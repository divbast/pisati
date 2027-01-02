// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/riverqueue/river"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/mailkit"
	"github.com/pisati-platform/pisati/internal/mailview"
	"github.com/pisati-platform/pisati/internal/relay"
	"github.com/pisati-platform/pisati/internal/relay/relaytest"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// stopAfter is a relay that passes each message on to its inner relay,
// and, once n messages are accepted, sends the next one too but then
// cancels the run, as a Pisati stopped while the relay answers would.
type stopAfter struct {
	inner  app.Relay
	n      int
	cancel context.CancelFunc

	mu   sync.Mutex
	sent int
}

func (s *stopAfter) Open(ctx context.Context) (app.RelayConn, error) {
	c, err := s.inner.Open(ctx)
	if err != nil {
		return nil, err
	}
	return stopConn{s: s, inner: c}, nil
}

// stopConn is a connection to a stopAfter.
type stopConn struct {
	s     *stopAfter
	inner app.RelayConn
}

func (c stopConn) Send(ctx context.Context, m relay.Message) error {
	err := c.inner.Send(ctx, m)
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	c.s.sent++
	if c.s.sent == c.s.n+1 {
		c.s.cancel()
		return context.Canceled
	}
	return err
}

func (c stopConn) Close() error { return c.inner.Close() }

// snoozed returns how long err snoozes the job, and true; or false when
// it is no snooze.
func snoozed(err error) (time.Duration, bool) {
	s, ok := errors.AsType[*river.JobSnoozeError](err)
	if !ok {
		return 0, false
	}
	return s.Duration, true
}

// TestChunkResumesAfterLastMark: a Pisati stopped after the relay took
// 20 messages of a chunk of 50 sends, when the chunk runs again, the 30
// left; only the message in flight when it stopped goes twice.
func TestChunkResumesAfterLastMark(t *testing.T) {
	t.Parallel()
	w, _ := newMailingWorldAt(t)
	addresses := w.readers(t, 50)
	id := w.news(t)
	if err := runMailing(t, w.mailingWorker(t, true), id); err != nil {
		t.Fatal(err)
	}
	srv, r := startTestRelay(t, relaytest.Config{}, mailRelaySeed)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if err := runChunk(ctx, w.chunkWorker(t, &stopAfter{inner: r, n: 20, cancel: cancel}, nil), id, 0); err == nil {
		t.Fatal("the stopped chunk returned no error")
	}
	if n := len(srv.Messages()); n != 21 {
		t.Fatalf("the relay took %d messages before the stop, want 21", n)
	}
	if n := w.recipients(t); n != 30 {
		t.Fatalf("%d recipients are left after the stop, want 30: the 20 accepted are marked", n)
	}
	if err := runChunk(t.Context(), w.chunkWorker(t, r, nil), id, 0); err != nil {
		t.Fatalf("the chunk run again: %v", err)
	}
	seen := map[string]int{}
	for _, m := range srv.Messages() {
		seen[strings.Join(m.To, ",")]++
	}
	for i, a := range addresses {
		want := 1
		if i == 20 {
			want = 2
		}
		if seen[a] != want {
			t.Errorf("%s got %d messages, want %d", a, seen[a], want)
		}
	}
	if got := w.row(t, id); got != (mailingRow{state: "sent", total: 50, sent: 50}) {
		t.Errorf("the mailing is %+v, want sent to 50", got)
	}
}

// stoppingRelay accepts every message, and stops the run as it accepts one.
type stoppingRelay struct {
	fakeRelay

	stop context.CancelFunc
}

func (r *stoppingRelay) Open(ctx context.Context) (app.RelayConn, error) {
	c, err := r.fakeRelay.Open(ctx)
	return stoppingConn{RelayConn: c, stop: r.stop}, err
}

// stoppingConn is a connection to a stoppingRelay.
type stoppingConn struct {
	app.RelayConn

	stop context.CancelFunc
}

func (c stoppingConn) Send(ctx context.Context, m relay.Message) error {
	defer c.stop()
	return c.RelayConn.Send(ctx, m)
}

// TestChunkSettlesWhatWasAccepted: a message the relay accepted just as
// Pisati stops is recorded as sent, so that the next run does not send it
// again.
func TestChunkSettlesWhatWasAccepted(t *testing.T) {
	t.Parallel()
	w, _ := newMailingWorldAt(t)
	w.readers(t, 2)
	id := w.news(t)
	if err := runMailing(t, w.mailingWorker(t, true), id); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f := &stoppingRelay{stop: cancel}
	wk := w.chunkWorker(t, f, nil)
	if err := runChunk(ctx, wk, id, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("the stopped chunk = %v, want context.Canceled", err)
	}
	if n := w.recipients(t); n != 1 {
		t.Errorf("%d recipients wait after the stop, want the one not sent", n)
	}
	if err := runChunk(t.Context(), wk, id, 0); err != nil {
		t.Fatalf("the chunk run again: %v", err)
	}
	if n := f.sentCount(); n != 2 {
		t.Errorf("the relay was given %d messages, want one for each reader", n)
	}
	if got := w.row(t, id); got != (mailingRow{state: "sent", total: 2, sent: 2}) {
		t.Errorf("the mailing is %+v, want sent to 2", got)
	}
}

// TestOneRecipientsFailureDelaysNoOther: a 451 for one recipient leaves
// it waiting, with a try counted, while the others get theirs; the chunk
// snoozes, and its next run tries that recipient alone.
func TestOneRecipientsFailureDelaysNoOther(t *testing.T) {
	t.Parallel()
	w, _ := newMailingWorldAt(t)
	w.readers(t, 4)
	w.reader(t, "late@example.org")
	id := w.news(t)
	if err := runMailing(t, w.mailingWorker(t, true), id); err != nil {
		t.Fatal(err)
	}
	srv, r := startTestRelay(t, relaytest.Config{Rcpt: map[string]relaytest.Reply{
		"late@example.org": {Code: 451, Enhanced: [3]int{4, 3, 0}, Text: "Try again later"},
	}}, mailRelaySeed)
	wk := w.chunkWorker(t, r, nil)
	err := runChunk(t.Context(), wk, id, 0)
	if d, ok := snoozed(err); !ok || d < 24*time.Second || d > 36*time.Second {
		t.Errorf("the chunk = %v, want a snooze of 30 s ± 20%%", err)
	}
	if n := len(srv.Messages()); n != 4 {
		t.Errorf("the relay took %d messages, want the 4 others'", n)
	}
	if n := w.id(t, `SELECT tries FROM mailing_recipients`); n != 1 {
		t.Errorf("the recipient left has %d tries, want 1", n)
	}
	mails := srv.Mails()
	err = runChunk(t.Context(), wk, id, 0)
	if d, ok := snoozed(err); !ok || d < 48*time.Second || d > 72*time.Second {
		t.Errorf("the chunk again = %v, want a snooze of 60 s ± 20%%", err)
	}
	if n := srv.Mails() - mails; n != 1 {
		t.Errorf("the chunk's next run sent %d messages, want the one left alone", n)
	}
	if got := w.row(t, id); got != (mailingRow{state: "sending", total: 5, sent: 4}) {
		t.Errorf("the mailing is %+v, want sending with 4 sent", got)
	}
}

// refusalDay sends a new newsletter to w's subscribers through f, at the
// time of the bubble.
func refusalDay(t *testing.T, w *mailingWorld, f app.Relay) {
	t.Helper()
	id := w.news(t)
	w.send(t, f, id)
}

// TestRefusalDaysRemove: a subscriber the relay refuses for good on 3
// different UTC days is removed, and logged once; a second refusal on
// one day counts no more, and an accepted message between starts the
// count again.
func TestRefusalDaysRemove(t *testing.T) {
	t.Parallel()
	inBubble(t, func(t *testing.T, s *store.Store) {
		keys, _ := newKeyring(t, s)
		w := newMailingWorld(t, s, keys, time.Now)
		gone := w.reader(t, "gone@example.org")
		back := w.reader(t, "back@example.org")
		f := &addressRelay{}
		f.answer("gone@example.org", errRefusedForGood)
		f.answer("back@example.org", errRefusedForGood)
		days := func(id int64) int64 {
			return w.id(t, `SELECT coalesce((SELECT refusal_days FROM subscribers WHERE id = ?), -1)`, id)
		}
		refusalDay(t, w, f)
		refusalDay(t, w, f)
		if d, b := days(gone), days(back); d != 1 || b != 1 {
			t.Fatalf("after two refusals on one day: %d and %d refusal days, want 1 each", d, b)
		}
		time.Sleep(24 * time.Hour)
		refusalDay(t, w, f)
		f.answer("back@example.org", nil)
		time.Sleep(24 * time.Hour)
		refusalDay(t, w, f)
		if d, b := days(gone), days(back); d != -1 || b != 0 {
			t.Errorf("on the third day: %d and %d refusal days, want gone's row gone and back's count 0", d, b)
		}
		f.answer("back@example.org", errRefusedForGood)
		time.Sleep(24 * time.Hour)
		refusalDay(t, w, f)
		if b := days(back); b != 1 {
			t.Errorf("a refusal after the accepted message: %d refusal days, want 1", b)
		}
		wantLogged(t, w.logs, "a subscriber was removed after refusals on 3 different days", "INFO", 1, "gone@example.org")
		if !strings.Contains(w.logs.String(), `"subscriber":"`) || !strings.Contains(w.logs.String(), `"blog":"`) {
			t.Errorf("the record does not name the blog and the subscriber:\n%s", w.logs)
		}
	})
}

// TestRelayFaultCountsNoRefusal: a refusal of MAIL FROM is the relay's
// fault: it counts no refusal day, stops the chunk, which snoozes, and is
// logged as the relay failing.
func TestRelayFaultCountsNoRefusal(t *testing.T) {
	t.Parallel()
	w, _ := newMailingWorldAt(t)
	w.readers(t, 3)
	id := w.news(t)
	if err := runMailing(t, w.mailingWorker(t, true), id); err != nil {
		t.Fatal(err)
	}
	f := &fakeRelay{reply: &relay.RefusalError{Reply: mailkit.ParseReply(550, "5.7.1 Sender refused"), Stage: mail.StageMailFrom}}
	err := runChunk(t.Context(), w.chunkWorker(t, f, nil), id, 0)
	if _, ok := snoozed(err); !ok {
		t.Errorf("the chunk = %v, want a snooze", err)
	}
	if n := f.sentCount(); n != 1 {
		t.Errorf("the relay was given %d messages, want the first alone", n)
	}
	if n := w.id(t, `SELECT count(*) FROM subscribers WHERE refusal_days > 0`); n != 0 {
		t.Errorf("%d subscribers have refusal days, want none", n)
	}
	if n := w.recipients(t); n != 3 {
		t.Errorf("%d recipients wait, want all 3", n)
	}
	wantLogged(t, w.logs, "the relay failed", "WARN", 1, "@example.org")
}

// dyingRelay is a relay whose first connection refuses its first recipient
// for good and dies with the answer; every later one accepts its messages.
type dyingRelay struct{ fakeRelay }

func (r *dyingRelay) Open(ctx context.Context) (app.RelayConn, error) {
	c, err := r.fakeRelay.Open(ctx)
	if err != nil || r.opens > 1 {
		return c, err
	}
	return &dyingConn{}, nil
}

// dyingConn is the first connection to a dyingRelay.
type dyingConn struct{ dead bool }

func (c *dyingConn) Send(context.Context, relay.Message) error {
	if c.dead {
		return errRelayDown
	}
	c.dead = true
	return &relay.FailureError{Kind: relay.ErrConnect, Cause: errors.Join(errRefusedForGood, io.EOF)}
}

func (*dyingConn) Close() error { return nil }

// TestChunkGoesOnAfterADeadConnection: a connection that dies as the relay
// refuses a recipient is the relay's answer to that recipient, and no fault
// of the relay: the next message goes over a new connection.
func TestChunkGoesOnAfterADeadConnection(t *testing.T) {
	t.Parallel()
	w, _ := newMailingWorldAt(t)
	w.readers(t, 2)
	id := w.news(t)
	if err := runMailing(t, w.mailingWorker(t, true), id); err != nil {
		t.Fatal(err)
	}
	r := &dyingRelay{}
	if err := runChunk(t.Context(), w.chunkWorker(t, r, nil), id, 0); err != nil {
		t.Errorf("the chunk = %v, want it done in one run", err)
	}
	if got := r.sentTo(); !slices.Equal(got, []string{"newsletter reader-1@example.org"}) || r.opens != 2 {
		t.Errorf("the relay took %v over %d connections, want the second reader's message over the second", got, r.opens)
	}
	if strings.Contains(w.logs.String(), "the relay failed") {
		t.Errorf("the relay is logged as failing:\n%s", w.logs)
	}
}

// TestChunksShareOneRelayFault: a relay that is down is tried, and logged,
// once for all the chunks of a newsletter: a chunk that runs while it is
// held back waits too, without a try. Once it is back, all are sent.
func TestChunksShareOneRelayFault(t *testing.T) {
	t.Parallel()
	w, clock := newMailingWorldAt(t)
	w.readers(t, app.NewsletterChunk+1)
	id := w.news(t)
	if err := runMailing(t, w.mailingWorker(t, true), id); err != nil {
		t.Fatal(err)
	}
	f := &addressRelay{down: errRelayDown}
	wk := w.chunkWorker(t, f, nil)
	for chunk := range 2 {
		if _, ok := snoozed(runChunk(t.Context(), wk, id, chunk)); !ok {
			t.Errorf("chunk %d with the relay down does not snooze", chunk)
		}
	}
	if f.opens != 1 {
		t.Errorf("the relay was tried %d times, want once for both chunks", f.opens)
	}
	if n := w.id(t, `SELECT count(*) FROM mailing_recipients WHERE tries > 0`); n != 1 {
		t.Errorf("%d recipients have a try counted, want the one in hand", n)
	}
	wantLogged(t, w.logs, "the relay failed", "WARN", 1, "@example.org")
	clock.set(clock.now().Add(40 * time.Second))
	f.down = nil
	for chunk := range 2 {
		if err := runChunk(t.Context(), wk, id, chunk); err != nil {
			t.Errorf("chunk %d with the relay back = %v, want it done", chunk, err)
		}
	}
	if got := w.row(t, id); got.state != "sent" || got.sent != app.NewsletterChunk+1 {
		t.Errorf("the mailing is %+v, want sent to all", got)
	}
}

// untilDone runs the chunk of wk until it returns no snooze, sleeping
// each snooze, and returns how many runs it took.
func untilDone(t *testing.T, wk *app.ChunkWorker, id int64) int {
	t.Helper()
	for runs := 1; ; runs++ {
		err := runChunk(t.Context(), wk, id, 0)
		d, ok := snoozed(err)
		if !ok {
			if err != nil {
				t.Fatalf("run %d: %v", runs, err)
			}
			return runs
		}
		if runs > 100 {
			t.Fatal("the chunk still snoozes after 100 runs")
		}
		time.Sleep(d)
	}
}

// cutoffMailOffByChunk runs, with mail off, the chunk of the mailing id
// until it stops snoozing at the cut-off, then the mailing waiting.
func cutoffMailOffByChunk(t *testing.T, w *mailingWorld, id, waiting int64) {
	t.Helper()
	wk, err := app.NewChunkWorker(app.ChunkDeps{Store: w.s, Clock: time.Now, Rand: rand.Reader, Log: w.log})
	if err != nil {
		t.Fatal(err)
	}
	// Its last few minutes are enough: with mail off a chunk runs again
	// every 10 minutes, and at the cut-off.
	time.Sleep(app.NewsletterLife - 5*time.Minute)
	for runs := 0; ; runs++ {
		d, ok := snoozed(runChunk(t.Context(), wk, id, 0))
		if !ok {
			break
		}
		if runs > 5000 {
			t.Fatal("the chunk still snoozes")
		}
		time.Sleep(d)
	}
	if err := runMailing(t, w.mailingWorker(t, false), waiting); err != nil {
		t.Fatal(err)
	}
}

// cutoffMailOffBySweep waits, with mail off, past the cut-off, and runs
// the mail sweeps.
func cutoffMailOffBySweep(t *testing.T, w *mailingWorld) {
	t.Helper()
	time.Sleep(app.NewsletterLife + time.Hour)
	sweeps, err := app.NewMailSweeps(app.MailSweepsDeps{Store: w.s, Clock: time.Now, Log: w.log})
	if err != nil {
		t.Fatal(err)
	}
	if err := app.SweepNow(t.Context(), slog.New(slog.DiscardHandler), sweeps.Sweeps()...); err != nil {
		t.Fatal(err)
	}
}

// TestCutoffDrops: with the relay failing, a chunk snoozes, never
// failing, so River's 12 attempts never run out, and at the cut-off, 24
// hours after it was due, drops what is left: the mailing ends dropped,
// or partly when some went, for relay-failing, and is logged. The sweep
// ends a mailing whose chunk no longer runs, and one never started.
func TestCutoffDrops(t *testing.T) {
	t.Parallel()
	t.Run("down", func(t *testing.T) {
		inBubble(t, func(t *testing.T, s *store.Store) {
			keys, _ := newKeyring(t, s)
			w := newMailingWorld(t, s, keys, time.Now)
			w.readers(t, 3)
			id := w.news(t)
			if err := runMailing(t, w.mailingWorker(t, true), id); err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			runs := untilDone(t, w.chunkWorker(t, &addressRelay{down: errRelayDown}, nil), id)
			if runs <= 12 {
				t.Errorf("the chunk ran %d times, want more than River's 12 attempts", runs)
			}
			if took := time.Since(start); took < app.NewsletterLife || took > app.NewsletterLife+time.Minute {
				t.Errorf("the chunk ended %v after it was due, want at its cut-off, 24 h", took)
			}
			if got := w.row(t, id); got != (mailingRow{state: "dropped", reason: "relay-failing", total: 3, dropped: 3}) {
				t.Errorf("the mailing is %+v, want dropped for relay-failing", got)
			}
			if n := w.recipients(t); n != 0 {
				t.Errorf("%d recipients are kept, want none", n)
			}
			if !strings.Contains(w.logs.String(), `"msg":"a newsletter was not sent"`) ||
				!strings.Contains(w.logs.String(), `"reason":"relay-failing"`) {
				t.Errorf("no record of the newsletter not sent:\n%s", w.logs)
			}
		})
	})
	t.Run("partly", func(t *testing.T) {
		inBubble(t, func(t *testing.T, s *store.Store) {
			keys, _ := newKeyring(t, s)
			w := newMailingWorld(t, s, keys, time.Now)
			w.readers(t, 2)
			w.reader(t, "last@example.org")
			id := w.news(t)
			if err := runMailing(t, w.mailingWorker(t, true), id); err != nil {
				t.Fatal(err)
			}
			f := &addressRelay{}
			f.answer("last@example.org", &relay.FailureError{Kind: relay.ErrConnect, Cause: errors.New("connection reset")})
			untilDone(t, w.chunkWorker(t, f, nil), id)
			if got := w.row(t, id); got != (mailingRow{state: "partly", reason: "relay-failing", total: 3, sent: 2, dropped: 1}) {
				t.Errorf("the mailing is %+v, want partly for relay-failing", got)
			}
		})
	})
	t.Run("sweep", func(t *testing.T) {
		w, clock := newMailingWorldAt(t)
		w.readers(t, 3)
		started := w.news(t)
		waiting := w.news(t)
		if err := runMailing(t, w.mailingWorker(t, true), started); err != nil {
			t.Fatal(err)
		}
		clock.set(clock.now().Add(app.NewsletterLife + time.Hour))
		sweeps, err := app.NewMailSweeps(app.MailSweepsDeps{On: true, Store: w.s, Jobs: w.jobs, Clock: clock.now, Log: w.log})
		if err != nil {
			t.Fatal(err)
		}
		if err := app.SweepNow(t.Context(), slog.New(slog.DiscardHandler), sweeps.Sweeps()...); err != nil {
			t.Fatal(err)
		}
		if got := w.row(t, started); got != (mailingRow{state: "dropped", reason: "relay-failing", total: 3, dropped: 3}) {
			t.Errorf("the mailing started is %+v, want dropped for relay-failing", got)
		}
		if got := w.row(t, waiting); got != (mailingRow{state: "dropped", reason: "relay-failing"}) {
			t.Errorf("the mailing never started is %+v, want dropped for relay-failing", got)
		}
		if n := w.recipients(t); n != 0 {
			t.Errorf("%d recipients are kept, want none", n)
		}
		wantLogged(t, w.logs, "a newsletter was not sent", "INFO", 2, "@example.org")
	})
	t.Run("mail off", func(t *testing.T) {
		// Chunks that wait out mail being off until the cut-off end for
		// mail-off, whether the chunk or the sweep ends them; so does a
		// mailing never started.
		for _, by := range []string{"chunk", "sweep"} {
			t.Run(by, func(t *testing.T) {
				inBubble(t, func(t *testing.T, s *store.Store) {
					keys, _ := newKeyring(t, s)
					w := newMailingWorld(t, s, keys, time.Now)
					w.readers(t, 3)
					id := w.news(t)
					waiting := w.news(t)
					if err := runMailing(t, w.mailingWorker(t, true), id); err != nil {
						t.Fatal(err)
					}
					if by == "chunk" {
						cutoffMailOffByChunk(t, w, id, waiting)
					} else {
						cutoffMailOffBySweep(t, w)
					}
					if got := w.row(t, id); got != (mailingRow{state: "dropped", reason: "mail-off", total: 3, dropped: 3}) {
						t.Errorf("the mailing is %+v, want dropped for mail-off", got)
					}
					if got := w.row(t, waiting); got != (mailingRow{state: "dropped", reason: "mail-off"}) {
						t.Errorf("the mailing never started is %+v, want dropped for mail-off", got)
					}
				})
			})
		}
	})
	t.Run("message in flight", func(t *testing.T) {
		// A message begun just before the cut-off may still be with the
		// relay: the sweep leaves its mailing until that message's time is
		// surely up, so that it never counts dropped what went.
		w, clock := newMailingWorldAt(t)
		w.readers(t, 3)
		id := w.news(t)
		if err := runMailing(t, w.mailingWorker(t, true), id); err != nil {
			t.Fatal(err)
		}
		clock.set(clock.now().Add(app.NewsletterLife + time.Minute))
		sweep(t, w, clock.now)
		if got := w.row(t, id); got.state != "sending" {
			t.Fatalf("a minute past its cut-off the mailing is %+v, want still sending", got)
		}
		clock.set(clock.now().Add(10 * time.Minute))
		sweep(t, w, clock.now)
		if got := w.row(t, id); got != (mailingRow{state: "dropped", reason: "relay-failing", total: 3, dropped: 3}) {
			t.Errorf("the mailing is %+v, want dropped for relay-failing", got)
		}
	})
}

// timedRelay is a fakeRelay that records when each message reached it.
type timedRelay struct {
	fakeRelay

	at []time.Time
}

func (r *timedRelay) Open(context.Context) (app.RelayConn, error) { return timedConn{r}, nil }

// timedConn is a connection to a timedRelay.
type timedConn struct{ r *timedRelay }

func (c timedConn) Send(ctx context.Context, m relay.Message) error {
	c.r.mu.Lock()
	c.r.at = append(c.r.at, time.Now())
	c.r.mu.Unlock()
	return fakeConn{&c.r.fakeRelay}.Send(ctx, m)
}

func (timedConn) Close() error { return nil }

// TestChunkStopsAtCutoff: a chunk that starts 30 s before its mailing's
// cut-off, at 10 messages a minute, sends nothing after the cut-off, and
// drops the recipients it did not reach.
func TestChunkStopsAtCutoff(t *testing.T) {
	t.Parallel()
	inBubble(t, func(t *testing.T, s *store.Store) {
		keys, _ := newKeyring(t, s)
		w := newMailingWorld(t, s, keys, time.Now)
		w.readers(t, 50)
		id := w.news(t)
		if err := runMailing(t, w.mailingWorker(t, true), id); err != nil {
			t.Fatal(err)
		}
		cutoff := time.Now().Add(30 * time.Second)
		w.exec(t, `UPDATE mailings SET cutoff_at = ? WHERE id = ?`, cutoff.UnixMilli(), id)
		pacer, err := app.NewPacer(10, time.Now)
		if err != nil {
			t.Fatal(err)
		}
		f := &timedRelay{}
		if err := runChunk(t.Context(), w.chunkWorker(t, f, pacer), id, 0); err != nil {
			t.Fatalf("the chunk = %v, want it ended", err)
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if len(f.at) == 0 || len(f.at) > 6 {
			t.Errorf("the chunk sent %d messages in 30 s, want about 5", len(f.at))
		}
		for _, at := range f.at {
			if !at.Before(cutoff) {
				t.Errorf("a message went %v after the cut-off", at.Sub(cutoff))
			}
		}
		n := int64(len(f.at))
		if got := w.row(t, id); got != (mailingRow{state: "partly", reason: "relay-failing", total: 50, sent: n, dropped: 50 - n}) {
			t.Errorf("the mailing is %+v, want partly: %d sent, the rest dropped for relay-failing", got, n)
		}
	})
}

// TestChunkPausesAtBudget: at 10 messages a minute a chunk of 50 stops
// after 2 minutes 30 seconds and snoozes for a second, then finishes in
// later runs.
func TestChunkPausesAtBudget(t *testing.T) {
	t.Parallel()
	inBubble(t, func(t *testing.T, s *store.Store) {
		keys, _ := newKeyring(t, s)
		w := newMailingWorld(t, s, keys, time.Now)
		w.readers(t, 50)
		id := w.news(t)
		if err := runMailing(t, w.mailingWorker(t, true), id); err != nil {
			t.Fatal(err)
		}
		pacer, err := app.NewPacer(10, time.Now)
		if err != nil {
			t.Fatal(err)
		}
		f := &fakeRelay{}
		wk := w.chunkWorker(t, f, pacer)
		start := time.Now()
		err = runChunk(t.Context(), wk, id, 0)
		if d, ok := snoozed(err); !ok || d != time.Second {
			t.Fatalf("the chunk = %v, want a snooze of 1 s", err)
		}
		if budget := 150 * time.Second; time.Since(start) < budget || time.Since(start) > budget+6*time.Second {
			t.Errorf("the chunk paused after %v, want 2 minutes 30 seconds", time.Since(start))
		}
		if n := f.sentCount(); n < 25 || n > 27 {
			t.Errorf("the chunk sent %d messages in 2 minutes 30 seconds, want about 26", n)
		}
		time.Sleep(time.Second)
		if err := runChunk(t.Context(), wk, id, 0); err != nil {
			t.Fatalf("the chunk's next run: %v", err)
		}
		if got := w.row(t, id); got != (mailingRow{state: "sent", total: 50, sent: 50}) {
			t.Errorf("the mailing is %+v, want sent to 50", got)
		}
	})
}

// TestChunkPauseKeepsErrors: a chunk that pauses at its budget returns the
// error of a message it could not build, which River logs before it runs
// the job again.
func TestChunkPauseKeepsErrors(t *testing.T) {
	t.Parallel()
	inBubble(t, func(t *testing.T, s *store.Store) {
		keys, _ := newKeyring(t, s)
		w := newMailingWorld(t, s, keys, time.Now)
		w.readers(t, 50)
		w.exec(t, `UPDATE subscribers SET address = x'00' WHERE id = (SELECT min(id) FROM subscribers)`)
		id := w.news(t)
		if err := runMailing(t, w.mailingWorker(t, true), id); err != nil {
			t.Fatal(err)
		}
		pacer, err := app.NewPacer(10, time.Now)
		if err != nil {
			t.Fatal(err)
		}
		err = runChunk(t.Context(), w.chunkWorker(t, &fakeRelay{}, pacer), id, 0)
		if err == nil || !strings.Contains(err.Error(), "cannot be opened") {
			t.Fatalf("the chunk = %v, want the error of the address it could not open", err)
		}
	})
}

// TestChunkBeginsNoMessagePastBudget: a chunk that waits for its turn as
// its budget runs out pauses then, and begins no message later, so that
// the jobs' time limit never cuts a send off.
func TestChunkBeginsNoMessagePastBudget(t *testing.T) {
	t.Parallel()
	inBubble(t, func(t *testing.T, s *store.Store) {
		keys, _ := newKeyring(t, s)
		w := newMailingWorld(t, s, keys, time.Now)
		w.readers(t, 4)
		id := w.news(t)
		if err := runMailing(t, w.mailingWorker(t, true), id); err != nil {
			t.Fatal(err)
		}
		pacer, err := app.NewPacer(1, time.Now)
		if err != nil {
			t.Fatal(err)
		}
		f := &timedRelay{}
		wk := w.chunkWorker(t, f, pacer)
		start := time.Now()
		err = runChunk(t.Context(), wk, id, 0)
		if d, ok := snoozed(err); !ok || d != time.Second {
			t.Fatalf("the chunk = %v, want a snooze of 1 s", err)
		}
		if took := time.Since(start); took != 150*time.Second {
			t.Errorf("the chunk paused after %v, want 2 minutes 30 seconds", took)
		}
		if len(f.at) != 3 { // at 0, 60 and 120 s
			t.Errorf("the chunk began %d messages, want 3", len(f.at))
		}
		if n := w.id(t, `SELECT count(*) FROM mailing_recipients WHERE tries > 0`); n != 0 {
			t.Errorf("%d recipients have a try counted for the pause, want none", n)
		}
		untilDone(t, wk, id)
		if got := w.row(t, id); got != (mailingRow{state: "sent", total: 4, sent: 4}) {
			t.Errorf("the mailing is %+v, want sent to 4", got)
		}
	})
}

// TestUnsubscribeBeforeNextChunk: a subscriber who unsubscribes after the
// first chunk went gets nothing from the second.
func TestUnsubscribeBeforeNextChunk(t *testing.T) {
	t.Parallel()
	w, _ := newMailingWorldAt(t)
	w.readers(t, 59)
	quitter := w.reader(t, "quitter@example.org")
	id := w.news(t)
	if err := runMailing(t, w.mailingWorker(t, true), id); err != nil {
		t.Fatal(err)
	}
	srv, r := startTestRelay(t, relaytest.Config{}, mailRelaySeed)
	wk := w.chunkWorker(t, r, nil)
	if err := runChunk(t.Context(), wk, id, 0); err != nil {
		t.Fatal(err)
	}
	u, err := app.NewUnsubscribe(app.UnsubscribeDeps{MailOn: true, Store: w.s, Keys: w.mailKeys})
	if err != nil {
		t.Fatal(err)
	}
	if err := u.Do(t.Context(), w.token(t, quitter)); err != nil {
		t.Fatal(err)
	}
	if err := runChunk(t.Context(), wk, id, 1); err != nil {
		t.Fatal(err)
	}
	msgs := srv.Messages()
	for _, m := range msgs {
		if slices.Contains(m.To, "quitter@example.org") {
			t.Error("the second chunk sent to a subscriber who had unsubscribed")
		}
	}
	if len(msgs) != 59 {
		t.Errorf("the relay took %d messages, want 59", len(msgs))
	}
	if got := w.row(t, id); got.state != "sent" || got.sent != 59 {
		t.Errorf("the mailing is %+v, want sent to 59", got)
	}
}

// TestBulkWaitsForAccountMail: an account message queued while a chunk
// sends goes before the chunk's next message, as both share one budget.
func TestBulkWaitsForAccountMail(t *testing.T) {
	t.Parallel()
	inBubble(t, func(t *testing.T, s *store.Store) {
		keys, _ := newKeyring(t, s)
		w := newMailingWorld(t, s, keys, time.Now)
		w.readers(t, 3)
		id := w.news(t)
		if err := runMailing(t, w.mailingWorker(t, true), id); err != nil {
			t.Fatal(err)
		}
		pacer, err := app.NewPacer(2, time.Now)
		if err != nil {
			t.Fatal(err)
		}
		f := &addressRelay{}
		chunk := w.chunkWorker(t, f, pacer)
		dispatcher, err := app.NewDispatchWorker(app.DispatchDeps{
			Store: s, Keys: keys, MailKeys: w.mailKeys, Relay: f, Pacer: pacer, Text: mailview.Texts{}, Mail: w.mailOptions(t, "relay.example", 465),
			Jobs: w.jobs, Clock: time.Now, Rand: rand.Reader, Log: w.log,
		})
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		wg.Go(func() {
			if err := runChunk(t.Context(), chunk, id, 0); err != nil {
				t.Errorf("the chunk: %v", err)
			}
		})
		time.Sleep(10 * time.Second)
		w.put(t, app.OutboxMessage{Kind: mail.KindMethodChanged, User: w.owner})
		wg.Go(func() {
			if err := dispatch(t, dispatcher); err != nil {
				t.Errorf("the dispatcher: %v", err)
			}
		})
		wg.Wait()
		want := []string{
			"newsletter reader-0@example.org", "method-changed ana@example.org", "newsletter reader-1@example.org",
			"newsletter reader-2@example.org",
		}
		if got := f.sentTo(); !slices.Equal(got, want) {
			t.Errorf("the relay was given %v, want %v", got, want)
		}
	})
}

// TestChunkWaitsWhileMailOff: with mail off, a chunk sends nothing and
// snoozes, keeping its recipients until mail is on again or its cut-off.
// Each snooze is 10 minutes, and no try is counted, so that the newsletter
// goes soon after mail is on again.
func TestChunkWaitsWhileMailOff(t *testing.T) {
	t.Parallel()
	w, _ := newMailingWorldAt(t)
	w.readers(t, 2)
	id := w.news(t)
	if err := runMailing(t, w.mailingWorker(t, true), id); err != nil {
		t.Fatal(err)
	}
	wk, err := app.NewChunkWorker(app.ChunkDeps{Store: w.s, Clock: w.clock, Rand: rand.Reader, Log: w.log})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 4 {
		if d, ok := snoozed(runChunk(t.Context(), wk, id, 0)); !ok || d != 10*time.Minute {
			t.Fatalf("run %d of the chunk with mail off = %v, want a snooze of 10 minutes", i+1, d)
		}
	}
	if n := w.recipients(t); n != 2 {
		t.Errorf("%d recipients wait, want both", n)
	}
	if n := w.id(t, `SELECT sum(tries) FROM mailing_recipients`); n != 0 {
		t.Errorf("the recipients have %d tries, want none", n)
	}
}

// TestSendingStopsWhenGateCloses: a newsletter that changes so that it
// must not go while it sends, after its first chunk went, sends nothing
// more: its later chunk's recipients are dropped with the reason, and it
// ends partly, logged once. A site made members-only drops the later
// chunk's subscribers by address for site-off and still sends to its
// members.
func TestSendingStopsWhenGateCloses(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	for _, c := range []struct {
		name, reason string
		during       func(t *testing.T, w *mailingWorld, post int64)
	}{
		{"site-off", "site-off", func(t *testing.T, w *mailingWorld, _ int64) {
			w.exec(t, `UPDATE site_settings SET subscriptions = 0`)
		}},
		{"blog-off", "blog-off", func(t *testing.T, w *mailingWorld, _ int64) { w.exec(t, `UPDATE blogs SET mail_on = 0`) }},
		{"unpublished", "not-public", func(t *testing.T, w *mailingWorld, post int64) {
			w.exec(t, `UPDATE posts SET state = 'draft' WHERE id = ?`, post)
			w.exec(t, `DELETE FROM revisions WHERE post_id = ?`, post)
		}},
		{"private", "not-public", func(t *testing.T, w *mailingWorld, _ int64) {
			w.exec(t, `UPDATE blogs SET visibility = 'private'`)
		}},
		{"writer-off", "writer-off", func(t *testing.T, w *mailingWorld, _ int64) {
			w.exec(t, `UPDATE users SET state = 'disabled' WHERE id = ?`, w.owner)
		}},
		{"suspended", "not-public", func(t *testing.T, w *mailingWorld, _ int64) {
			w.exec(t, `UPDATE blogs SET standing = 'suspended'`)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, _ := newMailingWorldAt(t)
			w.readers(t, app.NewsletterChunk+2)
			post := w.post(t, "Hello", "<p>A new post.</p>")
			id := w.mailing(t, post)
			if err := runMailing(t, w.mailingWorker(t, true), id); err != nil {
				t.Fatal(err)
			}
			srv, r := startTestRelay(t, relaytest.Config{}, mailRelaySeed)
			wk := w.chunkWorker(t, r, nil)
			if err := runChunk(t.Context(), wk, id, 0); err != nil {
				t.Fatal(err)
			}
			c.during(t, w, post)
			if err := runChunk(t.Context(), wk, id, 1); err != nil {
				t.Fatal(err)
			}
			if n := len(srv.Messages()); n != app.NewsletterChunk {
				t.Errorf("the relay took %d messages, want the first chunk's %d alone", n, app.NewsletterChunk)
			}
			want := mailingRow{
				state: "partly", reason: c.reason, total: app.NewsletterChunk + 2, sent: app.NewsletterChunk, dropped: 2,
			}
			if got := w.row(t, id); got != want {
				t.Errorf("the mailing is %+v, want %+v", got, want)
			}
			if n := w.recipients(t); n != 0 {
				t.Errorf("%d recipients are kept, want none", n)
			}
			wantLogged(t, w.logs, "a newsletter was not sent", "INFO", 1, "reader-")
		})
	}

	t.Run("members-only", func(t *testing.T) {
		w, _ := newMailingWorldAt(t)
		w.readers(t, app.NewsletterChunk+1)
		w.member(t, w.user(t, "mel", account.RoleUser, account.StateActive, "mel@example.org"))
		id := w.news(t)
		if err := runMailing(t, w.mailingWorker(t, true), id); err != nil {
			t.Fatal(err)
		}
		srv, r := startTestRelay(t, relaytest.Config{}, mailRelaySeed)
		wk := w.chunkWorker(t, r, nil)
		if err := runChunk(t.Context(), wk, id, 0); err != nil {
			t.Fatal(err)
		}
		w.exec(t, `UPDATE site_settings SET members_only = 1`)
		if err := runChunk(t.Context(), wk, id, 1); err != nil {
			t.Fatal(err)
		}
		msgs := srv.Messages()
		if n := len(msgs); n != app.NewsletterChunk+1 || !slices.Contains(msgs[n-1].To, "mel@example.org") {
			t.Errorf("the relay took %d messages, the last to %v; want the first chunk's and mel's", n, msgs[n-1].To)
		}
		want := mailingRow{
			state: "partly", reason: "site-off", total: app.NewsletterChunk + 2, sent: app.NewsletterChunk + 1, dropped: 1,
		}
		if got := w.row(t, id); got != want {
			t.Errorf("the mailing is %+v, want %+v", got, want)
		}
		if n := w.id(t, `SELECT count(*) FROM subscribers`); n != app.NewsletterChunk+2 {
			t.Errorf("%d subscribers are kept, want every one", n)
		}
	})
}

// TestOneBadAddressHoldsBackNoOneElse: an address the relay drops the
// connection for goes last in its chunk, and only it waits for its tries:
// however often it fails, and after a restart, the chunks of the others
// wait a few minutes at most.
func TestOneBadAddressHoldsBackNoOneElse(t *testing.T) {
	t.Parallel()
	w, clock := newMailingWorldAt(t)
	bad := w.readers(t, 2*app.NewsletterChunk+1)[0]
	id := w.news(t)
	if err := runMailing(t, w.mailingWorker(t, true), id); err != nil {
		t.Fatal(err)
	}
	f := &addressRelay{}
	f.answer(bad, errRelayDown)
	wk := w.chunkWorker(t, f, nil)
	var d time.Duration
	for range 9 {
		clock.set(clock.now().Add(d + time.Millisecond))
		d, _ = snoozed(runChunk(t.Context(), wk, id, 0))
	}
	if d < time.Hour {
		t.Errorf("the chunk left with the bad address waits %v, want its tries' hours", d)
	}
	if got := w.row(t, id); got.sent != app.NewsletterChunk-1 {
		t.Errorf("%d messages are sent, want all the chunk's but the bad address's", got.sent)
	}
	clock.set(clock.now().Add(5 * time.Minute))
	if err := runChunk(t.Context(), wk, id, 1); err != nil {
		t.Errorf("the second chunk, 5 minutes after the ninth fault = %v, want it done", err)
	}
	wk = w.chunkWorker(t, f, nil)
	f.down = errRelayDown
	if _, ok := snoozed(runChunk(t.Context(), wk, id, 0)); !ok {
		t.Error("the chunk with the relay down does not snooze")
	}
	clock.set(clock.now().Add(40 * time.Second))
	f.down = nil
	if err := runChunk(t.Context(), wk, id, 2); err != nil {
		t.Errorf("the third chunk, 40 s after a restarted Pisati's first fault = %v, want it done", err)
	}
}

// TestChunkStopsWhenTheRelayCloses: a relay that answers a recipient with
// 421 is closing, whoever the recipient is: the run stops, and logs it,
// rather than connect again for each of the others.
func TestChunkStopsWhenTheRelayCloses(t *testing.T) {
	t.Parallel()
	w, _ := newMailingWorldAt(t)
	f := &addressRelay{}
	for _, a := range w.readers(t, 3) {
		f.answer(a, &relay.RefusalError{Reply: mailkit.ParseReply(421, "4.3.2 closing"), Stage: mail.StageRcpt})
	}
	id := w.news(t)
	if err := runMailing(t, w.mailingWorker(t, true), id); err != nil {
		t.Fatal(err)
	}
	if _, ok := snoozed(runChunk(t.Context(), w.chunkWorker(t, f, nil), id, 0)); !ok {
		t.Error("the chunk with the relay closing does not snooze")
	}
	if len(f.sent) != 1 {
		t.Errorf("the relay was given %d messages, want it left alone after the first", len(f.sent))
	}
	wantLogged(t, w.logs, "the relay failed", "WARN", 1, "@example.org")
}
