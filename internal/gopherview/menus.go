// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gopherview

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/address"
	"github.com/divbast/pisati/internal/core/blog"
	"github.com/divbast/pisati/internal/core/gophersite"
	"github.com/divbast/pisati/internal/core/post"
	"github.com/divbast/pisati/internal/core/search"
	"github.com/divbast/pisati/internal/core/site"
	"github.com/divbast/pisati/internal/gopher"
	"github.com/divbast/pisati/internal/web/msg"
)

// info returns an info line showing text.
func info(text string) gophersite.Entry {
	return gophersite.Entry{Type: gopher.TypeInfo, Text: text}
}

// blank is an empty info line, which parts a menu.
func blank() gophersite.Entry { return info("") }

// menuOf returns a menu at at, of entries, last changed when f says.
func (h *Handler) menuOf(at gophersite.Place, f app.Frame, entries []gophersite.Entry) gophersite.Menu {
	return gophersite.Menu{At: at, Changed: f.Changed, Entries: entries, Untitled: msg.Untitled(h.lang)}
}

// pageLinks returns the lines leading from page p of a list to the page
// before it, shown as before, and, when more says there is one, the page
// after it, shown as after, each at the place at gives.
func pageLinks(p address.PageNumber, more app.More, at func(address.PageNumber) gophersite.Place,
	before, after string,
) []gophersite.Entry {
	var out []gophersite.Entry
	if n := p.Number(); n > 1 {
		prev, _ := address.PageNumberOf(n - 1)
		out = append(out, gophersite.Entry{Type: gopher.TypeMenu, Text: before, To: at(prev)})
	}
	if next, ok := address.PageNumberOf(p.Number() + 1); ok && more == app.HasMore {
		out = append(out, gophersite.Entry{Type: gopher.TypeMenu, Text: after, To: at(next)})
	}
	return out
}

// postPages returns the lines leading from page p of a blog's list of
// posts in format f to the pages next to it: in a novel, which lists
// its oldest posts first, the page after holds newer posts; in any other
// blog, older ones.
func (h *Handler) postPages(f blog.Format, p address.PageNumber, more app.More,
	at func(address.PageNumber) gophersite.Place,
) []gophersite.Entry {
	newer, older := msg.NewerPosts(h.lang), msg.OlderPosts(h.lang)
	if f == blog.FormatNovel {
		return pageLinks(p, more, at, older, newer)
	}
	return pageLinks(p, more, at, newer, older)
}

// heading returns the lines that start a menu: text, and a blank line.
func heading(text string) []gophersite.Entry {
	return []gophersite.Entry{info(text), blank()}
}

// webLink returns a line showing text that leads to a on the web.
func (h *Handler) webLink(text string, a address.Address) (gophersite.Entry, error) {
	u, err := h.webURL(a)
	if err != nil {
		return gophersite.Entry{}, err
	}
	l, ok := gophersite.WebLinkTo(u)
	if !ok {
		return gophersite.Entry{}, fmt.Errorf("the site's web address of a page is not one a web link holds, %s", bug)
	}
	return gophersite.Entry{Type: gopher.TypeHTML, Text: text, To: l}, nil
}

// top answers ask with page p of the top menu: the site's name and
// description and a link to it on the web; in multi mode, while the
// reader is on, site search and the blogs Gopher lists; in single mode,
// before the site's blog exists, that it has none.
func (h *Handler) top(ctx context.Context, ask gopher.Ask, p gophersite.Top, facts siteFacts) (gopher.Answer,
	error,
) {
	set, changed := facts.set, facts.changed
	var blogs []gophersite.Entry
	if h.mode == site.ModeSingle {
		blogs = []gophersite.Entry{info(msg.GopherNoBlogYet(h.lang))}
	} else {
		list, err := h.lists.Blogs(ctx, p.Page)
		if err != nil {
			return nil, err
		}
		set, changed = list.Site, list.Changed
		if set.Reader == site.On {
			blogs = h.blogLines(list)
		}
	}
	entries := []gophersite.Entry{info(set.Name.String())}
	if d := set.Description.String(); d != "" {
		entries = append(entries, info(d))
	}
	web, err := h.webLink(msg.GopherVisitWeb(h.lang), address.Root{})
	if err != nil {
		return nil, err
	}
	entries = append(entries, blank(), web)
	entries = append(entries, blogs...)
	return h.menuAnswer(ask, shown{
		menu: h.menuOf(p, app.Frame{Changed: changed}, entries),
		self: gophersite.Entry{Type: gopher.TypeMenu, Text: set.Name.String(), To: p, Abstract: set.Description.String()},
	})
}

// blogLines returns the lines of the top menu while the reader is on:
// site search, and list's blogs, with the links to the pages next to it.
func (h *Handler) blogLines(list app.BlogList) []gophersite.Entry {
	out := []gophersite.Entry{
		{Type: gopher.TypeSearch, Text: msg.GopherSearchAll(h.lang), To: gophersite.Web{Address: address.ReaderSearch{}}},
		blank(), info(msg.GopherBlogs(h.lang)),
	}
	for _, b := range list.Blogs {
		out = append(out, gophersite.Entry{
			Type: gopher.TypeMenu, Text: b.Title, To: gophersite.Web{Address: address.BlogHome{Blog: b.Name}},
			Changed: b.Changed, Abstract: b.DescriptionText,
		})
	}
	if len(list.Blogs) == 0 {
		out = append(out, info(msg.GopherNoBlogs(h.lang)))
	}
	return append(out, pageLinks(list.Page, list.Older, func(n address.PageNumber) gophersite.Place {
		return gophersite.Top{Page: n}
	}, msg.GopherPreviousBlogs(h.lang), msg.GopherMoreBlogs(h.lang))...)
}

// home answers ask with a page of a blog's menu: its title and
// description, its posts, the links to the pages next to it, to its
// archive, tags and search, its pages, and a link to it on the web.
func (h *Handler) home(ctx context.Context, ask gopher.Ask, a address.BlogHome) (gopher.Answer, error) {
	page, err := h.reading.Home(ctx, stranger(), a.Blog, a.Page)
	if err != nil {
		return nil, err
	}
	b := page.Blog.Blog
	entries := []gophersite.Entry{info(b.Settings.Title.String())}
	if d := page.Blog.DescriptionText; d != "" {
		entries = append(entries, info(d))
	}
	entries = append(entries, blank())
	for _, p := range page.Posts {
		entries = append(entries, postEntry(page.Frame, p, postAt(b.Name, p.Slug)))
	}
	if len(page.Posts) == 0 {
		entries = append(entries, info(msg.NoPostsYet(h.lang)))
	}
	entries = append(entries, h.postPages(b.Settings.Format, page.Page, page.Older,
		func(n address.PageNumber) gophersite.Place {
			return gophersite.Web{Address: address.BlogHome{Blog: b.Name, Page: n}}
		})...)
	entries = append(entries,
		gophersite.Entry{Type: gopher.TypeMenu, Text: msg.ArchiveLink(h.lang), To: gophersite.Web{Address: address.Archive{Blog: b.Name}}},
		gophersite.Entry{Type: gopher.TypeMenu, Text: msg.GopherTags(h.lang), To: gophersite.Tags{Blog: b.Name}},
		gophersite.Entry{Type: gopher.TypeSearch, Text: msg.GopherSearchBlog(h.lang), To: gophersite.Web{Address: address.BlogSearch{Blog: b.Name}}},
	)
	for _, m := range page.Blog.Menu {
		entries = append(entries, gophersite.Entry{Type: gopher.TypeText, Text: m.Title, To: postAt(b.Name, m.Slug), Lang: m.Lang})
	}
	web, err := h.webLink(msg.GopherReadOnWeb(h.lang), address.BlogHome{Blog: b.Name})
	if err != nil {
		return nil, err
	}
	at := gophersite.Web{Address: a}
	return h.menuAnswer(ask, shown{
		menu: h.menuOf(at, page.Frame, append(entries, web)),
		self: gophersite.Entry{Type: gopher.TypeMenu, Text: b.Settings.Title.String(), To: at, Abstract: page.Blog.DescriptionText},
	})
}

// postAt is the place of the post of slug s in the blog named b.
func postAt(b blog.Name, s post.Slug) gophersite.Place {
	return gophersite.Web{Address: address.Post{Blog: b, Slug: s}}
}

// tags answers ask with a page of a blog's tags, each with how many
// posts have it.
func (h *Handler) tags(ctx context.Context, ask gopher.Ask, p gophersite.Tags) (gopher.Answer, error) {
	list, err := h.lists.Tags(ctx, p.Blog, p.Page)
	if err != nil {
		return nil, err
	}
	b := list.Blog.Blog.Name
	entries := heading(msg.GopherTags(h.lang))
	for _, t := range list.Tags {
		entries = append(entries, gophersite.Entry{
			Type: gopher.TypeMenu, Text: msg.GopherTagCount(h.lang, t.Written, t.Posts),
			To: gophersite.Web{Address: address.Tag{Blog: b, Tag: t.Key}}, Changed: t.Changed,
		})
	}
	if len(list.Tags) == 0 {
		entries = append(entries, info(msg.GopherNoTags(h.lang)))
	}
	entries = append(entries, pageLinks(list.Page, list.Older, func(n address.PageNumber) gophersite.Place {
		return gophersite.Tags{Blog: b, Page: n}
	}, msg.GopherPreviousTags(h.lang), msg.GopherMoreTags(h.lang))...)
	return h.menuAnswer(ask, shown{
		menu: h.menuOf(p, list.Frame, entries),
		self: gophersite.Entry{Type: gopher.TypeMenu, Text: msg.GopherTags(h.lang), To: p},
	})
}

// tag answers ask with a page of a blog's posts with one tag.
func (h *Handler) tag(ctx context.Context, ask gopher.Ask, a address.Tag) (gopher.Answer, error) {
	page, err := h.reading.Tag(ctx, stranger(), a.Blog, a.Tag, a.Page)
	if err != nil {
		return nil, err
	}
	b := page.Blog.Blog
	title := msg.GopherTagHeading(h.lang, page.Written)
	entries := heading(title)
	for _, p := range page.Posts {
		entries = append(entries, postEntry(page.Frame, p, postAt(b.Name, p.Slug)))
	}
	entries = append(entries, h.postPages(b.Settings.Format, page.Page, page.Older, func(n address.PageNumber) gophersite.Place {
		return gophersite.Web{Address: address.Tag{Blog: b.Name, Tag: a.Tag, Page: n}}
	})...)
	at := gophersite.Web{Address: a}
	return h.menuAnswer(ask, shown{
		menu: h.menuOf(at, page.Frame, entries),
		self: gophersite.Entry{Type: gopher.TypeMenu, Text: title, To: at},
	})
}

// archive answers ask with a page of a blog's archive: its posts by
// year, each with its date, as the web's archive shows them.
func (h *Handler) archive(ctx context.Context, ask gopher.Ask, a address.Archive) (gopher.Answer, error) {
	page, err := h.reading.Archive(ctx, stranger(), a.Blog, a.Page)
	if err != nil {
		return nil, err
	}
	b := page.Blog.Blog
	title := msg.ArchiveHeading(h.lang)
	entries := heading(title)
	for i, y := range page.Years {
		if i > 0 {
			entries = append(entries, blank())
		}
		entries = append(entries, info(strconv.Itoa(y.Year)))
		for _, it := range y.Items {
			entries = append(entries, gophersite.Entry{
				Type: gopher.TypeText, Text: it.Title, Date: it.Date, To: postAt(b.Name, it.Slug), Lang: it.Lang,
			})
		}
	}
	if len(page.Years) == 0 {
		entries = append(entries, info(msg.NoPostsYet(h.lang)))
	}
	entries = append(entries, h.postPages(b.Settings.Format, page.Page, page.Older, func(n address.PageNumber) gophersite.Place {
		return gophersite.Web{Address: address.Archive{Blog: b.Name, Page: n}}
	})...)
	at := gophersite.Web{Address: a}
	return h.menuAnswer(ask, shown{
		menu: h.menuOf(at, page.Frame, entries),
		self: gophersite.Entry{Type: gopher.TypeMenu, Text: title, To: at},
	})
}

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
		return nil, &app.NotFound{}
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
	select {
	case h.searches <- struct{}{}:
	default:
		h.busy()
		return nil, errSearchBusy
	}
	res, err := run(q, MaxResults)
	<-h.searches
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
