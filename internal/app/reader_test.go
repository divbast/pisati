// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"errors"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/access"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/site"
)

// The visitor text the feeds are given, as cmd/pisati gives them msg's:
// the tests pin that each reaches the documents.
const testReadTheRest = "Read the rest"

// testReaderTitle is the reader's feed's title, of the site named name.
func testReaderTitle(name string) string { return name + ": new posts" }

// discoveryWorld is a search world with the reader, the feeds and the
// sitemap, on a site in multi mode at httpsBase.
type discoveryWorld struct {
	*searchWorld
	reader      *app.Reader
	feeds       *app.Feeds
	sitemaps    *app.Sitemaps
	sitemapLogs *logBuffer
}

func newDiscoveryWorld(t *testing.T) *discoveryWorld {
	t.Helper()
	return newDiscoveryWorldWith(t, 0)
}

// newDiscoveryWorldWith returns a discovery world whose sitemap files
// hold perFile addresses each, 0 for sitemap.MaxURLs.
func newDiscoveryWorldWith(t *testing.T, perFile int) *discoveryWorld {
	t.Helper()
	w := &discoveryWorld{searchWorld: newSearchWorld(t), sitemapLogs: &logBuffer{}}
	var err error
	if w.reader, err = app.NewReader(app.ReaderDeps{Reading: w.reading, Mode: site.ModeMulti}); err != nil {
		t.Fatalf("NewReader: %v", err)
	}
	if w.feeds, err = app.NewFeeds(app.FeedsDeps{
		Reading: w.reading, Mode: site.ModeMulti, Base: baseURL(t, httpsBase), ReadTheRest: testReadTheRest,
		ReaderTitle: testReaderTitle,
	}); err != nil {
		t.Fatalf("NewFeeds: %v", err)
	}
	if w.sitemaps, err = app.NewSitemaps(app.SitemapsDeps{
		Reading: w.reading, Mode: site.ModeMulti, Base: baseURL(t, httpsBase), PerFile: perFile,
		Log: slog.New(slog.NewJSONHandler(w.sitemapLogs, nil)),
	}); err != nil {
		t.Fatalf("NewSitemaps: %v", err)
	}
	return w
}

// membersOnly sets the site's members-only switch to s.
func (w *discoveryWorld) membersOnly(t *testing.T, s site.Switch) {
	t.Helper()
	if _, err := w.settings.ChangeSite(t.Context(), site.ModeMulti, func(set *site.Settings) error {
		set.MembersOnly = s
		return nil
	}); err != nil {
		t.Fatalf("ChangeSite: %v", err)
	}
}

// readerPage is the reader's page n for who, of the tag k (the zero
// TagKey for every post), failing the test on an error.
func (w *discoveryWorld) readerPage(t *testing.T, who access.Asker, k address.TagKey, n int) app.ReaderPage {
	t.Helper()
	p, err := w.reader.Page(t.Context(), who, k, pageNumber(t, n))
	if err != nil {
		t.Fatalf("Reader.Page(%v, %d): %v", k, n, err)
	}
	return p
}

// entryTitles returns the titles of entries, in order.
func entryTitles(entries []app.ReaderEntry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.Title
	}
	return out
}

// TestReaderListsPublicBlogsOfActiveWritersOnly: the reader lists the
// published posts, never pages or drafts, of public blogs whose writers
// are active, each with its blog, its blog's title, its writer and its
// slug; unlisted, private and password blogs, and a disabled writer's
// public blog, are left out, for a stranger and a member alike.
func TestReaderListsPublicBlogsOfActiveWritersOnly(t *testing.T) {
	t.Parallel()
	w := newDiscoveryWorld(t)
	w.readerOn(t)
	ann := w.blogOf(t, "ann", "blog")
	_, slug := w.publish(t, ann, titled("Ann's post", "Plovers"))
	page := titled("Ann's page", "About")
	page.Kind, page.Menu = post.KindPage, "1"
	w.publish(t, ann, page)
	w.create(t, ann, titled("Ann's draft", "Not yet"), app.HowSave)
	for name, vis := range map[string]string{"ben": "unlisted", "cat": "private", "dan": "password", "eve": "public"} {
		bw := w.blogOf(t, name, "blog")
		w.publish(t, bw, titled(name+"'s post", "Terns"))
		w.settle(t, bw, func(f *app.SettingsForm) {
			if vis == "password" {
				*f = withPhrase(*f, "a long blog password")
			}
			f.Visibility = vis
		})
		if name == "eve" {
			exec(t, w.s, `UPDATE users SET state = 'disabled' WHERE id = ?`, bw.acct.ID)
		}
	}
	for who, a := range map[string]access.Asker{"a stranger": access.Stranger{}, "ann": asMember(ann).Who} {
		p := w.readerPage(t, a, address.TagKey{}, 1)
		if got := entryTitles(p.Entries); !slices.Equal(got, []string{"Ann's post"}) {
			t.Fatalf("for %s the reader lists %v, want Ann's post alone", who, got)
		}
		e := p.Entries[0]
		if e.Blog != ann.blog.Name || e.BlogTitle != "Notes" || e.Writer.String() != "ann" || e.Slug != slug {
			t.Errorf("for %s the entry is %+v, want ann's blog Notes, by ann, at %s", who, e, slug)
		}
		if e.Summary == "" || e.FirstPublic.IsZero() || e.Lang != "en" {
			t.Errorf("for %s the entry has no summary, first-public time or language: %+v", who, e)
		}
	}
}

// TestReaderOrdersByFirstPublic: the reader's newest entry is the one
// that went public last, so a post backdated by its writer sits where it
// first went public, not at its date.
func TestReaderOrdersByFirstPublic(t *testing.T) {
	t.Parallel()
	w := newDiscoveryWorld(t)
	w.readerOn(t)
	ann := w.blogOf(t, "ann", "blog")
	ben := w.blogOf(t, "ben", "blog")
	at := time.Date(2026, time.March, 1, 12, 0, 0, 0, time.UTC)
	w.clock.set(at)
	w.publish(t, ann, titled("First", "One"))
	w.clock.set(at.Add(time.Hour))
	w.publish(t, ben, dated("Backdated", "Two", "2019-01-01T10:00"))
	w.clock.set(at.Add(2 * time.Hour))
	w.publish(t, ann, titled("Newest", "Three"))
	p := w.readerPage(t, access.Stranger{}, address.TagKey{}, 1)
	if got, want := entryTitles(p.Entries), []string{"Newest", "Backdated", "First"}; !slices.Equal(got, want) {
		t.Fatalf("the reader lists %v, want %v", got, want)
	}
	if got := p.Entries[1].FirstPublic; !got.Equal(at.Add(time.Hour)) {
		t.Errorf("the backdated post's first-public time is %v, want %v", got, at.Add(time.Hour))
	}
	if p.Older != app.NoMore || !p.Modified.After(at) {
		t.Errorf("one page: Older = %v, Modified = %v", p.Older, p.Modified)
	}
}

// TestReaderShowsNoWriterHTML: neither a reader's page nor its entries
// can hold a writer's HTML: no field is a StoredHTML, and a summary is
// the render's plain text.
func TestReaderShowsNoWriterHTML(t *testing.T) {
	t.Parallel()
	html := reflect.TypeFor[app.StoredHTML]()
	for _, typ := range []reflect.Type{reflect.TypeFor[app.ReaderEntry](), reflect.TypeFor[app.ReaderPage]()} {
		for f := range typ.Fields() {
			if f.Type == html || (f.Type.Kind() == reflect.Slice && f.Type.Elem() == html) {
				t.Errorf("%s.%s is writer HTML", typ.Name(), f.Name)
			}
		}
	}
	w := newDiscoveryWorld(t)
	w.readerOn(t)
	ann := w.blogOf(t, "ann", "blog")
	w.publish(t, ann, titled("Bold", "Some **bold** words and <b>tags</b>."))
	p := w.readerPage(t, access.Stranger{}, address.TagKey{}, 1)
	if len(p.Entries) != 1 || strings.Contains(p.Entries[0].Summary, "<") ||
		!strings.Contains(p.Entries[0].Summary, "bold words") {
		t.Errorf("the summary is %+v, want the plain text", p.Entries)
	}
}

// TestReaderTagAcrossBlogs: a tag's reader page lists the listed posts
// with that tag, from every listed blog, as one of them writes it; a tag
// only a private blog's post has, and one no post has, are *NotFoundError.
func TestReaderTagAcrossBlogs(t *testing.T) {
	t.Parallel()
	w := newDiscoveryWorld(t)
	w.readerOn(t)
	ann := w.blogOf(t, "ann", "blog")
	ben := w.blogOf(t, "ben", "blog")
	cat := w.blogOf(t, "cat", "blog")
	w.publish(t, ann, titled("Ann tagged", "On the shore #Plovers"))
	w.publish(t, ann, titled("Ann untagged", "On the shore"))
	w.publish(t, ben, titled("Ben tagged", "Here too #plovers"))
	w.publish(t, cat, titled("Cat tagged", "Hidden #plovers #secret"))
	w.settle(t, cat, func(f *app.SettingsForm) { f.Visibility = "private" })
	p := w.readerPage(t, access.Stranger{}, tagKey(t, "plovers"), 1)
	got := entryTitles(p.Entries)
	slices.Sort(got)
	if !slices.Equal(got, []string{"Ann tagged", "Ben tagged"}) {
		t.Errorf("the tag lists %v, want Ann's and Ben's tagged posts", got)
	}
	if p.Tag != tagKey(t, "plovers") || (p.Written != "Plovers" && p.Written != "plovers") {
		t.Errorf("the tag page is of %v, written %q", p.Tag, p.Written)
	}
	for _, k := range []string{"secret", "nothing"} {
		if _, err := w.reader.Page(t.Context(), access.Stranger{}, tagKey(t, k), address.PageNumber{}); !isNotFound(err) {
			t.Errorf("the tag %s: %v, want *app.NotFoundError", k, err)
		}
	}
}

// cloneListed adds n published posts to bw's blog, copies of its post
// id, each with its own slug and an earlier first-public time, written
// to the database directly: a page of the reader reads them as any other.
func (w *discoveryWorld) cloneListed(t *testing.T, id int64, n int) {
	t.Helper()
	exec(t, w.s, `WITH RECURSIVE k(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM k WHERE i < ?)
		INSERT INTO posts (public_id, blog_id, kind, state, slug, first_public_at, title, body, font, lang, dir,
			created_at, updated_at)
		SELECT p.public_id || '-' || k.i, p.blog_id, p.kind, p.state, 'clone-' || k.i, p.first_public_at - k.i,
			p.title, p.body, p.font, p.lang, p.dir, p.created_at, p.updated_at
		FROM posts AS p CROSS JOIN k WHERE p.id = ?`, n, id)
	exec(t, w.s, `INSERT INTO revisions (post_id, number, role, title, body, font, lang, dir, saved_at, html,
			excerpt_html, summary, display_title, tags, needs_maths, needs_code, needs_styles, frame_origins,
			media_origins, signature_hidden, maths_failed, renderer_version, renderer_fingerprint, rendered_role,
			render_stamp, rendered_at)
		SELECT c.id, 1, 'public', r.title, r.body, r.font, r.lang, r.dir, r.saved_at, r.html, r.excerpt_html,
			r.summary, r.display_title, r.tags, r.needs_maths, r.needs_code, r.needs_styles, r.frame_origins,
			r.media_origins, r.signature_hidden, r.maths_failed, r.renderer_version, r.renderer_fingerprint,
			r.rendered_role, r.render_stamp, r.rendered_at
		FROM posts AS c CROSS JOIN revisions AS r ON r.post_id = ? AND r.role = 'public'
		WHERE c.slug LIKE 'clone-%'`, id)
}

// TestReaderGoesBackFiftyPages: with more listed posts than fifty pages
// hold, the reader's fiftieth page is full and says no older page
// follows, and the fifty-first is *NotFoundError.
func TestReaderGoesBackFiftyPages(t *testing.T) {
	t.Parallel()
	w := newDiscoveryWorld(t)
	w.readerOn(t)
	ann := w.blogOf(t, "ann", "blog")
	id, _ := w.publish(t, ann, titled("Original", "Plovers"))
	w.cloneListed(t, w.row(t, id).id, app.ReaderDepth*app.ReaderPageSize)
	if p := w.readerPage(t, access.Stranger{}, address.TagKey{}, 1); len(p.Entries) != app.ReaderPageSize ||
		p.Older != app.HasMore || p.Entries[0].Title != "Original" {
		t.Errorf("the first page holds %d entries, Older %v, first %q", len(p.Entries), p.Older, p.Entries[0].Title)
	}
	last := w.readerPage(t, access.Stranger{}, address.TagKey{}, app.ReaderDepth)
	if len(last.Entries) != app.ReaderPageSize || last.Older != app.NoMore {
		t.Errorf("page %d holds %d entries, Older %v; want %d and none older", app.ReaderDepth, len(last.Entries),
			last.Older, app.ReaderPageSize)
	}
	if _, err := w.reader.Page(t.Context(), access.Stranger{}, address.TagKey{},
		pageNumber(t, app.ReaderDepth+1)); !isNotFound(err) {
		t.Errorf("page %d: %v, want *app.NotFoundError", app.ReaderDepth+1, err)
	}
}

// TestReaderOffIsNotFound: the reader is *NotFoundError while it is off, and
// in single mode though it is on; on a members-only site a stranger is
// asked to sign in first, whatever the reader's switch, and a member's
// page is kept by no shared cache and hidden.
func TestReaderOffIsNotFound(t *testing.T) {
	t.Parallel()
	w := newDiscoveryWorld(t)
	ann := w.blogOf(t, "ann", "blog")
	w.publish(t, ann, titled("Post", "Plovers"))
	ctx, first := t.Context(), address.PageNumber{}
	for who, a := range map[string]access.Asker{"a stranger": access.Stranger{}, "ann": asMember(ann).Who} {
		if _, err := w.reader.Page(ctx, a, address.TagKey{}, first); !isNotFound(err) {
			t.Errorf("the reader off, for %s: %v, want *app.NotFoundError", who, err)
		}
	}
	w.readerOn(t)
	single, err := app.NewReader(app.ReaderDeps{Reading: w.reading, Mode: site.ModeSingle})
	if err != nil {
		t.Fatalf("NewReader: %v", err)
	}
	if _, err := single.Page(ctx, access.Stranger{}, address.TagKey{}, first); !isNotFound(err) {
		t.Errorf("single mode: %v, want *app.NotFoundError", err)
	}
	if p := w.readerPage(t, access.Stranger{}, address.TagKey{}, 1); p.Allowed !=
		(access.Allowed{Cache: access.CacheShared, Robots: access.RobotsIndex}) {
		t.Errorf("a stranger's reader is %+v, want shared and indexed", p.Allowed)
	}
	w.membersOnly(t, site.On)
	if _, err := w.reader.Page(ctx, access.Stranger{}, address.TagKey{}, first); !errors.Is(err,
		app.ErrSignInNeeded) {
		t.Errorf("members-only, a stranger: %v, want ErrSignInNeeded", err)
	}
	if p := w.readerPage(t, asMember(ann).Who, address.TagKey{}, 1); p.Allowed !=
		(access.Allowed{Cache: access.CachePrivate, Robots: access.RobotsHide}) || len(p.Entries) != 1 {
		t.Errorf("members-only, a member's reader is %+v with %d entries, want private and hidden, one", p.Allowed,
			len(p.Entries))
	}
}

// TestReaderDrawsStaleSummariesAgain: an entry whose stored render is
// stale shows the summary and display title of a render drawn again,
// which is stored, so that the next page draws nothing.
func TestReaderDrawsStaleSummariesAgain(t *testing.T) {
	t.Parallel()
	w := newDiscoveryWorld(t)
	w.readerOn(t)
	ann := w.blogOf(t, "ann", "blog")
	w.publish(t, ann, titled("", "Terns dive for fish."))
	exec(t, w.s, `UPDATE revisions SET render_stamp = 'stale', summary = 'stale summary',
		display_title = 'stale title'`)
	p := w.readerPage(t, access.Stranger{}, address.TagKey{}, 1)
	if len(p.Entries) != 1 || p.Entries[0].Summary == "stale summary" || p.Entries[0].Title == "stale title" ||
		!strings.Contains(p.Entries[0].Summary, "Terns dive") {
		t.Fatalf("the entry is %+v, want the summary and title drawn again", p.Entries)
	}
	if n := w.draws.Load(); n != 1 {
		t.Errorf("drawn %d times, want once", n)
	}
	w.readerPage(t, access.Stranger{}, address.TagKey{}, 1)
	if n := w.draws.Load(); n != 1 {
		t.Errorf("drawn %d times after a second page, want once: the first draw is stored", n)
	}
}

// TestNewReaderRefusesMissing: NewReader names a missing Reading and a
// mode that is none of the site's; Page of a Reader it did not make is an
// error.
func TestNewReaderRefusesMissing(t *testing.T) {
	t.Parallel()
	_, err := app.NewReader(app.ReaderDeps{Mode: site.Mode(9)})
	if err == nil || !strings.Contains(err.Error(), "Reading") || !strings.Contains(err.Error(), "mode") {
		t.Errorf("NewReader of nothing: %v, want it to name the Reading and the mode", err)
	}
	var r *app.Reader
	if _, err := r.Page(t.Context(), access.Stranger{}, address.TagKey{}, address.PageNumber{}); err == nil {
		t.Error("Page of a nil Reader answered")
	}
}
