// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"crypto/rand"
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/riverqueue/river"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/mailview"
	"github.com/pisati-platform/pisati/internal/relay/relaytest"
)

// emailWorld is a mailPostWorld with the post email page's use case.
type emailWorld struct {
	*mailPostWorld
	email *app.PostEmail
}

func newEmailWorld(t *testing.T) *emailWorld {
	t.Helper()
	w := &emailWorld{mailPostWorld: newMailPostWorld(t, &queuedJobs{})}
	w.posts = w.postsWith(t, w.postJobs, true)
	var err error
	w.email, err = app.NewPostEmail(app.PostEmailDeps{
		MailOn: true, Store: w.s, Keyring: w.keys, Keys: w.mail.mailKeys(t), Mail: w.mail.queue, Clock: w.now,
	})
	if err != nil {
		t.Fatalf("NewPostEmail: %v", err)
	}
	return w
}

// show returns the email page of the post id, for alice.
func (w *emailWorld) show(t *testing.T, id account.PublicID) app.PostEmailView {
	t.Helper()
	v, err := w.email.Show(t.Context(), w.sess(t, w.alice), id)
	if err != nil {
		t.Fatalf("Show: %v", err)
	}
	return v
}

// mailingOf returns the ID of the newsletter of the post id.
func (w *emailWorld) mailingOf(t *testing.T, id account.PublicID) int64 {
	t.Helper()
	return int64(w.count(t, `SELECT m.id FROM mailings AS m JOIN posts AS p ON p.id = m.post_id WHERE p.public_id = ?`, id.String()))
}

// TestPostEmailLines: the page tells each state of a post's newsletter:
// not yet queued, never queued, waiting with its time, sending with its
// counts, sent, sent partly with its reason, and dropped with it.
func TestPostEmailLines(t *testing.T) {
	t.Parallel()
	w := newEmailWorld(t)

	draft := w.create(t, w.alice, titled("Draft", "Draft"), app.HowSave)
	if v := w.show(t, draft); v.State != app.PostEmailNotYet || v.Title != "Draft" || !v.CanTest || v.Address != "alice@example.org" {
		t.Errorf("a draft shows %+v, want not yet, titled Draft, with the writer's address", v)
	}

	w.offer(t, newsletterOff)
	never := w.publish(t, "Never")
	w.offer(t, newsletterOn)
	if v := w.show(t, never); v.State != app.PostEmailNever {
		t.Errorf("a post public before the blog offered shows %+v, want never", v)
	}

	id := w.publish(t, "Sent")
	m := w.mailingOf(t, id)
	if v := w.show(t, id); v.State != app.PostEmailWaiting || !v.At.Equal(w.now().Add(10*time.Minute)) || v.Skip {
		t.Errorf("a newsletter that waits shows %+v, want waiting until %v", v, w.now().Add(10*time.Minute))
	}
	for _, c := range []struct {
		name  string
		set   string
		state app.PostEmailState
		sent  int
		total int
		why   mail.DropReason
	}{
		{"sending", `state = 'sending', total = 7, sent = 3`, app.PostEmailSending, 3, 7, 0},
		{"sent", `state = 'sent', total = 7, sent = 7, finished_at = 1`, app.PostEmailSent, 7, 7, 0},
		{
			"partly", `state = 'partly', total = 7, sent = 5, dropped = 2, reason = 'relay-failing', finished_at = 1`,
			app.PostEmailPartly, 5, 7, mail.DropRelayFailing,
		},
		{
			"dropped", `state = 'dropped', total = 0, reason = 'skipped', finished_at = 1`, app.PostEmailDropped, 0, 0,
			mail.DropSkipped,
		},
	} {
		exec(t, w.s, `UPDATE mailings SET state = 'waiting', finished_at = NULL, total = 0, sent = 0, dropped = 0, reason = '' WHERE id = ?`, m)
		exec(t, w.s, `UPDATE mailings SET `+c.set+` WHERE id = ?`, m)
		v := w.show(t, id)
		if v.State != c.state || v.Sent != c.sent || v.Total != c.total || v.Reason != c.why {
			t.Errorf("%s: the page shows %+v, want %v with %d of %d, %v", c.name, v, c.state, c.sent, c.total, c.why)
		}
	}
}

// TestPostEmailRefuses: the page is the writer's alone, for a post alone,
// and with mail on alone.
func TestPostEmailRefuses(t *testing.T) {
	t.Parallel()
	w := newEmailWorld(t)
	bob := w.writer(t, "bob", account.RoleUser)
	id := w.publish(t, "Mine")
	page := text("A page")
	page.Kind, page.Menu = post.KindPage, "1"
	pageID := w.create(t, w.alice, page, app.HowPublish)
	off, err := app.NewPostEmail(app.PostEmailDeps{Store: w.s})
	if err != nil {
		t.Fatal(err)
	}
	for name, got := range map[string]error{
		"another account's post": func() error { _, err := w.email.Show(t.Context(), w.sess(t, bob), id); return err }(),
		"a page":                 func() error { _, err := w.email.Show(t.Context(), w.sess(t, w.alice), pageID); return err }(),
		"mail off":               func() error { _, err := off.Show(t.Context(), w.sess(t, w.alice), id); return err }(),
		"skip, a page":           w.email.SetSkip(t.Context(), w.sess(t, w.alice), pageID, app.EmailSkipped),
		"test, a page":           w.email.Test(t.Context(), w.sess(t, w.alice), pageID),
		"test, another's":        w.email.Test(t.Context(), w.sess(t, bob), id),
	} {
		if _, ok := errors.AsType[*app.NotFoundError](got); !ok {
			t.Errorf("%s: %v, want *app.NotFoundError", name, got)
		}
	}
}

// TestSkipDuringHold: a post marked not to be emailed while its newsletter
// waits is dropped, for the writer's choice, when its hold ends; and the
// choice may be taken back until then. A post not yet public may be
// marked, too.
func TestSkipDuringHold(t *testing.T) {
	t.Parallel()
	w := newEmailWorld(t)
	draft := w.create(t, w.alice, titled("Draft", "Draft"), app.HowSave)
	if err := w.email.SetSkip(t.Context(), w.sess(t, w.alice), draft, app.EmailSkipped); err != nil {
		t.Fatalf("SetSkip on a draft: %v", err)
	}
	if v := w.show(t, draft); !v.Skip {
		t.Error("a draft marked not to be emailed shows Skip false")
	}

	id := w.publish(t, "Held")
	for _, skip := range []bool{true, false, true} {
		if err := w.email.SetSkip(t.Context(), w.sess(t, w.alice), id, app.EmailChoice(skip)); err != nil {
			t.Fatalf("SetSkip(%t): %v", skip, err)
		}
		if v := w.show(t, id); v.Skip != skip {
			t.Fatalf("the page shows Skip %t after SetSkip(%t)", v.Skip, skip)
		}
	}
	m := w.mailingOf(t, id)
	wk, err := app.NewMailingWorker(app.MailingDeps{
		Store: w.s, Text: mailview.Texts{}, Mail: w.mail.mailOptions(t, "relay.example", 465), Mode: site.ModeMulti,
		Jobs: w.mail.jobs, Clock: func() time.Time { return w.now().Add(11 * time.Minute) }, Rand: rand.Reader,
		Log: w.mail.log,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := wk.Work(t.Context(), &river.Job[app.MailingArgs]{Args: app.MailingArgs{Mailing: m}}); err != nil {
		t.Fatalf("the mailing job: %v", err)
	}
	if v := w.show(t, id); v.State != app.PostEmailDropped || v.Reason != mail.DropSkipped {
		t.Errorf("the page shows %+v after the hold ended, want dropped, skipped", v)
	}
}

// TestSkipRefusedAfterSending: once a newsletter has left its hold, the
// choice cannot be changed, and what was stored stays.
func TestSkipRefusedAfterSending(t *testing.T) {
	t.Parallel()
	w := newEmailWorld(t)
	id := w.publish(t, "Gone")
	m := w.mailingOf(t, id)
	for _, set := range []string{
		`state = 'sending'`, `state = 'sent', finished_at = 1`,
		`state = 'dropped', reason = 'mail-off', finished_at = 1`,
	} {
		exec(t, w.s, `UPDATE mailings SET state = 'waiting', finished_at = NULL, reason = '' WHERE id = ?`, m)
		exec(t, w.s, `UPDATE mailings SET `+set+` WHERE id = ?`, m)
		err := w.email.SetSkip(t.Context(), w.sess(t, w.alice), id, app.EmailSkipped)
		if _, ok := errors.AsType[*app.ConflictError](err); !ok {
			t.Errorf("SetSkip with the newsletter %s = %v, want *app.ConflictError", set, err)
		}
		if v := w.show(t, id); v.Skip {
			t.Errorf("the choice was stored with the newsletter %s", set)
		}
	}
}

// TestTestSendLimits: a writer may send themselves a test of a draft, 5 an
// hour; the 6th is refused and queues nothing; a writer with no address is
// refused first; and a draft with no saved revision has nothing to send.
func TestTestSendLimits(t *testing.T) {
	t.Parallel()
	w := newEmailWorld(t)
	draft := w.create(t, w.alice, titled("Draft", "Draft"), app.HowSave)
	for i := range 5 {
		if err := w.email.Test(t.Context(), w.sess(t, w.alice), draft); err != nil {
			t.Fatalf("test %d: %v", i+1, err)
		}
	}
	err := w.email.Test(t.Context(), w.sess(t, w.alice), draft)
	limited, ok := errors.AsType[*app.RateLimitedError](err)
	if !ok || limited.RetryAfter <= 0 || limited.RetryAfter > time.Hour {
		t.Fatalf("the 6th test = %v, want *app.RateLimitedError with a wait of at most an hour", err)
	}
	if n := w.mail.outbox(t); n != 5 {
		t.Errorf("%d tests wait in the outbox, want 5", n)
	}
	if n := w.count(t, `SELECT count(*) FROM mail_outbox WHERE kind = 'test' AND post_id IS NOT NULL AND user_id = ?`, w.alice.acct.ID); n != 5 {
		t.Errorf("%d outbox rows name the post and the writer, want 5", n)
	}
	w.now() // the window ends an hour after its first test
	later := newFakeClock(w.now().Add(61 * time.Minute))
	again, err := app.NewPostEmail(app.PostEmailDeps{
		MailOn: true, Store: w.s, Keyring: w.keys, Keys: w.mail.mailKeys(t), Mail: w.mail.queue, Clock: later.now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := again.Test(t.Context(), w.sess(t, w.alice), draft); err != nil {
		t.Errorf("a test an hour on: %v", err)
	}
}

// TestTestSendNeedsAddressAndText: a writer with no confirmed address is
// refused with FieldEmail Required, and a post with no revision has
// nothing to send.
func TestTestSendNeedsAddressAndText(t *testing.T) {
	t.Parallel()
	w := newEmailWorld(t)
	draft := w.create(t, w.alice, titled("Draft", "Draft"), app.HowSave)
	exec(t, w.s, `DELETE FROM account_addresses WHERE user_id = ?`, w.alice.acct.ID)
	err := w.email.Test(t.Context(), w.sess(t, w.alice), draft)
	inv, ok := errors.AsType[*app.InvalidError](err)
	if !ok || inv.Field != app.FieldEmail || inv.Reason != app.Required {
		t.Errorf("a test with no address = %v, want an InvalidError of FieldEmail, Required", err)
	}
	if v := w.show(t, draft); v.CanTest || v.Address != "" {
		t.Errorf("the page shows %+v for a writer with no address, want no test", v)
	}
	w.mail.address(t, w.alice.acct.ID, "alice@example.org")
	exec(t, w.s, `DELETE FROM revisions WHERE post_id = (SELECT id FROM posts WHERE public_id = ?)`, draft.String())
	err = w.email.Test(t.Context(), w.sess(t, w.alice), draft)
	if _, ok := errors.AsType[*app.ConflictError](err); !ok {
		t.Errorf("a test of a post with no revision = %v, want *app.ConflictError", err)
	}
	if n := w.mail.outbox(t); n != 0 {
		t.Errorf("%d messages wait in the outbox after two refused tests, want 0", n)
	}
}

// publicPost stores a published post of blog, titled title, whose public
// revision's HTML is html, and returns its ID.
func (w *mailWorld) publicPost(t *testing.T, blog int64, title, html string) int64 {
	t.Helper()
	now := w.clock().UnixMilli()
	id := w.id(t, `INSERT INTO posts (public_id, blog_id, kind, state, slug, first_public_at, title, body, lang, dir,
		created_at, updated_at) VALUES (?, ?, 'post', 'published', 'hello', ?, ?, '', 'en', 'auto', ?, ?) RETURNING id`,
		newPublicID(t).String(), blog, now, title, now, now)
	w.exec(t, `INSERT INTO revisions (post_id, number, role, title, body, font, lang, dir, saved_at, html, summary,
		display_title, tags, needs_maths, needs_code, needs_styles, signature_hidden, maths_failed, renderer_version,
		renderer_fingerprint, rendered_role, render_stamp)
		VALUES (?, 1, 'public', ?, '', 'serif', 'en', 'auto', ?, ?, '', ?, '[]', 0, 0, 0, 0, 0, 0, '', 'user', '')`,
		id, title, now, html, title)
	return id
}

// TestTestMessageUnsubscribeIsInert: the unsubscribe link of a test of a
// newsletter is made as a subscriber's is, but names none: opening it, and
// posting it, checks as no subscriber's and deletes no one's.
func TestTestMessageUnsubscribeIsInert(t *testing.T) {
	t.Parallel()
	w, _ := newMailWorldAt(t)
	ana := anaOf(t, w)
	blog := w.blog(t, ana, mail.FormatHTML)
	reader := w.subscriber(t, blog, "reader@example.org")
	w.exec(t, `UPDATE subscribers SET confirmed_at = 1, expires_at = NULL, nonce = ? WHERE id = ?`, lookup(t)[:16], reader)
	w.put(t, app.OutboxMessage{Kind: mail.KindTest, User: ana, Post: w.publicPost(t, blog, "Hello", "<p>Hi.</p>")})
	srv, r := startTestRelay(t, relaytest.Config{}, mailRelaySeed)
	if err := dispatch(t, w.worker(t, r, srv.Host, srv.Port)); err != nil {
		t.Fatalf("Work: %v", err)
	}
	msgs := srv.Messages()
	if len(msgs) != 1 {
		t.Fatalf("the relay got %d messages, want 1", len(msgs))
	}
	_, body := readable(t, msgs[0].Raw)
	m := regexp.MustCompile(`/_/unsubscribe/([A-Za-z0-9_-]{64})`).FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("the test carries no unsubscribe link:\n%s", body)
	}
	u, err := app.NewUnsubscribe(app.UnsubscribeDeps{MailOn: true, Store: w.s, Keys: w.mailKeys(t)})
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := u.Check(t.Context(), m[1]); err != nil || ok {
		t.Errorf("Check of the test's link = %t, %v, want false, nil", ok, err)
	}
	if err := u.Do(t.Context(), m[1]); err != nil {
		t.Errorf("Do of the test's link: %v", err)
	}
	if n := w.id(t, `SELECT count(*) FROM subscribers`); n != 1 {
		t.Errorf("%d subscribers after the test's link was posted, want 1", n)
	}
}
