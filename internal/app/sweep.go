// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/pisati-platform/pisati/internal/core/federation"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// rowBatch bounds how many rows one statement deletes or reads: a sweep
// transaction, so that a sweep holds the write lock only briefly at a
// time, and a batch of a list, so that a list holds no more rows than this
// in memory, however many it has to give.
const rowBatch = 500

// SweepName names a sweep in the log, as in "expired sessions": what it
// deletes, in a few plain words. The zero SweepName is none.
type SweepName string

// Sweep is one of the sweeps SweepEvery runs: Run deletes what has run
// out, and returns how many rows it deleted, or, for the check of the
// security log's chains, checks them, and returns how many it found
// broken; and What names it in the log.
type Sweep struct {
	What SweepName
	Run  func(context.Context) (int, error)
	// Counts is what Run's count is: rows deleted, the zero SweepCount,
	// or, for a check, what it found broken.
	Counts SweepCount
}

// SweepCount is what a Sweep's Run counts, which the log names it by. The
// zero SweepCount is rows deleted, as most sweeps count.
type SweepCount uint8

// What a sweep counts.
const (
	// SweepCountsDeleted is the rows a sweep deleted.
	SweepCountsDeleted SweepCount = iota
	// SweepCountsBroken is the chains a check found broken.
	SweepCountsBroken
)

// key returns the log key the count of a sweep that counts c goes under:
// deleted, or broken; deleted for a value that is not one of the
// constants, as for the zero SweepCount.
func (c SweepCount) key() string {
	switch c {
	case SweepCountsBroken:
		return "broken"
	case SweepCountsDeleted:
	}
	return "deleted"
}

// SweepNow runs each of sweeps once, one after another, as serve does
// before it starts serving, so that nothing is left to sweep from before
// it started, and no sweep runs beside its first requests. A sweep that
// fails is logged to log as a warning, naming the sweep by its What and
// saying how many rows it had deleted, or, for a check, how many it had
// found broken, as its Counts says, and the sweeps after it run. A
// sweep cut off because ctx ended is no failure, and is not logged, and
// no sweep after it starts. What a sweep committed before it was cut off
// stays deleted.
//
// It returns an error, sweeping nothing, for a nil log, no sweeps, or a
// sweep with no What or no Run, each a bug.
func SweepNow(ctx context.Context, log *slog.Logger, sweeps ...Sweep) error {
	if err := checkSweeps("app.SweepNow", log, sweeps); err != nil {
		return err
	}
	sweepRound(ctx, log, sweeps)
	return nil
}

// SweepEvery runs each of sweeps, one after another, each time every has
// passed, until ctx ends; it returns nil then. Every sweep of Pisati's runs
// this way, in the one goroutine that calls SweepEvery, after SweepNow has
// run them once: the expired sessions', the ended sessions' IDs past their
// cookies' life, the security log's, the daily check of its chains, the
// unenrolled accounts', the expired flows', the throttle's forgotten
// failures and expired device cookies, the expired one-time links', the
// ended invites', the expired notices', the expired share links', the
// followers' of servers that keep failing, the unused remote accounts', the
// activities' not delivered in time, the keys' of departed blogs, and the
// counts of session cookies that name no session, which web keeps in
// memory. One after another, they hold no more than one of the database's
// connections, and its write lock, at a time. Each round is as SweepNow's:
// a failure is logged and stops none of the others, and the next round runs
// on time.
//
// It returns an error at once, sweeping nothing, for an every that is not
// positive, and as SweepNow does.
func SweepEvery(ctx context.Context, log *slog.Logger, every time.Duration, sweeps ...Sweep) error {
	err := checkSweeps("app.SweepEvery", log, sweeps)
	if every <= 0 {
		err = errors.Join(err, fmt.Errorf("app.SweepEvery was given the interval %v, but it must be longer than 0, %s",
			every, bug))
	}
	if err != nil {
		return err
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
		sweepRound(ctx, log, sweeps)
	}
}

// checkSweeps returns an error, naming fn, for a nil log, no sweeps, or a
// sweep with no What or no Run.
func checkSweeps(fn string, log *slog.Logger, sweeps []Sweep) error {
	var errs []error
	if log == nil {
		errs = append(errs, fmt.Errorf("%s was given no logger, %s", fn, bug))
	}
	if len(sweeps) == 0 {
		errs = append(errs, fmt.Errorf("%s was given no sweep to run, %s", fn, bug))
	}
	for i, sw := range sweeps {
		if sw.What == "" || sw.Run == nil {
			errs = append(errs, fmt.Errorf("%s was given a sweep with no name or nothing to run, sweep number %d of %d, %s",
				fn, i+1, len(sweeps), bug))
		}
	}
	return errors.Join(errs...)
}

// sweepRound runs each of sweeps once, in turn, as SweepNow says.
func sweepRound(ctx context.Context, log *slog.Logger, sweeps []Sweep) {
	for _, sw := range sweeps {
		if ctx.Err() != nil {
			return
		}
		if n, err := sw.Run(ctx); err != nil && ctx.Err() == nil {
			log.WarnContext(ctx, "sweep did not finish", "sweep", sw.What, sw.Counts.key(), n, "error", err)
		}
	}
}

// sweepInBatches runs batch, which deletes at most rowBatch rows in the
// transaction it is given and returns how many it deleted, in one write
// transaction of s after another, until a batch deletes fewer than
// rowBatch, and returns how many rows they deleted in all. Each batch is
// given its transaction's opLog, written once that batch has committed.
// On an error it returns the error, and how many the batches before it
// deleted, which stay committed.
func sweepInBatches(ctx context.Context, s *store.Store, batch func(context.Context, *storedb.Queries, *opLog) (int64, error)) (int, error) {
	removed := 0
	for {
		var n int64
		if err := inTx(ctx, s, func(q *storedb.Queries, ops *opLog) error {
			var err error
			n, err = batch(ctx, q, ops)
			return err
		}); err != nil {
			return removed, err
		}
		removed += int(n)
		if n < rowBatch {
			return removed, nil
		}
	}
}

// unusedAccountAge is how long a remote account no row names is kept
// after it was last used.
const unusedAccountAge = 30 * 24 * time.Hour

// deadHostMsg is what the operator's log is told, once, of each server
// whose deliveries failed on federation.DeadDays different days with none
// arriving between, with its host and how many followers it lost.
const deadHostMsg = "a server that failed on 7 different days lost its followers"

// SweepDeadHosts removes the followers of each server whose deliveries
// failed on federation.DeadDays different UTC days, however far apart,
// with none arriving between, as Mastodon does. It removes the deliveries
// still waiting for the server too, and forgets it, one write transaction
// for each, so that it loses them once: a server that fails again counts
// its days from none. Many failures on one day count once, and a delivery
// that arrives starts the count again. Each server is logged once, at
// warning, with its host and how many followers it lost. It returns how
// many followers it removed.
func (f *Federation) SweepDeadHosts(ctx context.Context) (int, error) {
	if err := f.Made(); err != nil {
		return 0, err
	}
	removed := 0
	for {
		hosts, err := f.store.Queries().DeadHosts(ctx, storedb.DeadHostsParams{
			Days: sql.NullInt64{Int64: federation.DeadDays, Valid: true}, Max: rowBatch,
		})
		if err != nil {
			return removed, fmt.Errorf("the failing servers cannot be read from the database: %w", err)
		}
		for _, h := range hosts {
			n, err := f.dropHost(ctx, h)
			removed += n
			if err != nil {
				return removed, err
			}
		}
		if len(hosts) < rowBatch {
			return removed, nil
		}
	}
}

// dropHost removes the followers of the server host and the deliveries
// waiting for it, and forgets it, in one write transaction, and returns
// how many followers it removed. It reads the server's failing days again
// in that transaction, and removes nothing from a server that is no
// longer dead: a delivery that arrived since the sweep found it started
// its count again.
func (f *Federation) dropHost(ctx context.Context, host string) (int, error) {
	removed := 0
	err := inTx(ctx, f.store, func(q *storedb.Queries, ops *opLog) error {
		removed = 0
		h, err := q.RemoteHost(ctx, host)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return nil
		case err != nil:
			return fmt.Errorf("a failing server cannot be read from the database: %w", err)
		case !federation.HostDead(h.FailingDays.Int64):
			return nil
		}
		for {
			n, err := q.DeleteFollowersOfHost(ctx, storedb.DeleteFollowersOfHostParams{Host: host, Max: removeBatch})
			if err != nil {
				return fmt.Errorf("the followers of a dead server cannot be removed from the database: %w", err)
			}
			removed += int(n)
			if n < removeBatch {
				break
			}
		}
		for {
			n, err := q.DeleteOutboxInboxesOfHost(ctx, storedb.DeleteOutboxInboxesOfHostParams{Host: host, Max: removeBatch})
			if err != nil {
				return fmt.Errorf("the deliveries to a dead server cannot be removed from the database: %w", err)
			}
			if n < removeBatch {
				break
			}
		}
		if _, err := q.DeleteRemoteHost(ctx, host); err != nil {
			return fmt.Errorf("a dead server cannot be forgotten in the database: %w", err)
		}
		n := removed
		ops.add(func(ctx context.Context) {
			f.log.WarnContext(ctx, deadHostMsg, "host", host, "followers", n)
		})
		return nil
	})
	if err != nil {
		return 0, err
	}
	return removed, nil
}

// SweepUnusedAccounts deletes the remote accounts that no follow, like,
// boost or mention names and that were last used unusedAccountAge ago or
// more, in batches, and returns how many it deleted.
func (f *Federation) SweepUnusedAccounts(ctx context.Context) (int, error) {
	if err := f.Made(); err != nil {
		return 0, err
	}
	before := f.clock().Add(-unusedAccountAge).UnixMilli() + 1
	return sweepInBatches(ctx, f.store, func(ctx context.Context, q *storedb.Queries, _ *opLog) (int64, error) {
		n, err := q.DeleteUnusedRemoteActors(ctx, storedb.DeleteUnusedRemoteActorsParams{UsedBefore: before, Max: rowBatch})
		if err != nil {
			return 0, fmt.Errorf("the unused remote accounts cannot be deleted from the database: %w", err)
		}
		return n, nil
	})
}

// oldActivityAge is how long an activity that is not delivered is kept
// after it was made. Delivery gives up after about 2 days, so one this old
// was left by a delivery or a fan-out that ended without removing it.
const oldActivityAge = unusedAccountAge

// SweepOldOutbox deletes the activities made oldActivityAge ago or more
// that are still in the outbox, with their recipients, in batches, and
// returns how many it deleted.
func (f *Federation) SweepOldOutbox(ctx context.Context) (int, error) {
	if err := f.Made(); err != nil {
		return 0, err
	}
	before := f.clock().Add(-oldActivityAge).UnixMilli() + 1
	return sweepInBatches(ctx, f.store, func(ctx context.Context, q *storedb.Queries, _ *opLog) (int64, error) {
		n, err := q.DeleteOldOutbox(ctx, storedb.DeleteOldOutboxParams{MadeBefore: before, Max: rowBatch})
		if err != nil {
			return 0, fmt.Errorf("the old activities cannot be deleted from the outbox: %w", err)
		}
		return n, nil
	})
}

// SweepDepartedKeys erases the keys of the departed actors that have no
// activity left to send, in batches, and returns how many it erased: a
// delivery erases one as its last activity is done, and this catches any
// whose last activity went otherwise. SweepOldOutbox runs before it, so
// that a key goes in the same round as the last activity that held it.
func (f *Federation) SweepDepartedKeys(ctx context.Context) (int, error) {
	if err := f.Made(); err != nil {
		return 0, err
	}
	return sweepInBatches(ctx, f.store, func(ctx context.Context, q *storedb.Queries, _ *opLog) (int64, error) {
		n, err := q.EraseDepartedKeys(ctx, rowBatch)
		if err != nil {
			return 0, fmt.Errorf("the keys of departed actors cannot be erased: %w", err)
		}
		return n, nil
	})
}
