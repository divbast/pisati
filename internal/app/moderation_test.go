// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"bytes"
	"crypto/rand"
	"errors"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/admin"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
)

// newModeration returns the moderation of accounts, queueing its mail
// through q.
func newModeration(t *testing.T, accounts *app.Accounts, q app.MailQueue) *app.Moderation {
	t.Helper()
	m, err := app.NewModeration(app.ModerationDeps{Accounts: accounts, Mail: q})
	if err != nil {
		t.Fatalf("NewModeration: %v", err)
	}
	return m
}

// panelAdmin returns ByAdmin of a new full session of a new admin, name.
func (w *blogWorld) panelAdmin(t *testing.T, name string) app.ByAdmin {
	t.Helper()
	a := w.account(t, name, account.RoleAdmin, account.StateActive)
	c := renewWith(t, w.sessions, a.ID, auth.MethodPasskey, firefoxOnMac)
	return app.ByAdmin{Session: loaded(t, w.sessions, c.Value, "the admin's session")}
}

// setStanding gives the blog b the standing to, by, with the reason why,
// failing the test on an error.
func setStanding(t *testing.T, m *app.Moderation, by app.Changer, b blog.Name, to blog.Standing, why string) {
	t.Helper()
	r, err := admin.NewReason(why)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.SetStanding(t.Context(), by, b, to, r); err != nil {
		t.Fatalf("SetStanding(%s, %s): %v", b, to, err)
	}
}

// isSuspended reports whether err is a *ConflictError wrapping
// ErrBlogSuspended.
func isSuspended(err error) bool {
	return isConflict(err) && errors.Is(err, app.ErrBlogSuspended)
}

// isHeld reports whether err is a *ConflictError wrapping ErrBlogsHeld.
func isHeld(err error) bool {
	return isConflict(err) && errors.Is(err, app.ErrBlogsHeld)
}

// standingEntry is what an entry of the history holds of a blog's
// standing changed.
type standingEntry struct {
	byKind, kind, targetKind, targetName, old, new, reason string
}

// standingEntries returns the history's entries after the entry mark,
// oldest first.
func standingEntries(t *testing.T, w *blogWorld, mark int) []standingEntry {
	t.Helper()
	rows, err := w.s.DB().QueryContext(t.Context(), `SELECT by_kind, kind, target_kind, coalesce(target_name, ''),
		coalesce(old_value, ''), coalesce(new_value, ''), coalesce(reason, '') FROM admin_history WHERE id > ? ORDER BY id`,
		mark)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			t.Error(err)
		}
	}()
	var out []standingEntry
	for rows.Next() {
		var e standingEntry
		if err := rows.Scan(&e.byKind, &e.kind, &e.targetKind, &e.targetName, &e.old, &e.new, &e.reason); err != nil {
			t.Fatal(err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// noteOf returns the note the list of bw's blogs gives the blog id.
func (w *blogWorld) noteOf(t *testing.T, bw blogWriter, id account.PublicID) app.StandingNote {
	t.Helper()
	list, err := w.blogs.List(t.Context(), w.sess(t, bw))
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	for _, s := range list {
		if s.PublicID == id {
			return s.Note
		}
	}
	t.Fatalf("List does not hold the blog %s", id)
	return app.StandingNote{}
}

// TestSetStanding: each move between the standings, by the operator and
// by an admin, changes the blog's standing, reason and time, marks the
// site's pages changed, queues the writer's email when the writer has a
// confirmed address, and leaves one entry with the old and new standing
// and the reason; the writer's list of blogs tells it, and a lift for
// admin.LiftShown. A standing the blog has changes nothing; no blog, and
// the admin's own blog, change nothing.
func TestSetStanding(t *testing.T) {
	t.Parallel()
	w := newMailPostWorld(t, &queuedJobs{})
	m := newModeration(t, w.accounts, w.mail.queue)
	ada := w.panelAdmin(t, "ada")
	bob := w.writer(t, "bob", account.RoleUser)
	alice := w.alice
	name := alice.blog.Name
	mark := count(t, w.s, `SELECT coalesce(max(id), 0) FROM admin_history`)
	standingOf := func() (string, string, int64) {
		var s, r string
		var at int64
		if err := w.s.DB().QueryRowContext(t.Context(), `SELECT standing, standing_reason, coalesce(standing_at, 0)
			FROM blogs WHERE id = ?`, int64(alice.blog.ID)).Scan(&s, &r, &at); err != nil {
			t.Fatal(err)
		}
		return s, r, at
	}
	mailOf := func(user auth.UserID) []string {
		t.Helper()
		rows, err := w.s.DB().QueryContext(t.Context(), `SELECT kind || ' ' || detail FROM mail_outbox
			WHERE user_id = ? AND kind = 'blog-standing' ORDER BY id`, user)
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := rows.Close(); err != nil {
				t.Error(err)
			}
		}()
		var out []string
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				t.Fatal(err)
			}
			out = append(out, s)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}

	steps := []struct {
		by     app.Changer
		byKind string
		to     blog.Standing
		why    string
		was    string
	}{
		{app.ByOperator{}, "operator-cli", blog.StandingHidden, "Spam links", "normal"},
		{ada, "admin", blog.StandingSuspended, "Still spam", "hidden"},
		{ada, "admin", blog.StandingNormal, "", "suspended"},
	}
	var want []string
	for i, s := range steps {
		w.clock.set(start.Add(time.Duration(i+1) * time.Minute))
		setStanding(t, m, s.by, name, s.to, s.why)
		now := w.now()
		if got, reason, at := standingOf(); got != s.to.String() || reason != s.why || at != now.UnixMilli() {
			t.Errorf("after %s the blog is %s, %q, at %d; want %s, %q, at %d", s.to, got, reason, at, s.to, s.why,
				now.UnixMilli())
		}
		if got := siteChangedAt(t.Context(), t, w.signupWorld); got != now.UnixMilli() {
			t.Errorf("after %s the site's pages changed at %d, want %d", s.to, got, now.UnixMilli())
		}
		want = append(want, "blog-standing "+s.to.String())
		if got := mailOf(alice.acct.ID); !slices.Equal(got, want) {
			t.Errorf("after %s the outbox holds %q, want %q", s.to, got, want)
		}
		got := standingEntries(t, w.blogWorld, mark)
		wantEntry := standingEntry{s.byKind, "blog-standing", "blog", name.String(), s.was, s.to.String(), s.why}
		if len(got) != 1 || got[0] != wantEntry {
			t.Errorf("%s left %+v, want %+v", s.to, got, wantEntry)
		}
		mark = count(t, w.s, `SELECT max(id) FROM admin_history`)
		// The writer's list tells what was done.
		note := w.noteOf(t, alice, alice.blog.PublicID)
		if note.Standing != s.to || note.Reason != s.why || !note.At.Equal(now) {
			t.Errorf("after %s the list's note is %+v", s.to, note)
		}
		// The same standing again changes nothing.
		setStanding(t, m, s.by, name, s.to, "another reason")
		if got := standingEntries(t, w.blogWorld, mark); len(got) != 0 {
			t.Errorf("%s again left %+v, want nothing", s.to, got)
		}
		if got := mailOf(alice.acct.ID); len(got) != len(want) {
			t.Errorf("%s again queued %q", s.to, got)
		}
	}
	// A lift is told for admin.LiftShown, then no more.
	lifted := w.now()
	w.clock.set(lifted.Add(admin.LiftShown - time.Minute))
	// The writers sign in again, as their sessions ended meanwhile.
	alice.value = renewWith(t, w.sessions, alice.acct.ID, auth.MethodPasswordTOTP, firefoxOnMac).Value
	bob.value = renewWith(t, w.sessions, bob.acct.ID, auth.MethodPasswordTOTP, firefoxOnMac).Value
	if note := w.noteOf(t, alice, alice.blog.PublicID); note.Standing != blog.StandingNormal {
		t.Errorf("just before the lift ends showing, the note is %+v", note)
	}
	w.clock.set(lifted.Add(admin.LiftShown))
	if note := w.noteOf(t, alice, alice.blog.PublicID); note != (app.StandingNote{}) {
		t.Errorf("once the lift ends showing, the note is %+v, want none", note)
	}
	if note := w.noteOf(t, bob, bob.blog.PublicID); note != (app.StandingNote{}) {
		t.Errorf("a blog no admin acted on has the note %+v, want none", note)
	}

	// A writer with no confirmed address is told on the list alone.
	ada = w.panelAdmin(t, "ari")
	setStanding(t, m, ada, bob.blog.Name, blog.StandingHidden, "")
	if got := mailOf(bob.acct.ID); len(got) != 0 {
		t.Errorf("a writer with no address was queued %q", got)
	}
	mark = count(t, w.s, `SELECT max(id) FROM admin_history`)

	// No blog, and the admin's own, change nothing.
	if err := m.SetStanding(t.Context(), ada, blogName(t, "no-such-blog"), blog.StandingHidden, admin.Reason{}); !isNotFound(err) {
		t.Errorf("SetStanding of no blog = %v, want *NotFoundError", err)
	}
	ownBlog, err := w.blogs.Make(t.Context(), ada.Session, "ari")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.SetStanding(t.Context(), ada, ownBlog.Name, blog.StandingHidden, admin.Reason{}); !isForbidden(err) {
		t.Errorf("SetStanding of the admin's own blog = %v, want *ForbiddenError", err)
	}
	if got := standingEntries(t, w.blogWorld, mark); len(got) != 0 {
		t.Errorf("the refusals left %+v", got)
	}
}

// TestSuspendedWriterMay: the writer of a suspended blog may read it,
// preview and export it, withdraw a share link, delete its posts and
// remove a subscriber (TestNewBlogBlocked deletes a suspended blog); every other change is refused with ErrBlogSuspended,
// a post moved in or out of it among them.
func TestSuspendedWriterMay(t *testing.T) {
	t.Parallel()
	w := newEmailWorld(t)
	ctx := t.Context()
	m := newModeration(t, w.accounts, w.mail.queue)
	shares, err := app.NewShares(app.SharesDeps{Store: w.s, Log: w.log, Clock: w.now, Rand: rand.Reader})
	if err != nil {
		t.Fatal(err)
	}
	news, err := app.NewNewsletter(app.NewsletterDeps{
		MailOn: true, Store: w.s, Keyring: w.keys, Keys: w.mail.mailKeys(t), Mail: w.mail.queue, Clock: w.now,
	})
	if err != nil {
		t.Fatal(err)
	}
	subs, err := app.NewSubscribers(app.SubscribersDeps{MailOn: true, Store: w.s, Keyring: w.keys})
	if err != nil {
		t.Fatal(err)
	}
	alice := w.alice
	other := w.secondBlog(t, alice, "alice-other", "UTC")
	draft := w.create(t, alice, titled("Draft", "A draft"), app.HowSave)
	shared := w.create(t, alice, titled("Shared", "A shared draft"), app.HowSave)
	if _, err := shares.Make(ctx, w.sess(t, alice), shared); err != nil {
		t.Fatal(err)
	}
	pub := w.publish(t, "A published post")
	elsewhere := w.create(t, alice, e2(titled("Elsewhere", "In the other blog"), other.PublicID), app.HowSave)
	hist, err := w.posts.History(ctx, w.sess(t, alice), pub)
	if err != nil || len(hist.Revisions) == 0 {
		t.Fatalf("History: %d revisions, %v", len(hist.Revisions), err)
	}
	rev := hist.Revisions[0].Number
	subID := w.mail.subscriber(t, int64(alice.blog.ID), "reader@example.org")
	exec(t, w.s, `UPDATE subscribers SET confirmed_at = 1, expires_at = NULL, nonce = randomblob(16) WHERE id = ?`, subID)
	var subPublic string
	if err := w.s.DB().QueryRowContext(ctx, `SELECT public_id FROM subscribers WHERE id = ?`, subID).Scan(&subPublic); err != nil {
		t.Fatal(err)
	}
	sub, _ := account.ParsePublicID(subPublic)
	setStanding(t, m, app.ByOperator{}, alice.blog.Name, blog.StandingSuspended, "")

	s := w.sess(t, alice)
	id := alice.blog.PublicID
	second := func(_ any, err error) error { return err }
	cases := []struct {
		name    string
		do      func() error
		refused bool
	}{
		{"Posts.Create", func() error {
			return second(w.posts.Create(ctx, s, id, newKey(t), titled("New", "New"), app.HowSave))
		}, true},
		{"Posts.Create into it from another blog", func() error {
			return second(w.posts.Create(ctx, s, other.PublicID, newKey(t), e2(titled("New", "New"), id), app.HowSave))
		}, true},
		{"Posts.Save autosave", func() error {
			return second(w.posts.Save(ctx, s, draft, 1, titled("Draft", "Changed"), app.HowAutosave))
		}, true},
		{"Posts.Save", func() error {
			return second(w.posts.Save(ctx, s, draft, 1, titled("Draft", "Changed"), app.HowSave))
		}, true},
		{"Posts.Save publish", func() error {
			return second(w.posts.Save(ctx, s, draft, 1, titled("Draft", "Changed"), app.HowPublish))
		}, true},
		{"Posts.Save schedule", func() error {
			e := titled("Draft", "Changed")
			e.Date = formDate("2099-01-01T10:00")
			return second(w.posts.Save(ctx, s, draft, 1, e, app.HowPublish))
		}, true},
		{"Posts.Save unpublish", func() error {
			return second(w.posts.Save(ctx, s, pub, 1, titled("T A published post", "A published post"), app.HowUnpublish))
		}, true},
		{"Posts.Save moved out", func() error {
			return second(w.posts.Save(ctx, s, draft, 1, e2(titled("Draft", "A draft"), other.PublicID), app.HowSave))
		}, true},
		{"Posts.Save moved in", func() error {
			return second(w.posts.Save(ctx, s, elsewhere, 1, e2(titled("Elsewhere", "In"), id), app.HowSave))
		}, true},
		{"Posts.Restore", func() error { return third(w.posts.Restore(ctx, s, pub, rev, 1)) }, true},
		{"Shares.Make", func() error { return second(shares.Make(ctx, s, draft)) }, true},
		{"Blogs.SaveSettings", func() error { return w.blogs.SaveSettings(ctx, s, id, validForm()) }, true},
		{"Blogs.SaveCSS", func() error { return w.blogs.SaveCSS(ctx, s, id, "p { color: red }") }, true},
		{"Newsletter.Save", func() error { return news.Save(ctx, s, id, offered()) }, true},
		{"PostEmail.SetSkip", func() error { return w.email.SetSkip(ctx, s, pub, app.EmailSkipped) }, true},
		{"PostEmail.Test", func() error { return w.email.Test(ctx, s, pub) }, true},

		{"Posts.Get", func() error { return second(w.posts.Get(ctx, s, draft)) }, false},
		{"Posts.ListBlog", func() error { return second(w.posts.ListBlog(ctx, s, id, app.GroupPages{})) }, false},
		{"Posts.Preview", func() error { return second(w.posts.Preview(ctx, s, draft)) }, false},
		{"Posts.History", func() error { return second(w.posts.History(ctx, s, pub)) }, false},
		{"Shares.Status", func() error { return second(shares.Status(ctx, s, shared)) }, false},
		{"Shares.Withdraw", func() error { return shares.Withdraw(ctx, s, shared) }, false},
		{"Blogs.Get", func() error { return second(w.blogs.Get(ctx, s, id)) }, false},
		{"Blogs.List", func() error { return second(w.blogs.List(ctx, s)) }, false},
		{"Newsletter.Show", func() error { return second(news.Show(ctx, s, id)) }, false},
		{"PostEmail.Show", func() error { return second(w.email.Show(ctx, s, pub)) }, false},
		{"Accounts.Export", func() error { return second(w.accounts.Export(ctx, s)) }, false},
		{"Subscribers.Export", func() error { return second(subs.Export(ctx, s, id, &bytes.Buffer{})) }, false},
		{"Subscribers.Remove", func() error { return subs.Remove(ctx, s, id, sub) }, false},
		{"Posts.Delete", func() error { return w.posts.Delete(ctx, s, pub) }, false},
	}
	for _, c := range cases {
		err := c.do()
		switch {
		case c.refused && !isSuspended(err):
			t.Errorf("%s = %v, want a *ConflictError wrapping ErrBlogSuspended", c.name, err)
		case !c.refused && err != nil:
			t.Errorf("%s = %v, want it allowed", c.name, err)
		}
	}
}

// TestNewBlogBlocked: an account may not make a new blog while one of
// its blogs is suspended, nor once one was deleted while suspended, until
// an admin allows it again, which records new-blogs-allowed and one
// entry; allowing is refused while it is not held, and while a blog is
// suspended still, for which lifting the suspension is the way.
func TestNewBlogBlocked(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	ctx := t.Context()
	m := newModeration(t, w.accounts, app.MailQueue{})
	ada := w.panelAdmin(t, "ada")
	alice := w.writer(t, "alice", account.RoleUser)
	w.perAccount(t, "5")
	if err := m.AllowNewBlogs(ctx, ada, alice.acct.Username); !isConflict(err) {
		t.Errorf("AllowNewBlogs of an account not held = %v, want *ConflictError", err)
	}
	notes, err := w.blogs.Make(ctx, w.sess(t, alice), "alice-notes")
	if err != nil {
		t.Fatal(err)
	}
	setStanding(t, m, ada, notes.Name, blog.StandingSuspended, "")
	if _, err := w.blogs.Make(ctx, w.sess(t, alice), "alice-new"); !isHeld(err) {
		t.Errorf("Make while a blog is suspended = %v, want *ConflictError wrapping ErrBlogsHeld", err)
	}
	if err := m.AllowNewBlogs(ctx, ada, alice.acct.Username); !isConflict(err) {
		t.Errorf("AllowNewBlogs while a blog is suspended = %v, want *ConflictError", err)
	}
	// Lifting the suspension ends the block.
	setStanding(t, m, ada, notes.Name, blog.StandingNormal, "")
	if _, err := w.blogs.Make(ctx, w.sess(t, alice), "alice-two"); err != nil {
		t.Errorf("Make once the suspension is lifted = %v", err)
	}
	setStanding(t, m, ada, notes.Name, blog.StandingSuspended, "")
	if err := w.blogs.Delete(ctx, w.sess(t, alice), notes.PublicID, "alice-notes"); err != nil {
		t.Fatalf("Delete of the suspended blog: %v", err)
	}
	if _, err := w.blogs.Make(ctx, w.sess(t, alice), "alice-new"); !isHeld(err) {
		t.Errorf("Make after the suspended blog was deleted = %v, want ErrBlogsHeld", err)
	}
	mark := count(t, w.s, `SELECT max(id) FROM admin_history`)
	if err := m.AllowNewBlogs(ctx, ada, alice.acct.Username); err != nil {
		t.Fatalf("AllowNewBlogs: %v", err)
	}
	want := standingEntry{"admin", "blogs-allowed", "account", "alice", "", "", ""}
	if got := standingEntries(t, w.blogWorld, mark); len(got) != 1 || got[0] != want {
		t.Errorf("AllowNewBlogs left %+v, want %+v", got, want)
	}
	var actor string
	if err := w.s.DB().QueryRowContext(ctx, `SELECT actor FROM security_events WHERE user_id = ? AND
		kind = 'new-blogs-allowed'`, alice.acct.ID).Scan(&actor); err != nil || actor != "admin" {
		t.Errorf("the security log holds new-blogs-allowed by %q, %v; want it by an admin", actor, err)
	}
	if _, err := w.blogs.Make(ctx, w.sess(t, alice), "alice-new"); err != nil {
		t.Errorf("Make once allowed = %v", err)
	}
	if err := m.AllowNewBlogs(ctx, ada, alice.acct.Username); !isConflict(err) {
		t.Errorf("AllowNewBlogs again = %v, want *ConflictError", err)
	}
}

// TestOtherBlogsUntouched: suspending one of a writer's blogs leaves its
// other blogs as they were: the writer writes, publishes and changes
// their settings, and the list tells nothing of them.
func TestOtherBlogsUntouched(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	ctx := t.Context()
	m := newModeration(t, w.accounts, app.MailQueue{})
	alice := w.writer(t, "alice", account.RoleUser)
	other := w.secondBlog(t, alice, "alice-other", "UTC")
	setStanding(t, m, app.ByOperator{}, alice.blog.Name, blog.StandingSuspended, "")
	s := w.sess(t, alice)
	id, _, err := created(w.posts.Create(ctx, s, other.PublicID, newKey(t), titled("Fine", "Fine"), app.HowPublish))
	if err != nil {
		t.Errorf("Create in the other blog: %v", err)
	}
	if _, err := w.posts.Save(ctx, s, id, 1, titled("Fine", "Still fine"), app.HowSave); err != nil {
		t.Errorf("Save in the other blog: %v", err)
	}
	if err := w.blogs.SaveSettings(ctx, s, other.PublicID, validForm()); err != nil {
		t.Errorf("SaveSettings of the other blog: %v", err)
	}
	if err := w.blogs.SaveCSS(ctx, s, other.PublicID, "p { color: red }"); err != nil {
		t.Errorf("SaveCSS of the other blog: %v", err)
	}
	if note := w.noteOf(t, alice, other.PublicID); note != (app.StandingNote{}) {
		t.Errorf("the other blog has the note %+v, want none", note)
	}
	if note := w.noteOf(t, alice, alice.blog.PublicID); note.Standing != blog.StandingSuspended {
		t.Errorf("the suspended blog has the note %+v", note)
	}
}

// TestLiftRestoresEverything: a public blog suspended and made normal
// again is, for a stranger and over Gopher, on every surface as it was
// before: its pages, feeds, search, the reader, site-wide search, the
// sitemap and Gopher's pages.
func TestLiftRestoresEverything(t *testing.T) {
	t.Parallel()
	w := newDiscoveryWorld(t)
	w.readerOn(t)
	m := newModeration(t, w.accounts, app.MailQueue{})
	bw := w.blogOf(t, "alice", "blog")
	id, slug := w.publish(t, bw, titled("Open", "A note: zqalice #shore"))
	k := tagKey(t, "shore")
	before := w.surfacesOf(t, bw, id, slug, "zqalice", k)
	for _, s := range everySurface {
		if !before[s] {
			t.Errorf("before the suspension the post is not on its %s", s)
		}
	}
	gopher := func() map[string]bool {
		out := map[string]bool{}
		for page, err := range w.everyPage(t, overGopher(), bw.blog.Name, slug, k) {
			out[page] = err == nil
		}
		return out
	}
	gopherBefore := gopher()
	setStanding(t, m, app.ByOperator{}, bw.blog.Name, blog.StandingSuspended, "")
	for s, on := range w.surfacesOf(t, bw, id, slug, "zqalice", k) {
		if on {
			t.Errorf("suspended, the post is still on its %s", s)
		}
	}
	setStanding(t, m, app.ByOperator{}, bw.blog.Name, blog.StandingNormal, "")
	if after := w.surfacesOf(t, bw, id, slug, "zqalice", k); !maps.Equal(after, before) {
		t.Errorf("lifted, the post is on %v, want %v as before", after, before)
	}
	if after := gopher(); !maps.Equal(after, gopherBefore) {
		t.Errorf("lifted, Gopher serves %v, want %v as before", after, gopherBefore)
	}
}
