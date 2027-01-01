// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/riverqueue/river"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/jobs"
	"github.com/pisati-platform/pisati/internal/mailview"
	"github.com/pisati-platform/pisati/internal/relay"
)

// dispatchJobs returns a jobs Client on w's store that runs the
// dispatcher of w's outbox through r, as pisati serve does.
func (w *mailWorld) dispatchJobs(t *testing.T, r app.Relay) *jobs.Client {
	t.Helper()
	pacer, err := app.NewPacer(6000, w.clock)
	if err != nil {
		t.Fatal(err)
	}
	wk, err := app.NewDispatchWorker(app.DispatchDeps{
		Store: w.s, Keys: w.keys, MailKeys: w.mailKeys(t), Relay: r, Pacer: pacer, Text: mailview.Texts{},
		Mail: w.mailOptions(t, "relay.example", 465), Jobs: jobs.Running{}, Clock: w.clock, Rand: rand.Reader, Log: w.log,
	})
	if err != nil {
		t.Fatal(err)
	}
	workers := river.NewWorkers()
	if err := river.AddWorkerSafely(workers, wk); err != nil {
		t.Fatal(err)
	}
	c, err := jobs.New(jobs.Deps{
		Store: w.s, Workers: workers, Clock: w.clock, Rand: rand.Reader, Log: slog.New(slog.DiscardHandler),
		Options: jobs.DefaultOptions(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// startJobs runs c until the test ends.
func startJobs(t *testing.T, c *jobs.Client) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run: %v", err)
		}
	})
}

// heldBackSixHours has the dispatcher meet f's 451 for ana's message on its
// thirteenth try, run by c, so that it queues its next run 6 hours out;
// then has f take every message, and returns bob's account, which has an
// address.
func heldBackSixHours(t *testing.T, w *mailWorld, f *fakeRelay, c *jobs.Client) auth.UserID {
	t.Helper()
	ana := w.user(t, "ana", account.RoleUser, account.StateActive, "ana@example.org")
	bob := w.user(t, "bob", account.RoleUser, account.StateActive, "bob@example.org")
	w.put(t, app.OutboxMessage{Kind: mail.KindMethodChanged, User: ana})
	// Before c runs, so that the dispatcher never reads the row's first
	// try.
	w.exec(t, `UPDATE mail_outbox SET tries = 12`)
	startJobs(t, c)
	time.Sleep(5 * time.Second)
	if got := f.sentTo(); len(got) != 1 {
		t.Fatalf("the relay was given %v, want ana's message once", got)
	}
	if n := w.id(t, `SELECT count(*) FROM river_job WHERE kind = 'mail-dispatch' AND state = 'scheduled'
		AND scheduled_at > ?`, time.Now().Add(4*time.Hour).UTC().Format("2006-01-02 15:04:05.000")); n != 1 {
		// 6 hours less 20% of jitter is 4.8 hours.
		t.Fatalf("%d dispatch jobs wait for 6 hours ± 20%% from now, want 1", n)
	}
	f.answer(nil)
	return bob
}

// TestNewMailNotHeldByLaterDispatch: a reset link queued while the
// dispatcher's next run waits 6 hours out, after a 451, goes within
// seconds, through the job its transaction queues.
func TestNewMailNotHeldByLaterDispatch(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	keys, _ := newKeyring(t, s)
	synctest.Test(t, func(t *testing.T) {
		w := newMailWorld(t, s, keys, time.Now)
		f := &fakeRelay{reply: errTryLater}
		c := w.dispatchJobs(t, f)
		q, err := app.NewMailQueue(app.MailQueueDeps{On: true, Store: s, Jobs: c, Clock: time.Now, Log: w.log})
		if err != nil {
			t.Fatal(err)
		}
		w.queue = q
		bob := heldBackSixHours(t, w, f, c)
		w.put(t, app.OutboxMessage{Kind: mail.KindReset, User: bob})
		time.Sleep(5 * time.Second)
		if got := f.sentTo(); !slices.Contains(got, "reset bob@example.org") {
			t.Errorf("5 s after the reset link was queued, the relay was given %v, want the reset to bob", got)
		}
	})
}

// TestSweepNotHeldByLaterDispatch: the same, with a reset link queued by
// a command that runs no jobs: the next sweep has it sent within seconds.
func TestSweepNotHeldByLaterDispatch(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	keys, _ := newKeyring(t, s)
	synctest.Test(t, func(t *testing.T) {
		w := newMailWorld(t, s, keys, time.Now)
		f := &fakeRelay{reply: errTryLater}
		c := w.dispatchJobs(t, f)
		q, err := app.NewMailQueue(app.MailQueueDeps{On: true, Store: s, Jobs: c, Clock: time.Now, Log: w.log})
		if err != nil {
			t.Fatal(err)
		}
		w.queue = q
		bob := heldBackSixHours(t, w, f, c)
		noJobs, err := app.NewMailQueue(app.MailQueueDeps{On: true, Store: s, Clock: time.Now, Log: w.log})
		if err != nil {
			t.Fatal(err)
		}
		if err := app.QueueMail(t.Context(), s, noJobs, app.OutboxMessage{Kind: mail.KindReset, User: bob}); err != nil {
			t.Fatal(err)
		}
		sweeps, err := app.NewMailSweeps(app.MailSweepsDeps{On: true, Store: s, Jobs: c, Clock: time.Now, Log: slog.New(slog.DiscardHandler)})
		if err != nil {
			t.Fatal(err)
		}
		if err := app.SweepNow(t.Context(), slog.New(slog.DiscardHandler), sweeps.Sweeps()...); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Second)
		if got := f.sentTo(); !slices.Contains(got, "reset bob@example.org") {
			t.Errorf("5 s after the sweep, the relay was given %v, want the reset to bob", got)
		}
	})
}

// TestStartNotHeldByFailedDispatch: a dispatch job left waiting to be
// tried again hours out, as a start with mail off leaves one whose tries
// failed for want of its worker, does not hold back the job pisati serve
// queues as it starts with mail on: a reset link queued meanwhile goes
// within seconds.
func TestStartNotHeldByFailedDispatch(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	keys, _ := newKeyring(t, s)
	synctest.Test(t, func(t *testing.T) {
		w := newMailWorld(t, s, keys, time.Now)
		f := &fakeRelay{}
		c := w.dispatchJobs(t, f)
		if err := app.QueueMailDispatch(t.Context(), s, c); err != nil {
			t.Fatal(err)
		}
		w.exec(t, `UPDATE river_job SET state = 'retryable', attempt = 5, scheduled_at = ? WHERE kind = 'mail-dispatch'`,
			time.Now().Add(6*time.Hour).UTC().Format("2006-01-02 15:04:05.000"))
		bob := w.user(t, "bob", account.RoleUser, account.StateActive, "bob@example.org")
		noJobs, err := app.NewMailQueue(app.MailQueueDeps{On: true, Store: s, Clock: time.Now, Log: w.log})
		if err != nil {
			t.Fatal(err)
		}
		if err := app.QueueMail(t.Context(), s, noJobs, app.OutboxMessage{Kind: mail.KindReset, User: bob}); err != nil {
			t.Fatal(err)
		}
		if err := app.QueueMailDispatch(t.Context(), s, c); err != nil {
			t.Fatal(err)
		}
		startJobs(t, c)
		time.Sleep(5 * time.Second)
		if got := f.sentTo(); !slices.Contains(got, "reset bob@example.org") {
			t.Errorf("5 s after the start, the relay was given %v, want the reset to bob", got)
		}
	})
}

// TestDispatchRelayFaultBacksOffAll: with five messages due and the relay
// down, a run tries the relay once, logs once, moves every due message
// back by the backoff, and snoozes until then.
func TestDispatchRelayFaultBacksOffAll(t *testing.T) {
	t.Parallel()
	w, clock := newMailWorldAt(t)
	for _, name := range []string{"ana", "bob", "cai", "dee", "eve"} {
		u := w.user(t, name, account.RoleUser, account.StateActive, name+"@example.org")
		w.put(t, app.OutboxMessage{Kind: mail.KindMethodChanged, User: u})
	}
	f := &fakeRelay{open: &relay.FailureError{Kind: relay.ErrConnect, Cause: errors.New("connection refused")}}
	err := dispatch(t, w.worker(t, f, "relay.example", 465))
	snooze, ok := errors.AsType[*river.JobSnoozeError](err)
	if !ok || snooze.Duration < 24*time.Second || snooze.Duration > 36*time.Second {
		t.Errorf("Work = %v, want a snooze of 30 s ± 20%%", err)
	}
	if f.opens != 1 {
		t.Errorf("the relay was tried %d times, want once", f.opens)
	}
	wantLogged(t, w.logs, "the relay failed", "WARN", 1, "@example.org")
	if n := w.id(t, `SELECT count(*) FROM mail_outbox WHERE next_at <= ?`, clock.now().Add(20*time.Second).UnixMilli()); n != 0 {
		t.Errorf("%d messages are due within 20 s after the relay failed, want none", n)
	}
}

// TestDispatchDatabaseErrorChargesNoTry: a message whose build fails on
// the database, not on the message, ends the run with the error, and is
// not counted a try.
func TestDispatchDatabaseErrorChargesNoTry(t *testing.T) {
	t.Parallel()
	w, _ := newMailWorldAt(t)
	ana := w.user(t, "ana", account.RoleUser, account.StateActive, "ana@example.org")
	w.put(t, app.OutboxMessage{Kind: mail.KindRecoveryUsed, User: ana})
	w.exec(t, `DROP TABLE recovery_codes`)
	f := &fakeRelay{}
	if err := dispatch(t, w.worker(t, f, "relay.example", 465)); err == nil || errors.As(err, new(*river.JobSnoozeError)) {
		t.Errorf("Work = %v, want the database's error", err)
	}
	if n := w.id(t, `SELECT tries FROM mail_outbox`); n != 0 {
		t.Errorf("the message has %d tries, want none", n)
	}
	if f.opens != 0 {
		t.Errorf("the relay was tried %d times, want never", f.opens)
	}
}

// TestSweepKeepsReportedChange: an address change past its report link is
// kept while the message telling an admin it was reported waits, and
// swept once that message is gone.
func TestSweepKeepsReportedChange(t *testing.T) {
	t.Parallel()
	w, clock := newMailWorldAt(t)
	ana := w.user(t, "ana", account.RoleAdmin, account.StateActive, "ana@example.org")
	bob := w.user(t, "bob", account.RoleUser, account.StateActive, "")
	ch := w.change(t, bob, "change", "bob.new@example.org", "bob@example.org")
	clock.set(clock.now().Add(app.ReportLinkLife - time.Hour))
	w.put(t, app.OutboxMessage{Kind: mail.KindAddressReported, User: ana, Change: ch})
	clock.set(clock.now().Add(2 * time.Hour))
	sweeps, err := app.NewMailSweeps(app.MailSweepsDeps{On: true, Store: w.s, Jobs: w.jobs, Clock: clock.now, Log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	if err := app.SweepNow(t.Context(), slog.New(slog.DiscardHandler), sweeps.Sweeps()...); err != nil {
		t.Fatal(err)
	}
	if n := w.outbox(t); n != 1 {
		t.Fatalf("%d messages wait after the sweep, want the report's", n)
	}
	w.exec(t, `DELETE FROM mail_outbox`)
	if err := app.SweepNow(t.Context(), slog.New(slog.DiscardHandler), sweeps.Sweeps()...); err != nil {
		t.Fatal(err)
	}
	if n := w.id(t, `SELECT count(*) FROM address_changes`); n != 0 {
		t.Errorf("%d changes are kept once the report's message is gone, want none", n)
	}
}
