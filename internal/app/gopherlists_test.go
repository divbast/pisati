// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/access"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// gopherWorld is a search world with Gopher's lists.
type gopherWorld struct {
	*searchWorld
	lists *app.GopherLists
}

func newGopherWorld(t *testing.T) *gopherWorld {
	t.Helper()
	w := &gopherWorld{searchWorld: newSearchWorld(t)}
	var err error
	if w.lists, err = app.NewGopherLists(app.GopherListsDeps{Reading: w.reading}); err != nil {
		t.Fatalf("NewGopherLists: %v", err)
	}
	return w
}

// blogTitled makes the account name, with its first blog public and
// titled title.
func (w *gopherWorld) blogTitled(t *testing.T, name, title string) blogWriter {
	t.Helper()
	bw := w.writer(t, name, account.RoleUser)
	w.settle(t, bw, func(f *app.SettingsForm) { f.Title = title })
	return bw
}

// blogNames returns the names of l's blogs, in order.
func blogNames(l app.BlogList) []string {
	out := make([]string, len(l.Blogs))
	for i, b := range l.Blogs {
		out[i] = b.Name.String()
	}
	return out
}

// listed is Blogs' first page, failing the test on an error.
func (w *gopherWorld) listed(t *testing.T) app.BlogList {
	t.Helper()
	l, err := w.lists.Blogs(t.Context(), pageNumber(t, 1))
	if err != nil {
		t.Fatalf("Blogs(1): %v", err)
	}
	return l
}

// TestBlogsAlphabetical: Gopher's list of blogs is A to Z by title,
// ignoring case, and a title starting with an accented letter comes after
// Z; each entry holds the blog's title, its description as plain text and
// its language.
func TestBlogsAlphabetical(t *testing.T) {
	t.Parallel()
	w := newGopherWorld(t)
	w.readerOn(t)
	w.blogTitled(t, "eve", "Éclair")
	bob := w.blogTitled(t, "bob", "Banana")
	w.settle(t, bob, func(f *app.SettingsForm) {
		f.Title, f.Description, f.Lang = "Banana", "A *ripe* one", "fr"
	})
	w.blogTitled(t, "amy", "apple")
	l := w.listed(t)
	if got := blogNames(l); !slices.Equal(got, []string{"amy", "bob", "eve"}) {
		t.Errorf("Blogs lists %v, want amy (apple), bob (Banana), eve (Éclair)", got)
	}
	if len(l.Blogs) == 3 {
		if b := l.Blogs[1]; b.Title != "Banana" || b.DescriptionText != "A ripe one" || b.Lang != "fr" || b.Changed.IsZero() {
			t.Errorf("bob's entry = %+v, want Banana, \"A ripe one\", fr, with a time", b)
		}
	}
	if l.Older != app.NoMore || l.Site.Reader != site.On || l.Changed.IsZero() {
		t.Errorf("the list's Older %v, reader %v, Changed %v; want no more, on, a time", l.Older, l.Site.Reader, l.Changed)
	}
}

// TestBlogsChangedAsTheBlogsMenu: a blog's entry last changed when its
// own menu did, a post drawn again included.
func TestBlogsChangedAsTheBlogsMenu(t *testing.T) {
	t.Parallel()
	w := newGopherWorld(t)
	w.readerOn(t)
	bw := w.blogTitled(t, "amy", "Apple")
	id, _ := w.publish(t, bw, titled("Post", "Text"))
	drawn := w.clock.now().Add(time.Minute)
	exec(t, w.s, `UPDATE revisions SET rendered_at = ? WHERE post_id = ? AND role = 'public'`, drawn.UnixMilli(), w.row(t, id).id)
	if got := w.home(t, stranger(), bw, 1).Changed; !got.Equal(drawn) {
		t.Fatalf("the blog's menu changed at %v, want %v, when its post was drawn again", got, drawn)
	}
	if l := w.listed(t); len(l.Blogs) != 1 || !l.Blogs[0].Changed.Equal(drawn) {
		t.Errorf("Blogs = %+v, want amy's entry changed at %v, as its menu", l.Blogs, drawn)
	}
}

// TestBlogsLeavesOut: the list leaves out an unlisted, a private and a
// password blog, one whose Gopher switch is off, one whose writer is
// off, and one an admin hid or suspended.
func TestBlogsLeavesOut(t *testing.T) {
	t.Parallel()
	w := newGopherWorld(t)
	w.readerOn(t)
	w.blogTitled(t, "pub", "Public")
	for name, vis := range map[string]string{"unl": "unlisted", "pri": "private"} {
		bw := w.blogTitled(t, name, name)
		w.settle(t, bw, func(f *app.SettingsForm) { f.Visibility = vis })
	}
	w.passwordBlog(t, "pas")
	off := w.blogTitled(t, "swi", "Switched off")
	w.settle(t, off, func(f *app.SettingsForm) { f.Title, f.Gopher = "Switched off", blog.GopherOff })
	sus := w.blogTitled(t, "sus", "Suspended")
	exec(t, w.s, `UPDATE users SET state = 'disabled' WHERE id = ?`, sus.acct.ID)
	for name, standing := range map[string]string{"hid": "hidden", "sto": "suspended"} {
		bw := w.blogTitled(t, name, name)
		exec(t, w.s, `UPDATE blogs SET standing = ? WHERE id = ?`, standing, bw.blog.ID)
	}
	if got := blogNames(w.listed(t)); !slices.Equal(got, []string{"pub"}) {
		t.Errorf("Blogs lists %v, want pub alone", got)
	}
}

// TestBlogsReaderOff: with the reader off, the list has the site's
// settings and no blogs, a second page is *NotFoundError, and Gopher's site
// search is *NotFoundError; on a members-only site both ask to sign in. A
// page past the last is *NotFoundError, and the first is never.
func TestBlogsReaderOff(t *testing.T) {
	t.Parallel()
	w := newGopherWorld(t)
	w.blogTitled(t, "pub", "Public")
	ctx, q := t.Context(), query(t, "anything")
	l := w.listed(t)
	if len(l.Blogs) != 0 || l.Site.Reader != site.Off || l.Site.Name.String() != "Pisati" {
		t.Errorf("with the reader off, Blogs = %v with %+v; want none, with the site's settings", blogNames(l), l.Site)
	}
	_, err := w.lists.Blogs(ctx, pageNumber(t, 2))
	wantNotFound(t, "page 2 with the reader off", err)
	_, err = w.search.BestInSite(ctx, overGopher(), q, 50)
	wantNotFound(t, "Gopher's site search with the reader off", err)
	_, err = w.newSearch(t, site.ModeSingle).BestInSite(ctx, overGopher(), q, 50)
	wantNotFound(t, "Gopher's site search in single mode", err)
	if _, err := w.search.BestInSite(ctx, stranger(), q, 50); err == nil || isAppError(err) {
		t.Errorf("BestInSite asked from the web = %v, want a bug's error", err)
	}

	w.readerOn(t)
	_, err = w.lists.Blogs(ctx, pageNumber(t, 2))
	wantNotFound(t, "page 2 of one blog", err)
	if _, err := w.settings.ChangeSite(ctx, site.ModeMulti, func(s *site.Settings) error {
		s.MembersOnly = site.On
		return nil
	}); err != nil {
		t.Fatalf("ChangeSite: %v", err)
	}
	if _, err := w.lists.Blogs(ctx, pageNumber(t, 1)); !errors.Is(err, app.ErrSignInNeeded) {
		t.Errorf("Blogs on a members-only site = %v, want ErrSignInNeeded", err)
	}
	if _, err := w.search.BestInSite(ctx, overGopher(), q, 50); !errors.Is(err, app.ErrSignInNeeded) {
		t.Errorf("BestInSite on a members-only site = %v, want ErrSignInNeeded", err)
	}
}

// TestTagsCountPublishedOnly: a blog's tags are those of its published
// posts, by key, each with the number of them and the tag as written; a
// tag only a draft or a page has is absent.
func TestTagsCountPublishedOnly(t *testing.T) {
	t.Parallel()
	w := newGopherWorld(t)
	bw := w.blogOf(t, "alice", "blog")
	w.publish(t, bw, titled("One", "Text #Beta #alpha"))
	w.publish(t, bw, titled("Two", "Text #beta"))
	w.create(t, bw, titled("Draft", "Text #alpha #gamma"), app.HowSave)
	again, _ := w.publish(t, bw, titled("Again", "Text #alpha #delta"))
	w.saved(t, bw, again, 1, titled("Again", "Text #alpha #delta"), app.HowUnpublish)
	page := titled("About", "A page #about")
	page.Kind, page.Menu = post.KindPage, "1"
	w.publish(t, bw, page)
	l, err := w.lists.Tags(t.Context(), bw.blog.Name, address.PageNumber{})
	if err != nil {
		t.Fatalf("Tags: %v", err)
	}
	var got []string
	for _, e := range l.Tags {
		got = append(got, fmt.Sprintf("%s %d", e.Key, e.Posts))
		if e.Changed.IsZero() || e.Written == "" {
			t.Errorf("the tag %s has Written %q and Changed %v, want both", e.Key, e.Written, e.Changed)
		}
	}
	if !slices.Equal(got, []string{"alpha 1", "beta 2"}) {
		t.Errorf("Tags = %v, want alpha 1, beta 2", got)
	}
	if l.Older != app.NoMore || l.Blog.Blog.Name != bw.blog.Name || l.Changed.IsZero() {
		t.Errorf("Tags' Older %v, blog %s, Changed %v; want no more, alice's frame", l.Older, l.Blog.Blog.Name, l.Changed)
	}
}

// TestTagsPages: 501 tags make a page of 500 and a second of one; a third
// page is *NotFoundError, and a blog with no tags has an empty first page.
func TestTagsPages(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newGopherWorld(t)
	bw := w.blogOf(t, "alice", "blog")
	const tags = app.GopherTagsPageSize + 1
	for start := 0; start < tags; start += 100 {
		var text strings.Builder
		text.WriteString("Text")
		for i := start; i < min(start+100, tags); i++ {
			fmt.Fprintf(&text, " #t%03d", i)
		}
		w.publish(t, bw, titled(fmt.Sprintf("Post %d", start), text.String()))
	}
	ctx := t.Context()
	first, err := w.lists.Tags(ctx, bw.blog.Name, pageNumber(t, 1))
	if err != nil || len(first.Tags) != app.GopherTagsPageSize || first.Older != app.HasMore ||
		first.Tags[0].Key != tagKey(t, "t000") {
		t.Fatalf("page 1 = %d tags, older %v, %v; want 500 from t000, and more", len(first.Tags), first.Older, err)
	}
	second, err := w.lists.Tags(ctx, bw.blog.Name, pageNumber(t, 2))
	if err != nil || len(second.Tags) != 1 || second.Tags[0].Key != tagKey(t, "t500") || second.Older != app.NoMore {
		t.Errorf("page 2 = %+v, %v; want t500 alone, and no more", second.Tags, err)
	}
	_, err = w.lists.Tags(ctx, bw.blog.Name, pageNumber(t, 3))
	wantNotFound(t, "page 3", err)
	empty := w.blogOf(t, "bob", "blog")
	if l, err := w.lists.Tags(ctx, empty.blog.Name, pageNumber(t, 1)); err != nil || len(l.Tags) != 0 {
		t.Errorf("a blog with no tags = %+v, %v; want an empty first page", l.Tags, err)
	}
}

// switchedOffWithBetterHits makes 60 posts that match kittiwake in their
// titles, in a blog whose Gopher switch is off, and 3 that match it in
// their text alone, in a blog Gopher serves, which it returns.
func (w *gopherWorld) switchedOffWithBetterHits(t *testing.T) (off, on blogWriter) {
	t.Helper()
	off = w.blogOf(t, "otto", "blog")
	for i := range 60 {
		w.publish(t, off, titled(fmt.Sprintf("Kittiwake %d", i), "Kittiwake kittiwake"))
	}
	w.settle(t, off, func(f *app.SettingsForm) { f.Gopher = blog.GopherOff })
	on = w.blogOf(t, "alice", "blog")
	for i := range 3 {
		w.publish(t, on, titled(fmt.Sprintf("Seen %d", i), "A kittiwake flew by"))
	}
	return off, on
}

// TestBestInSiteSkipsSwitchedOff: Gopher's site search leaves out a blog
// whose switch is off in the query itself, so 60 better hits there never
// use up the 50 others may have: the 3 others are found, with no more.
func TestBestInSiteSkipsSwitchedOff(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newGopherWorld(t)
	w.readerOn(t)
	_, on := w.switchedOffWithBetterHits(t)
	r, err := w.search.BestInSite(t.Context(), overGopher(), query(t, "kittiwake"), 50)
	if err != nil {
		t.Fatalf("BestInSite: %v", err)
	}
	if len(r.Hits) != 3 || r.Older != app.NoMore {
		t.Fatalf("BestInSite found %v, older %v; want alice's 3 and no more", hitTitles(r), r.Older)
	}
	for _, h := range r.Hits {
		if h.Blog != on.blog.Name || h.Summary == "" || h.Changed.IsZero() {
			t.Errorf("a hit is %+v, want alice's, with a summary and a time", h)
		}
	}
	r, err = w.search.BestInSite(t.Context(), overGopher(), query(t, "kittiwake"), 2)
	if err != nil || len(r.Hits) != 2 || r.Older != app.HasMore {
		t.Errorf("BestInSite for 2 = %v, older %v, %v; want 2 and more", hitTitles(r), r.Older, err)
	}
}

// TestSiteSearchLeavesOutHidden: Gopher's site search, as the web's,
// leaves out a blog an admin hid, though Gopher still serves the blog
// itself.
func TestSiteSearchLeavesOutHidden(t *testing.T) {
	t.Parallel()
	w := newGopherWorld(t)
	w.readerOn(t)
	hid := w.blogOf(t, "hal", "blog")
	w.publish(t, hid, titled("Hidden", "A kittiwake flew by"))
	exec(t, w.s, `UPDATE blogs SET standing = 'hidden' WHERE id = ?`, hid.blog.ID)
	r, err := w.search.BestInSite(t.Context(), overGopher(), query(t, "kittiwake"), 50)
	if err != nil || len(r.Hits) != 0 {
		t.Errorf("BestInSite = %v, %v; want no hit of the hidden blog", hitTitles(r), err)
	}
}

// TestWebSearchStillFindsSwitchedOff: the web's site search, and its
// search of the blog, still find a blog whose Gopher switch is off;
// Gopher's search of that blog is *NotFoundError, and of a blog it serves
// finds its posts.
func TestWebSearchStillFindsSwitchedOff(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newGopherWorld(t)
	w.readerOn(t)
	off, on := w.switchedOffWithBetterHits(t)
	if r := w.site(t, access.Stranger{}, "kittiwake"); len(r.Hits) != app.SearchPageSize || r.Hits[0].Blog != off.blog.Name {
		t.Errorf("the web's site search found %d hits, the first in %s; want 20, otto's first", len(r.Hits), r.Hits[0].Blog)
	}
	if r := w.inBlog(t, stranger(), off, "kittiwake"); len(r.Hits) != app.SearchPageSize {
		t.Errorf("the web's search of otto's blog found %d, want 20", len(r.Hits))
	}
	ctx, q := t.Context(), query(t, "kittiwake")
	_, err := w.search.BestInBlog(ctx, overGopher(), off.blog.Name, q, 50)
	wantNotFound(t, "Gopher's search of a blog switched off", err)
	r, err := w.search.BestInBlog(ctx, overGopher(), on.blog.Name, q, 50)
	if err != nil || len(r.Hits) != 3 || r.Older != app.NoMore || r.Frame.Blog.Blog.Name != on.blog.Name {
		t.Errorf("Gopher's search of alice's blog = %v, older %v, %v; want 3 in her frame", hitTitles(r), r.Older, err)
	}
}
