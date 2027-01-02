// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/relay/relaytest"
)

// newsWorld is a blog world whose site sends mail, with the blogs'
// newsletter settings and the reply-to confirmation.
type newsWorld struct {
	*blogWorld
	mail     *mailWorld
	mailKeys app.MailKeys
	news     *app.Newsletter
	replyTo  *app.ReplyTo
}

// newNewsWorld returns a news world on a new store, mail on.
func newNewsWorld(t *testing.T) *newsWorld {
	t.Helper()
	w := &newsWorld{blogWorld: newBlogWorld(t)}
	w.mail = newMailWorld(t, w.s, w.keys, w.now)
	var err error
	if w.mailKeys, err = app.LoadMailKeys(t.Context(), w.s, w.keys, rand.Reader); err != nil {
		t.Fatalf("LoadMailKeys: %v", err)
	}
	if w.news, err = app.NewNewsletter(app.NewsletterDeps{
		MailOn: true, Store: w.s, Keyring: w.keys, Keys: w.mailKeys, Mail: w.mail.queue, Clock: w.now,
	}); err != nil {
		t.Fatalf("NewNewsletter: %v", err)
	}
	if w.replyTo, err = app.NewReplyTo(app.ReplyToDeps{MailOn: true, Store: w.s, Keyring: w.keys, Clock: w.now}); err != nil {
		t.Fatalf("NewReplyTo: %v", err)
	}
	return w
}

// offered is a form that turns the newsletter on, in HTML, whole, held
// for ten minutes, with no postal address and no reply-to address.
func offered() app.NewsletterForm {
	return app.NewsletterForm{On: true, Format: "html", Length: "full", Hold: "10"}
}

// publicBlog makes the blog of bw public.
func (w *newsWorld) publicBlog(t *testing.T, bw blogWriter) {
	t.Helper()
	exec(t, w.s, `UPDATE blogs SET visibility = 'public' WHERE id = ?`, int64(bw.blog.ID))
}

// save saves form as the newsletter settings of bw's blog, failing the
// test on an error.
func (w *newsWorld) save(t *testing.T, bw blogWriter, form app.NewsletterForm) {
	t.Helper()
	if err := w.news.Save(t.Context(), w.sess(t, bw), bw.blog.PublicID, form); err != nil {
		t.Fatalf("Save(%+v): %v", form, err)
	}
}

// show returns the newsletter page of bw's blog.
func (w *newsWorld) show(t *testing.T, bw blogWriter) app.NewsletterView {
	t.Helper()
	v, err := w.news.Show(t.Context(), w.sess(t, bw), bw.blog.PublicID)
	if err != nil {
		t.Fatalf("Show: %v", err)
	}
	return v
}

// confirmed adds a confirmed subscriber to bw's blog: an address, or, for
// a member, the account user.
func (w *newsWorld) confirmed(t *testing.T, bw blogWriter, address string, member int64) {
	t.Helper()
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	blogID := int64(bw.blog.ID)
	if member != 0 {
		exec(t, w.s, `INSERT INTO subscribers (public_id, blog_id, user_id, nonce, created_at, confirmed_at)
			VALUES (?, ?, ?, ?, 1, 1)`, newPublicID(t).String(), blogID, member, nonce)
		return
	}
	id := w.mail.subscriber(t, blogID, address)
	exec(t, w.s, `UPDATE subscribers SET confirmed_at = 1, expires_at = NULL, nonce = ? WHERE id = ?`, nonce, id)
}

// settingsOf returns the newsletter settings the blogs table holds for bw.
func (w *newsWorld) settingsOf(t *testing.T, bw blogWriter) [5]string {
	t.Helper()
	var on, hold int64
	var format, length, postal string
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT mail_on, mail_format, mail_length, mail_hold_minutes,
		mail_postal FROM blogs WHERE id = ?`, int64(bw.blog.ID)).Scan(&on, &format, &length, &hold, &postal); err != nil {
		t.Fatal(err)
	}
	return [5]string{map[int64]string{0: "off", 1: "on"}[on], format, length, (time.Duration(hold) * time.Minute).String(), postal}
}

// replyRow returns what blog_reply_to holds for bw: whether a row is
// there, and whether it is confirmed.
func (w *newsWorld) replyRow(t *testing.T, bw blogWriter) (there, confirmed bool) {
	t.Helper()
	var at sql.NullInt64
	err := w.s.DB().QueryRowContext(t.Context(), `SELECT confirmed_at FROM blog_reply_to WHERE blog_id = ?`,
		int64(bw.blog.ID)).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return false, false
	}
	if err != nil {
		t.Fatal(err)
	}
	return true, at.Valid
}

// outboxKinds returns the kinds of the outbox's rows, in order.
func (w *newsWorld) outboxKinds(t *testing.T) []string {
	t.Helper()
	rows, err := w.s.DB().QueryContext(t.Context(), `SELECT kind FROM mail_outbox ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			t.Error(err)
		}
	}()
	var kinds []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			t.Fatal(err)
		}
		kinds = append(kinds, k)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return kinds
}

// TestNewsletterSave: saving the settings stores each field, refuses each
// that is wrong with the field and the rule it breaks, all at once and
// storing none, and answers a blog of another account, and none, as
// missing.
func TestNewsletterSave(t *testing.T) {
	t.Parallel()
	w := newNewsWorld(t)
	ana := w.writer(t, "ana", account.RoleUser)
	if got, want := w.settingsOf(t, ana), [5]string{"off", "html", "full", "10m0s", ""}; got != want {
		t.Fatalf("a new blog's settings = %q, want %q", got, want)
	}
	form := app.NewsletterForm{On: true, Format: "text", Length: "excerpt", Hold: "0", Postal: "1 Quay Street\nRiverside"}
	w.save(t, ana, form)
	if got, want := w.settingsOf(t, ana), [5]string{"on", "text", "excerpt", "0s", "1 Quay Street\nRiverside"}; got != want {
		t.Errorf("settings after a save = %q, want %q", got, want)
	}
	w.save(t, ana, app.NewsletterForm{Format: "html", Length: "full", Hold: "1440"})
	if got, want := w.settingsOf(t, ana), [5]string{"off", "html", "full", "24h0m0s", ""}; got != want {
		t.Errorf("settings after turning it off = %q, want %q", got, want)
	}

	for _, c := range []struct {
		name   string
		change func(*app.NewsletterForm)
		field  app.Field
		reason app.Reason
	}{
		{"a format that is none", func(f *app.NewsletterForm) { f.Format = "pdf" }, app.FieldNewsletterFormat, app.Malformed},
		{"no format", func(f *app.NewsletterForm) { f.Format = "" }, app.FieldNewsletterFormat, app.Malformed},
		{"a length that is none", func(f *app.NewsletterForm) { f.Length = "half" }, app.FieldNewsletterLength, app.Malformed},
		{"a hold that is no number", func(f *app.NewsletterForm) { f.Hold = "ten" }, app.FieldHold, app.Malformed},
		{"no hold", func(f *app.NewsletterForm) { f.Hold = "" }, app.FieldHold, app.Malformed},
		{"a negative hold", func(f *app.NewsletterForm) { f.Hold = "-1" }, app.FieldHold, app.Malformed},
		{"a hold past a day", func(f *app.NewsletterForm) { f.Hold = "1441" }, app.FieldHold, app.Malformed},
		{"six lines of postal address", func(f *app.NewsletterForm) { f.Postal = "1\n2\n3\n4\n5\n6" }, app.FieldPostal, app.Malformed},
		{"a long postal address", func(f *app.NewsletterForm) { f.Postal = strings.Repeat("a", 301) }, app.FieldPostal, app.Malformed},
		{"a control character in the postal address", func(f *app.NewsletterForm) { f.Postal = "a\x07b" }, app.FieldPostal, app.Malformed},
		{"a reply-to that is no address", func(f *app.NewsletterForm) { f.ReplyTo = "not an address" }, app.FieldReplyTo, app.Malformed},
		{"a reply-to with a display name", func(f *app.NewsletterForm) { f.ReplyTo = "Ana <ana@example.org>" }, app.FieldReplyTo, app.Malformed},
		{"a reply-to that is not ASCII", func(f *app.NewsletterForm) { f.ReplyTo = "anaé@example.org" }, app.FieldReplyTo, app.NotAllowed},
	} {
		t.Run(c.name, func(t *testing.T) {
			before := w.settingsOf(t, ana)
			f := offered()
			c.change(&f)
			err := w.news.Save(t.Context(), w.sess(t, ana), ana.blog.PublicID, f)
			inv, ok := errors.AsType[*app.InvalidError](err)
			if !ok || inv.Field != c.field || inv.Reason != c.reason {
				t.Errorf("Save = %v, want an InvalidError of %s, %v", err, c.field, c.reason)
			}
			if after := w.settingsOf(t, ana); after != before {
				t.Errorf("a refused save changed the settings from %q to %q", before, after)
			}
			if there, _ := w.replyRow(t, ana); there {
				t.Error("a refused save stored a reply-to address")
			}
		})
	}

	// Every field that is wrong is refused at once.
	bad := app.NewsletterForm{On: true, Format: "pdf", Length: "half", Hold: "x", Postal: "1\n2\n3\n4\n5\n6", ReplyTo: "x"}
	err := w.news.Save(t.Context(), w.sess(t, ana), ana.blog.PublicID, bad)
	var fields []string
	for _, e := range joined(err) {
		if inv, ok := errors.AsType[*app.InvalidError](e); ok {
			fields = append(fields, string(inv.Field))
		}
	}
	slices.Sort(fields)
	if want := []string{"hold", "newsletter-format", "newsletter-length", "postal", "reply-to"}; !slices.Equal(fields, want) {
		t.Errorf("a form with five wrong fields is refused for %q, want %q", fields, want)
	}

	// Another account's blog, and none, are missing, and nothing of the
	// other's changes.
	bob := w.writer(t, "bob", account.RoleUser)
	before := w.settingsOf(t, ana)
	for _, id := range []account.PublicID{ana.blog.PublicID, newPublicID(t)} {
		if err := w.news.Save(t.Context(), w.sess(t, bob), id, offered()); !isNotFound(err) {
			t.Errorf("Save of %s by another account = %v, want *NotFoundError", id, err)
		}
		if _, err := w.news.Show(t.Context(), w.sess(t, bob), id); !isNotFound(err) {
			t.Errorf("Show of %s by another account = %v, want *NotFoundError", id, err)
		}
	}
	if after := w.settingsOf(t, ana); after != before {
		t.Errorf("another account's save changed the settings from %q to %q", before, after)
	}
}

// joined returns the errors err joins, or err alone.
func joined(err error) []error {
	if j, ok := err.(interface{ Unwrap() []error }); ok {
		return j.Unwrap()
	}
	return []error{err}
}

// TestNewsletterPostalLines: a browser sends the breaks of a textarea as
// CRLF, and may end it with one: five lines are kept, with their breaks
// as line feeds, and a break at either end is not a sixth line.
func TestNewsletterPostalLines(t *testing.T) {
	t.Parallel()
	w := newNewsWorld(t)
	ana := w.writer(t, "ana", account.RoleUser)
	for _, c := range []struct{ typed, want string }{
		{"1\r\n2\r\n3\r\n4\r\n5", "1\n2\n3\n4\n5"},
		{"1\r\n2\r\n3\r\n4\r\n5\r\n", "1\n2\n3\n4\n5"},
		{"\r\n  1 Quay Street\r\nRiverside  \r\n\r\n", "1 Quay Street\nRiverside"},
		{"  \r\n ", ""},
	} {
		f := offered()
		f.Postal = c.typed
		w.save(t, ana, f)
		if got := w.settingsOf(t, ana)[4]; got != c.want {
			t.Errorf("a postal address typed as %q is kept as %q, want %q", c.typed, got, c.want)
		}
	}
	f := offered()
	f.Postal = "1\r\n2\r\n3\r\n4\r\n5\r\n6"
	if err := w.news.Save(t.Context(), w.sess(t, ana), ana.blog.PublicID, f); err == nil {
		t.Error("Save kept six lines of postal address")
	}
}

// TestNewsletterReplyTo: a new reply-to address is stored unconfirmed and
// asked to confirm by mail; the same one again asks nothing; an empty one
// removes it. The address is asked at most once in 24 hours, whatever the
// blog or the owner, with the same answer.
func TestNewsletterReplyTo(t *testing.T) {
	t.Parallel()
	w := newNewsWorld(t)
	ana := w.writer(t, "ana", account.RoleUser)
	w.mail.exec(t, `INSERT INTO account_addresses (user_id, address, lookup, confirmed_at) VALUES (?, ?, ?, 1)`, int64(ana.acct.ID),
		w.mail.seal(t, "ana@example.org", app.AccountAddressField(), int64(ana.acct.ID)), lookup(t))

	f := offered()
	f.ReplyTo = " Replies@Example.org "
	w.save(t, ana, f)
	if there, confirmed := w.replyRow(t, ana); !there || confirmed {
		t.Fatalf("after a reply-to address: row %t, confirmed %t, want a row, unconfirmed", there, confirmed)
	}
	if got, want := w.outboxKinds(t), []string{"reply-to-confirm"}; !slices.Equal(got, want) {
		t.Fatalf("the outbox holds %q, want %q", got, want)
	}
	v := w.show(t, ana)
	if v.ReplyTo != "" || v.ReplyToPending != "Replies@example.org" {
		t.Errorf("the page shows reply-to %q, pending %q; want none, Replies@example.org", v.ReplyTo, v.ReplyToPending)
	}

	// The same address, in the form as typed again, asks nothing.
	f.ReplyTo = "Replies@example.org"
	w.save(t, ana, f)
	if got := w.outboxKinds(t); len(got) != 1 {
		t.Errorf("the same reply-to address again left the outbox at %q, want the one message", got)
	}

	// Another address replaces it, and asks.
	f.ReplyTo = "other@example.org"
	w.save(t, ana, f)
	if got := w.outboxKinds(t); len(got) != 2 {
		t.Errorf("a new reply-to address left the outbox at %q, want two messages", got)
	}
	if v := w.show(t, ana); v.ReplyToPending != "other@example.org" {
		t.Errorf("the page shows pending %q, want other@example.org", v.ReplyToPending)
	}

	// Back to the first address within a day: stored and shown all the same,
	// but the window of that address holds, so no message goes.
	f.ReplyTo = "replies@example.org"
	w.save(t, ana, f)
	if got := w.outboxKinds(t); len(got) != 2 {
		t.Errorf("an address asked twice in a day left the outbox at %q, want the two messages", got)
	}
	if v := w.show(t, ana); v.ReplyToPending != "replies@example.org" {
		t.Errorf("the page shows pending %q after the window held, want replies@example.org: the same answer", v.ReplyToPending)
	}

	// The window is the address's, so another blog asking it gets no mail
	// either; after a day it asks again.
	exec(t, w.s, `UPDATE mail_windows SET window_start = window_start - ?`, (25 * time.Hour).Milliseconds())
	f.ReplyTo = "other@example.org"
	w.save(t, ana, f)
	if got := w.outboxKinds(t); len(got) != 3 {
		t.Errorf("an address asked a day after its last ask left the outbox at %q, want three messages", got)
	}

	// An empty address removes it, whether it waits or is confirmed.
	f.ReplyTo = ""
	w.save(t, ana, f)
	if there, _ := w.replyRow(t, ana); there {
		t.Error("an empty reply-to address left the one stored")
	}
	if v := w.show(t, ana); v.ReplyTo != "" || v.ReplyToPending != "" {
		t.Errorf("the page shows reply-to %q, pending %q after it was removed", v.ReplyTo, v.ReplyToPending)
	}
}

// TestReplyToAddressWindow: the address's window counts every blog's
// request, the address's keyed hash alone, so a second blog is held by the
// first's.
func TestReplyToAddressWindow(t *testing.T) {
	t.Parallel()
	w := newNewsWorld(t)
	ana := w.writer(t, "ana", account.RoleUser)
	bob := w.writer(t, "bob", account.RoleUser)
	f := offered()
	f.ReplyTo = "shared@example.org"
	w.save(t, ana, f)
	w.save(t, bob, f)
	if got := w.outboxKinds(t); len(got) != 1 {
		t.Errorf("two blogs asking one address in a day left the outbox at %q, want one message", got)
	}
	if v := w.show(t, bob); v.ReplyToPending != "shared@example.org" {
		t.Errorf("the second blog's page shows pending %q, want the address: the same answer", v.ReplyToPending)
	}
	n := 0
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT count(*) FROM mail_windows WHERE purpose = 'reply-to'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("%d reply-to windows, %v; want the one of the address", n, err)
	}
}

// TestReplyToHeldIsRetried: an address the window held back, because the
// address was asked of another blog a moment ago, gets its link once the
// window has passed and the writer saves it again; a save of it inside the
// window queues nothing.
func TestReplyToHeldIsRetried(t *testing.T) {
	t.Parallel()
	w := newNewsWorld(t)
	ana := w.writer(t, "ana", account.RoleUser)
	bob := w.writer(t, "bob", account.RoleUser)
	f := offered()
	f.ReplyTo = "shared@example.org"
	w.save(t, bob, f)
	w.save(t, ana, f)
	count := func() int {
		n := 0
		if err := w.s.DB().QueryRowContext(t.Context(), `SELECT count(*) FROM mail_outbox`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(); n != 1 {
		t.Fatalf("%d messages after the held request, want 1 (bob's)", n)
	}
	w.save(t, ana, f)
	if n := count(); n != 1 {
		t.Errorf("a second save inside the window left %d messages, want 1", n)
	}
	exec(t, w.s, `UPDATE mail_windows SET window_start = window_start - ?`, (25 * time.Hour).Milliseconds())
	w.save(t, ana, f)
	if n := count(); n != 2 {
		t.Errorf("a save after the window left %d messages, want 2: the held address's link", n)
	}
	w.save(t, ana, f)
	if n := count(); n != 2 {
		t.Errorf("a save right after that left %d messages, want 2", n)
	}
}

// TestNewsletterCountMembersOnly: on a members-only site address
// subscribers get no mail, so the count is of members alone.
func TestNewsletterCountMembersOnly(t *testing.T) {
	t.Parallel()
	w := newNewsWorld(t)
	ana := w.writer(t, "ana", account.RoleUser)
	m1 := w.writer(t, "mia", account.RoleUser)
	w.confirmed(t, ana, "one@example.org", 0)
	w.confirmed(t, ana, "two@example.org", 0)
	w.confirmed(t, ana, "", int64(m1.acct.ID))
	if got := w.show(t, ana).Count; got != 3 {
		t.Errorf("an open site's Count = %d, want 3", got)
	}
	exec(t, w.s, `UPDATE site_settings SET members_only = 1`)
	if got := w.show(t, ana).Count; got != 1 {
		t.Errorf("a members-only site's Count = %d, want 1: the member", got)
	}
}

// TestNewsletterCount: the page counts the blog's confirmed subscribers,
// addresses and members both, and not those who have yet to confirm.
func TestNewsletterCount(t *testing.T) {
	t.Parallel()
	w := newNewsWorld(t)
	ana := w.writer(t, "ana", account.RoleUser)
	bea := w.writer(t, "bea", account.RoleUser)
	if got := w.show(t, ana).Count; got != 0 {
		t.Errorf("a new blog has %d subscribers, want 0", got)
	}
	w.confirmed(t, ana, "one@example.org", 0)
	w.confirmed(t, ana, "two@example.org", 0)
	w.confirmed(t, ana, "", int64(bea.acct.ID))
	w.mail.subscriber(t, int64(ana.blog.ID), "waiting@example.org")
	w.confirmed(t, bea, "elsewhere@example.org", 0)
	if got := w.show(t, ana).Count; got != 3 {
		t.Errorf("Count = %d, want 3: two addresses and a member, and not the one waiting", got)
	}
	if got := w.show(t, bea).Count; got != 1 {
		t.Errorf("another blog's Count = %d, want 1", got)
	}
}

// TestNewsletterPaused: the page says why a blog that is on does not
// offer subscriptions, the first reason of the site's switch, the blog
// not being public, its own switch and its writer's account; and nothing
// when it does, a members-only site's included.
func TestNewsletterPaused(t *testing.T) {
	t.Parallel()
	w := newNewsWorld(t)
	ana := w.writer(t, "ana", account.RoleUser)

	held := w.sess(t, ana)
	paused := func(want mail.PauseReason, isPaused bool, what string) {
		t.Helper()
		v, err := w.news.Show(t.Context(), held, ana.blog.PublicID)
		if err != nil {
			t.Fatalf("%s: Show: %v", what, err)
		}
		if v.PauseReason != want || v.Paused != isPaused {
			t.Errorf("%s: paused %t for %d, want %t for %d", what, v.Paused, v.PauseReason, isPaused, want)
		}
	}
	paused(mail.PausedVisibility, true, "an unlisted blog that is not on")
	w.publicBlog(t, ana)
	paused(mail.PausedOff, true, "a public blog whose switch is off")
	w.save(t, ana, offered())
	paused(0, false, "a public blog that is on")
	if v := w.show(t, ana); !v.Settings.On || v.MembersOnly {
		t.Errorf("the view of a public blog that is on = %+v, want it on, on an open site", v)
	}

	w.setSubscriptions(t, site.Off)
	paused(mail.PausedSite, true, "the site's switch off, which is the first reason")
	exec(t, w.s, `UPDATE blogs SET visibility = 'private' WHERE id = ?`, int64(ana.blog.ID))
	paused(mail.PausedSite, true, "the site's switch off over a private blog")
	w.setSubscriptions(t, site.On)
	paused(mail.PausedVisibility, true, "a private blog that is on")
	w.publicBlog(t, ana)

	exec(t, w.s, `UPDATE users SET state = 'disabled' WHERE id = ?`, int64(ana.acct.ID))
	paused(mail.PausedWriter, true, "a blog whose writer's account is off")
	exec(t, w.s, `UPDATE users SET state = 'active' WHERE id = ?`, int64(ana.acct.ID))
	paused(0, false, "the writer's account on again")

	if _, err := w.settings.ChangeSite(t.Context(), site.ModeMulti, func(s *site.Settings) error {
		s.MembersOnly = site.On
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	paused(0, false, "a members-only site, which offers it to members")
	if v := w.show(t, ana); !v.MembersOnly {
		t.Error("the view on a members-only site does not say so")
	}
}

// TestPrivateBlogCannotOffer: a blog that is not public keeps its switch
// on when it is saved on, and says it is paused, as the subscribers it has
// are kept; a public blog saves the same and offers.
func TestPrivateBlogCannotOffer(t *testing.T) {
	t.Parallel()
	w := newNewsWorld(t)
	ana := w.writer(t, "ana", account.RoleUser)
	exec(t, w.s, `UPDATE blogs SET visibility = 'private' WHERE id = ?`, int64(ana.blog.ID))
	w.confirmed(t, ana, "one@example.org", 0)
	w.save(t, ana, offered())
	v := w.show(t, ana)
	if !v.Settings.On || !v.Paused || v.PauseReason != mail.PausedVisibility || v.Count != 1 {
		t.Errorf("a private blog saved on shows %+v, want it on, paused for its visibility, with its subscriber kept", v)
	}
	if got := w.settingsOf(t, ana)[0]; got != "on" {
		t.Errorf("a private blog's switch is %s, want on", got)
	}
	w.publicBlog(t, ana)
	if v := w.show(t, ana); v.Paused {
		t.Errorf("the blog made public is still paused: %+v", v)
	}
}

// setSubscriptions sets the site's switch for subscriptions.
func (w *newsWorld) setSubscriptions(t *testing.T, sw site.Switch) {
	t.Helper()
	if _, err := w.settings.ChangeSite(t.Context(), site.ModeMulti, func(s *site.Settings) error {
		s.Subscriptions = sw
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// TestNewsletterHiddenWhenMailOff: with mail off, the page and its save
// are missing, whoever asks, and nothing is stored or queued.
func TestNewsletterHiddenWhenMailOff(t *testing.T) {
	t.Parallel()
	w := newBlogWorld(t)
	ana := w.writer(t, "ana", account.RoleUser)
	news, err := app.NewNewsletter(app.NewsletterDeps{Store: w.s})
	if err != nil {
		t.Fatalf("NewNewsletter: %v", err)
	}
	if news.MailOn() {
		t.Error("a Newsletter made with mail off says it is on")
	}
	if _, err := news.Show(t.Context(), w.sess(t, ana), ana.blog.PublicID); !isNotFound(err) {
		t.Errorf("Show with mail off = %v, want *NotFoundError", err)
	}
	if err := news.Save(t.Context(), w.sess(t, ana), ana.blog.PublicID, offered()); !isNotFound(err) {
		t.Errorf("Save with mail off = %v, want *NotFoundError", err)
	}
	var on int
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT mail_on FROM blogs WHERE id = ?`, int64(ana.blog.ID)).Scan(&on); err != nil || on != 0 {
		t.Errorf("mail_on = %d, %v after a refused save, want 0", on, err)
	}
	rt, err := app.NewReplyTo(app.ReplyToDeps{Store: w.s})
	if err != nil {
		t.Fatalf("NewReplyTo: %v", err)
	}
	token, digest := newLinkToken(t)
	exec(t, w.s, `INSERT INTO blog_reply_to (blog_id, address, token, expires_at) VALUES (?, x'00', ?, ?)`,
		int64(ana.blog.ID), digest, w.now().Add(time.Hour).UnixMilli())
	if _, ok, err := rt.Check(t.Context(), token); ok || err != nil {
		t.Errorf("Check with mail off = %t, %v, want false", ok, err)
	}
	if _, ok, err := rt.Confirm(t.Context(), token); ok || err != nil {
		t.Errorf("Confirm with mail off = %t, %v, want false", ok, err)
	}
}

// TestReplyToConfirm: the page of the link changes nothing; its button
// confirms the address, once; and a message's envelope carries the
// address only after.
func TestReplyToConfirm(t *testing.T) {
	t.Parallel()
	w := newNewsWorld(t)
	ana := w.writer(t, "ana", account.RoleUser)
	f := offered()
	f.ReplyTo = "replies@example.org"
	w.save(t, ana, f)
	token, digest := newLinkToken(t)
	exec(t, w.s, `UPDATE blog_reply_to SET token = ?, expires_at = ? WHERE blog_id = ?`, digest,
		w.now().Add(app.ReplyToLinkLife).UnixMilli(), int64(ana.blog.ID))

	w.publicBlog(t, ana)
	envelope := func(what string) string {
		t.Helper()
		exec(t, w.s, `DELETE FROM mail_outbox`)
		w.mail.put(t, app.OutboxMessage{Kind: mail.KindSubscribeConfirm, Subscriber: w.mail.subscriber(t, int64(ana.blog.ID), "reader@example.org")})
		srv, r := startTestRelay(t, relaytest.Config{}, mailRelaySeed)
		if err := dispatch(t, w.mail.worker(t, r, srv.Host, srv.Port)); err != nil {
			t.Fatalf("%s: Work: %v", what, err)
		}
		msgs := srv.Messages()
		if len(msgs) != 1 {
			t.Fatalf("%s: the relay got %d messages, want 1", what, len(msgs))
		}
		head, _ := readable(t, msgs[0].Raw)
		for line := range strings.Lines(head) {
			if v, ok := strings.CutPrefix(line, "Reply-To: "); ok {
				return strings.Trim(strings.TrimSpace(v), "<>")
			}
		}
		return ""
	}
	if got := envelope("before"); got != "" {
		t.Errorf("a message before the address is confirmed carries Reply-To %q, want none", got)
	}

	rowBefore := w.replyRowText(t, ana)
	v, ok, err := w.replyTo.Check(t.Context(), token)
	if err != nil || !ok || v.Address != "replies@example.org" || v.Blog != "ana" {
		t.Fatalf("Check = %+v, %t, %v; want the address and the blog's title", v, ok, err)
	}
	if got := w.replyRowText(t, ana); got != rowBefore {
		t.Errorf("Check changed the reply-to row from %q to %q", rowBefore, got)
	}
	if got := envelope("after a look"); got != "" {
		t.Errorf("a message after the link was only looked at carries Reply-To %q, want none", got)
	}

	v, ok, err = w.replyTo.Confirm(t.Context(), token)
	if err != nil || !ok || v.Address != "replies@example.org" {
		t.Fatalf("Confirm = %+v, %t, %v; want the address", v, ok, err)
	}
	if got := envelope("after"); got != "replies@example.org" {
		t.Errorf("a message after the confirmation carries Reply-To %q, want replies@example.org", got)
	}
	if there, confirmed := w.replyRow(t, ana); !there || !confirmed {
		t.Errorf("after Confirm: row %t, confirmed %t", there, confirmed)
	}
	if v := w.show(t, ana); v.ReplyTo != "replies@example.org" || v.ReplyToPending != "" {
		t.Errorf("the page shows reply-to %q, pending %q, want it confirmed", v.ReplyTo, v.ReplyToPending)
	}
	// The link works once.
	if _, ok, err := w.replyTo.Confirm(t.Context(), token); ok || err != nil {
		t.Errorf("Confirm of a used link = %t, %v, want false", ok, err)
	}
	if _, ok, err := w.replyTo.Check(t.Context(), token); ok || err != nil {
		t.Errorf("Check of a used link = %t, %v, want false", ok, err)
	}
}

// TestReplyToLinkRefusals: a token that is wrong, of no row, past its
// time, or whose address was replaced since, confirms nothing and is told
// apart by nothing.
func TestReplyToLinkRefusals(t *testing.T) {
	t.Parallel()
	w := newNewsWorld(t)
	ana := w.writer(t, "ana", account.RoleUser)
	f := offered()
	f.ReplyTo = "replies@example.org"
	w.save(t, ana, f)
	token, digest := newLinkToken(t)
	exec(t, w.s, `UPDATE blog_reply_to SET token = ?, expires_at = ? WHERE blog_id = ?`, digest,
		w.now().Add(time.Hour).UnixMilli(), int64(ana.blog.ID))
	other, _ := newLinkToken(t)
	for _, bad := range []string{"", "short", strings.Repeat("A", 43), other} {
		if _, ok, err := w.replyTo.Check(t.Context(), bad); ok || err != nil {
			t.Errorf("Check(%q) = %t, %v, want false", bad, ok, err)
		}
		if _, ok, err := w.replyTo.Confirm(t.Context(), bad); ok || err != nil {
			t.Errorf("Confirm(%q) = %t, %v, want false", bad, ok, err)
		}
	}
	w.clock.set(w.now().Add(2 * time.Hour))
	if _, ok, err := w.replyTo.Check(t.Context(), token); ok || err != nil {
		t.Errorf("Check past its time = %t, %v, want false", ok, err)
	}
	if _, ok, err := w.replyTo.Confirm(t.Context(), token); ok || err != nil {
		t.Errorf("Confirm past its time = %t, %v, want false", ok, err)
	}
	if _, confirmed := w.replyRow(t, ana); confirmed {
		t.Error("a refused link confirmed the address")
	}
}

// replyRowText returns what blog_reply_to holds for bw, as text.
func (w *newsWorld) replyRowText(t *testing.T, bw blogWriter) string {
	t.Helper()
	var addr []byte
	var token []byte
	var expires, confirmed sql.NullInt64
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT address, token, expires_at, confirmed_at FROM blog_reply_to
		WHERE blog_id = ?`, int64(bw.blog.ID)).Scan(&addr, &token, &expires, &confirmed); err != nil {
		t.Fatal(err)
	}
	return string(addr) + "|" + string(token) + "|" + w.fmtNull(expires) + "|" + w.fmtNull(confirmed)
}

// fmtNull spells n.
func (*newsWorld) fmtNull(n sql.NullInt64) string {
	if !n.Valid {
		return "null"
	}
	return time.UnixMilli(n.Int64).UTC().Format(time.RFC3339)
}

// TestReplyToConfirmationKeepsItsAddress: a confirmation that waits while
// the writer changes the reply-to address does not go to the new one,
// which gets its own alone.
func TestReplyToConfirmationKeepsItsAddress(t *testing.T) {
	t.Parallel()
	w := newNewsWorld(t)
	ana := w.writer(t, "ana", account.RoleUser)
	w.publicBlog(t, ana)
	for _, address := range []string{"a@example.org", "b@example.org"} {
		form := offered()
		form.ReplyTo = address
		w.save(t, ana, form)
	}
	f := &fakeRelay{}
	if err := dispatch(t, w.mail.worker(t, f, "relay.example", 465)); err != nil {
		t.Fatalf("Work: %v", err)
	}
	if got := f.sentTo(); !slices.Equal(got, []string{"reply-to-confirm b@example.org"}) {
		t.Errorf("sent %v, want one message, to b@example.org", got)
	}
}
