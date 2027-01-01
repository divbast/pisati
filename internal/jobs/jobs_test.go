// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package jobs_test

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/riverqueue/river/rivertype"

	"github.com/pisati-platform/pisati/internal/jobs"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

func TestNewRefusesInvalid(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	log, _ := newLogger()
	good := jobs.Deps{
		Store: s, Workers: registry{}.workers(t), Clock: time.Now, Rand: rand.Reader, Log: log,
		Options: jobs.DefaultOptions(),
	}
	if _, err := jobs.New(good); err != nil {
		t.Fatalf("New with every dependency: %v", err)
	}

	// Every problem at once, each named.
	err := func() error {
		_, err := jobs.New(jobs.Deps{})
		return err
	}()
	if !errors.Is(err, jobs.ErrInvalid) {
		t.Fatalf("New of nothing: %v, want ErrInvalid", err)
	}
	for _, want := range []string{
		"store", "workers", "clock", "random source", "logger",
		"Workers", "DeliveryWorkers", "MailWorkers", "BulkWorkers", "JobTimeout", "RescueAfter", "BackoffBase", "MaxAttempts", "Poll", "Drain", "Reserve",
		"KeepDone", "KeepDead",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("New of nothing: %q; want it to name %s", err, want)
		}
	}

	for _, c := range []struct {
		name   string
		change func(*jobs.Deps)
		names  string
	}{
		{"an unopened store", func(d *jobs.Deps) { d.Store = new(store.Store) }, "store"},
		{"no workers", func(d *jobs.Deps) { d.Workers = nil }, "workers"},
		{"no clock", func(d *jobs.Deps) { d.Clock = nil }, "clock"},
		{"no random source", func(d *jobs.Deps) { d.Rand = nil }, "random source"},
		{"no logger", func(d *jobs.Deps) { d.Log = nil }, "logger"},
		{"no workers to run at once", func(d *jobs.Deps) { d.Options.Workers = 0 }, "Workers"},
		{"too many workers to run at once", func(d *jobs.Deps) { d.Options.Workers = 10_001 }, "Workers"},
		{"no delivery workers", func(d *jobs.Deps) { d.Options.DeliveryWorkers = 0 }, "DeliveryWorkers"},
		{"too many delivery workers", func(d *jobs.Deps) { d.Options.DeliveryWorkers = 10_001 }, "DeliveryWorkers"},
		{"no mail workers", func(d *jobs.Deps) { d.Options.MailWorkers = 0 }, "MailWorkers"},
		{"too many mail workers", func(d *jobs.Deps) { d.Options.MailWorkers = 10_001 }, "MailWorkers"},
		{"no bulk mail workers", func(d *jobs.Deps) { d.Options.BulkWorkers = 0 }, "BulkWorkers"},
		{"too many bulk mail workers", func(d *jobs.Deps) { d.Options.BulkWorkers = 10_001 }, "BulkWorkers"},
		{"no job timeout", func(d *jobs.Deps) { d.Options.JobTimeout = 0 }, "JobTimeout"},
		{"no rescue time", func(d *jobs.Deps) { d.Options.RescueAfter = 0 }, "RescueAfter"},
		{"a rescue time no longer than the job timeout", func(d *jobs.Deps) {
			d.Options.RescueAfter = d.Options.JobTimeout
		}, "RescueAfter"},
		{"no backoff", func(d *jobs.Deps) { d.Options.BackoffBase = 0 }, "BackoffBase"},
		{"a cap below the backoff", func(d *jobs.Deps) { d.Options.BackoffCap = d.Options.BackoffBase - 1 }, "BackoffCap"},
		{"a negative jitter", func(d *jobs.Deps) { d.Options.Jitter = -0.1 }, "Jitter"},
		{"a jitter of the whole wait", func(d *jobs.Deps) { d.Options.Jitter = 1 }, "Jitter"},
		{"no attempts", func(d *jobs.Deps) { d.Options.MaxAttempts = 0 }, "MaxAttempts"},
		{"a poll faster than River fetches", func(d *jobs.Deps) { d.Options.Poll = 99 * time.Millisecond }, "Poll"},
		{"no drain", func(d *jobs.Deps) { d.Options.Drain = 0 }, "Drain"},
		{"no reserve", func(d *jobs.Deps) { d.Options.Reserve = 0 }, "Reserve"},
		{"a reserve of the whole drain", func(d *jobs.Deps) { d.Options.Reserve = d.Options.Drain }, "Reserve"},
		{"no time to keep a finished job", func(d *jobs.Deps) { d.Options.KeepDone = 0 }, "KeepDone"},
		{"no time to keep a failed job", func(d *jobs.Deps) { d.Options.KeepDead = 0 }, "KeepDead"},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := good
			c.change(&d)
			_, err := jobs.New(d)
			if !errors.Is(err, jobs.ErrInvalid) {
				t.Fatalf("New: %v, want ErrInvalid", err)
			}
			if !strings.Contains(err.Error(), c.names) {
				t.Errorf("New: %q; want it to name %s", err, c.names)
			}
		})
	}
}

func TestInsertTxCommitsWithTheCaller(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	c, _ := newClient(t, s, registry{}, jobs.DefaultOptions(), half)
	ctx := t.Context()

	errStop := errors.New("the change failed")
	err := s.InSQLTx(ctx, func(tx *sql.Tx, _ *storedb.Queries) error {
		if _, err := c.InsertTx(ctx, tx, testArgs{N: 1}); err != nil {
			return err
		}
		return errStop
	})
	if !errors.Is(err, errStop) {
		t.Fatalf("InSQLTx: %v, want the change's error", err)
	}
	if all := jobRows(t, s); len(all) != 0 {
		t.Fatalf("a job queued in a transaction that rolled back is kept: %+v", all)
	}

	if queued := insert(t, s, c, testArgs{N: 1}); !queued[0] {
		t.Fatal("InsertTx did not queue the job")
	}
	row := onlyRow(t, s)
	wantRow(t, row, "available", 0)
	if row.kind != "test.job" || row.args != `{"n":1}` || row.maxAttempts != 12 {
		t.Errorf("the job is %s %s with %d attempts, want test.job {\"n\":1} with 12", row.kind, row.args, row.maxAttempts)
	}
}

func TestInsertTxOnceByArgs(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	c, _ := newClient(t, s, registry{}, jobs.DefaultOptions(), half)

	if queued := insert(t, s, c, testArgs{N: 1}); !queued[0] {
		t.Fatal("the first InsertTx did not queue the job")
	}
	if queued := insert(t, s, c, testArgs{N: 1}); queued[0] {
		t.Error("InsertTx of the same arguments again queued a second job")
	}
	// In one transaction too.
	if queued := insert(t, s, c, testArgs{N: 2}, testArgs{N: 2}); !queued[0] || queued[1] {
		t.Errorf("InsertTx of another job twice in one transaction = %v, want [true false]", queued)
	}
	all := jobRows(t, s)
	if len(all) != 2 || all[0].args != `{"n":1}` || all[1].args != `{"n":2}` {
		t.Errorf("jobs %+v, want one of each arguments", all)
	}
}

func TestInsertRefusesAnUnregisteredKind(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	c, _ := newClient(t, s, registry{}, jobs.DefaultOptions(), half)
	ctx := t.Context()

	if err := s.InSQLTx(ctx, func(tx *sql.Tx, _ *storedb.Queries) error {
		queued, err := c.InsertTx(ctx, tx, unregisteredArgs{})
		if !errors.Is(err, jobs.ErrInvalid) || queued {
			t.Errorf("InsertTx of a kind no worker runs = %v, %v; want false, ErrInvalid", queued, err)
		}
		if _, ok := errors.AsType[*rivertype.UnknownJobKindError](err); !ok {
			t.Errorf("InsertTx: %v; want it to wrap River's error for the kind", err)
		}
		if err != nil && !strings.Contains(err.Error(), "test.unregistered") {
			t.Errorf("InsertTx: %q; want it to name the kind", err)
		}
		// The transaction is still the caller's to commit.
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if all := jobRows(t, s); len(all) != 0 {
		t.Errorf("a refused kind left jobs: %+v", all)
	}

	t.Run("what it cannot use", func(t *testing.T) {
		ctx := t.Context()
		if err := s.InSQLTx(ctx, func(tx *sql.Tx, _ *storedb.Queries) error {
			if _, err := c.InsertTx(ctx, tx, nil); !errors.Is(err, jobs.ErrInvalid) {
				t.Errorf("InsertTx of no arguments: %v, want ErrInvalid", err)
			}
			if _, err := c.InsertTx(ctx, nil, testArgs{N: 1}); !errors.Is(err, jobs.ErrInvalid) {
				t.Errorf("InsertTx with no transaction: %v, want ErrInvalid", err)
			}
			if _, err := new(jobs.Client).InsertTx(ctx, tx, testArgs{N: 1}); err == nil {
				t.Error("InsertTx of the zero Client: no error")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if all := jobRows(t, s); len(all) != 0 {
			t.Errorf("a refused InsertTx left jobs: %+v", all)
		}
	})
}

func TestRiverReadsTheInjectedClock(t *testing.T) {
	t.Parallel()
	inBubble(t, func(t *testing.T, s *store.Store) {
		// SQLite's own time, which River would write without the clock it is
		// given, comes from time.Now through the SQLite driver, and so is the
		// bubble's too: a clock two days behind it shows which River wrote.
		behind := func() time.Time { return time.Now().Add(-48 * time.Hour) }
		log, _ := newLogger()
		c, err := jobs.New(jobs.Deps{
			Store: s, Workers: registry{}.workers(t), Clock: behind, Rand: half, Log: log, Options: jobs.DefaultOptions(),
		})
		if err != nil {
			t.Fatal(err)
		}
		insert(t, s, c, testArgs{N: 1})
		row := onlyRow(t, s)
		if want := behind().UTC(); !row.createdAt.Equal(want) || !row.scheduledAt.Equal(want) {
			t.Errorf("the job was created at %v and scheduled for %v, want both at the injected clock's %v",
				row.createdAt, row.scheduledAt, want)
		}
	})
}
