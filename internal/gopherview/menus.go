// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gopherview

import (
	"context"
	"fmt"
	"strconv"
	"unicode/utf8"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/gophersite"
	"github.com/pisati-platform/pisati/internal/core/plaintext"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/gopher"
	"github.com/pisati-platform/pisati/internal/web/msg"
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
		// A long tag is cut, not its count: the count adds the same
		// characters and columns to any tag.
		room := gopher.MaxDisplay - utf8.RuneCountInString(msg.GopherTagCount(h.lang, "", t.Posts))
		entries = append(entries, gophersite.Entry{
			Type: gopher.TypeMenu, Text: msg.GopherTagCount(h.lang, plaintext.Clip(t.Written, room), t.Posts),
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
