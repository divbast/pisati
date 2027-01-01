// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package jobs_test

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/riverqueue/river"

	"github.com/pisati-platform/pisati/internal/jobs"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// newStore returns a store at Pisati's schema, a copy of the package's
// template, in a new state directory of its own, and closes it when the
// test ends.
func newStore(t *testing.T) *store.Store {
	t.Helper()
	s, _ := templateDB.Store(t)
	return s
}

// inBubble runs f in a synctest bubble, with a store at Pisati's schema.
// The store is opened outside the bubble, so that the goroutine
// database/sql starts for it is the test's, not the bubble's. Inside,
// time.Now, River's timers and the clock the Client is given are one fake
// clock, which starts at midnight UTC, 1 January 2000.
func inBubble(t *testing.T, f func(t *testing.T, s *store.Store)) {
	t.Helper()
	s := newStore(t)
	synctest.Test(t, func(t *testing.T) {
		f(t, s)
	})
}

// testArgs are the arguments of the tests' own kind of job, test.job: N
// tells one job from another. Two jobs with the same N are one, as River
// queues a job only once by its arguments.
type testArgs struct {
	N int `json:"n"`
}

func (testArgs) Kind() string { return "test.job" }

func (testArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{UniqueOpts: river.UniqueOpts{ByArgs: true}}
}

// onceArgs are the arguments of test.once, a job that has one attempt
// only, so that a failure discards it at once.
type onceArgs struct {
	N int `json:"n"`
}

func (onceArgs) Kind() string { return "test.once" }

func (onceArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: 1}
}

// deliveryArgs are the arguments of test.delivery, a job of the
// deliveries queue.
type deliveryArgs struct {
	N int `json:"n"`
}

func (deliveryArgs) Kind() string { return "test.delivery" }

func (deliveryArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: jobs.QueueDeliveries}
}

// queuedArgs are the arguments of test.queued, a job of the queue Q.
type queuedArgs struct {
	Q string `json:"q"`
}

func (queuedArgs) Kind() string { return "test.queued" }

func (a queuedArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: a.Q}
}

// unregisteredArgs are a kind of job no worker runs.
type unregisteredArgs struct{}

func (unregisteredArgs) Kind() string { return "test.unregistered" }

// work is what a test's worker does with a job.
type work[T river.JobArgs] func(ctx context.Context, j *river.Job[T]) error

// worker runs jobs of T's kind with its work.
type worker[T river.JobArgs] struct {
	river.WorkerDefaults[T]
	work work[T]
}

func (w *worker[T]) Work(ctx context.Context, j *river.Job[T]) error {
	return w.work(ctx, j)
}

// registry is what a test's Client runs: test.job with do, test.once with
// once, test.delivery with delivery, each that is nil with work that
// succeeds.
type registry struct {
	do       work[testArgs]
	once     work[onceArgs]
	delivery work[deliveryArgs]
	queued   work[queuedArgs]
}

// workers returns r as River's registry of workers.
func (r registry) workers(t *testing.T) *river.Workers {
	t.Helper()
	ws := river.NewWorkers()
	do, once, delivery, queued := r.do, r.once, r.delivery, r.queued
	if queued == nil {
		queued = func(context.Context, *river.Job[queuedArgs]) error { return nil }
	}
	if delivery == nil {
		delivery = func(context.Context, *river.Job[deliveryArgs]) error { return nil }
	}
	if do == nil {
		do = func(context.Context, *river.Job[testArgs]) error { return nil }
	}
	if once == nil {
		once = func(context.Context, *river.Job[onceArgs]) error { return nil }
	}
	if err := errors.Join(
		river.AddWorkerSafely(ws, &worker[testArgs]{work: do}),
		river.AddWorkerSafely(ws, &worker[onceArgs]{work: once}),
		river.AddWorkerSafely(ws, &worker[deliveryArgs]{work: delivery}),
		river.AddWorkerSafely(ws, &worker[queuedArgs]{work: queued}),
	); err != nil {
		t.Fatal(err)
	}
	return ws
}

// newClient returns a Client on s that runs r with opts, reading the
// clock with time.Now (the bubble's fake clock inside one), its jitter
// from rnd, and logging to the recorder it returns.
func newClient(t *testing.T, s *store.Store, r registry, opts jobs.Options, rnd io.Reader) (*jobs.Client, *recorder) {
	t.Helper()
	log, rec := newLogger()
	c, err := jobs.New(jobs.Deps{Store: s, Workers: r.workers(t), Clock: time.Now, Rand: rnd, Log: log, Options: opts})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return c, rec
}

// insert queues each of args through c, in one transaction of s's that it
// commits, and returns whether InsertTx queued each.
func insert(t *testing.T, s *store.Store, c *jobs.Client, args ...river.JobArgs) []bool {
	t.Helper()
	ctx := t.Context()
	var queued []bool
	if err := s.InSQLTx(ctx, func(tx *sql.Tx, _ *storedb.Queries) error {
		for _, a := range args {
			ok, err := c.InsertTx(ctx, tx, a)
			if err != nil {
				return err
			}
			queued = append(queued, ok)
		}
		return nil
	}); err != nil {
		t.Fatalf("InsertTx: %v", err)
	}
	return queued
}

// start runs c until the stop function it returns is called, or the test
// ends. stop cancels Run's context, waits for Run to return and returns
// its error; calling it again returns the same.
func start(t *testing.T, c *jobs.Client) (stop func() error) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- c.Run(ctx)
	}()
	stop = sync.OnceValue(func() error {
		cancel()
		return <-done
	})
	t.Cleanup(func() {
		if err := stop(); err != nil {
			t.Errorf("Run: %v", err)
		}
	})
	return stop
}

// stopped calls stop, failing the test if Run returned an error.
func stopped(t *testing.T, stop func() error) {
	t.Helper()
	if err := stop(); err != nil {
		t.Fatalf("Run: %v", err)
	}
}

// jobRow is a row of river_job, as the tests read it.
type jobRow struct {
	id                        int64
	kind, state, args, errors string
	attempt, maxAttempts      int
	createdAt, scheduledAt    time.Time
	attemptedAt, finalizedAt  sql.NullTime
}

// riverTime is the layout in which River's SQLite driver writes a time:
// UTC, to the millisecond.
const riverTime = "2006-01-02 15:04:05.000"

// parseTime parses v, a time River's driver wrote, failing the test unless
// it is one.
func parseTime(t *testing.T, v string) time.Time {
	t.Helper()
	at, err := time.Parse(riverTime, v)
	if err != nil {
		t.Fatalf("a time in river_job, %q: %v", v, err)
	}
	return at
}

// jobRows returns every row of river_job, in the order they were added.
func jobRows(t *testing.T, s *store.Store) []jobRow {
	t.Helper()
	rows, err := s.DB().QueryContext(t.Context(), `SELECT id, kind, state, json(args), coalesce(json(errors), ''),
		attempt, max_attempts, created_at, scheduled_at, coalesce(attempted_at, ''), coalesce(finalized_at, '')
		FROM river_job ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var all []jobRow
	for rows.Next() {
		var j jobRow
		var created, scheduled, attempted, finalized string
		if err := rows.Scan(&j.id, &j.kind, &j.state, &j.args, &j.errors, &j.attempt, &j.maxAttempts, &created,
			&scheduled, &attempted, &finalized); err != nil {
			t.Fatal(errors.Join(err, rows.Close()))
		}
		j.createdAt, j.scheduledAt = parseTime(t, created), parseTime(t, scheduled)
		if attempted != "" {
			j.attemptedAt = sql.NullTime{Time: parseTime(t, attempted), Valid: true}
		}
		if finalized != "" {
			j.finalizedAt = sql.NullTime{Time: parseTime(t, finalized), Valid: true}
		}
		all = append(all, j)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		t.Fatal(err)
	}
	return all
}

// onlyRow returns the one row of river_job, failing the test unless there
// is exactly one.
func onlyRow(t *testing.T, s *store.Store) jobRow {
	t.Helper()
	all := jobRows(t, s)
	if len(all) != 1 {
		t.Fatalf("%d jobs, want 1: %+v", len(all), all)
	}
	return all[0]
}

// wantRow fails the test unless row is in state after attempt attempts.
func wantRow(t *testing.T, row jobRow, state string, attempt int) {
	t.Helper()
	if row.state != state || row.attempt != attempt {
		t.Errorf("job %d (%s %s): %s at attempt %d, want %s at attempt %d", row.id, row.kind, row.args, row.state,
			row.attempt, state, attempt)
	}
}

// logRecord is one record a recorder kept: its level, message and
// attributes, each value as slog resolves it.
type logRecord struct {
	level slog.Level
	msg   string
	attrs map[string]string
}

// recorder is a slog.Handler that keeps every record, for a test to read.
type recorder struct {
	mu      sync.Mutex
	records []logRecord
}

// newLogger returns a logger that writes to a new recorder.
func newLogger() (*slog.Logger, *recorder) {
	r := &recorder{}
	return slog.New(r), r
}

func (*recorder) Enabled(context.Context, slog.Level) bool { return true }

func (r *recorder) Handle(_ context.Context, rec slog.Record) error {
	attrs := map[string]string{}
	rec.Attrs(func(a slog.Attr) bool {
		attrs[a.Key] = a.Value.Resolve().String()
		return true
	})
	r.mu.Lock()
	defer r.mu.Unlock()
	r.records = append(r.records, logRecord{level: rec.Level, msg: rec.Message, attrs: attrs})
	return nil
}

// River and the Client log through the handler as given, so these need
// do nothing more than satisfy slog.Handler.
func (r *recorder) WithAttrs([]slog.Attr) slog.Handler { return r }
func (r *recorder) WithGroup(string) slog.Handler      { return r }

// all returns every record kept.
func (r *recorder) all() []logRecord {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]logRecord(nil), r.records...)
}

// find returns the records with the message msg.
func (r *recorder) find(msg string) []logRecord {
	var found []logRecord
	for _, rec := range r.all() {
		if rec.msg == msg {
			found = append(found, rec)
		}
	}
	return found
}

// atLeast returns the records at level or above.
func (r *recorder) atLeast(level slog.Level) []logRecord {
	var found []logRecord
	for _, rec := range r.all() {
		if rec.level >= level {
			found = append(found, rec)
		}
	}
	return found
}

// mentions reports whether any record's message or attribute value
// contains text.
func (r *recorder) mentions(text string) bool {
	for _, rec := range r.all() {
		if strings.Contains(rec.msg, text) {
			return true
		}
		for _, v := range rec.attrs {
			if strings.Contains(v, text) {
				return true
			}
		}
	}
	return false
}

// fixedRand is a random source each 8 bytes of which are the same, so
// that every retry the Client schedules gets the same jitter.
type fixedRand [8]byte

func (f fixedRand) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = f[i%len(f)]
	}
	return len(p), nil
}

// The random sources the tests use, and the number in [0, 1) the Client
// reads from each: its top 53 bits over 2^53.
var (
	lowest  = fixedRand{}                                               // 0
	half    = fixedRand{0x80}                                           // 0.5: no jitter
	highest = fixedRand{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff} // 1 - 2^-53
)

// at returns a function that always returns u, as Backoff's rnd.
func at(u float64) func() float64 {
	return func() float64 { return u }
}

// alternatingRand is a random source whose reads give 0 and then the
// highest number by turns.
type alternatingRand struct {
	mu    sync.Mutex
	reads int
}

func (a *alternatingRand) Read(p []byte) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	fill := byte(0)
	if a.reads%2 == 1 {
		fill = 0xff
	}
	a.reads++
	for i := range p {
		p[i] = fill
	}
	return len(p), nil
}

// failingRand is a random source that cannot be read.
type failingRand struct{}

func (failingRand) Read([]byte) (int, error) {
	return 0, errors.New("no randomness to be had")
}

// try is one try of a job, as its worker saw it: when it began, and the
// job as River gave it.
type try[T river.JobArgs] struct {
	at  time.Time
	job *river.Job[T]
}

// tries keeps the tries a test's worker sees, safe for use from River's
// goroutines.
type tries[T river.JobArgs] struct {
	mu  sync.Mutex
	all []try[T]
}

// add records a try of j, begun now.
func (ts *tries[T]) add(j *river.Job[T]) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.all = append(ts.all, try[T]{at: time.Now(), job: j})
}

// list returns every try recorded.
func (ts *tries[T]) list() []try[T] {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return append([]try[T](nil), ts.all...)
}
