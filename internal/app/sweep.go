// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/divbast/pisati/internal/store"
	"github.com/divbast/pisati/internal/store/storedb"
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
// passed, until ctx ends; it returns nil then. Every sweep of Pisati's
// runs this way, in the one goroutine that calls SweepEvery, after
// SweepNow has run them once: the expired sessions', the ended sessions'
// IDs past their cookies' life, the security log's, the daily check of
// its chains, the unenrolled
// accounts', the expired flows', the throttle's forgotten failures and
// expired device cookies, the expired one-time links', the ended invites',
// the expired notices', the expired share links', and the counts of
// session cookies
// that name no session, which web keeps in memory. One after another, they
// hold no more than one of the database's connections, and its write
// lock, at a time. Each round is as SweepNow's: a failure is logged and
// stops none of the others, and the next round runs on time.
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
