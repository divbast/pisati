// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package jobs_test

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/divbast/pisati/internal/jobs"
	"github.com/divbast/pisati/internal/store"
	"github.com/divbast/pisati/internal/store/storedb"
)

func TestInsertTxAtRunsAtTime(t *testing.T) {
	inBubble(t, func(t *testing.T, s *store.Store) {
		var ts tries[testArgs]
		opts := jobs.DefaultOptions()
		c, _ := newClient(t, s, registry{do: func(_ context.Context, j *river.Job[testArgs]) error {
			ts.add(j)
			return nil
		}}, opts, half)
		ctx := t.Context()
		at := time.Now().Add(time.Hour)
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
