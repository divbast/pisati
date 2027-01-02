// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/search"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// The writer's search of their own posts.
const (
	// ownSearchPath is the writer's search, which the blog list and each
	// posts list send their search form to.
	ownSearchPath = "/blogs/search"
	// The query string's fields: the text typed, and the page of the
	// results.
	queryField = "q"
	pageField  = "page"
)

// The ids of the search boxes, one on a page.
const (
	blogSearchID   = "blog-search"
	readerSearchID = "reader-search"
	ownSearchID    = "posts-search"
)

// searchAsked is what a search page's address asks: the text typed, as
// the box shows it again; its query, the zero Query for none, as for a
// text that holds no word; whether the text is too long to search; the
// page of the results; and whether the page parameter named no page.
type searchAsked struct {
	typed   string
	query   search.Query
	tooLong bool
	page    address.PageNumber
	badPage bool
}

// searchAskedOf returns what r, a search page's request, asks. The query
// string is read here, once, and never logged. An error from
// search.ParseQuery that is neither of its own is a bug, which it
// returns, quoting nothing of the query.
func searchAskedOf(r *http.Request) (searchAsked, error) {
	v := r.URL.Query()
	a := searchAsked{typed: v.Get(queryField)}
	if v.Has(pageField) {
		var ok bool
		a.page, ok = address.ParsePageNumber(v.Get(pageField))
		a.badPage = !ok
	}
	q, err := search.ParseQuery(a.typed)
	switch {
	case err == nil:
		a.query = q
	case errors.Is(err, search.ErrQueryTooLong):
		a.tooLong = true
	case errors.Is(err, search.ErrQueryEmpty):
	default:
		return searchAsked{}, errors.New("search.ParseQuery answered an error web does not know, which is a bug in Pisati")
	}
	return a, nil
}

// searchOutcome is what a search page says below its form. The zero
// searchOutcome is searchPrompt.
type searchOutcome uint8

// The outcomes of a search page.
const (
	// searchPrompt is a page with no query: it says what a search may
	// hold.
	searchPrompt searchOutcome = iota
	// searchTooLong says the query is too long.
	searchTooLong
	// searchTooSlow says the search took too long.
	searchTooSlow
	// searchNone says nothing matches the query.
	searchNone
	// searchFound lists the results.
	searchFound
)

// searchView is what a search page shows: its heading; its form's
// action, its box's id and label, and the text typed, which the box
// shows again; what it says below the form; the query, as it was read;
// the results of this page; and the links to the pages next to it.
type searchView struct {
	heading              string
	action, boxID, label string
	typed                string
	outcome              searchOutcome
	query                string
	results              []searchResultView
	paging               searchPagingView
}

// searchResultView is a result as a search page shows it: its title and
// the address it links to; its blog's title, and the address of the
// blog's home in the reader's search, "" in a blog's own; in the writer's
// search, its kind, said only for a page, and its state; its date as
// shown and as RFC 3339 gives it, "" for none; and its snippet.
type searchResultView struct {
	title, href         string
	blogTitle, blogHref string
	kind, state         string
	date, datetime      string
	snippet             []search.Segment
	// lang and dir are the post's, which its snippet is written in, and
	// its title too when titled: an untitled post's title is the site's
	// word for it, in the page's language.
	lang, dir string
	titled    bool
}

// searchPagingView is the links from a page of results to the pages
// before and after it, each with its own label, "" for none.
type searchPagingView struct {
	before, beforeLabel string
	after, afterLabel   string
}

// searchViewOf returns the view of the answer res to the search a, its
// form sent to action: what it says below its form, its results, each as
// result gives it, and its paging.
func searchViewOf(a searchAsked, res app.Results, action string, result func(app.Hit) searchResultView) searchView {
	v := searchView{action: action, typed: a.typed, query: res.Query.String()}
	switch {
	case a.tooLong:
		v.outcome = searchTooLong
	case res.Query.Words() == "":
		v.outcome = searchPrompt
	case len(res.Hits) == 0:
		v.outcome = searchNone
	default:
		v.outcome = searchFound
		for _, h := range res.Hits {
			rv := result(h)
			rv.lang, rv.dir, rv.titled = h.Lang, h.Dir.String(), h.Title != ""
			v.results = append(v.results, rv)
		}
		v.paging = searchPagingOf(action, res)
	}
	return v
}

// searchPagingOf returns the links from the page of res, the results of
// the search at action, to the pages next to it.
func searchPagingOf(action string, res app.Results) searchPagingView {
	l := msg.English
	at := func(n int) string {
		v := url.Values{queryField: {res.Query.String()}}
		if n > 1 {
			v.Set(pageField, strconv.Itoa(n))
		}
		return action + "?" + v.Encode()
	}
	var pg searchPagingView
	if n := res.Page.Number(); n > 1 {
		pg.before, pg.beforeLabel = at(n-1), msg.PageNumber(l, n-1)
	}
	if res.Older == app.HasMore {
		n := res.Page.Number() + 1
		pg.after, pg.afterLabel = at(n), msg.PageNumber(l, n)
	}
	return pg
}

// hitDate returns the date of h as a result shows it and as RFC 3339
// gives it, "" for none.
func hitDate(h app.Hit) (string, string) {
	if h.Date.IsZero() {
		return "", ""
	}
	return msg.DateTimeIn(msg.English, h.Date), h.Date.Format(time.RFC3339)
}

// shownTitle returns what a post whose title is title is shown by: its
// title, Untitled for none.
func shownTitle(title string) string {
	if title == "" {
		return msg.Untitled(msg.English)
	}
	return title
}

// searchLimited serves r through the search limiter, with next.
func (s *Site) searchLimited(w http.ResponseWriter, r *http.Request, next http.HandlerFunc) {
	s.searchLimit(next).ServeHTTP(w, r)
}

// blogSearch serves the blog search a: the search inside the blog's
// layout, its form in the blog's header holding the text typed. It
// answers as the blog's pages do first: 404 for a missing or private
// blog, the unlock form for a password blog the reader has not unlocked,
// and sign-in on a members-only site. No cache keeps it, and no search
// engine indexes it.
func (s *Site) blogSearch(w http.ResponseWriter, r *http.Request, a address.BlogSearch) {
	markPrivate(r)
	asked, err := searchAskedOf(r)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if asked.badPage {
		s.notFound(w, r)
		return
	}
	res, err := s.search.InBlog(r.Context(), s.asking(r, a.Blog), a.Blog, asked.query, asked.page)
	if errors.Is(err, app.ErrSearchSlow) {
		// The blog's frame is not read yet: the page is Pisati's own.
		l := msg.English
		s.problem(w, r, http.StatusServiceUnavailable, msg.SearchLabel(l), msg.SearchTooSlow(l))
		return
	}
	if err != nil {
		s.readingFailed(w, r, err)
		return
	}
	l := msg.English
	f := res.Frame
	// Results change with any post the index holds, which the frame's
	// time does not follow: the page says no time it last changed.
	f.Modified = time.Time{}
	action := address.Path(s.mode, a)
	v := searchViewOf(asked, res, action, func(h app.Hit) searchResultView {
		date, datetime := hitDate(h)
		return searchResultView{
			title: shownTitle(h.Title), href: address.Path(s.mode, address.Post{Blog: a.Blog, Slug: h.Slug}),
			date: date, datetime: datetime, snippet: h.Snippet,
		}
	})
	v.heading = msg.SearchBlogTitle(l, f.Blog.Blog.Settings.Title.String())
	frame := s.frameViewOf(r, f.Blog, framePlain)
	frame.query = asked.typed
	//nolint:contextcheck // templ's generated components take their context from Render, which renderReading passes; contextcheck reads the closures they are built from as functions that drop it
	content := blogSearchPage(l, frame, v)
	s.serveBlogPage(w, r, blogPageOf{frame: f, address: a, title: v.heading}, content)
}

// readerSearch serves the reader's search: in readingLayout, with no
// script, each result naming its blog. It is 404 while the reader is off,
// and sends a stranger on a members-only site to sign in. No cache keeps
// it, and no search engine indexes it.
func (s *Site) readerSearch(w http.ResponseWriter, r *http.Request) {
	markPrivate(r)
	asked, err := searchAskedOf(r)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if asked.badPage {
		s.notFound(w, r)
		return
	}
	res, err := s.search.Site(r.Context(), s.asker(r), asked.query, asked.page)
	status := http.StatusOK
	switch {
	case errors.Is(err, app.ErrSearchSlow):
		status = http.StatusServiceUnavailable
	case err != nil:
		s.readingFailed(w, r, err)
		return
	}
	l := msg.English
	action := address.Path(s.mode, address.ReaderSearch{})
	v := searchViewOf(asked, res, action, func(h app.Hit) searchResultView {
		date, datetime := hitDate(h)
		return searchResultView{
			title: shownTitle(h.Title), href: address.Path(s.mode, address.Post{Blog: h.Blog, Slug: h.Slug}),
			blogTitle: msg.ReaderIn(l, h.BlogTitle), blogHref: address.Path(s.mode, address.BlogHome{Blog: h.Blog}),
			date: date, datetime: datetime, snippet: h.Snippet,
		}
	})
	if status == http.StatusServiceUnavailable {
		v.outcome = searchTooSlow
	}
	v.heading = msg.SearchSiteTitle(l, s.siteSettings(r).Name.String())
	v.boxID, v.label = readerSearchID, msg.SearchLabel(l)
	p := s.readingPage(r, v.heading)
	//nolint:contextcheck // templ's generated components take their context from Render, which renderPage passes; contextcheck reads the closures they are built from as functions that drop it
	s.renderPage(w, r, status, p, searchPage(l, v))
}

// ownSearch serves the writer's search of the posts, drafts and pages of
// all their blogs, in the site's layout: each result names its blog, its
// kind when it is a page, and its state, and links to its pad.
func (s *Site) ownSearch(w http.ResponseWriter, r *http.Request) {
	sess, _ := SessionFrom(r.Context())
	asked, err := searchAskedOf(r)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if asked.badPage {
		s.notFound(w, r)
		return
	}
	res, err := s.search.Own(r.Context(), sess, asked.query, asked.page)
	status := http.StatusOK
	switch {
	case errors.Is(err, app.ErrSearchSlow):
		status = http.StatusServiceUnavailable
	case err != nil:
		s.WriteError(w, r, err)
		return
	}
	l := msg.English
	v := searchViewOf(asked, res, ownSearchPath, func(h app.Hit) searchResultView {
		date, datetime := hitDate(h)
		rv := searchResultView{
			title: shownTitle(h.Title), href: padPath(h.Post), blogTitle: h.BlogTitle, state: stateText(h.State),
			date: date, datetime: datetime, snippet: h.Snippet,
		}
		if h.Kind == post.KindPage {
			rv.kind = msg.SearchKindPage(l)
		}
		return rv
	})
	if status == http.StatusServiceUnavailable {
		v.outcome = searchTooSlow
	}
	v.heading, v.boxID, v.label = msg.SearchOwnTitle(l), ownSearchID, msg.PostsSearchLabel(l)
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.render(w, r, status, v.heading, searchPage(l, v))
}

// stateText returns the state st as the writer's search says it.
func stateText(st post.State) string {
	l := msg.English
	switch st.(type) {
	case post.Scheduled:
		return msg.SearchStateScheduled(l)
	case post.Published:
		return msg.SearchStatePublished(l)
	case post.Draft, nil:
	}
	return msg.SearchStateDraft(l)
}
