// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package jobs_test

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/pisati-platform/pisati/internal/jobs"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
	"github.com/pisati-platform/pisati/internal/testtier"
)

func TestInsertTxAtRunsAtTime(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	inBubble(t, func(t *testing.T, s *store.Store) {
		var ts tries[testArgs]
		opts := jobs.DefaultOptions()
		c, _ := newClient(t, s, registry{do: func(_ context.Context, j *river.Job[testArgs]) error {
			ts.add(j)
			return nil
		}}, opts, half)
		ctx := t.Context()
		// A minute on: River's scheduler runs twelve times, and the Client
		// polls sixty times, before then, each a chance to run the job
		// early. Every second the Client runs costs real time in the
		// bubble, as each poll is a query. The minute covers the scheduler
		// and the poll, not every River maintenance service: none of the
		// ones Pisati sets runs at an interval between a minute and an
		// hour today. A maintainer added with such an interval would need
		// this window revisited, so that it too runs before the job's time.
		at := time.Now().Add(time.Minute)
		if err := s.InSQLTx(ctx, func(tx *sql.Tx, _ *storedb.Queries) error {
			queued, err := c.InsertTxAt(ctx, tx, testArgs{N: 1}, at)
			if !queued {
				t.Error("InsertTxAt did not queue the job")
			}
			return err
		}); err != nil {
			t.Fatalf("InsertTxAt: %v", err)
		}
		row := onlyRow(t, s)
		wantRow(t, row, "scheduled", 0)
		if !row.scheduledAt.Equal(at.UTC().Truncate(time.Millisecond)) {
			t.Errorf("the job is scheduled at %v, want %v", row.scheduledAt, at)
		}

		stop := start(t, c)
		// River's scheduler makes a scheduled job due every 5 s, and the
		// next poll fetches it.
		time.Sleep(time.Until(at) - time.Second)
		if n := len(ts.list()); n != 0 {
			t.Fatalf("the job ran %d times before its time", n)
		}
		time.Sleep(time.Second + schedulerEvery + opts.Poll + opts.Poll/10 + 100*time.Millisecond)
		if n := len(ts.list()); n != 1 {
			t.Fatalf("the job ran %d times after its time, want once", n)
		}
		wantRow(t, onlyRow(t, s), "completed", 1)
		stopped(t, stop)
	})
}

func TestInsertTxAtRefuses(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	c, _ := newClient(t, s, registry{}, jobs.DefaultOptions(), half)
	ctx := t.Context()
	at := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := s.InSQLTx(ctx, func(tx *sql.Tx, _ *storedb.Queries) error {
		if _, err := c.InsertTxAt(ctx, tx, unregisteredArgs{}, at); !errors.Is(err, jobs.ErrInvalid) {
			t.Errorf("InsertTxAt of a kind no worker runs: %v, want ErrInvalid", err)
		}
		if _, err := c.InsertTxAt(ctx, nil, testArgs{N: 1}, at); !errors.Is(err, jobs.ErrInvalid) {
			t.Errorf("InsertTxAt with no transaction: %v, want ErrInvalid", err)
		}
		if _, err := c.InsertTxAt(ctx, tx, nil, at); !errors.Is(err, jobs.ErrInvalid) {
			t.Errorf("InsertTxAt of no arguments: %v, want ErrInvalid", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if all := jobRows(t, s); len(all) != 0 {
		t.Errorf("a refused InsertTxAt left jobs: %+v", all)
	}
}

func TestRunningQueuesFromAWorker(t *testing.T) {
	t.Parallel()
	inBubble(t, func(t *testing.T, s *store.Store) {
		var mu sync.Mutex
		var refused []error
		opts := jobs.DefaultOptions()
		c, _ := newClient(t, s, registry{do: func(ctx context.Context, j *river.Job[testArgs]) error {
			return s.InSQLTx(ctx, func(tx *sql.Tx, _ *storedb.Queries) error {
				_, err := jobs.Running{}.InsertTx(ctx, tx, unregisteredArgs{})
				mu.Lock()
				refused = append(refused, err)
				mu.Unlock()
				if j.Args.N == 3 {
					return nil
				}
				_, err = jobs.Running{}.InsertTx(ctx, tx, testArgs{N: j.Args.N + 1})
				return err
			})
		}}, opts, half)
		insert(t, s, c, testArgs{N: 1})
		stop := start(t, c)
		time.Sleep(4 * (opts.Poll + opts.Poll/10 + 100*time.Millisecond))
		stopped(t, stop)
		all := jobRows(t, s)
		if len(all) != 3 {
			t.Fatalf("%d jobs, want the first and the two it led to: %+v", len(all), all)
		}
		for i, row := range all {
			wantRow(t, row, "completed", 1)
			if want := `{"n":` + string(rune('1'+i)) + `}`; row.args != want {
				t.Errorf("job %d has %s, want %s", i, row.args, want)
			}
		}
		mu.Lock()
		defer mu.Unlock()
		for _, err := range refused {
			if !errors.Is(err, jobs.ErrInvalid) {
				t.Errorf("Running.InsertTx of a kind no worker runs: %v, want ErrInvalid", err)
			}
			if _, ok := errors.AsType[*rivertype.UnknownJobKindError](err); !ok {
				t.Errorf("Running.InsertTx: %v; want it to wrap River's error for the kind", err)
			}
		}
	})
}

func TestRunningOutsideAWorker(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := t.Context()
	at := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := s.InSQLTx(ctx, func(tx *sql.Tx, _ *storedb.Queries) error {
		if _, err := (jobs.Running{}).InsertTx(ctx, tx, testArgs{N: 1}); err == nil {
			t.Error("Running.InsertTx outside a worker: no error")
		}
		if _, err := (jobs.Running{}).InsertTxAt(ctx, tx, testArgs{N: 1}, at); err == nil {
			t.Error("Running.InsertTxAt outside a worker: no error")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// waitingArgs are a kind of job queued once by its arguments while one
// waits, but not while one runs.
type waitingArgs struct {
	N int `json:"n"`
}

func (waitingArgs) Kind() string { return "test.waiting" }

func (waitingArgs) WaitingOnce() {}

func TestWaitingOnceQueuesWhileOneRuns(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ws := registry{}.workers(t)
	if err := river.AddWorkerSafely(ws, &worker[waitingArgs]{work: func(context.Context, *river.Job[waitingArgs]) error {
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	log, _ := newLogger()
	c, err := jobs.New(jobs.Deps{Store: s, Workers: ws, Clock: time.Now, Rand: half, Log: log, Options: jobs.DefaultOptions()})
	if err != nil {
		t.Fatal(err)
	}
	if q := insert(t, s, c, waitingArgs{N: 1}); !q[0] {
		t.Fatal("the first job was not queued")
	}
	if q := insert(t, s, c, waitingArgs{N: 1}, waitingArgs{N: 2}); q[0] || !q[1] {
		t.Errorf("queued %v, want the same arguments skipped while one waits, and others queued", q)
	}
	// Once the first runs, the same arguments are queued again: a change
	// made while a job runs gets a job of its own.
	if _, err := s.DB().ExecContext(t.Context(), `UPDATE river_job SET state = 'running' WHERE kind = 'test.waiting'
		AND json_extract(args, '$.n') = 1`); err != nil {
		t.Fatal(err)
	}
	if q := insert(t, s, c, waitingArgs{N: 1}); !q[0] {
		t.Error("the same arguments as a running job were not queued")
	}
	if q := insert(t, s, c, waitingArgs{N: 1}); q[0] {
		t.Error("the same arguments were queued twice while one waits")
	}
	// Through InsertTxAt, the same.
	ctx := t.Context()
	if err := s.InSQLTx(ctx, func(tx *sql.Tx, _ *storedb.Queries) error {
		queued, err := c.InsertTxAt(ctx, tx, waitingArgs{N: 2}, time.Now().Add(time.Hour))
		if queued {
			t.Error("InsertTxAt queued the same arguments while one waits")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if n := len(jobRows(t, s)); n != 3 {
		t.Errorf("%d jobs, want 3", n)
	}
}

// soonestArgs are a kind of job queued once while one waits, which an
// insert for now brings forward from a later time.
type soonestArgs struct {
	N int `json:"n"`
}

func (soonestArgs) Kind() string { return "test.soonest" }

func (soonestArgs) WaitingOnce() {}

func (soonestArgs) RunsSoonest() {}

// TestRunsSoonestBringsForward: a job of RunsSoonest arguments held for
// later is replaced by one due now when InsertTx asks for one now; one
// due now already, or an InsertTxAt for later, skips the insert as
// WaitingOnce does; and other WaitingOnce arguments held for later still
// skip an insert for now.
func TestRunsSoonestBringsForward(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ws := registry{}.workers(t)
	noop := func(context.Context, *river.Job[soonestArgs]) error { return nil }
	if err := errors.Join(
		river.AddWorkerSafely(ws, &worker[soonestArgs]{work: noop}),
		river.AddWorkerSafely(ws, &worker[waitingArgs]{work: func(context.Context, *river.Job[waitingArgs]) error {
			return nil
		}}),
	); err != nil {
		t.Fatal(err)
	}
	log, _ := newLogger()
	c, err := jobs.New(jobs.Deps{Store: s, Workers: ws, Clock: time.Now, Rand: half, Log: log, Options: jobs.DefaultOptions()})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	later := func(args river.JobArgs) bool {
		t.Helper()
		var queued bool
		if err := s.InSQLTx(ctx, func(tx *sql.Tx, _ *storedb.Queries) error {
			queued, err = c.InsertTxAt(ctx, tx, args, time.Now().Add(6*time.Hour))
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return queued
	}
	if !later(soonestArgs{N: 1}) || !later(waitingArgs{N: 1}) {
		t.Fatal("the jobs for later were not queued")
	}
	if later(soonestArgs{N: 1}) {
		t.Error("InsertTxAt queued the same RunsSoonest arguments while one waits")
	}
	if q := insert(t, s, c, soonestArgs{N: 1}, waitingArgs{N: 1}); !q[0] || q[1] {
		t.Errorf("queued %v, want the RunsSoonest job brought forward and the WaitingOnce one skipped", q)
	}
	if q := insert(t, s, c, soonestArgs{N: 1}); q[0] {
		t.Error("queued the same RunsSoonest arguments twice while one is due")
	}
	var states []string
	for _, r := range jobRows(t, s) {
		states = append(states, r.kind+" "+r.state)
	}
	if want := []string{"test.waiting scheduled", "test.soonest available"}; !slices.Equal(states, want) {
		t.Errorf("the jobs are %v, want %v", states, want)
	}
}

// TestRunsSoonestReplacesRetryable: a job of RunsSoonest arguments that
// failed and waits to be tried again later does not hold back an insert
// for now either: it is deleted, and the new one queued due now; a
// WaitingOnce job that waits to retry still skips its insert.
func TestRunsSoonestReplacesRetryable(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ws := registry{}.workers(t)
	if err := errors.Join(
		river.AddWorkerSafely(ws, &worker[soonestArgs]{work: func(context.Context, *river.Job[soonestArgs]) error {
			return nil
		}}),
		river.AddWorkerSafely(ws, &worker[waitingArgs]{work: func(context.Context, *river.Job[waitingArgs]) error {
			return nil
		}}),
	); err != nil {
		t.Fatal(err)
	}
	log, _ := newLogger()
	c, err := jobs.New(jobs.Deps{Store: s, Workers: ws, Clock: time.Now, Rand: half, Log: log, Options: jobs.DefaultOptions()})
	if err != nil {
		t.Fatal(err)
	}
	if q := insert(t, s, c, soonestArgs{N: 2}, waitingArgs{N: 2}); !q[0] || !q[1] {
		t.Fatalf("queued %v, want both", q)
	}
	// As River leaves a job whose try failed: retryable, due after its
	// backoff.
	if _, err := s.DB().ExecContext(t.Context(), `UPDATE river_job SET state = 'retryable', attempt = 1,
		scheduled_at = strftime('%Y-%m-%d %H:%M:%f', 'now', '+6 hours')`); err != nil {
		t.Fatal(err)
	}
	if q := insert(t, s, c, soonestArgs{N: 2}, waitingArgs{N: 2}); !q[0] || q[1] {
		t.Errorf("queued %v, want the RunsSoonest job queued for now and the WaitingOnce one skipped", q)
	}
	var states []string
	for _, r := range jobRows(t, s) {
		states = append(states, r.kind+" "+r.state)
	}
	if want := []string{"test.waiting retryable", "test.soonest available"}; !slices.Equal(states, want) {
		t.Errorf("the jobs are %v, want %v", states, want)
	}
}
