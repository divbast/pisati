// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/riverqueue/river"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/access"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/jobs"
	"github.com/pisati-platform/pisati/internal/testtier"
	"github.com/pisati-platform/pisati/internal/throttle"
)

// readingStart is when the reading worlds' Pisati started: before every time
// their tests write, so that it never decides a page's Last-Modified
// unless a test says so.
var readingStart = time.Date(2020, time.January, 1, 0, 0, 0, 0, time.UTC)

// readingWorld is a post world with the unlocks of password blogs, and
// the reading use cases, whose draws of stale renders are counted.
type readingWorld struct {
	*postWorld
	unlocks *app.Unlocks
	reading *app.Reading
	draws   atomic.Int64
	// hold, when set, runs in each draw of a stale render, after it is
	// drawn and before it is stored.
	hold func(context.Context)
}

func newReadingWorld(t *testing.T) *readingWorld {
	t.Helper()
	w := &readingWorld{postWorld: newPostWorld(t)}
	table, err := throttle.NewTable(app.UnlockTableSize)
	if err != nil {
		t.Fatalf("NewTable: %v", err)
	}
	if w.unlocks, err = app.NewUnlocks(app.UnlockDeps{
		Store: w.s, Hasher: w.verifier, Clock: w.now, Rand: &seqRand{}, Table: table, Policy: app.UnlockPolicy(), Logger: slog.New(slog.DiscardHandler),
	}); err != nil {
		t.Fatalf("NewUnlocks: %v", err)
	}
	w.reading = w.newReading(t, readingStart)
	return w
}

// newReading returns the world's reading use cases, of a Pisati that
// started at start, its draws counted.
func (w *readingWorld) newReading(t *testing.T, start time.Time) *app.Reading {
	t.Helper()
	fed, err := app.NewFederation(app.FederationDeps{
		Store: w.s, Keyring: w.keys, Clock: w.now, Rand: rand.Reader, Log: slog.New(slog.DiscardHandler),
		Base: baseURL(t, httpsBase), Mode: site.ModeMulti,
	})
	if err != nil {
		t.Fatalf("NewFederation: %v", err)
	}
	r, err := app.NewReading(app.ReadingDeps{
		Store: w.s, Renderer: w.renderer, Unlocks: w.unlocks, Zones: time.LoadLocation, Started: start, Federation: fed,
	})
	if err != nil {
		t.Fatalf("NewReading: %v", err)
	}
	app.SetOnDraw(r, func(ctx context.Context) {
		w.draws.Add(1)
		if w.hold != nil {
			w.hold(ctx)
		}
	})
	return r
}

// blogOf makes the account name, a user, with its first blog, public,
// in format, in English, in UTC, with no description or signature.
func (w *readingWorld) blogOf(t *testing.T, name, format string) blogWriter {
	t.Helper()
	bw := w.writer(t, name, account.RoleUser)
	w.settle(t, bw, func(f *app.SettingsForm) { f.Format = format })
	return bw
}

// settle saves bw's blog's settings: a public blog in UTC, as change
// leaves them.
func (w *readingWorld) settle(t *testing.T, bw blogWriter, change func(*app.SettingsForm)) {
	t.Helper()
	f := app.SettingsForm{
		Title: "Notes", Visibility: "public", Format: "blog", Lang: "en", Dir: "auto", Zone: "UTC",
		Maths: render.MathsOff, Accent: "250", Width: "medium", Scheme: "system", Feed: "full",
	}
	change(&f)
	if err := w.blogs.SaveSettings(t.Context(), w.sess(t, bw), bw.blog.PublicID, f); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
}

// publish makes and publishes a post in bw's first blog from e, and
// returns its ID and slug.
func (w *readingWorld) publish(t *testing.T, bw blogWriter, e app.Edit) (account.PublicID, post.Slug) {
	t.Helper()
	id := w.create(t, bw, e, app.HowPublish)
	return id, w.slugOf(t, id)
}

// slugOf returns the current slug of the post id.
func (w *readingWorld) slugOf(t *testing.T, id account.PublicID) post.Slug {
	t.Helper()
	s, err := post.ParseSlug(w.row(t, id).slug)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// dated returns an Edit titled title, with the text s and the writer's
// date d, a datetime-local field.
func dated(title, s, d string) app.Edit {
	e := titled(title, s)
	e.Date = formDate(d)
	return e
}

func stranger() app.Asking { return app.Asking{Who: access.Stranger{}} }

func asMember(bw blogWriter) app.Asking { return app.Asking{Who: access.Member{User: bw.acct.ID}} }

func pageNumber(t *testing.T, n int) address.PageNumber {
	t.Helper()
	p, ok := address.PageNumberOf(n)
	if !ok {
		t.Fatalf("PageNumberOf(%d)", n)
	}
	return p
}

func tagKey(t *testing.T, s string) address.TagKey {
	t.Helper()
	k, ok := address.ParseTagKey(s)
	if !ok {
		t.Fatalf("ParseTagKey(%q)", s)
	}
	return k
}

// home is Home of bw's blog's page n for a, failing the test on an error.
func (w *readingWorld) home(t *testing.T, a app.Asking, bw blogWriter, n int) app.HomePage {
	t.Helper()
	h, err := w.reading.Home(t.Context(), a, bw.blog.Name, pageNumber(t, n))
	if err != nil {
		t.Fatalf("Home(%s, %d): %v", bw.blog.Name, n, err)
	}
	return h
}

// postPage is Post of slug in bw's blog for a, failing the test on an
// error.
func (w *readingWorld) postPage(t *testing.T, a app.Asking, bw blogWriter, slug post.Slug) app.PostPage {
	t.Helper()
	p, err := w.reading.Post(t.Context(), a, bw.blog.Name, slug)
	if err != nil {
		t.Fatalf("Post(%s, %s): %v", bw.blog.Name, slug, err)
	}
	return p
}

// titles returns the titles of posts, in order.
func titles(posts []app.PublicPost) []string {
	out := make([]string, len(posts))
	for i, p := range posts {
		out[i] = p.Title
	}
	return out
}

// everyPage returns the error of each of a blog's pages, by its name,
// asked by a of the blog named b: its home, a post by slug, a tag and
// its archive.
func (w *readingWorld) everyPage(t *testing.T, a app.Asking, b blog.Name, slug post.Slug, tag address.TagKey,
) map[string]error {
	t.Helper()
	ctx := t.Context()
	first := address.PageNumber{}
	out := map[string]error{}
	_, out["home"] = w.reading.Home(ctx, a, b, first)
	_, out["post"] = w.reading.Post(ctx, a, b, slug)
	_, out["tag"] = w.reading.Tag(ctx, a, b, tag, first)
	_, out["archive"] = w.reading.Archive(ctx, a, b, first)
	return out
}

// TestHomeFollowsTheFormat: a blog's and a notebook's home show their
// newest post first, and a novel's its oldest, by the writer's date or,
// with none, when the post first went public; pages are left out; ten
// posts make a page, and the eleventh an older page.
func TestHomeFollowsTheFormat(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newReadingWorld(t)
	for _, format := range []string{"blog", "novel", "notebook"} {
		bw := w.blogOf(t, "w"+format, format)
		var oldestFirst []string
		for i := range 11 {
			title := string(rune('a' + i))
			e := dated(title, "Text "+title, time.Date(2025, time.March, 1+i, 9, 0, 0, 0, time.UTC).Format("2006-01-02T15:04"))
			if i == 5 {
				// No writer's date: it sits where it first went public.
				e.Date = post.NoDate{}
				w.clock.set(time.Date(2025, time.March, 6, 12, 0, 0, 0, time.UTC))
			}
			w.publish(t, bw, e)
			w.clock.set(at)
			oldestFirst = append(oldestFirst, title)
		}
		page := titled("About", "A page")
		page.Kind, page.Menu = post.KindPage, "1"
		w.publish(t, bw, page)

		want := oldestFirst
		if format != "novel" {
			want = reversed(oldestFirst)
		}
		first := w.home(t, stranger(), bw, 1)
		if got := titles(first.Posts); !slices.Equal(got, want[:10]) || first.Older != app.HasMore {
			t.Errorf("%s: page 1 = %v, older %v; want %v, HasMore", format, got, first.Older, want[:10])
		}
		second := w.home(t, stranger(), bw, 2)
		if got := titles(second.Posts); !slices.Equal(got, want[10:]) || second.Older != app.NoMore {
			t.Errorf("%s: page 2 = %v, older %v; want %v, NoMore", format, got, second.Older, want[10:])
		}
		if len(first.Blog.Menu) != 1 || first.Blog.Menu[0].Title != "About" {
			t.Errorf("%s: menu = %+v, want the page About", format, first.Blog.Menu)
		}
	}
}

func reversed(s []string) []string {
	out := make([]string, len(s))
	for i, v := range s {
		out[len(s)-1-i] = v
	}
	return out
}

// TestPagePastTheLastIsNotFound: the first page of a blog with no post is
// an empty home; a page past the last of the home, the archive or a tag is
// *NotFoundError.
func TestPagePastTheLastIsNotFound(t *testing.T) {
	t.Parallel()
	w := newReadingWorld(t)
	bw := w.blogOf(t, "alice", "blog")
	if h := w.home(t, stranger(), bw, 1); len(h.Posts) != 0 || h.Older != app.NoMore {
		t.Errorf("an empty blog's home = %+v, want no post", h.Posts)
	}
	w.publish(t, bw, titled("One", "Text #alpha"))
	ctx, two := t.Context(), pageNumber(t, 2)
	_, err := w.reading.Home(ctx, stranger(), bw.blog.Name, two)
	wantNotFound(t, "Home page 2", err)
	_, err = w.reading.Archive(ctx, stranger(), bw.blog.Name, two)
	wantNotFound(t, "Archive page 2", err)
	_, err = w.reading.Tag(ctx, stranger(), bw.blog.Name, tagKey(t, "alpha"), two)
	wantNotFound(t, "Tag page 2", err)
}

// TestHomeShowsExcerptUpToMore: a post with a <!--more--> mark has an
// excerpt of what comes before it; one without has none.
func TestHomeShowsExcerptUpToMore(t *testing.T) {
	t.Parallel()
	w := newReadingWorld(t)
	bw := w.blogOf(t, "alice", "blog")
	w.publish(t, bw, dated("Long", "Before the mark.\n\n<!--more-->\n\nAfter the mark.", "2025-01-02T10:00"))
	w.publish(t, bw, dated("Short", "All of it.", "2025-01-01T10:00"))
	h := w.home(t, stranger(), bw, 1)
	if len(h.Posts) != 2 {
		t.Fatalf("%d posts, want 2", len(h.Posts))
	}
	long, short := h.Posts[0], h.Posts[1]
	if ex := long.Excerpt.String(); !strings.Contains(ex, "Before the mark.") || strings.Contains(ex, "After") {
		t.Errorf("the excerpt = %q, want what comes before the mark alone", ex)
	}
	if !strings.Contains(long.Render.Body.String(), "After the mark.") {
		t.Errorf("the body = %q, want all of it", long.Render.Body)
	}
	if !short.Excerpt.IsZero() {
		t.Errorf("a post with no mark has the excerpt %q, want none", short.Excerpt)
	}
}

// TestPostShowsThePublicVersionOnly: a published post whose writer has
// saved and autosaved newer text since shows its public revision's title,
// text and tags, and its date and first public time.
func TestPostShowsThePublicVersionOnly(t *testing.T) {
	t.Parallel()
	w := newReadingWorld(t)
	bw := w.blogOf(t, "alice", "blog")
	id, slug := w.publish(t, bw, dated("Public", "The public text #alpha", "2025-05-01T08:00"))
	w.saved(t, bw, id, 1, dated("Saved", "Saved text #beta", "2025-05-01T08:00"), app.HowSave)
	w.saved(t, bw, id, 2, dated("Typed", "Typed text #gamma", "2025-05-01T08:00"), app.HowAutosave)

	p := w.postPage(t, stranger(), bw, slug).Post
	if p.Title != "Public" || !strings.Contains(p.Render.Body.String(), "The public text") || !slices.Equal(p.Render.Tags, []string{"alpha"}) {
		t.Errorf("Post = %q, %q, %v; want the public revision's", p.Title, p.Render.Body, p.Render.Tags)
	}
	if p.ID != id || p.Slug != slug || p.Kind != post.KindPost {
		t.Errorf("Post is %s %s %v, want %s %s a post", p.ID, p.Slug, p.Kind, id, slug)
	}
	if want := time.Date(2025, time.May, 1, 8, 0, 0, 0, time.UTC); !p.Date.Equal(want) || !p.FirstPublic.Equal(at) {
		t.Errorf("dates %v, %v; want %v, %v", p.Date, p.FirstPublic, want, at)
	}
}

// TestDraftsAndScheduledAreMissingToTheirWriterToo: a draft, one that
// was published once, and a scheduled post are *NotFoundError by their slug,
// to their writer too, and no home lists them.
func TestDraftsAndScheduledAreMissingToTheirWriterToo(t *testing.T) {
	t.Parallel()
	w := newReadingWorld(t)
	bw := w.blogOf(t, "alice", "blog")
	draft := w.create(t, bw, titled("Draft", "Not yet"), app.HowSave)
	scheduled := w.create(t, bw, dated("Later", "Soon", "2027-01-01T10:00"), app.HowPublish)
	unpublished := w.create(t, bw, titled("Withdrawn", "Was public"), app.HowPublish)
	w.saved(t, bw, unpublished, 1, titled("Withdrawn", "Was public"), app.HowUnpublish)
	for _, id := range []account.PublicID{draft, scheduled, unpublished} {
		for name, a := range map[string]app.Asking{"the writer": asMember(bw), "a stranger": stranger()} {
			_, err := w.reading.Post(t.Context(), a, bw.blog.Name, w.slugOf(t, id))
			wantNotFound(t, name+"'s Post of "+w.row(t, id).state, err)
		}
	}
	if h := w.home(t, asMember(bw), bw, 1); len(h.Posts) != 0 {
		t.Errorf("the writer's home lists %v, want nothing", titles(h.Posts))
	}
	// The read rule decides by the post's state, whatever revisions it
	// holds: a draft that still held a public revision is missing too.
	held, slug := w.publish(t, bw, titled("Held", "Text"))
	exec(t, w.s, `UPDATE posts SET state = 'draft' WHERE public_id = ?`, held.String())
	_, err := w.reading.Post(t.Context(), asMember(bw), bw.blog.Name, slug)
	wantNotFound(t, "a draft holding a public revision", err)
}

// TestPrivateAnswersAsMissing: to a stranger and to another member, each
// page of a private blog is the same *NotFoundError as a blog that does not
// exist, and reads no post: it answers so with the posts table gone.
func TestPrivateAnswersAsMissing(t *testing.T) {
	t.Parallel()
	w := newReadingWorld(t)
	bw := w.blogOf(t, "alice", "blog")
	_, slug := w.publish(t, bw, titled("Hidden", "Text #alpha"))
	w.settle(t, bw, func(f *app.SettingsForm) { f.Visibility = "private" })
	other := w.writer(t, "bob", account.RoleUser)
	missing := blogName(t, "no-such-blog")
	tag := tagKey(t, "alpha")

	exec(t, w.s, `ALTER TABLE posts RENAME TO posts_gone`)
	for name, a := range map[string]app.Asking{"a stranger": stranger(), "another member": asMember(other)} {
		private := w.everyPage(t, a, bw.blog.Name, slug, tag)
		none := w.everyPage(t, a, missing, slug, tag)
		for page, err := range private {
			wantNotFound(t, name+"'s "+page+" of a private blog", err)
			if err == nil || none[page] == nil || err.Error() != none[page].Error() {
				t.Errorf("%s's %s: private %v, missing %v; want the same", name, page, err, none[page])
			}
		}
		_, err := w.reading.Unlock(t.Context(), a, bw.blog.Name)
		wantNotFound(t, name+"'s unlock form of a private blog", err)
	}
	exec(t, w.s, `ALTER TABLE posts_gone RENAME TO posts`)
	if h := w.home(t, asMember(bw), bw, 1); len(h.Posts) != 1 || h.Allowed.Cache != access.CachePrivate {
		t.Errorf("the writer's home = %v, %+v; want the post, kept by no shared cache", titles(h.Posts), h.Allowed)
	}
}

// TestOldSlugRedirects: a post's old slug, in its blog, is *MovedError to its
// address now: its new slug, or its slug in the blog it moved to.
func TestOldSlugRedirects(t *testing.T) {
	t.Parallel()
	w := newReadingWorld(t)
	w.perAccount(t, "2")
	bw := w.blogOf(t, "alice", "blog")
	id, old := w.publish(t, bw, titled("First", "Text"))
	e := titled("First", "Text")
	e.Slug = "renamed"
	w.saved(t, bw, id, 1, e, app.HowPublish)
	_, err := w.reading.Post(t.Context(), stranger(), bw.blog.Name, old)
	want := address.Post{Blog: bw.blog.Name, Slug: w.slugOf(t, id)}
	if m, ok := errors.AsType[*app.MovedError](err); !ok || m.To != address.Address(want) {
		t.Fatalf("Post(old slug) = %v, want *MovedError to %+v", err, want)
	}

	second, err := w.blogs.Make(t.Context(), w.sess(t, bw), "alice-two")
	if err != nil {
		t.Fatal(err)
	}
	e.Blog = second.PublicID
	w.saved(t, bw, id, 2, e, app.HowPublish)
	for _, s := range []post.Slug{old, want.Slug} {
		_, err = w.reading.Post(t.Context(), stranger(), bw.blog.Name, s)
		to := address.Post{Blog: second.Name, Slug: w.slugOf(t, id)}
		if m, ok := errors.AsType[*app.MovedError](err); !ok || m.To != address.Address(to) {
			t.Errorf("Post(%s) after the move = %v, want *MovedError to %+v", s, err, to)
		}
	}
}

// TestOldSlugNeverNamesAHiddenBlog: an old slug is *NotFoundError, never
// *MovedError, when the post moved into a blog the asker may not read, private
// or locked, when it is no longer published, and when its writer is off.
func TestOldSlugNeverNamesAHiddenBlog(t *testing.T) {
	t.Parallel()
	w := newReadingWorld(t)
	w.perAccount(t, "3")
	bw := w.blogOf(t, "alice", "blog")
	move := func(t *testing.T, visibility, phrase string) post.Slug {
		t.Helper()
		id, old := w.publish(t, bw, titled("Moving "+visibility, "Text"))
		b, err := w.blogs.Make(t.Context(), w.sess(t, bw), "to-"+visibility)
		if err != nil {
			t.Fatal(err)
		}
		f := withPhrase(validForm(), phrase)
		f.Visibility = visibility
		if err := w.blogs.SaveSettings(t.Context(), w.sess(t, bw), b.PublicID, f); err != nil {
			t.Fatal(err)
		}
		e := titled("Moving "+visibility, "Text")
		e.Blog = b.PublicID
		w.saved(t, bw, id, 1, e, app.HowPublish)
		return old
	}
	ctx := t.Context()
	private := move(t, "private", "")
	locked := move(t, "password", "a long blog password")
	for name, s := range map[string]post.Slug{"private": private, "password": locked} {
		_, err := w.reading.Post(ctx, stranger(), bw.blog.Name, s)
		wantNotFound(t, "a stranger's old slug into a "+name+" blog", err)
	}
	if _, err := w.reading.Post(ctx, asMember(bw), bw.blog.Name, private); !isMoved(err) {
		t.Errorf("the writer's old slug into their private blog = %v, want *MovedError", err)
	}

	id, old := w.publish(t, bw, titled("Gone", "Text"))
	e := titled("Gone", "Text")
	e.Slug = "gone-now"
	w.saved(t, bw, id, 1, e, app.HowPublish)
	w.saved(t, bw, id, 2, e, app.HowUnpublish)
	_, err := w.reading.Post(ctx, asMember(bw), bw.blog.Name, old)
	wantNotFound(t, "an old slug of an unpublished post", err)

	id, old = w.publish(t, bw, titled("Off", "Text"))
	e = titled("Off", "Text")
	e.Slug = "off-now"
	w.saved(t, bw, id, 1, e, app.HowPublish)
	exec(t, w.s, `UPDATE users SET state = 'disabled' WHERE id = ?`, bw.acct.ID)
	_, err = w.reading.Post(ctx, asMember(bw), bw.blog.Name, old)
	wantNotFound(t, "an old slug of a writer who is off", err)
}

func isMoved(err error) bool {
	_, ok := errors.AsType[*app.MovedError](err)
	return ok
}

// blogPhrase is the password readers of passwordBlog's blogs type.
const blogPhrase = "a long blog password"

// passwordBlog makes the account name with a public blog, then makes it
// a password blog whose readers type blogPhrase, with a post tagged
// alpha, and returns the writer and the post's slug.
func (w *readingWorld) passwordBlog(t *testing.T, name string) (blogWriter, post.Slug) {
	t.Helper()
	bw := w.blogOf(t, name, "blog")
	_, slug := w.publish(t, bw, titled("Locked in", "Text #alpha"))
	w.settle(t, bw, func(f *app.SettingsForm) {
		*f = withPhrase(*f, blogPhrase)
		f.Visibility = "password"
	})
	return bw, slug
}

// TestPasswordBlogIsLockedUntilUnlocked: every page of a password blog
// is *LockedError, holding the blog's name and no more, until the asker's
// browser holds an unlock of it; then it is served, kept by no shared
// cache; another blog's unlock opens nothing. The unlock form is the
// blog's name while locked, and *MovedError to its home once unlocked.
func TestPasswordBlogIsLockedUntilUnlocked(t *testing.T) {
	t.Parallel()
	w := newReadingWorld(t)
	bw, slug := w.passwordBlog(t, "alice")
	other, _ := w.passwordBlog(t, "bob")
	tag := tagKey(t, "alpha")
	ctx := t.Context()

	for page, err := range w.everyPage(t, stranger(), bw.blog.Name, slug, tag) {
		l, ok := errors.AsType[*app.LockedError](err)
		if !ok || *l != (app.LockedError{Blog: bw.blog.Name}) {
			t.Errorf("a stranger's %s = %v, want *LockedError naming the blog", page, err)
		}
		if strings.Contains(err.Error(), bw.blog.Name.String()) {
			t.Errorf("%s's error %q names the blog", page, err)
		}
	}
	if name, err := w.reading.Unlock(ctx, stranger(), bw.blog.Name); err != nil || name != bw.blog.Name {
		t.Errorf("Unlock while locked = %v, %v; want the blog's name", name, err)
	}

	bobs, ok := w.try(t, other.blog.Name).(*app.Unlocked)
	if !ok {
		t.Fatal("bob's blog did not unlock")
	}
	withBobs := app.Asking{Who: access.Stranger{}, Unlock: bobs.Token}
	for page, err := range w.everyPage(t, withBobs, bw.blog.Name, slug, tag) {
		if _, ok := errors.AsType[*app.LockedError](err); !ok {
			t.Errorf("%s with another blog's unlock = %v, want *LockedError", page, err)
		}
	}

	alices, ok := w.try(t, bw.blog.Name).(*app.Unlocked)
	if !ok {
		t.Fatal("alice's blog did not unlock")
	}
	unlocked := app.Asking{Who: access.Stranger{}, Unlock: alices.Token}
	for page, err := range w.everyPage(t, unlocked, bw.blog.Name, slug, tag) {
		if err != nil {
			t.Errorf("%s once unlocked = %v, want it served", page, err)
		}
	}
	if h := w.home(t, unlocked, bw, 1); h.Allowed != (access.Allowed{Cache: access.CachePrivate, Robots: access.RobotsHide}) {
		t.Errorf("an unlocked home is %+v, want kept by no shared cache, hidden", h.Allowed)
	}
	_, err := w.reading.Unlock(ctx, unlocked, bw.blog.Name)
	if m, ok := errors.AsType[*app.MovedError](err); !ok || m.To != address.Address(address.BlogHome{Blog: bw.blog.Name}) {
		t.Errorf("Unlock once unlocked = %v, want *MovedError to the blog's home", err)
	}
}

// try is Try by a stranger of blogPhrase at the blog named b.
func (w *readingWorld) try(t *testing.T, b blog.Name) app.UnlockResult {
	t.Helper()
	r, err := w.unlocks.Try(t.Context(), access.Stranger{}, b, blogPhrase)
	if err != nil {
		t.Fatalf("Try: %v", err)
	}
	return r
}

// TestOwnerNeedsNoPassword: a password blog's writer reads it with no
// unlock, and its unlock form sends them on to its home; a blog that is
// not a password blog has no unlock form, for its writer too.
func TestOwnerNeedsNoPassword(t *testing.T) {
	t.Parallel()
	w := newReadingWorld(t)
	bw, slug := w.passwordBlog(t, "alice")
	for page, err := range w.everyPage(t, asMember(bw), bw.blog.Name, slug, tagKey(t, "alpha")) {
		if err != nil {
			t.Errorf("the writer's %s = %v, want it served", page, err)
		}
	}
	if _, err := w.reading.Unlock(t.Context(), asMember(bw), bw.blog.Name); !isMoved(err) {
		t.Errorf("the writer's Unlock = %v, want *MovedError", err)
	}
	open := w.blogOf(t, "bob", "blog")
	for name, a := range map[string]app.Asking{"the writer": asMember(open), "a stranger": stranger()} {
		_, err := w.reading.Unlock(t.Context(), a, open.blog.Name)
		wantNotFound(t, name+"'s Unlock of a public blog", err)
	}
}

// TestMembersOnlyAsksStrangersToSignIn: on a members-only site every
// page and unlock form a stranger asks for is ErrSignInNeeded, of a
// public, a private and a missing blog alike; a member reads a public
// blog, kept by no shared cache and hidden from search engines.
func TestMembersOnlyAsksStrangersToSignIn(t *testing.T) {
	t.Parallel()
	w := newReadingWorld(t)
	open := w.blogOf(t, "alice", "blog")
	_, slug := w.publish(t, open, titled("Open", "Text #alpha"))
	hidden := w.blogOf(t, "bob", "blog")
	w.settle(t, hidden, func(f *app.SettingsForm) { f.Visibility = "private" })
	if _, err := w.settings.ChangeSite(t.Context(), site.ModeMulti, func(s *site.Settings) error {
		s.MembersOnly = site.On
		return nil
	}); err != nil {
		t.Fatalf("ChangeSite: %v", err)
	}
	for _, b := range []blog.Name{open.blog.Name, hidden.blog.Name, blogName(t, "no-such-blog")} {
		for page, err := range w.everyPage(t, stranger(), b, slug, tagKey(t, "alpha")) {
			if !errors.Is(err, app.ErrSignInNeeded) {
				t.Errorf("a stranger's %s of %s = %v, want ErrSignInNeeded", page, b, err)
			}
		}
		if _, err := w.reading.Unlock(t.Context(), stranger(), b); !errors.Is(err, app.ErrSignInNeeded) {
			t.Errorf("a stranger's Unlock of %s = %v, want ErrSignInNeeded", b, err)
		}
	}
	h := w.home(t, asMember(hidden), open, 1)
	if len(h.Posts) != 1 || h.Allowed != (access.Allowed{Cache: access.CachePrivate, Robots: access.RobotsHide}) {
		t.Errorf("a member's home = %v, %+v; want the post, private and hidden", titles(h.Posts), h.Allowed)
	}
}

// TestWriterOffIsMissingEverywhere: a blog whose writer's account is
// disabled is *NotFoundError on every page, to its writer too.
func TestWriterOffIsMissingEverywhere(t *testing.T) {
	t.Parallel()
	w := newReadingWorld(t)
	bw := w.blogOf(t, "alice", "blog")
	_, slug := w.publish(t, bw, titled("Text", "Text #alpha"))
	exec(t, w.s, `UPDATE users SET state = 'disabled' WHERE id = ?`, bw.acct.ID)
	for name, a := range map[string]app.Asking{"the writer": asMember(bw), "a stranger": stranger()} {
		for page, err := range w.everyPage(t, a, bw.blog.Name, slug, tagKey(t, "alpha")) {
			wantNotFound(t, name+"'s "+page, err)
		}
	}
}

// TestTagListsPublicTagsOnly: a tag page lists the posts whose public
// revision has the tag, as a post first wrote it; a tag that only a
// draft, or only a published post's newer saved copy, has is *NotFoundError.
func TestTagListsPublicTagsOnly(t *testing.T) {
	t.Parallel()
	w := newReadingWorld(t)
	bw := w.blogOf(t, "alice", "blog")
	id, _ := w.publish(t, bw, titled("Tagged", "Text #Alpha"))
	w.saved(t, bw, id, 1, titled("Tagged", "Text #Alpha #beta"), app.HowSave)
	w.create(t, bw, titled("Draft", "Text #gamma"), app.HowSave)
	ctx, first := t.Context(), address.PageNumber{}
	page, err := w.reading.Tag(ctx, stranger(), bw.blog.Name, tagKey(t, "alpha"), first)
	if err != nil || !slices.Equal(titles(page.Posts), []string{"Tagged"}) || page.Written != "Alpha" ||
		page.Tag != tagKey(t, "alpha") {
		t.Errorf("Tag(alpha) = %v, %q, %v; want Tagged, written Alpha", titles(page.Posts), page.Written, err)
	}
	for _, tag := range []string{"beta", "gamma"} {
		_, err := w.reading.Tag(ctx, asMember(bw), bw.blog.Name, tagKey(t, tag), first)
		wantNotFound(t, "Tag("+tag+")", err)
	}
}

// TestTagWithNoPublishedPostIsNotFound: a tag no post has, and a tag only
// a page has, are *NotFoundError.
func TestTagWithNoPublishedPostIsNotFound(t *testing.T) {
	t.Parallel()
	w := newReadingWorld(t)
	bw := w.blogOf(t, "alice", "blog")
	page := titled("About", "A page #about")
	page.Kind, page.Menu = post.KindPage, "1"
	w.publish(t, bw, page)
	for _, tag := range []string{"never", "about"} {
		_, err := w.reading.Tag(t.Context(), stranger(), bw.blog.Name, tagKey(t, tag), address.PageNumber{})
		wantNotFound(t, "Tag("+tag+")", err)
	}
}

// TestArchiveGroupsByYearInTheBlogsZone: the archive lists each post's
// title and date by year in the blog's time zone, newest first: a post at
// 23:30 UTC on 31 December sits in the next year in Australia/Sydney.
func TestArchiveGroupsByYearInTheBlogsZone(t *testing.T) {
	t.Parallel()
	w := newReadingWorld(t)
	bw := w.blogOf(t, "alice", "blog")
	w.settle(t, bw, func(f *app.SettingsForm) { f.Zone = "Australia/Sydney" })
	// Sydney is 11 hours ahead of UTC in its summer.
	w.publish(t, bw, dated("New year", "Text", "2026-01-01T10:30"))
	w.publish(t, bw, dated("Winter", "Text", "2025-06-01T10:00"))
	a, err := w.reading.Archive(t.Context(), stranger(), bw.blog.Name, address.PageNumber{})
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Years) != 2 || a.Years[0].Year != 2026 || a.Years[1].Year != 2025 || a.Older != app.NoMore {
		t.Fatalf("years = %+v, want 2026 then 2025", a.Years)
	}
	item := a.Years[0].Items[0]
	if item.Title != "New year" || !item.Date.Equal(time.Date(2025, time.December, 31, 23, 30, 0, 0, time.UTC)) ||
		item.Date.Location().String() != "Australia/Sydney" {
		t.Errorf("the first item = %+v, want New year at 23:30 UTC on 31 December, in Sydney", item)
	}
}

// TestNovelHasNeighbours: a novel's post links to the posts before and
// after it in the novel's order, and the first and last to none.
func TestNovelHasNeighbours(t *testing.T) {
	t.Parallel()
	w := newReadingWorld(t)
	bw := w.blogOf(t, "alice", "novel")
	_, one := w.publish(t, bw, dated("One", "Text", "2025-01-01T10:00"))
	_, two := w.publish(t, bw, dated("", "Second words", "2025-01-02T10:00"))
	_, three := w.publish(t, bw, dated("Three", "Text", "2025-01-03T10:00"))
	mid := w.postPage(t, stranger(), bw, two)
	if mid.Previous != (app.Neighbour{Title: "One", Slug: one, Lang: "en", Dir: render.DirAuto}) ||
		mid.Next != (app.Neighbour{Title: "Three", Slug: three, Lang: "en", Dir: render.DirAuto}) {
		t.Errorf("the middle post's neighbours = %+v, %+v; want One and Three", mid.Previous, mid.Next)
	}
	first, last := w.postPage(t, stranger(), bw, one), w.postPage(t, stranger(), bw, three)
	if first.Previous != (app.Neighbour{}) || last.Next != (app.Neighbour{}) {
		t.Errorf("first's previous %+v, last's next %+v; want none", first.Previous, last.Next)
	}
	if first.Next.Title != "Second words" || first.Next.Slug != two {
		t.Errorf("an untitled neighbour = %+v, want its display title", first.Next)
	}
}

// TestBlogHasNoNeighbours: a post in a blog that is not a novel links to
// no other.
func TestBlogHasNoNeighbours(t *testing.T) {
	t.Parallel()
	w := newReadingWorld(t)
	bw := w.blogOf(t, "alice", "blog")
	w.publish(t, bw, dated("One", "Text", "2025-01-01T10:00"))
	_, two := w.publish(t, bw, dated("Two", "Text", "2025-01-02T10:00"))
	w.publish(t, bw, dated("Three", "Text", "2025-01-03T10:00"))
	if p := w.postPage(t, stranger(), bw, two); p.Previous != (app.Neighbour{}) || p.Next != (app.Neighbour{}) {
		t.Errorf("neighbours = %+v, %+v; want none", p.Previous, p.Next)
	}
}

// staleAll makes every stored render of the posts look made by another
// renderer, so that none passes Fresh.
func (w *readingWorld) staleAll(t *testing.T) {
	t.Helper()
	exec(t, w.s, `UPDATE revisions SET render_stamp = 'stale', display_title = 'stale title', html = '<p>stale</p>'`)
}

// TestArchiveDrawsStaleTitlesAgain: an untitled post's display title in
// the archive comes from a render drawn again when the stored one is
// stale, and that render is stored; a titled post's title needs none.
func TestArchiveDrawsStaleTitlesAgain(t *testing.T) {
	t.Parallel()
	w := newReadingWorld(t)
	bw := w.blogOf(t, "alice", "blog")
	w.publish(t, bw, dated("", "Words from the text", "2025-01-02T10:00"))
	w.publish(t, bw, dated("Titled", "Text", "2025-01-01T10:00"))
	w.staleAll(t)
	a, err := w.reading.Archive(t.Context(), stranger(), bw.blog.Name, address.PageNumber{})
	if err != nil {
		t.Fatal(err)
	}
	items := a.Years[0].Items
	if items[0].Title != "Words from the text" || items[1].Title != "Titled" {
		t.Errorf("titles = %q, %q; want the drawn display title, then the title", items[0].Title, items[1].Title)
	}
	if n := w.draws.Load(); n != 1 {
		t.Errorf("%d draws, want 1", n)
	}
	if n := w.count(t, `SELECT count(*) FROM revisions WHERE render_stamp = 'stale'`); n != 1 {
		t.Errorf("%d renders still stale, want only the titled post's", n)
	}
}

// TestStaleRenderIsDrawnAgainAndStored: a stale render is never shown:
// the page shows it drawn again, which is stored, recording when, so the
// next page draws nothing.
func TestStaleRenderIsDrawnAgainAndStored(t *testing.T) {
	t.Parallel()
	w := newReadingWorld(t)
	bw := w.blogOf(t, "alice", "blog")
	w.publish(t, bw, titled("Post", "The real text"))
	w.staleAll(t)
	before := time.Now()
	h := w.home(t, stranger(), bw, 1)
	if body := h.Posts[0].Render.Body.String(); !strings.Contains(body, "The real text") {
		t.Errorf("the home shows %q, want the post drawn again", body)
	}
	if n := w.count(t, `SELECT count(*) FROM revisions WHERE render_stamp = 'stale' OR rendered_at < ?`,
		before.UnixMilli()); n != 0 {
		t.Errorf("%d revisions still stale, or not stamped when drawn again", n)
	}
	w.home(t, stranger(), bw, 1)
	if n := w.draws.Load(); n != 1 {
		t.Errorf("%d draws over two pages, want 1", n)
	}
}

// TestStaleRenderIsDrawnOnceForManyAskers: fifty readers asking for a
// post whose render is stale, together, wait for one draw, and each gets
// the page.
func TestStaleRenderIsDrawnOnceForManyAskers(t *testing.T) {
	t.Parallel()
	w := newReadingWorld(t)
	bw := w.blogOf(t, "alice", "blog")
	_, slug := w.publish(t, bw, titled("Post", "The real text"))
	w.staleAll(t)
	w.hold = func(context.Context) { time.Sleep(time.Second) }
	synctest.Test(t, func(t *testing.T) {
		var wg sync.WaitGroup
		var served atomic.Int64
		for range 50 {
			wg.Go(func() {
				p, err := w.reading.Post(t.Context(), stranger(), bw.blog.Name, slug)
				if err != nil {
					t.Errorf("Post: %v", err)
					return
				}
				if strings.Contains(p.Post.Render.Body.String(), "The real text") {
					served.Add(1)
				}
			})
		}
		wg.Wait()
		if n := served.Load(); n != 50 {
			t.Errorf("%d readers got the post drawn again, want 50", n)
		}
	})
	if n := w.draws.Load(); n != 1 {
		t.Errorf("%d draws, want 1", n)
	}
}

// TestStaleRenderPastItsLimitIsBusy: a reader whose page's stale render
// is not drawn again within StaleRenderLimit is ErrRenderBusy, whether
// it draws or waits; the draw goes on, and a reader asking while it does
// gets the page once it ends.
func TestStaleRenderPastItsLimitIsBusy(t *testing.T) {
	t.Parallel()
	w := newReadingWorld(t)
	bw := w.blogOf(t, "alice", "blog")
	_, slug := w.publish(t, bw, titled("Post", "The real text"))
	w.staleAll(t)
	w.hold = func(context.Context) { time.Sleep(app.StaleRenderLimit + time.Second) }
	synctest.Test(t, func(t *testing.T) {
		ask := func() error {
			_, err := w.reading.Post(t.Context(), stranger(), bw.blog.Name, slug)
			return err
		}
		var wg sync.WaitGroup
		var drawer, waiter, late error
		wg.Go(func() { drawer = ask() })
		synctest.Wait()
		wg.Go(func() { waiter = ask() })
		time.Sleep(app.StaleRenderLimit + time.Second/2)
		wg.Go(func() { late = ask() })
		wg.Wait()
		if !errors.Is(drawer, app.ErrRenderBusy) || !errors.Is(waiter, app.ErrRenderBusy) {
			t.Errorf("the drawer's answer %v, the waiter's %v; want ErrRenderBusy for both", drawer, waiter)
		}
		if late != nil {
			t.Errorf("a reader asking while the draw went on = %v, want the page", late)
		}
	})
	if n := w.draws.Load(); n != 1 {
		t.Errorf("%d draws, want 1", n)
	}
	w.hold = nil
	if p := w.postPage(t, stranger(), bw, slug); !strings.Contains(p.Post.Render.Body.String(), "The real text") {
		t.Errorf("the next reader's post = %q, want it drawn", p.Post.Render.Body)
	}
}

// TestDemotedWritersRichRenderIsNeverShown: a post drawn with the rich
// set for a trusted writer is shown drawn again with the safe set once
// the writer is a user.
func TestDemotedWritersRichRenderIsNeverShown(t *testing.T) {
	t.Parallel()
	w := newReadingWorld(t)
	bw := w.writer(t, "alice", account.RoleTrusted)
	w.settle(t, bw, func(*app.SettingsForm) {})
	_, slug := w.publish(t, bw, titled("Rich", richBody))
	wantRich(t, "the trusted writer's post", w.postPage(t, stranger(), bw, slug).Post.Render.Body.String())
	exec(t, w.s, `UPDATE users SET role = 'user' WHERE id = ?`, bw.acct.ID)
	p := w.postPage(t, stranger(), bw, slug).Post
	wantSafe(t, "the demoted writer's post", p.Render.Body.String())
	if p.Render.Trust != render.TrustSafe {
		t.Errorf("the post is drawn for %v, want the safe set", p.Render.Trust)
	}
	wantSafe(t, "the home", w.home(t, stranger(), bw, 1).Posts[0].Render.Body.String())
}

// TestModifiedFollowsEveryInput: a page's Modified is the latest of when
// a post it shows was saved, or drawn again, when the blog's settings and
// the site's last changed, and when Pisati started; its Changed is the
// same without when Pisati started.
func TestModifiedFollowsEveryInput(t *testing.T) {
	t.Parallel()
	w := newReadingWorld(t)
	bw := w.blogOf(t, "alice", "blog")
	ctx := t.Context()
	modified := func(t *testing.T) time.Time {
		t.Helper()
		return w.home(t, stranger(), bw, 1).Modified
	}
	step := func(t *testing.T, what string, change func()) {
		t.Helper()
		next := w.clock.now().Add(time.Minute)
		w.clock.set(next)
		change()
		if h := w.home(t, stranger(), bw, 1); !h.Modified.Equal(next) || !h.Changed.Equal(next) {
			t.Errorf("after %s, Modified, Changed = %v, %v; want %v", what, h.Modified, h.Changed, next)
		}
	}
	var id account.PublicID
	step(t, "a post is published", func() { id, _ = w.publish(t, bw, titled("Post", "Text")) })
	step(t, "the post changes", func() { w.saved(t, bw, id, 1, titled("Post", "New text"), app.HowPublish) })
	step(t, "the blog's settings change", func() {
		w.settle(t, bw, func(f *app.SettingsForm) { f.Title = "Renamed" })
	})
	step(t, "the site's settings change", func() {
		if _, err := w.settings.ChangeSite(ctx, site.ModeMulti, func(s *site.Settings) error {
			s.MembersOnly = site.Off
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	})
	// The render shown drawn again, as after a change of role: the time
	// it was drawn, by the renderer's clock.
	was := modified(t)
	w.staleAll(t)
	if got := modified(t); !got.After(was) || got.After(time.Now()) {
		t.Errorf("after a draw, Modified = %v, want after %v and by now", got, was)
	}
	later := time.Now().Add(time.Hour).Truncate(time.Millisecond).UTC()
	h, err := w.newReading(t, later).Home(ctx, stranger(), bw.blog.Name, address.PageNumber{})
	if err != nil || !h.Modified.Equal(later) {
		t.Errorf("Modified of a Pisati started after every change = %v, %v; want %v", h.Modified, err, later)
	}
	if !h.Changed.Equal(modified(t)) {
		t.Errorf("Changed of a Pisati started after every change = %v, want the last change, %v", h.Changed, modified(t))
	}
}

// TestNewReadingRefusesMissing: NewReading names each part it is not
// given, and the zero Reading refuses every call.
func TestNewReadingRefusesMissing(t *testing.T) {
	t.Parallel()
	if _, err := app.NewReading(app.ReadingDeps{}); err == nil {
		t.Error("NewReading with nothing = nil error")
	}
	var r app.Reading
	if _, err := r.Home(t.Context(), stranger(), blogName(t, "alice"), address.PageNumber{}); err == nil {
		t.Error("the zero Reading's Home = nil error")
	}
}

// TestSessionAsker: a full session of an active account asks as its
// member; the zero session, and one signed in with a password alone, as
// a stranger.
func TestSessionAsker(t *testing.T) {
	t.Parallel()
	w := newReadingWorld(t)
	bw := w.writer(t, "alice", account.RoleUser)
	if got := w.sess(t, bw).Asker(); got != access.Asker(access.Member{User: bw.acct.ID}) {
		t.Errorf("a full session asks as %#v, want alice's member", got)
	}
	if got := (app.Session{}).Asker(); got != access.Asker(access.Stranger{}) {
		t.Errorf("the zero session asks as %#v, want a stranger", got)
	}
	half := renewWith(t, w.sessions, bw.acct.ID, auth.MethodPassword, firefoxOnMac).Value
	if got := loaded(t, w.sessions, half, "a password alone").Asker(); got != access.Asker(access.Stranger{}) {
		t.Errorf("a password-only session asks as %#v, want a stranger", got)
	}
}

// TestStaleBlogTextsAreDrawnAgain: a blog whose description and
// signature were drawn by another renderer, or for more trust than its
// writer has now, shows them drawn again, and stores them, with a CSS
// file rewritten for the writer's trust.
func TestStaleBlogTextsAreDrawnAgain(t *testing.T) {
	t.Parallel()
	w := newReadingWorld(t)
	bw := w.blogOf(t, "alice", "blog")
	w.settle(t, bw, func(f *app.SettingsForm) { f.Description, f.Signature = "A *short* line", "With **love**" })
	exec(t, w.s, `UPDATE blogs SET render_stamp = 'stale', description_html = 'stale', signature_html = 'stale'`)
	h := w.home(t, stranger(), bw, 1)
	if d, s := h.Blog.Description.String(), h.Blog.Signature.String(); !strings.Contains(d, "<em>short</em>") ||
		!strings.Contains(s, "<strong>love</strong>") {
		t.Errorf("the blog's texts = %q, %q; want them drawn again", d, s)
	}
	if n := w.count(t, `SELECT count(*) FROM blogs WHERE render_stamp = 'stale'`); n != 0 {
		t.Error("the texts drawn again were not stored")
	}
	if h.Blog.CSS == "" {
		t.Error("the blog's page names no CSS file")
	}
}

// TestStaleRenderDrawerAnswersByTheLimit: the request that starts a draw
// of a stale render waits for it no longer than StaleRenderLimit, then
// answers ErrRenderBusy; the draw goes on and stores its render, which the
// next reader, after it ends, is shown without a draw of its own.
func TestStaleRenderDrawerAnswersByTheLimit(t *testing.T) {
	t.Parallel()
	w := newReadingWorld(t)
	bw := w.blogOf(t, "alice", "blog")
	_, slug := w.publish(t, bw, titled("Post", "The real text"))
	w.staleAll(t)
	const hold = 30 * time.Second
	w.hold = func(context.Context) { time.Sleep(hold) }
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		_, err := w.reading.Post(t.Context(), stranger(), bw.blog.Name, slug)
		if took := time.Since(start); !errors.Is(err, app.ErrRenderBusy) || took > app.StaleRenderLimit {
			t.Errorf("the drawer answered %v after %v; want ErrRenderBusy by %v", err, took, app.StaleRenderLimit)
		}
		time.Sleep(hold)
		synctest.Wait()
		p, err := w.reading.Post(t.Context(), stranger(), bw.blog.Name, slug)
		if err != nil || !strings.Contains(p.Post.Render.Body.String(), "The real text") {
			t.Errorf("the next reader's post = %q, %v; want it drawn", p.Post.Render.Body, err)
		}
	})
	if n := w.draws.Load(); n != 1 {
		t.Errorf("%d draws, want 1", n)
	}
}

// TestCloseWaitsForDraws: Close waits for a draw that outlived its
// request, or answers ctx's error when ctx ends first; once closed, a
// stale render is not drawn, and its page answers ErrRenderBusy.
func TestCloseWaitsForDraws(t *testing.T) {
	t.Parallel()
	w := newReadingWorld(t)
	bw := w.blogOf(t, "alice", "blog")
	_, first := w.publish(t, bw, titled("First", "Text"))
	_, second := w.publish(t, bw, titled("Second", "Text"))
	w.staleAll(t)
	const hold = 30 * time.Second
	w.hold = func(context.Context) { time.Sleep(hold) }
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		if _, err := w.reading.Post(t.Context(), stranger(), bw.blog.Name, first); !errors.Is(err, app.ErrRenderBusy) {
			t.Fatalf("the drawer answered %v, want ErrRenderBusy", err)
		}
		short, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if err := w.reading.Close(short); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Close with a draw running past its context = %v, want context.DeadlineExceeded", err)
		}
		if err := w.reading.Close(t.Context()); err != nil {
			t.Errorf("Close = %v", err)
		}
		if took := time.Since(start); took < hold {
			t.Errorf("Close returned after %v, before the draw of %v ended", took, hold)
		}
		if _, err := w.reading.Post(t.Context(), stranger(), bw.blog.Name, second); !errors.Is(err, app.ErrRenderBusy) {
			t.Errorf("a stale page once closed = %v, want ErrRenderBusy", err)
		}
	})
	if n := w.draws.Load(); n != 1 {
		t.Errorf("%d draws, want 1: none once closed", n)
	}
}

// TestStaleBlogTextsAreDrawnOnceForManyAskers: readers asking at once for
// a blog whose texts are stale share one draw of them, and each is
// served; a draw that outlives StaleRenderLimit answers ErrRenderBusy by
// then, and stores the texts for the readers after it.
func TestStaleBlogTextsAreDrawnOnceForManyAskers(t *testing.T) {
	t.Parallel()
	w := newReadingWorld(t)
	bw := w.blogOf(t, "alice", "blog")
	w.settle(t, bw, func(f *app.SettingsForm) { f.Description = "A *short* line" })
	stale := func() { exec(t, w.s, `UPDATE blogs SET render_stamp = 'stale', description_html = 'stale'`) }
	stale()
	var draws atomic.Int64
	hold := time.Second
	// A Reading's draws run in one group, which may not span two bubbles:
	// each bubble below reads through a Reading of its own.
	reading := func() *app.Reading {
		r := w.newReading(t, readingStart)
		app.SetOnBlogDraw(r, func(context.Context) {
			draws.Add(1)
			time.Sleep(hold)
		})
		return r
	}
	r := reading()
	synctest.Test(t, func(t *testing.T) {
		const askers = 20
		errs := make([]error, askers)
		var wg sync.WaitGroup
		for i := range askers {
			wg.Go(func() { _, errs[i] = r.Home(t.Context(), stranger(), bw.blog.Name, address.PageNumber{}) })
		}
		wg.Wait()
		if err := errors.Join(errs...); err != nil {
			t.Errorf("the readers' homes: %v", err)
		}
	})
	if n := draws.Load(); n != 1 {
		t.Errorf("%d draws of the blog's texts for 20 readers, want 1", n)
	}
	stale()
	draws.Store(0)
	hold = 30 * time.Second
	r = reading()
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		_, err := r.Home(t.Context(), stranger(), bw.blog.Name, address.PageNumber{})
		if took := time.Since(start); !errors.Is(err, app.ErrRenderBusy) || took > app.StaleRenderLimit {
			t.Errorf("the drawer answered %v after %v; want ErrRenderBusy by %v", err, took, app.StaleRenderLimit)
		}
		time.Sleep(hold)
		synctest.Wait()
		h, err := r.Home(t.Context(), stranger(), bw.blog.Name, address.PageNumber{})
		if err != nil || !strings.Contains(h.Blog.Description.String(), "<em>short</em>") {
			t.Errorf("the next reader's home = %q, %v; want the texts drawn", h.Blog.Description, err)
		}
	})
	if n := draws.Load(); n != 1 {
		t.Errorf("%d draws past the limit, want 1", n)
	}
}

// TestRenderDrawnForAnotherTrustIsBusy: a render drawn again while the
// writer's role changed, for a trust other than the one the page was read
// for, is never shown: the page answers ErrRenderBusy.
func TestRenderDrawnForAnotherTrustIsBusy(t *testing.T) {
	t.Parallel()
	w := newReadingWorld(t)
	bw := w.blogOf(t, "alice", "blog")
	w.publish(t, bw, titled("One", richBody))
	w.publish(t, bw, titled("Two", richBody))
	w.staleAll(t)
	w.hold = func(ctx context.Context) {
		if w.draws.Load() != 1 {
			return
		}
		// The hold runs on the draw's own goroutine, where t.Fatal may not.
		if _, err := w.s.DB().ExecContext(ctx, `UPDATE users SET role = 'trusted' WHERE id = ?`, bw.acct.ID); err != nil {
			t.Errorf("promote the writer: %v", err)
		}
	}
	h, err := w.reading.Home(t.Context(), stranger(), bw.blog.Name, address.PageNumber{})
	if !errors.Is(err, app.ErrRenderBusy) {
		bodies := make([]string, len(h.Posts))
		for i, p := range h.Posts {
			bodies[i] = p.Render.Body.String()
		}
		t.Errorf("a home read for a user, drawn after a promotion = %q, %v; want ErrRenderBusy", bodies, err)
	}
}

// TestModifiedNeverMovesBack: a blog's pages' Modified moves on when a
// published post leaves them or changes how they show it, though no time
// they read of a post moves: unpublished, renamed, deleted, moved to
// another blog, or published by its job.
func TestModifiedNeverMovesBack(t *testing.T) {
	t.Parallel()
	w := newReadingWorld(t)
	w.perAccount(t, "3")
	bw := w.blogOf(t, "alice", "blog")
	ctx := t.Context()
	other, err := w.blogs.Make(ctx, w.sess(t, bw), "elsewhere")
	if err != nil {
		t.Fatal(err)
	}
	modified := func(t *testing.T, b blog.Name) time.Time {
		t.Helper()
		h, err := w.reading.Home(t.Context(), stranger(), b, address.PageNumber{})
		if err != nil {
			t.Fatalf("Home(%s): %v", b, err)
		}
		return h.Modified
	}
	step := func(t *testing.T, what string, change func(), blogs ...blog.Name) {
		t.Helper()
		next := w.clock.now().Add(time.Minute)
		w.clock.set(next)
		change()
		for _, b := range blogs {
			if got := modified(t, b); !got.Equal(next) {
				t.Errorf("after %s, %s's Modified = %v, want %v", what, b, got, next)
			}
		}
	}
	w.publish(t, bw, titled("Old", "Text"))
	newest, _ := w.publish(t, bw, titled("Newest", "Text"))
	renamed, _ := w.publish(t, bw, titled("Renamed", "Text"))
	gone, _ := w.publish(t, bw, titled("Gone", "Text"))
	moving, _ := w.publish(t, bw, titled("Moving", "Text"))
	// Saved before every step, so that only its publishing can move the
	// pages on.
	due := w.create(t, bw, dated("Due", "Text", "2026-11-27T12:00"), app.HowPublish)
	if st := w.row(t, due).state; st != "scheduled" {
		t.Fatalf("the post to publish by its job is %s, want scheduled", st)
	}
	step(t, "a post moves to another blog", func() {
		e := titled("Moving", "Text")
		e.Blog = other.PublicID
		w.saved(t, bw, moving, 1, e, app.HowPublish)
	}, bw.blog.Name, other.Name)
	step(t, "a post is deleted", func() {
		if err := w.posts.Delete(t.Context(), w.sess(t, bw), gone); err != nil {
			t.Fatal(err)
		}
	}, bw.blog.Name)
	step(t, "a post's slug changes", func() {
		e := titled("Renamed", "Text")
		e.Slug = "another-slug"
		w.saved(t, bw, renamed, 1, e, app.HowSave)
	}, bw.blog.Name)
	step(t, "the newest post is unpublished", func() {
		w.saved(t, bw, newest, 1, titled("Newest", "Text"), app.HowUnpublish)
	}, bw.blog.Name)

	was := modified(t, bw.blog.Name)
	pw, err := app.NewPublishWorker(app.PublishDeps{
		Store: w.s, Renderer: w.renderer, Jobs: jobs.Running{}, Base: baseURL(t, httpsBase), Clock: time.Now,
		Log: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := pw.Work(ctx, &river.Job[app.PublishArgs]{Args: app.PublishArgs{Post: post.ID(w.row(t, due).id)}}); err != nil {
		t.Fatalf("the publish job: %v", err)
	}
	if got := modified(t, bw.blog.Name); !got.After(was) {
		t.Errorf("after a scheduled post is published, Modified = %v, want after %v", got, was)
	}
}
