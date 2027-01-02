// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"bytes"
	"crypto/rand"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/riverqueue/river"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/relay/relaytest"
)

const (
	adminSubject = "Planned maintenance"
	adminText    = "The site will be down on Sunday from 02:00 to 03:00 UTC."
)

// adminMail returns the use case that queues w's admin messages, with mail
// on or off.
func (w *mailingWorld) adminMail(t *testing.T, on bool) *app.AdminMail {
	t.Helper()
	a, err := app.NewAdminMail(app.AdminMailDeps{
		On: on, Store: w.s, Jobs: w.jobs, Clock: w.clock, Rand: rand.Reader, Log: w.log,
	})
	if err != nil {
		t.Fatalf("NewAdminMail: %v", err)
	}
	return a
}

// accounts stores, besides ana, whom the world has: bob and cy, active with
// an address; dis, disabled, and pen, pending, with one; and bare, active
// with none.
func (w *mailingWorld) accounts(t *testing.T) {
	t.Helper()
	w.user(t, "bob", account.RoleUser, account.StateActive, "bob@example.org")
	w.user(t, "cy", account.RoleAdmin, account.StateActive, "cy@example.org")
	w.user(t, "dis", account.RoleUser, account.StateDisabled, "dis@example.org")
	w.user(t, "pen", account.RoleUser, account.StatePending, "pen@example.org")
	w.user(t, "bare", account.RoleUser, account.StateActive, "")
}

// runQueued snapshots the admin mailing as its job was queued, with its
// arguments, as River would, and returns the mailing's ID.
func (w *mailingWorld) runQueued(t *testing.T, on bool) int64 {
	t.Helper()
	var args app.MailingArgs
	for _, a := range w.jobs.args {
		if m, ok := a.(app.MailingArgs); ok {
			args = m
		}
	}
	if args.Mailing == 0 {
		t.Fatal("no mailing job was queued")
	}
	if err := w.mailingWorker(t, on).Work(t.Context(), &river.Job[app.MailingArgs]{Args: args}); err != nil {
		t.Fatalf("the mailing job: %v", err)
	}
	return args.Mailing
}

// sendQueued runs the queued admin mailing and each of its chunks once
// through r.
func (w *mailingWorld) sendQueued(t *testing.T, r app.Relay) {
	t.Helper()
	w.runQueued(t, true)
	wk := w.chunkWorker(t, r, nil)
	for _, c := range w.chunks() {
		if err := runChunk(t.Context(), wk, c.Mailing, c.Chunk); err != nil && !errors.As(err, new(*river.JobSnoozeError)) {
			t.Fatalf("chunk %d: %v", c.Chunk, err)
		}
	}
}

// adminMailing returns the ID of the one admin mailing w holds.
func (w *mailingWorld) adminMailing(t *testing.T) int64 {
	t.Helper()
	return w.id(t, `SELECT id FROM mailings WHERE kind = 'admin'`)
}

// bodyKept reports whether any admin message still holds its text.
func (w *mailingWorld) bodyKept(t *testing.T) bool {
	t.Helper()
	return w.id(t, `SELECT count(*) FROM admin_messages WHERE body IS NOT NULL`) > 0
}

func adminUser(t *testing.T, s string) account.Username {
	t.Helper()
	u, err := account.ParseUsername(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// TestAdminMailRecipients: an admin message goes to each active account
// with a confirmed address, and to no disabled account, pending account
// or account without an address; each gets one message of its own, from
// the site, marked automatic, with the admin's text and the line that says
// what the message is, and no unsubscribe link.
func TestAdminMailRecipients(t *testing.T) {
	t.Parallel()
	w, _ := newMailingWorldAt(t)
	w.accounts(t)
	n, err := w.adminMail(t, true).Queue(t.Context(), app.ByOperator{}, adminSubject, []byte(adminText),
		app.ToEveryAccount())
	if err != nil || n != 3 {
		t.Fatalf("Queue = %d, %v; want 3, nil: ana, bob and cy", n, err)
	}
	id := w.adminMailing(t)
	if !slices.ContainsFunc(w.jobs.args, func(a river.JobArgs) bool { return a == app.MailingArgs{Mailing: id} }) {
		t.Errorf("no mailing job was queued for the mailing: %v", w.jobs.args)
	}
	srv, r := startTestRelay(t, relaytest.Config{}, mailRelaySeed)
	w.sendQueued(t, r)
	var to []string
	for _, m := range srv.Messages() {
		to = append(to, m.To...)
	}
	slices.Sort(to)
	if want := []string{"ana@example.org", "bob@example.org", "cy@example.org"}; !slices.Equal(to, want) {
		t.Fatalf("the relay took messages to %v, want %v", to, want)
	}
	for _, m := range srv.Messages() {
		head, text := readable(t, m.Raw)
		for _, want := range []string{"Subject: " + adminSubject, "Auto-Submitted: auto-generated"} {
			if !strings.Contains(head, want) {
				t.Errorf("the headers lack %q:\n%s", want, head)
			}
		}
		i, j := strings.Index(text, adminText), strings.Index(text, "This is a service message from the admins of")
		if i < 0 || j < i {
			t.Errorf("the text is not the admin's words, then the footer:\n%s", text)
		}
		if bytes.Contains(m.Raw, []byte("List-Unsubscribe")) || bytes.Contains(m.Raw, []byte("List-Id")) {
			t.Errorf("an admin message carries list headers:\n%s", m.Raw)
		}
	}
	if got := w.row(t, id); got != (mailingRow{state: "sent", total: 3, sent: 3}) {
		t.Errorf("the mailing is %+v, want sent to 3", got)
	}
	if n := w.recipients(t); n != 0 {
		t.Errorf("%d recipients are kept, want none", n)
	}
}

// TestAdminMailOne: a message to one account goes to it alone, when it is
// active and has a confirmed address; for any other, or none by that name,
// nothing is stored or queued.
func TestAdminMailOne(t *testing.T) {
	t.Parallel()
	t.Run("goes", func(t *testing.T) {
		w, _ := newMailingWorldAt(t)
		w.accounts(t)
		n, err := w.adminMail(t, true).Queue(t.Context(), app.ByOperator{}, adminSubject, []byte(adminText),
			app.ToAccount(adminUser(t, "bob")))
		if err != nil || n != 1 {
			t.Fatalf("Queue = %d, %v; want 1, nil", n, err)
		}
		srv, r := startTestRelay(t, relaytest.Config{}, mailRelaySeed)
		w.sendQueued(t, r)
		msgs := srv.Messages()
		if len(msgs) != 1 || !slices.Equal(msgs[0].To, []string{"bob@example.org"}) {
			t.Errorf("the relay got %+v, want one message to bob", msgs)
		}
	})
	for _, name := range []string{"dis", "pen", "bare", "zed"} {
		t.Run(name, func(t *testing.T) {
			w, _ := newMailingWorldAt(t)
			w.accounts(t)
			n, err := w.adminMail(t, true).Queue(t.Context(), app.ByOperator{}, adminSubject, []byte(adminText),
				app.ToAccount(adminUser(t, name)))
			if !errors.Is(err, app.ErrAdminNoRecipient) || n != 0 {
				t.Errorf("Queue = %d, %v; want 0, ErrAdminNoRecipient", n, err)
			}
			if got := w.id(t, `SELECT count(*) FROM mailings`) + w.id(t, `SELECT count(*) FROM admin_messages`); got != 0 {
				t.Errorf("%d rows were stored, want none", got)
			}
		})
	}
}

// TestAdminMailNobody: with no account to go to, nothing is queued, and
// the count is 0.
func TestAdminMailNobody(t *testing.T) {
	t.Parallel()
	w, _ := newMailingWorldAt(t)
	w.exec(t, `DELETE FROM account_addresses`)
	n, err := w.adminMail(t, true).Queue(t.Context(), app.ByOperator{}, adminSubject, []byte(adminText),
		app.ToEveryAccount())
	if err != nil || n != 0 {
		t.Fatalf("Queue = %d, %v; want 0, nil", n, err)
	}
	if got := w.id(t, `SELECT count(*) FROM mailings`) + w.id(t, `SELECT count(*) FROM admin_messages`); got != 0 {
		t.Errorf("%d rows were stored, want none", got)
	}
	if len(w.jobs.args) != 0 {
		t.Errorf("jobs were queued: %v", w.jobs.args)
	}
}

// TestAdminMailRefusals: a message with no subject, a subject of more
// than 200 characters, a text of more than 64 KiB, or a subject or text
// that is not UTF-8 is refused, and nothing is stored; the limits
// themselves are allowed.
func TestAdminMailRefusals(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("é", app.AdminSubjectMax+1)
	for _, c := range []struct {
		name, subject string
		body          []byte
		want          error
	}{
		{"empty subject", "", []byte(adminText), app.ErrAdminSubject},
		{"blank subject", " \t ", []byte(adminText), app.ErrAdminSubject},
		{"201 characters", long, []byte(adminText), app.ErrAdminSubject},
		{"subject not UTF-8", "bad \xff subject", []byte(adminText), app.ErrAdminSubject},
		{"empty text", adminSubject, nil, app.ErrAdminBody},
		{"blank text", adminSubject, []byte(" \n "), app.ErrAdminBody},
		{"64 KiB + 1", adminSubject, bytes.Repeat([]byte("a"), app.AdminBodyMax+1), app.ErrAdminBody},
		{"text not UTF-8", adminSubject, []byte("bad \xff text"), app.ErrAdminBody},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, _ := newMailingWorldAt(t)
			n, err := w.adminMail(t, true).Queue(t.Context(), app.ByOperator{}, c.subject, c.body, app.ToEveryAccount())
			if !errors.Is(err, c.want) || n != 0 {
				t.Errorf("Queue = %d, %v; want 0, %v", n, err, c.want)
			}
			if got := w.id(t, `SELECT count(*) FROM mailings`) + w.id(t, `SELECT count(*) FROM admin_messages`); got != 0 {
				t.Errorf("%d rows were stored, want none", got)
			}
			if strings.Contains(err.Error(), "subject") && strings.Contains(err.Error(), c.subject) && c.subject != "" {
				t.Errorf("the error repeats the subject: %v", err)
			}
		})
	}
	t.Run("the limits", func(t *testing.T) {
		w, _ := newMailingWorldAt(t)
		n, err := w.adminMail(t, true).Queue(t.Context(), app.ByOperator{}, strings.Repeat("é", app.AdminSubjectMax),
			bytes.Repeat([]byte("a"), app.AdminBodyMax), app.ToEveryAccount())
		if err != nil || n != 1 {
			t.Errorf("Queue at the limits = %d, %v; want 1, nil", n, err)
		}
	})
}

// TestAdminMailOffRefused: with mail off, nothing is queued.
func TestAdminMailOffRefused(t *testing.T) {
	t.Parallel()
	w, _ := newMailingWorldAt(t)
	n, err := w.adminMail(t, false).Queue(t.Context(), app.ByOperator{}, adminSubject, []byte(adminText),
		app.ToEveryAccount())
	if !errors.Is(err, app.ErrMailOff) || n != 0 {
		t.Errorf("Queue = %d, %v; want 0, ErrMailOff", n, err)
	}
	if got := w.id(t, `SELECT count(*) FROM mailings`) + w.id(t, `SELECT count(*) FROM admin_messages`); got != 0 {
		t.Errorf("%d rows were stored, want none", got)
	}
}

// TestAdminMailAsksWhoFirst: a message by no admin is refused for that
// before anything else, so that it does not tell whether mail is on.
func TestAdminMailAsksWhoFirst(t *testing.T) {
	t.Parallel()
	w, _ := newMailingWorldAt(t)
	n, err := w.adminMail(t, false).Queue(t.Context(), app.ByAdmin{}, "", nil, app.ToEveryAccount())
	if !isNotFound(err) || n != 0 {
		t.Errorf("Queue by no admin = %d, %v; want 0, *app.NotFoundError", n, err)
	}
}

// TestAdminMailLog: queueing logs one line, naming the operator and the
// count, and never the subject or the text.
func TestAdminMailLog(t *testing.T) {
	t.Parallel()
	w, _ := newMailingWorldAt(t)
	w.accounts(t)
	if _, err := w.adminMail(t, true).Queue(t.Context(), app.ByOperator{}, adminSubject, []byte(adminText),
		app.ToEveryAccount()); err != nil {
		t.Fatal(err)
	}
	got := w.logs.butHistory()
	for _, want := range []string{`"msg":"an admin message was queued"`, `"by":"operator-cli"`, `"recipients":3`} {
		if !strings.Contains(got, want) {
			t.Errorf("the log lacks %s:\n%s", want, got)
		}
	}
	if strings.Count(got, "\n") != 1 || strings.Contains(got, adminSubject) || strings.Contains(got, "Sunday") {
		t.Errorf("the log is not one line without the subject or the text:\n%s", got)
	}
}

// TestAdminMailRechecksAtSend: an account that is disabled, or has lost
// its address, after the snapshot is sent nothing, and counted dropped; an
// address the relay refuses is counted dropped too, with no refusal day to
// count it on.
func TestAdminMailRechecksAtSend(t *testing.T) {
	t.Parallel()
	w, _ := newMailingWorldAt(t)
	w.accounts(t)
	if _, err := w.adminMail(t, true).Queue(t.Context(), app.ByOperator{}, adminSubject, []byte(adminText),
		app.ToEveryAccount()); err != nil {
		t.Fatal(err)
	}
	id := w.runQueued(t, true)
	w.exec(t, `UPDATE users SET state = 'disabled' WHERE username = 'bob'`)
	f := &addressRelay{}
	f.answer("cy@example.org", errRefusedForGood)
	wk := w.chunkWorker(t, f, nil)
	for _, c := range w.chunks() {
		if err := runChunk(t.Context(), wk, c.Mailing, c.Chunk); err != nil {
			t.Fatal(err)
		}
	}
	if got := f.sentTo(); !slices.Equal(got, []string{"admin-message ana@example.org", "admin-message cy@example.org"}) {
		t.Errorf("the relay was given %v, want ana's and cy's", got)
	}
	if got := w.row(t, id); got != (mailingRow{state: "partly", total: 3, sent: 1, dropped: 2}) {
		t.Errorf("the mailing is %+v, want partly: 1 sent, bob and cy dropped", got)
	}
}

// TestAdminBodyErasedAfterSend: the text is kept while the mailing runs,
// and deleted when it ends, however it ends: sent, at its chunk's cut-off,
// by the sweep, while waiting or sending, or dropped at once with mail off.
func TestAdminBodyErasedAfterSend(t *testing.T) {
	t.Parallel()
	queue := func(t *testing.T) (*mailingWorld, *fakeClock, int64) {
		t.Helper()
		w, clock := newMailingWorldAt(t)
		w.accounts(t)
		if _, err := w.adminMail(t, true).Queue(t.Context(), app.ByOperator{}, adminSubject, []byte(adminText),
			app.ToEveryAccount()); err != nil {
			t.Fatal(err)
		}
		if !w.bodyKept(t) {
			t.Fatal("the text is not kept after queueing")
		}
		return w, clock, w.adminMailing(t)
	}
	erased := func(t *testing.T, w *mailingWorld, id int64, state string) {
		t.Helper()
		if got := w.row(t, id); got.state != state {
			t.Errorf("the mailing is %+v, want %s", got, state)
		}
		if w.bodyKept(t) {
			t.Error("the text is kept after the mailing ended")
		}
		if got := w.id(t, `SELECT count(*) FROM mailings WHERE text IS NOT NULL OR subject IS NOT NULL`); got != 0 {
			t.Error("the mailing keeps its rendered parts after it ended")
		}
	}
	t.Run("sent", func(t *testing.T) {
		w, _, id := queue(t)
		w.runQueued(t, true)
		if !w.bodyKept(t) {
			t.Error("the text is gone while the mailing is sending")
		}
		_, r := startTestRelay(t, relaytest.Config{}, mailRelaySeed)
		wk := w.chunkWorker(t, r, nil)
		for _, c := range w.chunks() {
			if err := runChunk(t.Context(), wk, c.Mailing, c.Chunk); err != nil {
				t.Fatal(err)
			}
		}
		erased(t, w, id, "sent")
	})
	t.Run("chunk cut-off", func(t *testing.T) {
		w, clock, id := queue(t)
		w.runQueued(t, true)
		clock.set(clock.now().Add(app.AdminMessageLife + time.Minute))
		wk := w.chunkWorker(t, &addressRelay{}, nil)
		for _, c := range w.chunks() {
			if err := runChunk(t.Context(), wk, c.Mailing, c.Chunk); err != nil {
				t.Fatal(err)
			}
		}
		erased(t, w, id, "dropped")
	})
	t.Run("sweep sending", func(t *testing.T) {
		w, clock, id := queue(t)
		w.runQueued(t, true)
		clock.set(clock.now().Add(app.AdminMessageLife + time.Hour))
		sweep(t, w, clock.now)
		erased(t, w, id, "dropped")
	})
	t.Run("sweep waiting", func(t *testing.T) {
		w, clock, id := queue(t)
		clock.set(clock.now().Add(app.AdminMessageLife + time.Hour))
		sweep(t, w, clock.now)
		erased(t, w, id, "dropped")
	})
	t.Run("job past cut-off", func(t *testing.T) {
		w, clock, id := queue(t)
		clock.set(clock.now().Add(app.AdminMessageLife + time.Hour))
		w.runQueued(t, true)
		erased(t, w, id, "dropped")
	})
	t.Run("mail off", func(t *testing.T) {
		w, _, id := queue(t)
		w.runQueued(t, false)
		erased(t, w, id, "dropped")
		if got := w.row(t, id); got.reason != "mail-off" {
			t.Errorf("the mailing is %+v, want dropped for mail-off", got)
		}
	})
	t.Run("no recipient left", func(t *testing.T) {
		w, _, id := queue(t)
		w.exec(t, `DELETE FROM account_addresses`)
		w.runQueued(t, true)
		erased(t, w, id, "sent")
	})
}

// TestAdminMailNeverLogsAsNewsletter: an admin message that does not go
// to everyone is not told of as a newsletter.
func TestAdminMailNeverLogsAsNewsletter(t *testing.T) {
	t.Parallel()
	w, clock := newMailingWorldAt(t)
	w.accounts(t)
	if _, err := w.adminMail(t, true).Queue(t.Context(), app.ByOperator{}, adminSubject, []byte(adminText),
		app.ToEveryAccount()); err != nil {
		t.Fatal(err)
	}
	clock.set(clock.now().Add(app.AdminMessageLife + time.Hour))
	sweep(t, w, clock.now)
	if strings.Contains(w.logs.String(), "a newsletter was not sent") {
		t.Errorf("an admin message was logged as a newsletter:\n%s", w.logs)
	}
}

// TestAdminMessageLife: an admin message is cut off 24 hours after it is
// due, the same time as a newsletter, which the sweep's rule for a mailing
// that waits relies on.
func TestAdminMessageLife(t *testing.T) {
	t.Parallel()
	if got, want := app.AdminMessageLife, 24*time.Hour; got != want {
		t.Errorf("AdminMessageLife = %v, want %v", got, want)
	}
	if app.AdminMessageLife != app.NewsletterLife {
		t.Errorf("AdminMessageLife = %v, NewsletterLife = %v; want them equal", app.AdminMessageLife, app.NewsletterLife)
	}
}
