// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/riverqueue/river"
	"golang.org/x/net/html"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/post"
	sitecfg "github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/logtest"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// searchBlog makes uma's public blog, titled Uma's notes, with two
// published posts: dawn, about sanderlings, and tide, about high water;
// and returns uma.
func searchBlog(p *pisati) blogWriter {
	p.t.Helper()
	uma := p.writer("uma", account.RoleUser)
	p.setBlog(uma, "Uma's notes", nil)
	p.publish(uma, "dawn", app.Edit{
		Title: "At dawn", Text: "We watched the sanderlings run along the shore.", Date: formDate("2026-01-02T10:00"),
	})
	p.publish(uma, "tide", app.Edit{Title: "Tide tables", Text: "High water at noon.", Date: formDate("2026-01-03T10:00")})
	return uma
}

// indexed runs the job that indexes the working copy of the post id, as
// serve's queue would, so that its writer's search finds it.
func (p *pisati) indexed(id account.PublicID) {
	p.t.Helper()
	var internal int64
	if err := p.store.DB().QueryRowContext(p.t.Context(), `SELECT id FROM posts WHERE public_id = ?`, id.String()).
		Scan(&internal); err != nil {
		p.t.Fatalf("the post %s: %v", id, err)
	}
	w, err := app.NewIndexWorker(p.renderer)
	if err != nil {
		p.t.Fatalf("NewIndexWorker: %v", err)
	}
	if err := w.Work(p.t.Context(), &river.Job[app.IndexPostArgs]{Args: app.IndexPostArgs{Post: post.ID(internal)}}); err != nil {
		p.t.Fatalf("the index job of %s: %v", id, err)
	}
}

// searchFor returns the address of the search at path for q.
func searchFor(path, q string) string {
	return path + "?" + url.Values{"q": {q}}.Encode()
}

// searchInput returns the search box of doc's form whose action is
// action, failing the test unless there is exactly one such form.
func searchInput(t *testing.T, doc *html.Node, action string) *html.Node {
	t.Helper()
	forms := byAttr(doc, "form", "action", action)
	if len(forms) != 1 {
		t.Fatalf("%d forms send to %s, want 1", len(forms), action)
	}
	if m, _ := attr(forms[0], "method"); m != "get" {
		t.Errorf("the search form's method is %q, want get", m)
	}
	inputs := byAttr(forms[0], "input", "name", "q")
	if len(inputs) != 1 {
		t.Fatalf("the search form holds %d boxes named q, want 1", len(inputs))
	}
	return inputs[0]
}

// resultsOf returns the results of doc: each search-result item of its
// one search-results list, failing the test unless the list is an ol.
func resultsOf(t *testing.T, doc *html.Node) []*html.Node {
	t.Helper()
	lists := classed(doc, "search-results")
	if len(lists) != 1 || lists[0].Data != "ol" {
		t.Fatalf("the page holds %d search-results lists, want one ol", len(lists))
	}
	return classed(lists[0], "search-result")
}

// marks returns the text of each mark element under n.
func marks(n *html.Node) []string {
	var out []string
	for _, m := range all(n, "mark") {
		out = append(out, text(m))
	}
	return out
}

func TestBlogSearchPage(t *testing.T) {
	t.Parallel()

	en := msg.English
	p := newPisati(t, options{})
	searchBlog(p)
	w, doc := p.page(searchFor("/uma/search", "sanderlings"), http.StatusOK)
	wantNoScript(t, w, "a blog's search")
	if got := h1s(doc); !slices.Equal(got, []string{msg.SearchBlogTitle(en, "Uma's notes")}) {
		t.Errorf("h1s = %q, want the blog's search title", got)
	}
	if v, _ := attr(searchInput(t, doc, "/uma/search"), "value"); v != "sanderlings" {
		t.Errorf("the search box holds %q, want the query", v)
	}
	results := resultsOf(t, doc)
	if len(results) != 1 {
		t.Fatalf("%d results, want 1", len(results))
	}
	r := results[0]
	if !insideFrame(r) {
		t.Error("the results are outside the blog's frame, where its CSS cannot reach them")
	}
	if href, ok := linkByText(r, "At dawn"); !ok || href != "/uma/dawn" {
		t.Errorf("the result links %q (%t), want /uma/dawn", href, ok)
	}
	// A title and a snippet take the direction of their own text, so that
	// one in another script cannot reorder the line around it.
	for _, n := range append(byAttr(r, "a", "href", "/uma/dawn"), classed(r, "search-snippet")...) {
		if d, _ := attr(n, "dir"); d != "auto" {
			t.Errorf("the result's %s has dir %q, want auto", n.Data, d)
		}
	}
	if times := all(r, "time"); len(times) != 1 || attrOr(times[0], "datetime") != "2026-01-02T10:00:00Z" {
		t.Errorf("the result's dates are %d, want one, 2026-01-02T10:00:00Z", len(times))
	}
	snippets := classed(r, "search-snippet")
	if len(snippets) != 1 {
		t.Fatalf("%d snippets, want 1", len(snippets))
	}
	if got := marks(snippets[0]); !slices.Equal(got, []string{"sanderlings"}) {
		t.Errorf("the snippet marks %q, want the word matched", got)
	}
	if got := text(snippets[0]); !strings.Contains(got, "We watched the sanderlings run") {
		t.Errorf("the snippet reads %q, want the post's text", got)
	}
	headings := byText(doc, "h2", msg.SearchResultsHeading(en, "sanderlings").String())
	if len(headings) != 1 {
		t.Fatalf("no h2 says the results' heading")
	}
	if b := all(headings[0], "bdi"); len(b) != 1 || text(b[0]) != "sanderlings" {
		t.Error("the results' heading does not isolate the query in a bdi")
	}
	if paging := classed(doc, "paging"); len(paging) != 0 {
		t.Error("a single page of results has paging links")
	}
}

// byText returns the elements named tag under n whose text is s.
func byText(n *html.Node, tag, s string) []*html.Node {
	var out []*html.Node
	for _, e := range all(n, tag) {
		if text(e) == s {
			out = append(out, e)
		}
	}
	return out
}

func TestSearchEscapesTheQueryAndSnippets(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := searchBlog(p)
	p.publish(uma, "code", app.Edit{Date: post.NoDate{}, Title: "On <b>tags</b>", Text: "Write `<img src=x onerror=alert(1)>` for herons."})
	p.readerOn()
	typed := `<script>alert(1)</script> herons`
	for _, path := range []string{"/uma/search", "/read/search"} {
		w, doc := p.page(searchFor(path, typed), http.StatusOK)
		body := w.Body.String()
		if strings.Contains(body, "<script") || strings.Contains(body, "<img") || strings.Contains(body, "<b>") {
			t.Errorf("%s: the page holds markup from the query or a post", path)
		}
		if len(all(doc, "script")) != 0 || len(all(doc, "img")) != 0 || len(all(doc, "b")) != 0 {
			t.Errorf("%s: the query or a post made elements", path)
		}
		if v, _ := attr(searchInput(t, doc, path), "value"); v != typed {
			t.Errorf("%s: the box holds %q, want the query as typed", path, v)
		}
		none := byText(doc, "p", msg.SearchNone(msg.English, typed).String())
		if len(none) != 1 {
			t.Errorf("%s: no paragraph says nothing matches the query", path)
		}
	}
	w, doc := p.page(searchFor("/uma/search", "herons"), http.StatusOK)
	if strings.Contains(w.Body.String(), "<img") {
		t.Error("a snippet's text was written as markup")
	}
	results := resultsOf(t, doc)
	if len(results) != 1 {
		t.Fatalf("%d results, want 1", len(results))
	}
	if got := text(classed(results[0], "search-snippet")[0]); !strings.Contains(got, "<img src=x onerror=alert(1)>") {
		t.Errorf("the snippet reads %q, want the code's text, as text", got)
	}
	if _, ok := linkByText(results[0], "On <b>tags</b>"); !ok {
		t.Error("the result's title is not the post's own, as text")
	}
}

// signedSearch returns the writer's search with q for the writer bw.
func (p *pisati) signedSearch(bw blogWriter, q string, status int) (*httptest.ResponseRecorder, *html.Node) {
	p.t.Helper()
	return p.page(searchFor("/blogs/search", q), status, bw.cookie)
}

func TestSearchWithNoQueryShowsThePrompt(t *testing.T) {
	t.Parallel()

	en := msg.English
	p := newPisati(t, options{})
	uma := searchBlog(p)
	p.readerOn()
	for _, path := range []string{"/uma/search", "/read/search", "/blogs/search"} {
		for i, target := range []string{path, path + "?q=", searchFor(path, `"" !!! `), searchFor(path, "\t"), path + "?q=%CC%81"} {
			// Each from a client of its own, past the search limiter's burst.
			w := p.do(request{target: target, cookies: []*http.Cookie{uma.cookie}, remote: fmt.Sprintf("192.0.2.%d:1234", 10+i)})
			if w.Code != http.StatusOK {
				t.Fatalf("GET %s = %d, want 200", target, w.Code)
			}
			doc := parse(t, w)
			if got := byText(doc, "p", msg.SearchPrompt(en)); len(got) != 1 {
				t.Errorf("%s: the page does not show the prompt", target)
			}
			if len(classed(doc, "search-results")) != 0 {
				t.Errorf("%s: the page lists results", target)
			}
			searchInput(t, doc, path)
		}
	}
}

func TestSearchTooLong(t *testing.T) {
	t.Parallel()

	en := msg.English
	p := newPisati(t, options{})
	uma := searchBlog(p)
	p.readerOn()
	for _, typed := range []string{
		"one two three four five six seven eight nine ten eleven",
		strings.Repeat("a", 201),
	} {
		for _, path := range []string{"/uma/search", "/read/search", "/blogs/search"} {
			_, doc := p.page(searchFor(path, typed), http.StatusOK, uma.cookie)
			if got := byText(doc, "p", msg.SearchTooLong(en)); len(got) != 1 {
				t.Errorf("%s, %d characters: the page does not say the search is too long", path, len(typed))
			}
			if len(classed(doc, "search-results")) != 0 {
				t.Errorf("%s: the page lists results", path)
			}
		}
	}
}

// holdDatabase takes, on a connection of its own, the database's
// exclusive lock, which every other connection waits for, until the test
// ends.
func holdDatabase(t *testing.T, p *pisati) {
	t.Helper()
	ctx := context.WithoutCancel(t.Context())
	c, err := p.store.DB().Conn(ctx)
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

// TestSearchTooSlowIs503: a search that does not end within its limit is
// 503, saying so, and kept by no cache.
func TestSearchTooSlowIs503(t *testing.T) {
	t.Parallel()

	en := msg.English
	p := newPisati(t, options{})
	searchBlog(p)
	p.readerOn()
	holdDatabase(t, p)
	synctest.Test(t, func(t *testing.T) {
		for _, path := range []string{"/uma/search", "/read/search"} {
			r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, searchFor(path, "sanderlings"), nil)
			r.Host = host
			w := httptest.NewRecorder()
			p.h.ServeHTTP(w, r)
			if w.Code != http.StatusServiceUnavailable {
				t.Errorf("%s = %d, want 503", path, w.Code)
				continue
			}
			wantCache(t, w, noStore, path)
			if !strings.Contains(w.Body.String(), msg.SearchTooSlow(en)) {
				t.Errorf("%s: the page does not say the search took too long", path)
			}
		}
	})
}

// TestSearchBadPageSearchesNothing: a page parameter that names no page is
// 404 before any search runs: one that ran here would end as 503.
func TestSearchBadPageSearchesNothing(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	searchBlog(p)
	p.readerOn()
	holdDatabase(t, p)
	synctest.Test(t, func(t *testing.T) {
		for _, path := range []string{"/uma/search", "/read/search"} {
			r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, searchFor(path, "sanderlings")+"&page=x", nil)
			r.Host = host
			w := httptest.NewRecorder()
			p.h.ServeHTTP(w, r)
			if w.Code != http.StatusNotFound {
				t.Errorf("%s with a page that is no number = %d, want 404", path, w.Code)
			}
		}
	})
}

func TestSearchIsNeverCachedOrIndexed(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := searchBlog(p)
	p.readerOn()
	for _, tc := range []struct {
		target  string
		cookies []*http.Cookie
	}{
		{target: searchFor("/uma/search", "sanderlings")},
		{target: "/uma/search"},
		{target: searchFor("/read/search", "sanderlings")},
		{target: "/read/search"},
		{target: searchFor("/blogs/search", "sanderlings"), cookies: []*http.Cookie{uma.cookie}},
		{target: "/blogs/search", cookies: []*http.Cookie{uma.cookie}},
	} {
		w, _ := p.page(tc.target, http.StatusOK, tc.cookies...)
		wantCache(t, w, noStore, tc.target)
		if got := w.Header().Get("X-Robots-Tag"); got != "noindex, nofollow" {
			t.Errorf("%s: X-Robots-Tag %q, want noindex, nofollow", tc.target, got)
		}
	}
	// A search of a blog that does not exist is missing, and no cache
	// keeps that answer, whose address holds the query, either.
	target := searchFor("/nemo/search", "sanderlings")
	w, _ := p.page(target, http.StatusNotFound)
	wantCache(t, w, noStore, target)
}

func TestSearchOfALockedBlogSendsToUnlock(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := aLockedBlog(p)
	for _, target := range []string{searchFor("/uma/search", "hello"), "/uma/search"} {
		w := wantMovedTo(t, p, target, http.StatusSeeOther, "/uma/unlock?next="+url.QueryEscape(target))
		wantCache(t, w, noStore, target)
	}
	w, doc := p.page(searchFor("/uma/search", "hello"), http.StatusOK, p.unlockCookie(uma))
	wantCache(t, w, noStore, "an unlocked blog's search")
	if got := len(resultsOf(t, doc)); got != 1 {
		t.Errorf("an unlocked blog's search found %d posts, want 1", got)
	}
}

// TestSearchOnAMembersOnlySiteAsksToSignIn: on a members-only site a
// stranger is sent to sign in from a blog's search, public or missing, as
// from the blog's pages, and comes back to it with no query; a member
// searches.
func TestSearchOnAMembersOnlySiteAsksToSignIn(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	searchBlog(p)
	p.changeSite(func(s *sitecfg.Settings) { s.MembersOnly = sitecfg.On })
	for _, blogName := range []string{"uma", "nemo"} {
		path := "/" + blogName + "/search"
		for _, target := range []string{searchFor(path, "sanderlings"), path} {
			w := wantMovedTo(t, p, target, http.StatusSeeOther, "/login?next="+url.QueryEscape(path))
			wantCache(t, w, noStore, target)
		}
	}
	cleo := p.writer("cleo", account.RoleUser)
	_, doc := p.page(searchFor("/uma/search", "sanderlings"), http.StatusOK, cleo.cookie)
	if got := len(resultsOf(t, doc)); got != 1 {
		t.Errorf("a member's search found %d posts, want 1", got)
	}
}

func TestSearchOfAPrivateBlogIsTheSame404(t *testing.T) {
	t.Parallel()

	private := newPisati(t, options{})
	uma := private.writer("uma", account.RoleUser)
	private.setBlog(uma, "Uma", func(f *app.SettingsForm) { f.Visibility = "private" })
	private.publish(uma, "hello", app.Edit{Date: post.NoDate{}, Title: "Hello", Text: "About #rain."})
	missing := newPisati(t, options{})
	for _, target := range []string{searchFor("/uma/search", "hello"), "/uma/search", searchFor("/uma/search", strings.Repeat("a", 201))} {
		a, b := private.do(request{target: target}), missing.do(request{target: target})
		if a.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", target, a.Code)
		}
		sameAnswer(t, target, a, b)
	}
}

func TestReaderSearchNeedsTheReader(t *testing.T) {
	t.Parallel()

	en := msg.English
	p := publishedReader(t)
	target := searchFor("/read/search", "rain")
	w, _ := p.page(target, http.StatusNotFound)
	wantCache(t, w, noStore, "the reader's search while the reader is off")
	p.page("/read/search", http.StatusNotFound)
	p.readerOn()
	w, doc := p.page(target, http.StatusOK)
	wantNoScript(t, w, "the reader's search")
	if strings.Contains(w.Body.String(), "/_/blog-css/") || len(classed(doc, "blog-frame")) != 0 {
		t.Error("the reader's search is drawn in a blog's layout")
	}
	if got := h1s(doc); !slices.Equal(got, []string{msg.SearchSiteTitle(en, "Pisati")}) {
		t.Errorf("h1s = %q, want the site's search title", got)
	}
	results := resultsOf(t, doc)
	if len(results) != 1 {
		t.Fatalf("%d results, want 1", len(results))
	}
	if href, ok := linkByText(results[0], msg.ReaderIn(en, "Uma's notes")); !ok || href != "/uma/" {
		t.Errorf("the result names its blog by %q (%t), want a link to /uma/", href, ok)
	}
	if href, _ := linkByText(results[0], "Hello"); href != "/uma/hello" {
		t.Errorf("the result links %q, want /uma/hello", href)
	}
	if got := marks(classed(results[0], "search-snippet")[0]); !slices.Equal(got, []string{"rain"}) {
		t.Errorf("the snippet marks %q, want rain", got)
	}
	// Sent to sign in, the stranger comes back to the search, but never
	// with a query, which a next carries none of.
	p.changeSite(func(s *sitecfg.Settings) { s.MembersOnly = sitecfg.On })
	wantMovedTo(t, p, target, http.StatusSeeOther, "/login?next="+url.QueryEscape("/read/search"))
}

func TestWriterSearchNamesBlogKindAndState(t *testing.T) {
	t.Parallel()

	en := msg.English
	p := newPisati(t, options{})
	uma := searchBlog(p)
	p.allowBlogs("2")
	second := p.makeBlog(uma, "umasdrafts")
	other := blogWriter{acct: uma.acct, cookie: uma.cookie, blog: second}
	p.setBlog(other, "Uma's drafts", nil)
	draft := p.newPost(other, app.Edit{Date: post.NoDate{}, Title: "Heron draft", Text: "Herons wait.", Lang: "en"}, app.HowSave)
	untitled := p.newPost(other, app.Edit{Date: post.NoDate{}, Text: "A heron, untitled.", Lang: "en"}, app.HowAutosave)
	page := p.newPost(uma, app.Edit{Date: post.NoDate{}, Title: "Heron page", Text: "About herons.", Lang: "en", Kind: post.KindPage, Menu: "1"},
		app.HowPublish)
	bob := p.writer("bob", account.RoleUser)
	bobs := p.newPost(bob, app.Edit{Date: post.NoDate{}, Title: "Bob's heron", Text: "Herons.", Lang: "en"}, app.HowSave)
	for _, id := range []account.PublicID{draft, untitled, page, bobs} {
		p.indexed(id)
	}
	w, doc := p.signedSearch(uma, "heron", http.StatusOK)
	if strings.Contains(w.Body.String(), "/_/blog-css/") {
		t.Error("the writer's search links a blog's stylesheet")
	}
	if got := h1s(doc); !slices.Equal(got, []string{msg.SearchOwnTitle(en)}) {
		t.Errorf("h1s = %q, want the writer's search title", got)
	}
	results := resultsOf(t, doc)
	byPad := map[string]string{}
	for _, r := range results {
		for _, a := range all(r, "a") {
			if href := attrOr(a, "href"); strings.HasPrefix(href, "/posts/") {
				byPad[href] = text(r)
			}
		}
	}
	if len(results) != 3 || len(byPad) != 3 {
		t.Fatalf("%d results linking %d pads, want uma's 3: %v", len(results), len(byPad), byPad)
	}
	for _, tc := range []struct {
		id        account.PublicID
		want, not []string
	}{
		{draft, []string{"Heron draft", "Uma's drafts", msg.SearchStateDraft(en)}, []string{msg.SearchKindPage(en)}},
		{untitled, []string{msg.Untitled(en), "Uma's drafts", msg.SearchStateDraft(en)}, nil},
		{page, []string{"Heron page", "Uma's notes", msg.SearchKindPage(en), msg.SearchStatePublished(en)}, nil},
	} {
		got, ok := byPad[padPath(tc.id)]
		if !ok {
			t.Errorf("no result links the pad of %s", tc.id)
			continue
		}
		for _, s := range tc.want {
			if !strings.Contains(got, s) {
				t.Errorf("the result %q does not say %q", got, s)
			}
		}
		for _, s := range tc.not {
			if strings.Contains(got, s) {
				t.Errorf("the result %q says %q", got, s)
			}
		}
	}
}

func TestWriterSearchNeedsASession(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	searchBlog(p)
	target := searchFor("/blogs/search", "sanderlings")
	w := p.do(request{target: target})
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/login") {
		t.Errorf("a stranger's search = %d to %q, want 303 to sign in", w.Code, w.Header().Get("Location"))
	}
}

func TestWriterSearchFormIsOnTheBlogListAndPostsLists(t *testing.T) {
	t.Parallel()

	en := msg.English
	p := newPisati(t, options{})
	uma := searchBlog(p)
	for _, target := range []string{"/blogs", "/blogs/" + uma.blog.PublicID.String()} {
		_, doc := p.page(target, http.StatusOK, uma.cookie)
		box := searchInput(t, doc, "/blogs/search")
		id, _ := attr(box, "id")
		labels := byAttr(doc, "label", "for", id)
		if id == "" || len(labels) != 1 || text(labels[0]) != msg.PostsSearchLabel(en) {
			t.Errorf("%s: the writer's search box is not labelled %q", target, msg.PostsSearchLabel(en))
		}
	}
}

func TestSearchPassesItsLimiter(t *testing.T) {
	t.Parallel()

	clock := newTestClock(time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC))
	p := newPisati(t, options{clock: clock.now})
	uma := searchBlog(p)
	p.readerOn()
	targets := []string{searchFor("/uma/search", "dawn"), searchFor("/read/search", "dawn"), searchFor("/blogs/search", "dawn")}
	for i := range 10 {
		target := targets[i%len(targets)]
		if w := p.do(request{target: target, cookies: []*http.Cookie{uma.cookie}}); w.Code != http.StatusOK {
			t.Fatalf("search %d, %s = %d, want 200", i+1, target, w.Code)
		}
	}
	for _, target := range targets {
		if w := p.do(request{target: target, cookies: []*http.Cookie{uma.cookie}}); w.Code != http.StatusTooManyRequests {
			t.Errorf("past the burst, %s = %d, want 429", target, w.Code)
		}
	}
	// Another client has its own bucket, and a blog's other pages pass.
	if w := p.do(request{target: targets[0], remote: "192.0.2.9:1234"}); w.Code != http.StatusOK {
		t.Errorf("another client's search = %d, want 200", w.Code)
	}
	if w := p.do(request{target: "/uma/dawn"}); w.Code != http.StatusOK {
		t.Errorf("a post's page past the search's burst = %d, want 200", w.Code)
	}
}

func TestQueryStringNeverLogged(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{level: slog.LevelDebug})
	h := httpx.Chain(p.h, httpx.RequestID(), httpx.Recover(p.log, httpx.PathMask{}), httpx.AccessLog(p.log, time.Now, httpx.PathMask{}))
	uma := searchBlog(p)
	const word = "zygomorphic"
	id := p.publish(uma, "flowers", app.Edit{Date: post.NoDate{}, Title: "Flowers", Text: "A " + word + " flower."})
	p.indexed(id)
	p.readerOn()
	send := func(ctx context.Context, target string, cookies ...*http.Cookie) int {
		r := httptest.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		r.Host = host
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for _, target := range []string{
		searchFor("/uma/search", word), searchFor("/read/search", word), searchFor("/blogs/search", word),
		searchFor("/uma/search", word+" "+strings.Repeat("x", 200)), searchFor("/nemo/search", word),
		searchFor("/blogs/search", word+" nothing"),
	} {
		send(t.Context(), target, uma.cookie)
	}
	if !strings.Contains(p.logs.String(), "/uma/search") {
		t.Fatal("the access log recorded no search, so this test proves nothing")
	}
	// A search the index cannot run is a server error, which logs its
	// error.
	p.exec(`DROP TABLE search_words`)
	if code := send(t.Context(), searchFor("/uma/search", word)); code != http.StatusInternalServerError {
		t.Fatalf("a search with no index = %d, want 500", code)
	}
	// A search past its limit is 503, and the page drawn after it logs
	// that the site's settings could not be read.
	holdDatabase(t, p)
	synctest.Test(t, func(t *testing.T) {
		for _, path := range []string{"/uma/search", "/read/search"} {
			if code := send(t.Context(), searchFor(path, word)); code != http.StatusServiceUnavailable {
				t.Errorf("%s past its limit = %d, want 503", path, code)
			}
		}
	})
	if !strings.Contains(p.logs.String(), "request answered with status 500") {
		t.Error("no server error was logged, so this test proves nothing of one")
	}
	if v, found, err := logtest.NameIn(p.logs.String(), word); err != nil || found {
		t.Errorf("a record holds the query: %q, %v", v, err)
	}
}
