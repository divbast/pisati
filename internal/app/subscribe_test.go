// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"log/slog"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/storetest"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// subWorld is a news world with the readers' subscriptions.
type subWorld struct {
	*newsWorld
	subs *app.Subscriptions
}

// newSubWorld returns a subscription world on a new store, mail on.
func newSubWorld(t *testing.T) *subWorld {
	t.Helper()
	w := &subWorld{newsWorld: newNewsWorld(t)}
	w.subs = newSubscriptions(t, w.s, w.keys, w.mailKeys, w.mail.queue, w.now)
	return w
}

// newSubscriptions returns the subscriptions of s, mail on, reading the
// time from clock.
func newSubscriptions(t *testing.T, s *store.Store, keys *crypto.Keyring, mk app.MailKeys, q app.MailQueue,
	clock func() time.Time,
) *app.Subscriptions {
	t.Helper()
	subs, err := app.NewSubscriptions(app.SubscriptionsDeps{
		MailOn: true, Store: s, Keyring: keys, Keys: mk, Mail: q, Clock: clock, Rand: rand.Reader,
	})
	if err != nil {
		t.Fatalf("NewSubscriptions: %v", err)
	}
	return subs
}

// offering makes bw's blog public and turns its newsletter on.
func (w *subWorld) offering(t *testing.T, bw blogWriter) {
	t.Helper()
	w.publicBlog(t, bw)
	w.save(t, bw, offered())
}

// subscribe subscribes typed to bw's blog, failing the test on an error.
func (w *subWorld) subscribe(t *testing.T, bw blogWriter, typed string) app.SubscribeAnswer {
	t.Helper()
	a, err := w.subs.Subscribe(t.Context(), bw.blog.PublicID, typed)
	if err != nil {
		t.Fatalf("Subscribe(%q): %v", typed, err)
	}
	return a
}

// subRow is a subscriber row as the database holds it.
type subRow struct {
	id                 int64
	public             string
	user               sql.NullInt64
	expires, confirmed sql.NullInt64
	token, nonce       []byte
	address            []byte
}

// rows returns the subscriber rows of bw's blog, oldest first.
func (w *subWorld) rows(t *testing.T, bw blogWriter) []subRow {
	t.Helper()
	rs, err := w.s.DB().QueryContext(t.Context(), `SELECT id, public_id, user_id, expires_at, confirmed_at, confirm_token,
		nonce, address FROM subscribers WHERE blog_id = ? ORDER BY id`, int64(bw.blog.ID))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := rs.Close(); err != nil {
			t.Error(err)
		}
	}()
	var out []subRow
	for rs.Next() {
		var r subRow
		if err := rs.Scan(&r.id, &r.public, &r.user, &r.expires, &r.confirmed, &r.token, &r.nonce, &r.address); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rs.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// windows returns how many subscribe windows the database holds, and the
// count of the one window when there is one.
func (w *subWorld) windows(t *testing.T) (rows, counted int) {
	t.Helper()
	rows = count(t, w.s, `SELECT count(*) FROM mail_windows WHERE purpose = 'subscribe'`)
	if rows == 1 {
		counted = count(t, w.s, `SELECT count FROM mail_windows WHERE purpose = 'subscribe'`)
	}
	return rows, counted
}

// fillSubscribers gives the blog blogID n confirmed subscribers by address at once.
// Their public IDs and lookups count up, so that the indexes on them grow
// at their end as the rows go in, and none is a lookup an address hashes
// to.
func fillSubscribers(t *testing.T, s *store.Store, blogID int64, n int) {
	t.Helper()
	storetest.Bulk(t, s, `WITH RECURSIVE k(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM k WHERE n < ?)
		INSERT INTO subscribers (public_id, blog_id, address, lookup, nonce, created_at, confirmed_at)
		SELECT printf('%032x', n), ?, x'00', unhex(printf('%064x', n)), randomblob(16), 1, 1 FROM k`, n, blogID)
}

// confirmLink gives the subscriber id a confirmation link, live for
// app.SubscribeLinkLife from now, as the dispatcher does when it sends its
// message, and returns its token.
func confirmLink(t *testing.T, s *store.Store, id int64, now time.Time) string {
	t.Helper()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	tok := base64.RawURLEncoding.EncodeToString(b)
	parsed, ok := auth.ParseToken(tok)
	if !ok {
		t.Fatalf("%q is no token", tok)
	}
	d := parsed.Digest()
	exec(t, s, `UPDATE subscribers SET confirm_token = ?, expires_at = ? WHERE id = ?`, d[:],
		now.Add(app.SubscribeLinkLife).UnixMilli(), id)
	return tok
}

// wantSent fails the test unless a is *app.SubscribeSent.
func wantSent(t *testing.T, what string, a app.SubscribeAnswer) {
	t.Helper()
	if _, ok := a.(*app.SubscribeSent); !ok {
		t.Errorf("%s: answered %T, want *app.SubscribeSent", what, a)
	}
}

// TestSubscribeStates: a new address is stored waiting, for three days,
// with its confirmation queued; a waiting one gets a new confirmation,
// and three days more, once a day has passed, and nothing before; a
// confirmed one gets nothing. Each answers the same, and writes one
// subscribe window.
func TestSubscribeStates(t *testing.T) {
	t.Parallel()
	w := newSubWorld(t)
	ana := w.writer(t, "ana", account.RoleUser)
	w.offering(t, ana)

	start := w.now()
	wantSent(t, "a new address", w.subscribe(t, ana, " Reader@Example.org "))
	rows := w.rows(t, ana)
	if len(rows) != 1 || rows[0].confirmed.Valid || rows[0].expires.Int64 != start.Add(72*time.Hour).UnixMilli() ||
		len(rows[0].address) == 0 {
		t.Fatalf("a new address stored %+v, want one row waiting until now + 72 h", rows)
	}
	if got := w.outboxKinds(t); !slices.Equal(got, []string{"subscribe-confirm"}) {
		t.Errorf("a new address queued %q, want its confirmation", got)
	}
	if n, c := w.windows(t); n != 1 || c != 1 {
		t.Errorf("a new address wrote %d windows counting %d, want one counting 1", n, c)
	}

	w.clock.set(start.Add(time.Hour))
	wantSent(t, "a waiting address within the day", w.subscribe(t, ana, "reader@example.org"))
	if got := w.outboxKinds(t); len(got) != 1 {
		t.Errorf("a waiting address within the day queued %q more", got[1:])
	}
	if r := w.rows(t, ana); len(r) != 1 || r[0].expires != rows[0].expires {
		t.Errorf("a waiting address within the day changed its row: %+v", r)
	}

	later := start.Add(25 * time.Hour)
	w.clock.set(later)
	wantSent(t, "a waiting address a day on", w.subscribe(t, ana, "reader@example.org"))
	if got := w.outboxKinds(t); len(got) != 2 {
		t.Errorf("a waiting address a day on queued %q, want a second confirmation", got)
	}
	if r := w.rows(t, ana); len(r) != 1 || r[0].expires.Int64 != later.Add(72*time.Hour).UnixMilli() {
		t.Errorf("a new confirmation left the row ending at %v, want now + 72 h", r[0].expires)
	}

	exec(t, w.s, `UPDATE subscribers SET confirmed_at = 1, expires_at = NULL, confirm_token = NULL, nonce = randomblob(16)`)
	exec(t, w.s, `DELETE FROM mail_outbox`)
	exec(t, w.s, `DELETE FROM mail_windows`)
	wantSent(t, "a confirmed address", w.subscribe(t, ana, "reader@example.org"))
	if got := w.outboxKinds(t); len(got) != 0 {
		t.Errorf("a confirmed address queued %q", got)
	}
	if n, c := w.windows(t); n != 1 || c != 0 {
		t.Errorf("a confirmed address wrote %d windows counting %d, want one counting 0", n, c)
	}
	if r := w.rows(t, ana); len(r) != 1 {
		t.Errorf("a confirmed address has %d rows", len(r))
	}
}

// wantNothingDone subscribes an address to the blog id and fails the test
// unless it answers as any other, writing one subscribe window, and
// nothing else.
func (w *subWorld) wantNothingDone(t *testing.T, what string, id account.PublicID) {
	t.Helper()
	exec(t, w.s, `DELETE FROM mail_windows`)
	before := count(t, w.s, `SELECT count(*) FROM subscribers`)
	a, err := w.subs.Subscribe(t.Context(), id, "reader@example.org")
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
	wantSent(t, what, a)
	if n := count(t, w.s, `SELECT count(*) FROM subscribers`); n != before {
		t.Errorf("%s: %d subscribers, want %d", what, n, before)
	}
	if got := w.outboxKinds(t); len(got) != 0 {
		t.Errorf("%s: queued %q", what, got)
	}
	if n, _ := w.windows(t); n != 1 {
		t.Errorf("%s: %d windows written, want 1", what, n)
	}
}

// TestSubscribeOffersNothing: a blog that does not offer subscriptions
// and a blog that does not exist each answer as any other, with one
// subscribe window and nothing else.
func TestSubscribeOffersNothing(t *testing.T) {
	t.Parallel()
	w := newSubWorld(t)
	ana := w.writer(t, "ana", account.RoleUser)
	w.publicBlog(t, ana)
	w.wantNothingDone(t, "a blog that does not offer", ana.blog.PublicID)
	w.wantNothingDone(t, "no blog", newPublicID(t))
}

// TestSubscribeAtCap: a blog keeps 50,000 subscribers; a new address past
// them answers as any other, with one subscribe window and nothing else.
// Filling the blog takes seconds.
func TestSubscribeAtCap(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	if app.MaxSubscribers != 50_000 {
		t.Errorf("MaxSubscribers = %d, want 50,000", app.MaxSubscribers)
	}
	w := newSubWorld(t)
	bea := w.writer(t, "bea", account.RoleUser)
	w.offering(t, bea)
	fillSubscribers(t, w.s, int64(bea.blog.ID), app.MaxSubscribers-1)
	wantSent(t, "the last place", w.subscribe(t, bea, "last@example.org"))
	if got := w.outboxKinds(t); len(got) != 1 {
		t.Fatalf("the last place queued %q, want its confirmation", got)
	}
	exec(t, w.s, `DELETE FROM mail_outbox`)
	w.wantNothingDone(t, "a blog at its cap", bea.blog.PublicID)
}

// TestOneConfirmationPerAddressPerDay: one address, however written,
// subscribing to two blogs within a day waits on both, and gets one
// confirmation.
func TestOneConfirmationPerAddressPerDay(t *testing.T) {
	t.Parallel()
	w := newSubWorld(t)
	ana := w.writer(t, "ana", account.RoleUser)
	bea := w.writer(t, "bea", account.RoleUser)
	w.offering(t, ana)
	w.offering(t, bea)
	wantSent(t, "the first blog", w.subscribe(t, ana, "reader@example.org"))
	wantSent(t, "the second blog", w.subscribe(t, bea, "Reader@EXAMPLE.org"))
	if len(w.rows(t, ana)) != 1 || len(w.rows(t, bea)) != 1 {
		t.Error("the address does not wait on both blogs")
	}
	if got := w.outboxKinds(t); !slices.Equal(got, []string{"subscribe-confirm"}) {
		t.Errorf("queued %q, want one confirmation", got)
	}
}

// TestSubscribeInvalid: what is no address is refused as malformed, and
// nothing is written.
func TestSubscribeInvalid(t *testing.T) {
	t.Parallel()
	w := newSubWorld(t)
	ana := w.writer(t, "ana", account.RoleUser)
	w.offering(t, ana)
	for _, typed := range []string{"", "not an address", "Ana <a@b.example>", "a@[127.0.0.1]"} {
		a := w.subscribe(t, ana, typed)
		if inv, ok := a.(*app.SubscribeInvalid); !ok || inv.Reason != app.Malformed {
			t.Errorf("Subscribe(%q) = %#v, want *SubscribeInvalid{Malformed}", typed, a)
		}
	}
	if n := count(t, w.s, `SELECT count(*) FROM subscribers`) + count(t, w.s, `SELECT count(*) FROM mail_windows`); n != 0 {
		t.Errorf("a refused address wrote %d rows", n)
	}
}

// TestConfirmThenUnsubscribeTokenWorks: the link's page shows the blog and
// the address, and changes nothing; its button confirms, giving the row
// the nonce its unsubscribe link is made from, and ends the link; the
// unsubscribe token made from it checks.
func TestConfirmThenUnsubscribeTokenWorks(t *testing.T) {
	t.Parallel()
	w := newSubWorld(t)
	ana := w.writer(t, "ana", account.RoleUser)
	w.offering(t, ana)
	w.subscribe(t, ana, "Reader@example.org")
	row := w.rows(t, ana)[0]
	tok := confirmLink(t, w.s, row.id, w.now())

	v, ok, err := w.subs.Check(t.Context(), tok)
	if err != nil || !ok || v.Address != "Reader@example.org" || v.Blog != ana.blog.Settings.Title.String() {
		t.Fatalf("Check = %+v, %t, %v", v, ok, err)
	}
	if r := w.rows(t, ana)[0]; r.confirmed.Valid || len(r.token) == 0 {
		t.Fatal("Check changed the row")
	}
	v, ok, err = w.subs.Confirm(t.Context(), tok)
	if err != nil || !ok || v.Address != "Reader@example.org" {
		t.Fatalf("Confirm = %+v, %t, %v", v, ok, err)
	}
	r := w.rows(t, ana)[0]
	if !r.confirmed.Valid || r.expires.Valid || r.token != nil || len(r.nonce) != 16 {
		t.Fatalf("a confirmed row is %+v, want confirmed, with no end or token and a nonce", r)
	}
	if _, ok, err := w.subs.Confirm(t.Context(), tok); ok || err != nil {
		t.Errorf("the link confirmed twice: %t, %v", ok, err)
	}
	if _, ok, err := w.subs.Check(t.Context(), tok); ok || err != nil {
		t.Errorf("the link's page still works once used: %t, %v", ok, err)
	}
	public, ok := account.ParsePublicID(r.public)
	if !ok {
		t.Fatal("the row's public ID is not one")
	}
	id, mac, ok := app.ParseUnsubscribe(w.mailKeys.UnsubscribeToken(public, r.nonce))
	if !ok || id != public || !w.mailKeys.ValidUnsubscribe(id, r.nonce, mac) {
		t.Error("the unsubscribe token made from the confirmed row does not check")
	}
}

// TestSubscriptionLinkGone: a token that is not one, unknown, or past its
// time does not work, nor one of a suspended blog, as for a blog that is
// gone, and with mail off no link does.
func TestSubscriptionLinkGone(t *testing.T) {
	t.Parallel()
	w := newSubWorld(t)
	ana := w.writer(t, "ana", account.RoleUser)
	w.offering(t, ana)
	w.subscribe(t, ana, "reader@example.org")
	tok := confirmLink(t, w.s, w.rows(t, ana)[0].id, w.now())
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "short", base64.RawURLEncoding.EncodeToString(b)} {
		if _, ok, err := w.subs.Check(t.Context(), bad); ok || err != nil {
			t.Errorf("Check(%q) = %t, %v", bad, ok, err)
		}
		if _, ok, err := w.subs.Confirm(t.Context(), bad); ok || err != nil {
			t.Errorf("Confirm(%q) = %t, %v", bad, ok, err)
		}
	}
	off, err := app.NewSubscriptions(app.SubscriptionsDeps{Store: w.s})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := off.Check(t.Context(), tok); ok || err != nil {
		t.Errorf("with mail off, Check = %t, %v", ok, err)
	}
	if _, err := off.Subscribe(t.Context(), ana.blog.PublicID, "reader@example.org"); !errors.As(err, new(*app.NotFoundError)) {
		t.Errorf("with mail off, Subscribe = %v, want *NotFoundError", err)
	}
	exec(t, w.s, `UPDATE blogs SET standing = 'suspended' WHERE id = ?`, int64(ana.blog.ID))
	if _, ok, err := w.subs.Check(t.Context(), tok); ok || err != nil {
		t.Errorf("of a suspended blog, Check = %t, %v", ok, err)
	}
	if _, ok, err := w.subs.Confirm(t.Context(), tok); ok || err != nil {
		t.Errorf("of a suspended blog, Confirm = %t, %v", ok, err)
	}
	exec(t, w.s, `UPDATE blogs SET standing = 'normal' WHERE id = ?`, int64(ana.blog.ID))
	if _, ok, err := w.subs.Check(t.Context(), tok); !ok || err != nil {
		t.Errorf("once the suspension is lifted, Check = %t, %v; want it to work", ok, err)
	}
	w.clock.set(w.now().Add(app.SubscribeLinkLife))
	if _, ok, err := w.subs.Check(t.Context(), tok); ok || err != nil {
		t.Errorf("past its time, Check = %t, %v", ok, err)
	}
}

// TestUnconfirmedExpire: a subscription never confirmed is kept for 72
// hours, and the next sweep after deletes it.
func TestUnconfirmedExpire(t *testing.T) {
	t.Parallel()
	w := newSubWorld(t)
	ana := w.writer(t, "ana", account.RoleUser)
	w.offering(t, ana)
	synctest.Test(t, func(t *testing.T) {
		subs := newSubscriptions(t, w.s, w.keys, w.mailKeys, newMailWorld(t, w.s, w.keys, time.Now).queue, time.Now)
		if _, err := subs.Subscribe(t.Context(), ana.blog.PublicID, "reader@example.org"); err != nil {
			t.Fatal(err)
		}
		sweeps, err := app.NewMailSweeps(app.MailSweepsDeps{On: true, Store: w.s, Jobs: &queuedJobs{}, Clock: time.Now, Log: slog.New(slog.DiscardHandler)})
		if err != nil {
			t.Fatal(err)
		}
		sweep := func() {
			for _, s := range sweeps.Sweeps() {
				if _, err := s.Run(t.Context()); err != nil {
					t.Fatalf("%s: %v", s.What, err)
				}
			}
		}
		time.Sleep(app.SubscribeLinkLife - time.Minute)
		sweep()
		if n := len(w.rows(t, ana)); n != 1 {
			t.Fatalf("before 72 h the sweep left %d rows, want 1", n)
		}
		time.Sleep(time.Minute)
		sweep()
		if n := len(w.rows(t, ana)); n != 0 {
			t.Errorf("after 72 h the sweep left %d rows, want none", n)
		}
	})
}

// TestSubscribeMember: on a members-only site, a member with a confirmed
// address is subscribed at once, with no message, no window and no link,
// once however often they ask; one without an address is told to add
// one; a visitor who is no member, and an address typed, are answered as
// a blog offering nothing would be, and change nothing.
func TestSubscribeMember(t *testing.T) {
	t.Parallel()
	w := newSubWorld(t)
	ana := w.writer(t, "ana", account.RoleUser)
	mia := w.writer(t, "mia", account.RoleUser)
	nia := w.writer(t, "nia", account.RoleUser)
	w.offering(t, ana)
	exec(t, w.s, `UPDATE site_settings SET members_only = 1`)
	exec(t, w.s, `INSERT INTO account_addresses (user_id, address, lookup, confirmed_at) VALUES (?, ?, ?, 1)`,
		int64(mia.acct.ID), w.mail.seal(t, "mia@example.org", app.AccountAddressField(), int64(mia.acct.ID)), lookup(t))

	for range 2 {
		a, err := w.subs.SubscribeMember(t.Context(), w.sess(t, mia), ana.blog.PublicID)
		if _, ok := a.(*app.SubscribedMember); err != nil || !ok {
			t.Fatalf("a member with an address: %T, %v", a, err)
		}
	}
	rows := w.rows(t, ana)
	if len(rows) != 1 || rows[0].user.Int64 != int64(mia.acct.ID) || !rows[0].confirmed.Valid || len(rows[0].nonce) != 16 ||
		rows[0].token != nil || rows[0].address != nil {
		t.Fatalf("a member's subscription is %+v, want one confirmed row with a nonce and nothing else", rows)
	}
	a, err := w.subs.SubscribeMember(t.Context(), w.sess(t, nia), ana.blog.PublicID)
	if _, ok := a.(*app.SubscribeNeedsAddress); err != nil || !ok {
		t.Errorf("a member with no address: %T, %v", a, err)
	}
	a, err = w.subs.SubscribeMember(t.Context(), app.Session{}, ana.blog.PublicID)
	if err != nil {
		t.Fatal(err)
	}
	wantSent(t, "no member", a)
	wantSent(t, "an address on a members-only site", w.subscribe(t, ana, "reader@example.org"))
	if n := len(w.rows(t, ana)); n != 1 {
		t.Errorf("%d rows, want the one member's", n)
	}
	if got := w.outboxKinds(t); len(got) != 0 {
		t.Errorf("queued %q", got)
	}
	exec(t, w.s, `UPDATE site_settings SET members_only = 0`)
	a, err = w.subs.SubscribeMember(t.Context(), w.sess(t, nia), ana.blog.PublicID)
	if err != nil {
		t.Fatal(err)
	}
	wantSent(t, "a member on an open site", a)
}

// TestSubscribeOffered: the page every subscription is answered with
// names a blog that offers subscriptions by address, a hidden one among
// them, and no other: not a suspended one.
func TestSubscribeOffered(t *testing.T) {
	t.Parallel()
	w := newSubWorld(t)
	ana := w.writer(t, "ana", account.RoleUser)
	if _, ok, err := w.subs.Offered(t.Context(), ana.blog.PublicID); ok || err != nil {
		t.Errorf("a blog that does not offer: %t, %v", ok, err)
	}
	w.offering(t, ana)
	b, ok, err := w.subs.Offered(t.Context(), ana.blog.PublicID)
	if err != nil || !ok || b.Name != ana.blog.Name || b.Title != ana.blog.Settings.Title.String() || b.Owner != "ana" {
		t.Errorf("an offering blog: %+v, %t, %v", b, ok, err)
	}
	exec(t, w.s, `UPDATE blogs SET standing = 'hidden' WHERE id = ?`, int64(ana.blog.ID))
	if _, ok, err := w.subs.Offered(t.Context(), ana.blog.PublicID); !ok || err != nil {
		t.Errorf("a hidden blog: %t, %v; want it offering", ok, err)
	}
	exec(t, w.s, `UPDATE blogs SET standing = 'suspended' WHERE id = ?`, int64(ana.blog.ID))
	if _, ok, err := w.subs.Offered(t.Context(), ana.blog.PublicID); ok || err != nil {
		t.Errorf("a suspended blog: %t, %v", ok, err)
	}
	exec(t, w.s, `UPDATE blogs SET standing = 'normal' WHERE id = ?`, int64(ana.blog.ID))
	exec(t, w.s, `UPDATE site_settings SET members_only = 1`)
	if _, ok, err := w.subs.Offered(t.Context(), ana.blog.PublicID); ok || err != nil {
		t.Errorf("a members-only site's blog: %t, %v", ok, err)
	}
}

// TestNewsletterSwitchChangesPages: turning a blog's newsletter on or off
// moves when its pages last changed, as the form they show changes with
// it, and a save that leaves the switch as it was does not.
func TestNewsletterSwitchChangesPages(t *testing.T) {
	t.Parallel()
	w := newSubWorld(t)
	ana := w.writer(t, "ana", account.RoleUser)
	w.publicBlog(t, ana)
	changed := func() int { return count(t, w.s, `SELECT changed_at FROM blogs WHERE id = ?`, int64(ana.blog.ID)) }
	start := w.now().Add(time.Minute)
	w.clock.set(start)
	w.save(t, ana, offered())
	if got := changed(); got != int(start.UnixMilli()) {
		t.Errorf("turning it on left the pages changed at %d, want %d", got, start.UnixMilli())
	}
	w.clock.set(start.Add(time.Minute))
	w.save(t, ana, offered())
	if got := changed(); got != int(start.UnixMilli()) {
		t.Errorf("a save that changed nothing moved the pages to %d", got)
	}
}
