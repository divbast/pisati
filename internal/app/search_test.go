// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/access"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/search"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/logtest"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// searchWorld is a reading world with the search use cases, on a site in
// multi mode.
type searchWorld struct {
	*readingWorld
	search *app.Search
}

func newSearchWorld(t *testing.T) *searchWorld {
	t.Helper()
	w := &searchWorld{readingWorld: newReadingWorld(t)}
	w.search = w.newSearch(t, site.ModeMulti)
	return w
}

// newSearch returns the world's search use cases on a site in mode m.
func (w *searchWorld) newSearch(t *testing.T, m site.Mode) *app.Search {
	t.Helper()
	s, err := app.NewSearch(app.SearchDeps{Reading: w.reading, Mode: m})
	if err != nil {
		t.Fatalf("NewSearch: %v", err)
	}
	return s
}

// readerOn turns the site's reader on, and with it site-wide search.
func (w *searchWorld) readerOn(t *testing.T) {
	t.Helper()
	if _, err := w.settings.ChangeSite(t.Context(), site.ModeMulti, func(s *site.Settings) error {
		s.Reader = site.On
		return nil
	}); err != nil {
		t.Fatalf("ChangeSite: %v", err)
	}
}

// inBlog is InBlog of bw's blog for a, page 1, failing the test on an
// error.
func (w *searchWorld) inBlog(t *testing.T, a app.Asking, bw blogWriter, words string) app.Results {
	t.Helper()
	r, err := w.search.InBlog(t.Context(), a, bw.blog.Name, query(t, words), address.PageNumber{})
	if err != nil {
		t.Fatalf("InBlog(%s, %q): %v", bw.blog.Name, words, err)
	}
	return r
}

// own is Own for bw's session, page 1, failing the test on an error.
func (w *searchWorld) own(t *testing.T, bw blogWriter, words string) app.Results {
	t.Helper()
	r, err := w.search.Own(t.Context(), w.sess(t, bw), query(t, words), address.PageNumber{})
	if err != nil {
		t.Fatalf("Own(%q): %v", words, err)
	}
	return r
}

// site is Site for who, page 1, failing the test on an error.
func (w *searchWorld) site(t *testing.T, who access.Asker, words string) app.Results {
	t.Helper()
	r, err := w.search.Site(t.Context(), who, query(t, words), address.PageNumber{})
	if err != nil {
		t.Fatalf("Site(%q): %v", words, err)
	}
	return r
}

// indexed runs the index job of the post id, so that its writer's
// search finds its working copy.
func (w *searchWorld) indexed(t *testing.T, id account.PublicID) {
	t.Helper()
	runIndexJob(t, w.renderer, w.row(t, id).id)
}

// hitTitles returns the titles of r's hits, in order.
func hitTitles(r app.Results) []string {
	out := make([]string, len(r.Hits))
	for i, h := range r.Hits {
		out[i] = h.Title
	}
	return out
}

// TestWholeWordsComeBeforeSubstrings: lang finds the posts holding the
// word lang first, then those holding it inside a word, golang, though
// golang is in the latter's title.
func TestWholeWordsComeBeforeSubstrings(t *testing.T) {
	t.Parallel()
	w := newSearchWorld(t)
	bw := w.blogOf(t, "alice", "blog")
	w.publish(t, bw, titled("Golang tips", "Notes on golang and its tools"))
	w.publish(t, bw, titled("Words", "A note on one lang"))
	w.publish(t, bw, titled("Other", "Nothing here"))
	r := w.inBlog(t, stranger(), bw, "lang")
	if got := hitTitles(r); !slices.Equal(got, []string{"Words", "Golang tips"}) {
		t.Errorf("lang found %v, want Words, then Golang tips", got)
	}
	if r.Hits[0].Blog != bw.blog.Name || r.Hits[0].BlogTitle != "Notes" || r.Hits[0].Kind != post.KindPost {
		t.Errorf("the first hit is %+v, want alice's post in Notes", r.Hits[0])
	}
	if _, ok := r.Hits[0].State.(post.Published); !ok {
		t.Errorf("the first hit's state is %#v, want published", r.Hits[0].State)
	}
}

// TestTitleAndTagsOutrankText: a match in the title comes before one in
// the tags, and one in the tags before one in the text alone.
func TestTitleAndTagsOutrankText(t *testing.T) {
	t.Parallel()
	w := newSearchWorld(t)
	bw := w.blogOf(t, "alice", "blog")
	w.publish(t, bw, titled("Text", "Some words about kestrel birds here"))
	w.publish(t, bw, titled("Tags", "Some words about other birds #kestrel"))
	w.publish(t, bw, titled("Kestrel", "Some words about other birds here"))
	if got := hitTitles(w.inBlog(t, stranger(), bw, "kestrel")); !slices.Equal(got, []string{"Kestrel", "Tags", "Text"}) {
		t.Errorf("kestrel found %v, want Kestrel, Tags, Text", got)
	}
}

// TestTwoCharacterTermsSkipSubstrings: a term of two characters finds
// whole words only; and a query that holds one is never widened by the
// parts of words its longer terms match, as every term must match.
func TestTwoCharacterTermsSkipSubstrings(t *testing.T) {
	t.Parallel()
	w := newSearchWorld(t)
	bw := w.blogOf(t, "alice", "blog")
	w.publish(t, bw, titled("Whole", "We go home"))
	w.publish(t, bw, titled("Inside", "A gopher is here"))
	w.publish(t, bw, titled("Longer", "A gopher and a golang"))
	if got := hitTitles(w.inBlog(t, stranger(), bw, "go")); !slices.Equal(got, []string{"Whole"}) {
		t.Errorf("go found %v, want Whole alone", got)
	}
	// golang is inside no word but its own, and go is no whole word of
	// Longer: the trigram pass would find Longer for golang alone.
	if got := hitTitles(w.inBlog(t, stranger(), bw, "go lang")); len(got) != 0 {
		t.Errorf("go lang found %v, want nothing", got)
	}
	if got := hitTitles(w.inBlog(t, stranger(), bw, "lang")); !slices.Equal(got, []string{"Longer"}) {
		t.Errorf("lang found %v, want Longer, inside golang", got)
	}
}

// TestAllWordsMustMatch: every word typed must be in a post, in either
// pass.
func TestAllWordsMustMatch(t *testing.T) {
	t.Parallel()
	w := newSearchWorld(t)
	bw := w.blogOf(t, "alice", "blog")
	w.publish(t, bw, titled("Both", "The heron and the egret"))
	w.publish(t, bw, titled("One", "The heron alone"))
	w.publish(t, bw, titled("Parts", "Herons and egrets"))
	if got := hitTitles(w.inBlog(t, stranger(), bw, "heron egret")); !slices.Equal(got, []string{"Both", "Parts"}) {
		t.Errorf("heron egret found %v, want Both, then Parts", got)
	}
}

// TestPhraseMatchesInOrder: a phrase in double quotes matches its words
// next to each other, in order.
func TestPhraseMatchesInOrder(t *testing.T) {
	t.Parallel()
	w := newSearchWorld(t)
	bw := w.blogOf(t, "alice", "blog")
	w.publish(t, bw, titled("In order", "The quick fox ran"))
	w.publish(t, bw, titled("Reversed", "The fox was quick"))
	if got := hitTitles(w.inBlog(t, stranger(), bw, `"quick fox"`)); !slices.Equal(got, []string{"In order"}) {
		t.Errorf(`"quick fox" found %v, want In order alone`, got)
	}
	if got := hitTitles(w.inBlog(t, stranger(), bw, "quick fox")); len(got) != 2 {
		t.Errorf("quick fox found %v, want both", got)
	}
}

// TestCJKQueryOfOneCharacter: one Han character finds the post holding
// it, though it is no word of its own.
func TestCJKQueryOfOneCharacter(t *testing.T) {
	t.Parallel()
	w := newSearchWorld(t)
	bw := w.blogOf(t, "alice", "blog")
	w.publish(t, bw, titled("Tokyo", "東京は大きい"))
	w.publish(t, bw, titled("Other", "大阪"))
	if got := hitTitles(w.inBlog(t, stranger(), bw, "京")); !slices.Equal(got, []string{"Tokyo"}) {
		t.Errorf("京 found %v, want Tokyo", got)
	}
}

// TestPagesOfTwentyAndTenPagesAtMost: hits come SearchPageSize to a page,
// each page saying whether another follows, for SearchDepth hits at
// most: the tenth page is the last, and the eleventh, as an empty page
// past the first, is *NotFoundError.
func TestPagesOfTwentyAndTenPagesAtMost(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	if app.SearchPageSize != 20 || app.SearchDepth != 200 || app.SearchLimit != 2*time.Second {
		t.Errorf("SearchPageSize %d, SearchDepth %d, SearchLimit %v; want 20, 200 and 2s", app.SearchPageSize,
			app.SearchDepth, app.SearchLimit)
	}
	w := newSearchWorld(t)
	bw := w.blogOf(t, "alice", "blog")
	for i := range app.SearchDepth + 5 {
		w.publish(t, bw, titled(fmt.Sprintf("Post %d", i), "A note on plovers"))
	}
	w.publish(t, bw, titled("Lonely", "A note on one lapwing"))
	ctx, q := t.Context(), query(t, "plovers")
	seen := map[account.PublicID]bool{}
	for n := 1; n <= 10; n++ {
		r, err := w.search.InBlog(ctx, stranger(), bw.blog.Name, q, pageNumber(t, n))
		if err != nil {
			t.Fatalf("page %d: %v", n, err)
		}
		if len(r.Hits) != app.SearchPageSize || r.Page != pageNumber(t, n) {
			t.Errorf("page %d holds %d hits, as page %d; want %d", n, len(r.Hits), r.Page.Number(), app.SearchPageSize)
		}
		if want := map[bool]app.More{true: app.NoMore, false: app.HasMore}[n == 10]; r.Older != want {
			t.Errorf("page %d's Older = %v, want %v", n, r.Older, want)
		}
		for _, h := range r.Hits {
			if seen[h.Post] {
				t.Errorf("page %d shows %s again", n, h.Title)
			}
			seen[h.Post] = true
		}
	}
	_, err := w.search.InBlog(ctx, stranger(), bw.blog.Name, q, pageNumber(t, 11))
	wantNotFound(t, "page 11", err)
	// A query with one hit: its one page, and no second.
	r, err := w.search.InBlog(ctx, stranger(), bw.blog.Name, query(t, "lapwing"), pageNumber(t, 2))
	wantNotFound(t, fmt.Sprintf("an empty page 2 (%d hits)", len(r.Hits)), err)
	if r := w.inBlog(t, stranger(), bw, "lapwing"); len(r.Hits) != 1 || r.Older != app.NoMore {
		t.Errorf("lapwing found %v, %v; want Lonely and no more", hitTitles(r), r.Older)
	}
	// No hit at all is an empty first page.
	if r := w.inBlog(t, stranger(), bw, "albatross"); len(r.Hits) != 0 || r.Older != app.NoMore {
		t.Errorf("albatross found %v, want nothing", hitTitles(r))
	}
}

// wantSameError fails the test unless got and want are the same outcome:
// both nil, or both the same one of the reading errors.
func wantSameError(t *testing.T, what string, got, want error) {
	t.Helper()
	kind := func(err error) string {
		switch {
		case err == nil:
			return "nil"
		case errors.Is(err, app.ErrSignInNeeded):
			return "sign in"
		}
		if _, ok := errors.AsType[*app.NotFoundError](err); ok {
			return "not found"
		}
		if l, ok := errors.AsType[*app.LockedError](err); ok {
			return "locked " + l.Blog.String()
		}
		return "other: " + err.Error()
	}
	if kind(got) != kind(want) || kind(got) == "nil" || strings.HasPrefix(kind(got), "other") {
		t.Errorf("%s: search answered %v, the page %v; want the same refusal", what, got, want)
	}
}

// TestSearchNeverReturnsWhatTheSearcherCannotOpen: a blog's search of a
// private blog, a locked password blog and a blog whose writer is off
// answers as the blog's home does; site-wide search never finds a post
// of an unlisted, a password or a private blog, of a writer who is off,
// or a draft, to anyone, their writers included.
func TestSearchNeverReturnsWhatTheSearcherCannotOpen(t *testing.T) {
	t.Parallel()
	w := newSearchWorld(t)
	w.readerOn(t)
	listed := w.blogOf(t, "lister", "blog")
	w.publish(t, listed, titled("Listed", "A word on puffins"))
	w.create(t, listed, titled("Draft", "A draft on puffins"), app.HowSave)
	blogs := map[string]blogWriter{}
	for vis, name := range map[string]string{"unlisted": "umber", "private": "prue"} {
		bw := w.blogOf(t, name, "blog")
		w.publish(t, bw, titled(vis, "A word on puffins"))
		w.settle(t, bw, func(f *app.SettingsForm) { f.Visibility = vis })
		blogs[vis] = bw
	}
	blogs["password"], _ = w.passwordBlog(t, "pat")
	w.publish(t, blogs["password"], titled("password", "A word on puffins"))
	off := w.blogOf(t, "otto", "blog")
	w.publish(t, off, titled("off", "A word on puffins"))
	blogs["off"] = off
	exec(t, w.s, `UPDATE users SET state = 'disabled' WHERE id = ?`, off.acct.ID)

	askers := map[string]app.Asking{"a stranger": stranger(), "a member": asMember(listed)}
	for name, bw := range blogs {
		askers[name+"'s writer"] = asMember(bw)
	}
	for who, a := range askers {
		if got := hitTitles(w.site(t, a.Who, "puffins")); !slices.Equal(got, []string{"Listed"}) {
			t.Errorf("site-wide search by %s found %v, want Listed alone", who, got)
		}
	}
	ctx, q := t.Context(), query(t, "puffins")
	for name, bw := range map[string]blogWriter{"private": blogs["private"], "password": blogs["password"], "off": off} {
		for who, a := range map[string]app.Asking{"a stranger": stranger(), "a member": asMember(listed)} {
			r, err := w.search.InBlog(ctx, a, bw.blog.Name, q, address.PageNumber{})
			_, page := w.reading.Home(ctx, a, bw.blog.Name, address.PageNumber{})
			wantSameError(t, who+" searching the "+name+" blog", err, page)
			if len(r.Hits) != 0 {
				t.Errorf("%s searching the %s blog found %v", who, name, hitTitles(r))
			}
		}
	}
	// The writer of a private or password blog searches it; the writer
	// who is off does not.
	for _, name := range []string{"private", "password", "unlisted"} {
		if got := hitTitles(w.inBlog(t, asMember(blogs[name]), blogs[name], "puffins")); !slices.Equal(got, []string{name}) {
			t.Errorf("the %s blog's writer found %v, want %s", name, got, name)
		}
	}
	_, err := w.search.InBlog(ctx, asMember(off), off.blog.Name, q, address.PageNumber{})
	wantNotFound(t, "the writer who is off", err)
	// A draft is never in a blog's search, to its writer too.
	if got := hitTitles(w.inBlog(t, asMember(listed), listed, "puffins")); !slices.Equal(got, []string{"Listed"}) {
		t.Errorf("the listed blog's writer found %v, want Listed alone", got)
	}
}

// TestBlogSearchIsInItsFrame: a blog's search answers with the blog's
// frame, kept by no shared cache and hidden from search engines, even
// for a stranger on a public blog; a missing blog is *NotFoundError; a zero
// query reads the frame and finds nothing.
func TestBlogSearchIsInItsFrame(t *testing.T) {
	t.Parallel()
	w := newSearchWorld(t)
	bw := w.blogOf(t, "alice", "blog")
	w.publish(t, bw, titled("Post", "A word on terns"))
	r := w.inBlog(t, stranger(), bw, "terns")
	if r.Frame.Blog.Blog.Name != bw.blog.Name || r.Frame.Allowed != (access.Allowed{Cache: access.CachePrivate, Robots: access.RobotsHide}) {
		t.Errorf("the frame is of %s, %+v; want alice's, private and hidden", r.Frame.Blog.Blog.Name, r.Frame.Allowed)
	}
	if r.Query.String() != "terns" || len(r.Hits) != 1 {
		t.Errorf("the results are %q, %v; want terns, one hit", r.Query.String(), hitTitles(r))
	}
	empty, err := w.search.InBlog(t.Context(), stranger(), bw.blog.Name, search.Query{}, address.PageNumber{})
	if err != nil || len(empty.Hits) != 0 || empty.Frame.Blog.Blog.Name != bw.blog.Name {
		t.Errorf("a zero query = %v hits, frame %s, %v; want none, alice's frame", len(empty.Hits), empty.Frame.Blog.Blog.Name, err)
	}
	gone := bw.blog.Name
	exec(t, w.s, `UPDATE blogs SET name = 'renamed' WHERE id = ?`, bw.blog.ID)
	_, err = w.search.InBlog(t.Context(), stranger(), gone, query(t, "terns"), address.PageNumber{})
	wantNotFound(t, "a missing blog", err)
}

// TestOwnSearchCoversEveryBlogOfTheWriter: a writer's search finds their
// drafts, scheduled and published posts and pages, in both their blogs,
// each with its kind, state and blog; and never another account's.
func TestOwnSearchCoversEveryBlogOfTheWriter(t *testing.T) {
	t.Parallel()
	w := newSearchWorld(t)
	alice := w.blogOf(t, "alice", "blog")
	second := w.secondBlog(t, alice, "second", "UTC")
	bob := w.blogOf(t, "bob", "blog")
	ids := []account.PublicID{
		w.create(t, alice, titled("Draft", "On grebes"), app.HowSave),
		w.create(t, alice, dated("Scheduled", "On grebes", "2099-01-01T10:00"), app.HowPublish),
		w.create(t, alice, titled("Published", "On grebes"), app.HowPublish),
		w.create(t, alice, app.Edit{Date: post.NoDate{}, Title: "Page", Text: "On grebes", Lang: "en", Kind: post.KindPage, Menu: "1"},
			app.HowPublish),
	}
	moved := titled("Elsewhere", "On grebes")
	moved.Blog = second.PublicID
	ids = append(ids, w.create(t, alice, moved, app.HowSave), w.create(t, bob, titled("Bob's", "On grebes"), app.HowSave))
	for _, id := range ids {
		w.indexed(t, id)
	}
	r := w.own(t, alice, "grebes")
	got := map[string]app.Hit{}
	for _, h := range r.Hits {
		got[h.Title] = h
	}
	if len(got) != 5 || len(r.Hits) != 5 {
		t.Fatalf("alice's search found %v, want her five posts", hitTitles(r))
	}
	for title, want := range map[string]struct {
		kind  post.Kind
		state string
		blog  string
	}{
		"Draft": {post.KindPost, "draft", "alice"}, "Scheduled": {post.KindPost, "scheduled", "alice"},
		"Published": {post.KindPost, "published", "alice"}, "Page": {post.KindPage, "published", "alice"},
		"Elsewhere": {post.KindPost, "draft", "second"},
	} {
		h := got[title]
		if h.Kind != want.kind || post.StateName(h.State) != want.state || h.Blog.String() != want.blog {
			t.Errorf("%s is a %v, %s, in %s; want a %v, %s, in %s", title, h.Kind, post.StateName(h.State), h.Blog,
				want.kind, want.state, want.blog)
		}
	}
	if got := hitTitles(w.own(t, bob, "grebes")); !slices.Equal(got, []string{"Bob's"}) {
		t.Errorf("bob's search found %v, want his own alone", got)
	}
	_, err := w.search.Own(t.Context(), app.Session{}, query(t, "grebes"), address.PageNumber{})
	if _, ok := errors.AsType[*app.UnauthenticatedError](err); !ok {
		t.Errorf("Own with no session = %v, want *app.UnauthenticatedError", err)
	}
}

// TestOwnSearchReadsTheWorkingCopy: the writer's search reads each
// post's working copy, which readers never see, and its title; an
// untitled post shows its newest revision's display title, as the
// writer's list of posts does.
func TestOwnSearchReadsTheWorkingCopy(t *testing.T) {
	t.Parallel()
	w := newSearchWorld(t)
	bw := w.blogOf(t, "alice", "blog")
	id, _ := w.publish(t, bw, titled("Public", "On avocets"))
	w.saved(t, bw, id, 1, titled("Working", "On stilts"), app.HowAutosave)
	w.indexed(t, id)
	if got := hitTitles(w.own(t, bw, "stilts")); !slices.Equal(got, []string{"Working"}) {
		t.Errorf("the writer's stilts found %v, want Working", got)
	}
	if got := hitTitles(w.own(t, bw, "avocets")); len(got) != 0 {
		t.Errorf("the writer's avocets found %v, want nothing: the copy no longer holds it", got)
	}
	if got := hitTitles(w.inBlog(t, stranger(), bw, "avocets")); !slices.Equal(got, []string{"Public"}) {
		t.Errorf("a reader's avocets found %v, want Public", got)
	}
	if got := hitTitles(w.inBlog(t, stranger(), bw, "stilts")); len(got) != 0 {
		t.Errorf("a reader's stilts found %v, want nothing", got)
	}
	untitled := w.create(t, bw, text("Curlews on the shore"), app.HowSave)
	w.indexed(t, untitled)
	r := w.own(t, bw, "curlews")
	if len(r.Hits) != 1 || r.Hits[0].Title == "" || !strings.Contains(r.Hits[0].Title, "Curlews") {
		t.Errorf("the untitled draft's hit is titled %v, want its display title", hitTitles(r))
	}
}

// TestSiteSearchNeedsTheReader: site-wide search is *NotFoundError while the
// reader is off and in single mode; on a members-only site a stranger is
// sent to sign in first, whatever the reader's switch; its results are
// in no blog's frame.
func TestSiteSearchNeedsTheReader(t *testing.T) {
	t.Parallel()
	w := newSearchWorld(t)
	bw := w.blogOf(t, "alice", "blog")
	w.publish(t, bw, titled("Post", "On dunlins"))
	ctx, q := t.Context(), query(t, "dunlins")
	_, err := w.search.Site(ctx, access.Stranger{}, q, address.PageNumber{})
	wantNotFound(t, "the reader off", err)
	w.readerOn(t)
	r := w.site(t, access.Stranger{}, "dunlins")
	if f := r.Frame; !slices.Equal(hitTitles(r), []string{"Post"}) || f.Blog.Blog.Name.String() != "" ||
		f.Allowed != (access.Allowed{}) || !f.Modified.IsZero() || f.Facts != (access.Blog{}) {
		t.Errorf("site-wide search found %v in the frame %+v, want Post in none", hitTitles(r), f)
	}
	if r.Hits[0].Blog != bw.blog.Name || r.Hits[0].BlogTitle != "Notes" {
		t.Errorf("the hit names the blog %s, %q; want alice, Notes", r.Hits[0].Blog, r.Hits[0].BlogTitle)
	}
	_, err = w.newSearch(t, site.ModeSingle).Site(ctx, access.Stranger{}, q, address.PageNumber{})
	wantNotFound(t, "single mode", err)
	_, err = w.search.Site(ctx, access.Stranger{}, q, pageNumber(t, 11))
	wantNotFound(t, "page 11", err)
	if _, err := w.settings.ChangeSite(ctx, site.ModeMulti, func(s *site.Settings) error {
		s.MembersOnly, s.Reader = site.On, site.Off
		return nil
	}); err != nil {
		t.Fatalf("ChangeSite: %v", err)
	}
	if _, err := w.search.Site(ctx, access.Stranger{}, q, address.PageNumber{}); !errors.Is(err, app.ErrSignInNeeded) {
		t.Errorf("a stranger on a members-only site = %v, want ErrSignInNeeded", err)
	}
	_, err = w.search.Site(ctx, access.Member{User: bw.acct.ID}, q, address.PageNumber{})
	wantNotFound(t, "a member, the reader off", err)
}

// holdDatabase takes, on a connection of its own, the database's
// exclusive lock, which every other connection waits for, until the test
// ends.
func holdDatabase(t *testing.T, w *searchWorld) {
	t.Helper()
	ctx := context.WithoutCancel(t.Context())
	c, err := w.s.DB().Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{"PRAGMA locking_mode = EXCLUSIVE", "BEGIN IMMEDIATE", "UPDATE search_state SET id = 1"} {
		if _, err := c.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	t.Cleanup(func() {
		for _, stmt := range []string{"ROLLBACK", "PRAGMA locking_mode = NORMAL", "SELECT 1 FROM search_state"} {
			if _, err := c.ExecContext(ctx, stmt); err != nil {
				t.Errorf("%s: %v", stmt, err)
			}
		}
		if err := c.Close(); err != nil {
			t.Error(err)
		}
	})
}

// TestSearchStopsAtItsLimit: each search, waiting on a database another
// connection holds, stops at SearchLimit with ErrSearchSlow; a request
// that ends first answers its own end.
func TestSearchStopsAtItsLimit(t *testing.T) {
	t.Parallel()
	w := newSearchWorld(t)
	w.readerOn(t)
	bw := w.blogOf(t, "alice", "blog")
	w.publish(t, bw, titled("Post", "On sanderlings"))
	q, sess := query(t, "sanderlings"), w.sess(t, bw)
	holdDatabase(t, w)
	synctest.Test(t, func(t *testing.T) {
		for name, run := range map[string]func(context.Context) error{
			"InBlog": func(ctx context.Context) error {
				_, err := w.search.InBlog(ctx, stranger(), bw.blog.Name, q, address.PageNumber{})
				return err
			},
			"Site": func(ctx context.Context) error {
				_, err := w.search.Site(ctx, access.Stranger{}, q, address.PageNumber{})
				return err
			},
			"Own": func(ctx context.Context) error {
				_, err := w.search.Own(ctx, sess, q, address.PageNumber{})
				return err
			},
		} {
			start := time.Now()
			if err := run(t.Context()); !errors.Is(err, app.ErrSearchSlow) {
				t.Errorf("%s = %v, want ErrSearchSlow", name, err)
			}
			if took := time.Since(start); took < app.SearchLimit || took > app.SearchLimit+50*time.Millisecond {
				t.Errorf("%s answered after %v, want %v", name, took, app.SearchLimit)
			}
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			err := run(ctx)
			cancel()
			if errors.Is(err, app.ErrSearchSlow) || !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("%s past its request's own end = %v, want the request's end", name, err)
			}
		}
	})
}

// TestSnippetIsSegmentsNotMarkup: a hit's snippet is plain text in
// segments, the matched words marked, with no markup of the post's
// Markdown and no mark character left in any segment.
func TestSnippetIsSegmentsNotMarkup(t *testing.T) {
	t.Parallel()
	w := newSearchWorld(t)
	bw := w.blogOf(t, "alice", "blog")
	w.publish(t, bw, titled("Post", "Some **bold** text, a <b>tag</b> & the godwit"))
	r := w.inBlog(t, stranger(), bw, "godwit")
	if len(r.Hits) != 1 {
		t.Fatalf("godwit found %v, want Post", hitTitles(r))
	}
	var marked []string
	var all strings.Builder
	for _, s := range r.Hits[0].Snippet {
		all.WriteString(s.Text)
		if s.Marked == search.Matched {
			marked = append(marked, s.Text)
		}
		if strings.ContainsAny(s.Text, search.MarkOpen+search.MarkClose) {
			t.Errorf("a segment holds a mark: %q", s.Text)
		}
	}
	if !slices.Equal(marked, []string{"godwit"}) {
		t.Errorf("the marked segments are %q, want godwit", marked)
	}
	if text := all.String(); strings.Contains(text, "**") || strings.Contains(text, "<strong>") ||
		!strings.Contains(text, "bold") {
		t.Errorf("the snippet reads %q, want the plain text", text)
	}
}

// TestQueryNeverLogged: no record the use cases write, and no error a
// search returns, names the query: on a search that finds, one that is
// refused, one past its limit and one whose index fails.
func TestQueryNeverLogged(t *testing.T) {
	t.Parallel()
	const secret = "zanzibarquux"
	w := newSearchWorld(t)
	w.readerOn(t)
	bw := w.blogOf(t, "alice", "blog")
	w.publish(t, bw, titled("Post", "On "+secret))
	q := query(t, secret)
	ctx := t.Context()
	var errs []error
	sess := w.sess(t, bw)
	every := func(ctx context.Context) {
		_, err := w.search.InBlog(ctx, stranger(), bw.blog.Name, q, address.PageNumber{})
		errs = append(errs, err)
		_, err = w.search.Site(ctx, access.Stranger{}, q, address.PageNumber{})
		errs = append(errs, err)
		_, err = w.search.Own(ctx, sess, q, address.PageNumber{})
		errs = append(errs, err)
	}
	every(ctx)
	_, err := w.search.InBlog(ctx, stranger(), bw.blog.Name, q, pageNumber(t, 11))
	errs = append(errs, err)
	done, cancel := context.WithCancel(ctx)
	cancel()
	every(done)
	exec(t, w.s, `DROP TRIGGER search_docs_ai`)
	exec(t, w.s, `DROP TRIGGER search_docs_ad`)
	exec(t, w.s, `DROP TRIGGER search_docs_au`)
	exec(t, w.s, `DROP TABLE search_words`)
	before := len(errs)
	every(ctx)
	// A page past the last is refused before any index is read.
	_, err = w.search.InBlog(ctx, stranger(), bw.blog.Name, q, pageNumber(t, 11))
	wantNotFound(t, "page 11 on a broken index", err)
	for i, err := range errs[before:] {
		ie, ok := errors.AsType[*store.IndexError](err)
		if !ok || ie.Code != 1 || strings.Contains(err.Error(), "search_words") {
			t.Errorf("search %d on a broken index = %v, want SQLite's code 1 and no table's name", i, err)
		}
	}
	for _, err := range errs {
		if err != nil && (strings.Contains(err.Error(), secret) || logtest.NameInText(err.Error(), secret)) {
			t.Errorf("an error names the query: %v", err)
		}
	}
	for name, log := range map[string]string{"blogs": w.blogLogs.String(), "invites": w.inviteLogs.String()} {
		if v, found, err := logtest.NameIn(log, secret); err != nil || found {
			t.Errorf("the %s log names the query in %q (%v)", name, v, err)
		}
	}
}

// TestNewSearchRefusesMissing: NewSearch names a missing Reading and a
// Mode outside its set; the zero Search is refused.
func TestNewSearchRefusesMissing(t *testing.T) {
	t.Parallel()
	if _, err := app.NewSearch(app.SearchDeps{Mode: site.Mode(9)}); err == nil ||
		!strings.Contains(err.Error(), "Reading") || !strings.Contains(err.Error(), "mode") {
		t.Errorf("NewSearch of nothing = %v, want an error naming the Reading and the mode", err)
	}
	var s app.Search
	if _, err := s.Site(t.Context(), access.Stranger{}, search.Query{}, address.PageNumber{}); err == nil {
		t.Error("the zero Search searched")
	}
}

// TestPublicHitNeverShowsAnUnpublishedTitle: a reader's hit of an
// untitled post whose public version draws no display title is untitled,
// in a blog's search and site-wide, though a newer saved copy, which
// readers never see, draws one.
func TestPublicHitNeverShowsAnUnpublishedTitle(t *testing.T) {
	t.Parallel()
	w := newSearchWorld(t)
	w.readerOn(t)
	bw := w.blogOf(t, "alice", "blog")
	id, _ := w.publish(t, bw, text("```\nzebra\n```"))
	w.saved(t, bw, id, 1, text("Secret unpublished sentence. More."), app.HowSave)
	for name, r := range map[string]app.Results{
		"InBlog": w.inBlog(t, stranger(), bw, "zebra"), "Site": w.site(t, access.Stranger{}, "zebra"),
	} {
		if got := hitTitles(r); !slices.Equal(got, []string{""}) {
			t.Errorf("%s found %q, want one untitled hit", name, got)
		}
	}
}

// errorKind names the reading outcome err is, for comparing a search's
// answer with a page's: "" for none.
func errorKind(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, app.ErrSignInNeeded):
		return "sign in"
	}
	if _, ok := errors.AsType[*app.NotFoundError](err); ok {
		return "not found"
	}
	if l, ok := errors.AsType[*app.LockedError](err); ok {
		return "locked " + l.Blog.String()
	}
	return "other: " + err.Error()
}

// ruleBlog is a blog TestSearchFollowsTheReadRule made: its writer, its
// visibility, whether its writer is active, and its published posts and
// pages.
type ruleBlog struct {
	bw        blogWriter
	vis       string
	active    bool
	published []account.PublicID
}

// ruleBlogMade makes the blog name, of the visibility vis, behind the
// password phrase for a password blog, whose writer is active or off as
// active says, with a published post and page and, drawn from rng, posts
// and pages in every state, each indexed.
func ruleBlogMade(t *testing.T, w *searchWorld, rng *rand.Rand, name, vis string, active bool, phrase string) ruleBlog {
	t.Helper()
	rb := ruleBlog{bw: w.blogOf(t, name, "blog"), vis: vis, active: active}
	// A published post and a published page in every blog, so
	// that each visibility and writer state has something a
	// search could show where it must not; then the drawn ones.
	for _, kind := range []post.Kind{post.KindPost, post.KindPage} {
		e := titled(fmt.Sprintf("%s %v", rb.bw.blog.Name, kind), "A note on plovers")
		e.Kind = kind
		if kind == post.KindPage {
			e.Menu = "9"
		}
		id := w.create(t, rb.bw, e, app.HowPublish)
		rb.published = append(rb.published, id)
		w.indexed(t, id)
	}
	for n := range 1 + rng.IntN(4) {
		e := titled(fmt.Sprintf("%s %d", rb.bw.blog.Name, n), "A note on plovers")
		var id account.PublicID
		switch rng.IntN(4) {
		case 0:
			id = w.create(t, rb.bw, e, app.HowPublish)
			rb.published = append(rb.published, id)
		case 1:
			id = w.create(t, rb.bw, e, app.HowSave)
		case 2:
			e.Date = formDate("2099-01-01T10:00")
			id = w.create(t, rb.bw, e, app.HowPublish)
		case 3:
			e.Kind, e.Menu = post.KindPage, strconv.Itoa(n+1)
			id = w.create(t, rb.bw, e, app.HowPublish)
			rb.published = append(rb.published, id)
		}
		// Each post has its writer's document too, which no
		// reader's search may find.
		w.indexed(t, id)
	}
	w.settle(t, rb.bw, func(f *app.SettingsForm) {
		if vis == "password" {
			*f = withPhrase(*f, phrase)
		}
		f.Visibility = vis
	})
	return rb
}

// TestSearchFollowsTheReadRule: over blogs of every visibility, with
// their writers active and off, each holding a published post and page
// and generated posts and pages in every state, on a site open or for
// members only with the reader on or off, and for a stranger, another
// member, each blog's writer and a reader who unlocked a password blog:
// every hit of a blog's search and of site-wide search opens through
// Reading.Post for its searcher; a blog's search answers as the blog's
// home does, and finds every published post and page of a blog the
// searcher may read; site-wide search finds exactly the published posts
// and pages of the public blogs of active writers, whenever the searcher
// may search the site.
func TestSearchFollowsTheReadRule(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newSearchWorld(t)
	// A fixed seed, so that every run makes the same cases.
	//nolint:gosec // G404: the generator picks test cases, repeatably; nothing it draws is a secret
	rng := rand.New(rand.NewPCG(14, 1))
	names := []string{"ann", "ben", "cat", "dan", "eve", "fay", "gus", "hal"}
	var blogs []ruleBlog
	for _, vis := range []string{"public", "unlisted", "private", "password"} {
		for _, active := range []bool{true, false} {
			blogs = append(blogs, ruleBlogMade(t, w, rng, names[len(blogs)], vis, active, blogPhrase))
		}
	}
	askers := map[string]app.Asking{"a stranger": stranger(), "another member": asMember(w.blogOf(t, "mel", "blog"))}
	for _, rb := range blogs {
		askers[rb.bw.blog.Name.String()+"'s writer"] = asMember(rb.bw)
		if rb.vis == "password" {
			u, ok := w.try(t, rb.bw.blog.Name).(*app.Unlocked)
			if !ok {
				t.Fatalf("the unlock of %s failed", rb.bw.blog.Name)
			}
			askers["a reader who unlocked "+rb.bw.blog.Name.String()] = app.Asking{Who: access.Stranger{}, Unlock: u.Token}
		}
	}
	listed := map[account.PublicID]bool{}
	for _, rb := range blogs {
		if !rb.active {
			exec(t, w.s, `UPDATE users SET state = 'disabled' WHERE id = ?`, rb.bw.acct.ID)
		} else if rb.vis == "public" {
			for _, id := range rb.published {
				listed[id] = true
			}
		}
	}
	ctx, q := t.Context(), query(t, "plovers")
	// opens fails the test unless every hit opens for a, and returns
	// the posts found.
	opens := func(what string, a app.Asking, hits []app.Hit) map[account.PublicID]bool {
		t.Helper()
		found := map[account.PublicID]bool{}
		for _, h := range hits {
			found[h.Post] = true
			page, err := w.reading.Post(ctx, a, h.Blog, h.Slug)
			if err != nil || page.Post.ID != h.Post {
				t.Errorf("%s found %s/%s, which does not open for its searcher: %v", what, h.Blog, h.Slug, err)
			}
		}
		return found
	}
	for _, mo := range []site.Switch{site.Off, site.On} {
		for _, reader := range []site.Switch{site.Off, site.On} {
			if _, err := w.settings.ChangeSite(ctx, site.ModeMulti, func(s *site.Settings) error {
				s.MembersOnly, s.Reader = mo, reader
				return nil
			}); err != nil {
				t.Fatalf("ChangeSite: %v", err)
			}
			for who, a := range askers {
				on := fmt.Sprintf("members-only %v, reader %v, %s", mo, reader, who)
				r, err := w.search.Site(ctx, a.Who, q, address.PageNumber{})
				want := ""
				switch {
				case mo == site.On && a.Who == access.Asker(access.Stranger{}):
					want = "sign in"
				case reader == site.Off:
					want = "not found"
				}
				if errorKind(err) != want {
					t.Errorf("%s: site-wide search = %v, want %q", on, err, want)
				}
				found := opens(on+": site-wide search", a, r.Hits)
				if err == nil && (!maps.Equal(found, listed) || len(r.Hits) != len(listed)) {
					t.Errorf("%s: site-wide search found %d hits, want the %d listed", on, len(r.Hits), len(listed))
				}
				for _, rb := range blogs {
					r, err := w.search.InBlog(ctx, a, rb.bw.blog.Name, q, address.PageNumber{})
					_, page := w.reading.Home(ctx, a, rb.bw.blog.Name, address.PageNumber{})
					what := on + ": the search of " + rb.bw.blog.Name.String()
					if errorKind(err) != errorKind(page) {
						t.Errorf("%s = %v, the home %v; want the same", what, err, page)
					}
					found := opens(what, a, r.Hits)
					if err == nil && (len(r.Hits) != len(rb.published) || len(found) != len(rb.published) ||
						!allIn(rb.published, found)) {
						t.Errorf("%s found %d hits, want its %d published", what, len(r.Hits), len(rb.published))
					}
				}
			}
		}
	}
}

// allIn reports whether every one of ids is in set.
func allIn(ids []account.PublicID, set map[account.PublicID]bool) bool {
	for _, id := range ids {
		if !set[id] {
			return false
		}
	}
	return true
}
