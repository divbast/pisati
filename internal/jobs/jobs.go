// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package jobs runs Pisati's effects as jobs, on River, in its database's
// job tables. A use case queues each effect with InsertTx, in the
// transaction of the change that causes it (store.Store.InSQLTx), so that
// the effect is queued if and only if the change commits: a transactional
// outbox. Run works the jobs due, each with the worker registered for its
// kind, tries a failed job again after a backoff, and cancels one whose
// worker panics. River's own services, which Run's Client owns, record
// the outcomes, give back a try that a stopped process left running, and
// delete finished jobs once they are past their retention.
//
// A job runs at least once, not exactly once: a try that Pisati's process
// did not see to its end runs again once River finds it stuck,
// Options.RescueAfter after it began. Every worker must therefore be
// idempotent. A job's arguments hold IDs only, never a secret or personal
// data: River keeps them as JSON, and its log records name a job's ID,
// kind and error.
package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"sync/atomic"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riversqlite"
	"github.com/riverqueue/river/rivertype"

	"github.com/pisati-platform/pisati/internal/explain"
	"github.com/pisati-platform/pisati/internal/store"
)

// ErrInvalid is something New or InsertTx refuses: a missing dependency,
// Options outside their range, or a job no worker runs. Every error the
// package returns for one wraps it and says which rule.
var ErrInvalid = errors.New("invalid")

// QueueDeliveries is the queue of the jobs that send activities to other
// servers and fan them out, which runs on workers of its own
// (Options.DeliveryWorkers), so that a backlog of deliveries never holds
// back a job of the default queue, such as a scheduled post's.
const QueueDeliveries = "deliveries"

// QueueMail is the queue of the job that sends account and blog mail,
// one message at a time, on workers of its own (Options.MailWorkers), so
// that a long newsletter never holds a worker an account message needs.
const QueueMail = "mail"

// QueueBulk is the queue of the jobs that send mail to many, a chunk at a
// time, and take a newsletter's snapshot, on workers of their own
// (Options.BulkWorkers).
const QueueBulk = "bulk-mail"

// Options are how a Client runs its jobs, each mapped onto River's
// configuration. New refuses Options with any field outside its range,
// the zero Options included. DefaultOptions returns the values Pisati
// runs with.
type Options struct {
	// Workers is how many jobs run at once, each on a goroutine of its
	// own: the MaxWorkers of River's default queue. 1 to 10,000.
	Workers int
	// DeliveryWorkers is how many jobs of QueueDeliveries run at once,
	// beside Workers: the MaxWorkers of that queue. 1 to 10,000.
	DeliveryWorkers int
	// MailWorkers is how many jobs of QueueMail run at once: the
	// MaxWorkers of that queue. 1 to 10,000.
	MailWorkers int
	// BulkWorkers is how many jobs of QueueBulk run at once: the
	// MaxWorkers of that queue. 1 to 10,000.
	BulkWorkers int
	// JobTimeout is how long one try may run, after which its context
	// ends with context.DeadlineExceeded, and the try counts as failed.
	// Positive.
	JobTimeout time.Duration
	// RescueAfter is how long after a try began River gives it back, as
	// one that a stopped process left running, its try counted. Longer
	// than JobTimeout, so that a try whose worker returns once its context
	// ends has ended before then. A worker that ignores its context may
	// still be running when River gives its try back, and its job then
	// runs twice at once.
	RescueAfter time.Duration
	// BackoffBase is how long a job waits after its first failed attempt,
	// doubling after each attempt after it up to BackoffCap. Positive,
	// with BackoffCap no shorter.
	BackoffBase, BackoffCap time.Duration
	// Jitter moves each wait by up to this fraction of it either way, so
	// that jobs that failed together are not all tried again together.
	// In [0, 1).
	Jitter float64
	// MaxAttempts is how many attempts a job has before River discards
	// it. At least 1.
	MaxAttempts int
	// Poll is how often Run looks for jobs that are due: River runs in
	// poll-only mode, which opens nothing but the database. At least
	// River's shortest wait between fetches, 100 ms.
	Poll time.Duration
	// Drain is how long Run takes at most to stop, once its context ends:
	// the tries then running may go on for Drain less Reserve, after
	// which River ends their contexts, and Reserve is left to record
	// their outcomes. Positive.
	Drain time.Duration
	// Reserve is the end of Drain kept for recording the outcomes of the
	// tries cut off. Positive, and shorter than Drain.
	Reserve time.Duration
	// KeepDone is how long a job is kept once it is completed, and
	// KeepDead how long once it is discarded or cancelled, before River
	// deletes it. A job's arguments stay taken, for a job queued once by
	// them, as long as it is kept completed. Positive.
	KeepDone, KeepDead time.Duration
}

// DefaultJobTimeout is the time limit on each try that DefaultOptions
// gives, which the mail jobs' budgets are set against.
const DefaultJobTimeout = 5 * time.Minute

// DefaultOptions returns the Options Pisati runs with: 4 workers, 8
// more for the deliveries queue, 1 for the mail queue and 2 for the bulk
// mail queue, a 5 min
// time limit on each try, a try given back 6 min after it began, a
// backoff of 30 s doubling to 6 h with ±20% jitter, 12 attempts, a poll
// every second, an 8 s drain whose last second is kept for recording
// outcomes, and completed jobs kept for 7 days and failed ones for 30.
func DefaultOptions() Options {
	return Options{
		Workers:         4,
		DeliveryWorkers: 8,
		MailWorkers:     1,
		BulkWorkers:     2,
		JobTimeout:      DefaultJobTimeout,
		RescueAfter:     6 * time.Minute,
		BackoffBase:     30 * time.Second,
		BackoffCap:      6 * time.Hour,
		Jitter:          0.2,
		MaxAttempts:     12,
		Poll:            time.Second,
		Drain:           8 * time.Second,
		Reserve:         time.Second,
		KeepDone:        7 * 24 * time.Hour,
		KeepDead:        30 * 24 * time.Hour,
	}
}

// problems returns an error for each field of o outside its range.
func (o Options) problems() []error {
	errs := o.workerProblems()
	if o.MaxAttempts < 1 {
		errs = append(errs, badOptions("MaxAttempts is %d, but it must be at least 1", o.MaxAttempts))
	}
	errs = append(errs, o.durationProblems()...)
	if o.RescueAfter > 0 && o.RescueAfter <= o.JobTimeout {
		errs = append(errs, badOptions("RescueAfter is %v, but it must be longer than JobTimeout, %v", o.RescueAfter,
			o.JobTimeout))
	}
	if o.Poll < river.FetchCooldownDefault {
		errs = append(errs, badOptions("Poll is %v, but it must be at least %v, the shortest wait between River's fetches",
			o.Poll, river.FetchCooldownDefault))
	}
	if o.BackoffCap < o.BackoffBase {
		errs = append(errs, badOptions("BackoffCap is %v, but it must be no shorter than BackoffBase, %v",
			o.BackoffCap, o.BackoffBase))
	}
	if o.Reserve > 0 && o.Reserve >= o.Drain {
		errs = append(errs, badOptions("Reserve is %v, but it must be shorter than Drain, %v", o.Reserve, o.Drain))
	}
	if math.IsNaN(o.Jitter) || o.Jitter < 0 || o.Jitter >= 1 {
		errs = append(errs, badOptions("Jitter is %v, but it must be at least 0 and below 1", o.Jitter))
	}
	return errs
}

// workerProblems returns an error for each worker count of o outside
// its range.
func (o Options) workerProblems() []error {
	var errs []error
	if o.Workers < 1 || o.Workers > river.QueueNumWorkersMax {
		errs = append(errs, badOptions("Workers is %d, but it must be from 1 to %d", o.Workers, river.QueueNumWorkersMax))
	}
	for _, w := range []struct {
		name  string
		value int
	}{
		{"DeliveryWorkers", o.DeliveryWorkers},
		{"MailWorkers", o.MailWorkers},
		{"BulkWorkers", o.BulkWorkers},
	} {
		if w.value < 1 || w.value > river.QueueNumWorkersMax {
			errs = append(errs, badOptions("%s is %d, but it must be from 1 to %d", w.name, w.value,
				river.QueueNumWorkersMax))
		}
	}
	return errs
}

// durationProblems returns an error for each of o's durations that is not
// longer than 0.
func (o Options) durationProblems() []error {
	var errs []error
	for _, d := range []struct {
		name  string
		value time.Duration
	}{
		{"JobTimeout", o.JobTimeout},
		{"RescueAfter", o.RescueAfter},
		{"BackoffBase", o.BackoffBase},
		{"Drain", o.Drain},
		{"Reserve", o.Reserve},
		{"KeepDone", o.KeepDone},
		{"KeepDead", o.KeepDead},
	} {
		if d.value <= 0 {
			errs = append(errs, badOptions("%s is %v, but it must be longer than 0", d.name, d.value))
		}
	}
	return errs
}

// badOptions is the error for Options whose field breaks its rule, as
// format and args say: a bug in Pisati, which gives its Options in code.
func badOptions(format string, args ...any) error {
	return explain.New(ErrInvalid, "jobs.New was given Options whose %s, which is a bug in Pisati",
		fmt.Sprintf(format, args...))
}

// Deps is what New builds a Client from.
type Deps struct {
	// Store is the open database whose job tables hold the jobs.
	Store *store.Store
	// Workers is River's registry of a worker for each kind of job. New
	// keeps it as it is: register every worker before New.
	Workers *river.Workers
	// Clock gives the time each insert, try, retry and outcome is
	// recorded at, and the time River's elector, producer and scheduler
	// read: time.Now in Pisati, as River's services that measure an age
	// read time.Now themselves. It is called from many goroutines at
	// once, so it must be safe for concurrent use.
	Clock func() time.Time
	// Rand is the source of the backoff's jitter, crypto/rand.Reader in
	// Pisati. It is read from one goroutine at a time.
	Rand io.Reader
	// Log receives the Client's events, and River's own at warning level
	// and above.
	Log *slog.Logger
	// Options are how the Client runs.
	Options Options
}

// Client queues jobs in a Store's job tables, and runs them once Run is
// called; a Client that never runs is one that only queues. Make one
// with New. Its methods are safe for concurrent use. The zero Client
// holds nothing: InsertTx and Run return an error.
type Client struct {
	river *river.Client[*sql.Tx]
	log   *slog.Logger
	opts  Options
	// ran is set by the first Run, so that every later one is refused.
	ran atomic.Bool
	// stopping is set once Run's context has ended, for the middleware
	// that gives back the tries the stop cuts off.
	stopping atomic.Bool
}

// New returns a Client of d.Store's job tables, which runs each job with
// the worker d.Workers holds for its kind. River runs in poll-only mode,
// so that it opens nothing but the database: no listener, process or
// connection out. River reads its time from d.Clock, through its
// configuration for tests, as in production: every one of its services
// takes that clock. Those that measure an age read time.Now themselves:
// the job cleaner, the rescuer, the queue and notification cleaners, and
// the reindexer's schedule.
//
// New returns an error wrapping ErrInvalid, naming every problem at once,
// when d.Store is not open, d.Workers, d.Clock, d.Rand or d.Log is nil,
// or d.Options has a field outside its range.
func New(d Deps) (*Client, error) {
	var errs []error
	const bug = "which is a bug in Pisati"
	if d.Store.DB() == nil {
		errs = append(errs, explain.New(ErrInvalid, "jobs.New was given a store that is not open, %s", bug))
	}
	if d.Workers == nil {
		errs = append(errs, explain.New(ErrInvalid, "jobs.New was given no registry of workers, %s", bug))
	}
	if d.Clock == nil {
		errs = append(errs, explain.New(ErrInvalid, "jobs.New was given no clock, %s", bug))
	}
	if d.Rand == nil {
		errs = append(errs, explain.New(ErrInvalid, "jobs.New was given no random source, %s", bug))
	}
	if d.Log == nil {
		errs = append(errs, explain.New(ErrInvalid, "jobs.New was given no logger, %s", bug))
	}
	errs = append(errs, d.Options.problems()...)
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	o := d.Options
	c := &Client{log: d.Log, opts: o}
	policy := newRetryPolicy(d.Clock, o, d.Rand, d.Log)
	rc, err := river.NewClient(riversqlite.New(d.Store.DB()), &river.Config{
		CancelledJobRetentionPeriod: o.KeepDead,
		CompletedJobRetentionPeriod: o.KeepDone,
		DiscardedJobRetentionPeriod: o.KeepDead,
		ErrorHandler:                errorHandler{policy: policy, log: d.Log},
		FetchPollInterval:           o.Poll,
		JobTimeout:                  o.JobTimeout,
		Logger:                      slog.New(fromRiver{inner: d.Log.Handler(), stopping: &c.stopping}),
		MaxAttempts:                 o.MaxAttempts,
		Middleware:                  []rivertype.Middleware{&workerMiddleware{client: c}},
		PollOnly:                    true,
		Queues: map[string]river.QueueConfig{
			river.QueueDefault: {MaxWorkers: o.Workers},
			QueueDeliveries:    {MaxWorkers: o.DeliveryWorkers},
			QueueMail:          {MaxWorkers: o.MailWorkers},
			QueueBulk:          {MaxWorkers: o.BulkWorkers},
		},
		// River's reindexer runs at midnight UTC, and its own list of
		// indexes names three that its SQLite schema does not have, for
		// which it would log a warning each night: these are the ones its
		// migrations make.
		ReindexerIndexNames: []string{
			"river_job_kind",
			"river_job_prioritized_fetching_index",
			"river_job_state_and_finalized_at_index",
			"river_job_unique_idx",
		},
		RescueStuckJobsAfter: o.RescueAfter,
		RetryPolicy:          policy,
		SoftStopTimeout:      o.Drain - o.Reserve,
		Test:                 river.TestConfig{Time: clock{now: d.Clock}},
		Workers:              d.Workers,
	})
	if err != nil {
		return nil, explain.New(errors.Join(ErrInvalid, err), "River refuses the settings jobs.New gives it, %s: %s", bug,
			err)
	}
	c.river = rc
	return c, nil
}

// InsertTx queues a job of args' kind, with args, in tx, the caller's
// transaction (store.Store.InSQLTx), so that the job commits or rolls back
// with the change that causes it. River runs it once the transaction has
// committed, at a running Client's next poll. It reports whether it
// queued the job: false, with no error, when River skipped it as a
// duplicate, as args' InsertOpts may ask for jobs unique by their
// arguments. It reads no clock but the Client's.
//
// A kind for which the Client has no worker is refused with an error
// wrapping ErrInvalid, and River's *rivertype.UnknownJobKindError; so are
// a nil args or tx. Either way, InsertTx writes nothing, and the
// transaction stays the caller's to commit or roll back.
func (c *Client) InsertTx(ctx context.Context, tx *sql.Tx, args river.JobArgs) (bool, error) {
	if c == nil || c.river == nil {
		return false, errors.New("jobs.Client.InsertTx was called on a Client that jobs.New did not make, which is a " +
			"bug in Pisati")
	}
	return insertTx(ctx, c.river, tx, args, nil)
}

// InsertTxAt queues a job as InsertTx does, refusing what it refuses, to
// run no earlier than at: River holds it as scheduled until then, and a
// running Client runs it at its first poll after River's scheduler has
// made it due, within seconds of at.
func (c *Client) InsertTxAt(ctx context.Context, tx *sql.Tx, args river.JobArgs, at time.Time) (bool, error) {
	if c == nil || c.river == nil {
		return false, errors.New("jobs.Client.InsertTxAt was called on a Client that jobs.New did not make, which is " +
			"a bug in Pisati")
	}
	return insertTx(ctx, c.river, tx, args, &river.InsertOpts{ScheduledAt: at})
}

// Running queues jobs through the Client that runs the job whose worker
// calls it, which River puts in the context it gives the worker: so a
// worker queues the next job without holding the Client, which is made
// only once every worker is. Its methods are InsertTx's and InsertTxAt's,
// refusing what they refuse, and given a context that is not a worker's,
// they return an error. The zero Running is ready to use.
type Running struct{}

// InsertTx queues a job as Client.InsertTx does, through the Client
// running the worker whose context ctx is.
func (Running) InsertTx(ctx context.Context, tx *sql.Tx, args river.JobArgs) (bool, error) {
	rc, err := river.ClientFromContextSafely[*sql.Tx](ctx)
	if err != nil {
		return false, explain.Wrap(err, "jobs.Running.InsertTx was called outside a worker, which is a bug in Pisati")
	}
	return insertTx(ctx, rc, tx, args, nil)
}

// InsertTxAt queues a job as Client.InsertTxAt does, through the Client
// running the worker whose context ctx is.
func (Running) InsertTxAt(ctx context.Context, tx *sql.Tx, args river.JobArgs, at time.Time) (bool, error) {
	rc, err := river.ClientFromContextSafely[*sql.Tx](ctx)
	if err != nil {
		return false, explain.Wrap(err, "jobs.Running.InsertTxAt was called outside a worker, which is a bug in Pisati")
	}
	return insertTx(ctx, rc, tx, args, &river.InsertOpts{ScheduledAt: at})
}

// insertTx queues a job of args' kind through rc, in tx, with opts, nil
// for args' own: see Client.InsertTx.
func insertTx(ctx context.Context, rc *river.Client[*sql.Tx], tx *sql.Tx, args river.JobArgs, opts *river.InsertOpts) (bool,
	error,
) {
	if args == nil {
		return false, explain.New(ErrInvalid, "jobs.Client.InsertTx was given no job, which is a bug in Pisati")
	}
	if tx == nil {
		return false, explain.New(ErrInvalid, "jobs.Client.InsertTx was given no transaction for a %s job, which is a "+
			"bug in Pisati", args.Kind())
	}
	if _, soonest := args.(RunsSoonest); soonest && opts == nil {
		if err := dropLaterWith(ctx, tx, args); err != nil {
			return false, err
		}
	}
	if _, once := args.(WaitingOnce); once {
		waiting, err := waitingWith(ctx, tx, args)
		if err != nil {
			return false, err
		}
		if waiting {
			return false, nil
		}
	}
	res, err := rc.InsertTx(ctx, tx, args, opts)
	if unknown, ok := errors.AsType[*rivertype.UnknownJobKindError](err); ok {
		return false, explain.New(errors.Join(ErrInvalid, unknown), "Pisati cannot queue a %s job, as no worker for "+
			"that kind is registered, which is a bug in Pisati", args.Kind())
	}
	if err != nil {
		return false, explain.Wrap(err, "Pisati cannot queue a %s job", args.Kind())
	}
	return !res.UniqueSkippedAsDuplicate, nil
}

// WaitingOnce marks job arguments that are queued once by their kind and
// arguments while a job of them waits, as River's unique jobs are, but
// not while one runs: a change that commits while such a job runs, after
// the job has read what the change touches, gets a job of its own. River's
// own uniqueness always counts a running job, which is why this is
// Pisati's. The check is made in the inserting transaction, which holds
// the database's write lock, so two inserts never both pass it.
type WaitingOnce interface {
	river.JobArgs
	// WaitingOnce marks the type; it does nothing.
	WaitingOnce()
}

// RunsSoonest marks WaitingOnce job arguments for which an insert that
// asks for a run now, through InsertTx, is never skipped for a job of
// them that waits for a later time, scheduled or waiting to be tried
// again after a failed try: that job is deleted, and the new one queued
// due now. So a job that queues itself again for later, as one that
// retries its work at a set time does, or one whose tries failed, as one
// left from a start without its worker does, never holds back work that
// is due now. A job due now already still skips the insert, as with
// WaitingOnce, and InsertTxAt skips it for any job that waits.
type RunsSoonest interface {
	WaitingOnce
	// RunsSoonest marks the type; it does nothing.
	RunsSoonest()
}

// dropLaterWith deletes, in tx, the jobs of args' kind and arguments
// that River holds for a later time: scheduled, or retryable after a
// failed try. None of them runs.
func dropLaterWith(ctx context.Context, tx *sql.Tx, args river.JobArgs) error {
	encoded, err := json.Marshal(args)
	if err != nil {
		return explain.Wrap(err, "Pisati cannot write the arguments of a %s job as JSON", args.Kind())
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM river_job WHERE kind = ? AND state IN ('scheduled', 'retryable')
		AND json(args) = json(?)`, args.Kind(), string(encoded)); err != nil {
		return explain.Wrap(err, "Pisati cannot bring a %s job forward", args.Kind())
	}
	return nil
}

// waitingWith reports whether a job of args' kind and arguments waits in
// the job tables, as tx sees them: available, scheduled, pending or
// retryable.
func waitingWith(ctx context.Context, tx *sql.Tx, args river.JobArgs) (bool, error) {
	encoded, err := json.Marshal(args)
	if err != nil {
		return false, explain.Wrap(err, "Pisati cannot write the arguments of a %s job as JSON", args.Kind())
	}
	var waiting bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM river_job WHERE kind = ?
		AND state IN ('available', 'scheduled', 'pending', 'retryable') AND json(args) = json(?))`, args.Kind(),
		string(encoded)).Scan(&waiting); err != nil {
		return false, explain.Wrap(err, "Pisati cannot tell whether a %s job waits already", args.Kind())
	}
	return waiting, nil
}
