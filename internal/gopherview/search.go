// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gopherview

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/gophersite"
	"github.com/pisati-platform/pisati/internal/core/search"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/gopher"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// searchBlog answers r for a blog's search item: its own attributes for
// "!", and for "$" with no search words; else the results of r's words,
// or the line saying how to search when it holds none.
func (h *Handler) searchBlog(ctx context.Context, r gopher.Request, a address.BlogSearch, facts siteFacts) (
	gopher.Answer, error,
) {
	at := gophersite.Web{Address: a}
	run := func(q search.Query, most int) (app.Results, error) {
		return h.search.BestInBlog(ctx, stranger(), a.Blog, q, most)
	}
	// The zero query reads no index: it asks the read rule alone.
	before, err := run(search.Query{}, 1)
	if err != nil {
		return nil, err
	}
	self := gophersite.Entry{Type: gopher.TypeSearch, Text: msg.GopherSearchBlog(h.lang), To: at}
	return h.searchAnswer(r, at, before.Frame, self, facts, run)
}

// searchSite answers r for the site's search item, as searchBlog does a
// blog's. It exists while the reader is on.
func (h *Handler) searchSite(ctx context.Context, r gopher.Request, a address.ReaderSearch, facts siteFacts) (
	gopher.Answer, error,
) {
	if facts.set.Reader != site.On {
		return nil, &app.NotFoundError{}
	}
	at := gophersite.Web{Address: a}
	self := gophersite.Entry{Type: gopher.TypeSearch, Text: msg.GopherSearchAll(h.lang), To: at}
	return h.searchAnswer(r, at, app.Frame{Changed: facts.changed}, self, facts,
		func(q search.Query, most int) (app.Results, error) {
			return h.search.BestInSite(ctx, stranger(), q, most)
		})
}

// searchAnswer answers r for the search item self at at, whose blog's
// frame, or the site's, is f, running r's words through run, within the
// cap of searches at once.
func (h *Handler) searchAnswer(r gopher.Request, at gophersite.Place, f app.Frame, self gophersite.Entry,
	facts siteFacts, run func(search.Query, int) (app.Results, error),
) (gopher.Answer, error) {
	_, item := r.Ask.(gopher.ItemAttributes)
	_, all := r.Ask.(gopher.AllAttributes)
	if item || (all && r.Words == "") {
		one, err := h.entryAttributes(h.menuOf(at, f, nil), self)
		if err != nil {
			return nil, err
		}
		return gopher.AttributeList{Of: []gopher.Attributes{one}}, nil
	}
	if fetch, ok := r.Ask.(gopher.Fetch); ok && fetch.View != "" {
		return nil, errUnknownView
	}
	note := func(text string) (gopher.Answer, error) {
		return h.menuAnswer(r.Ask, shown{menu: h.menuOf(at, f, []gophersite.Entry{info(text)}), self: self})
	}
	q, err := search.ParseQuery(r.Words)
	switch {
	case errors.Is(err, search.ErrQueryTooLong):
		return note(msg.SearchTooLong(h.lang))
	case errors.Is(err, search.ErrQueryEmpty):
		return note(msg.SearchPrompt(h.lang))
	case err != nil:
		return nil, fmt.Errorf("search.ParseQuery gave an error gopherview does not know, %s: %w", bug, err)
	}
	res, err := h.capped(func() (app.Results, error) { return run(q, MaxResults) })
	if errors.Is(err, app.ErrSearchSlow) {
		return note(msg.SearchTooSlow(h.lang))
	}
	if err != nil {
		return nil, err
	}
	if res.Frame.Changed.IsZero() {
		res.Frame.Changed = facts.changed
	}
	return h.menuAnswer(r.Ask, shown{menu: h.menuOf(at, res.Frame, h.hitLines(res)), self: self})
}

// capped returns what run returns, run within the cap of searches at
// once; over the cap, it calls Busy and returns errSearchBusy at once.
// The slot is given back however run ends, a panic included, which the
// server recovers from and keeps serving.
func (h *Handler) capped(run func() (app.Results, error)) (app.Results, error) {
	select {
	case h.searches <- struct{}{}:
	default:
		h.busy()
		return app.Results{}, errSearchBusy
	}
	defer func() { <-h.searches }()
	return run()
}

// hitLines returns the lines of res, a search's results: each post, its
// blog in the site's search, whose results have no blog's frame, and its
// snippet; or that nothing matched; and, when there are more, that there
// are.
func (h *Handler) hitLines(res app.Results) []gophersite.Entry {
	site := res.Frame.Blog.Blog.Name == (blog.Name{})
	var out []gophersite.Entry
	for _, hit := range res.Hits {
		out = append(out, gophersite.Entry{
			Type: gopher.TypeText, Text: hit.Title, Date: hit.Date, To: postAt(hit.Blog, hit.Slug),
			Changed: hit.Changed, Lang: hit.Lang, Abstract: hit.Summary,
		})
		if site {
			out = append(out, info(msg.ReaderIn(h.lang, hit.BlogTitle)))
		}
		var snippet strings.Builder
		for _, s := range hit.Snippet {
			snippet.WriteString(s.Text)
		}
		if snippet.Len() > 0 {
			out = append(out, info(snippet.String()))
		}
	}
	if len(res.Hits) == 0 {
		out = append(out, info(msg.GopherNoResults(h.lang)))
	}
	if res.Older == app.HasMore {
		out = append(out, info(msg.GopherMoreResults(h.lang)))
	}
	return out
}
