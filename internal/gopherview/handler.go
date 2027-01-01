// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package gopherview answers Gopher requests for the site: each request,
// read by package gopher, becomes the menu, post, attributes, search
// results or error it names, built from the web's own use cases. Every
// request asks as a stranger, and nothing is ever unlocked, so Gopher
// never shows what the web would not show a visitor who is not signed
// in.
//
// A Handler dispatches on the place a selector names, then on what the
// request asks for: an RFC 1436 answer, a Gopher+ answer, or attributes.
// On a site for members only it gives one answer to everything but
// caps.txt and URL: selectors, before it looks at the selector.
// Something missing and something hidden get the same answer, byte for
// byte, and no answer repeats the request.
package gopherview

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/access"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/gophersite"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/gopher"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// MaxResults is the most hits a Gopher search shows, best first, in one
// menu: no selector ever holds a reader's search words, so there are no
// later pages.
const MaxResults = 50

// bug ends the text of an error that only a bug in Pisati can cause.
const bug = "which is a bug in Pisati"

// Deps is what New builds a Handler from: the web's use cases, which it
// reads through as a stranger; where its items are fetched from and who
// answers for them; the site's web address and mode; how many searches
// may run at once; what to call each time a search is refused for
// that; and where to log a request it cannot answer.
type Deps struct {
	Reading  *app.Reading
	Search   *app.Search
	Lists    *app.GopherLists
	Blogs    *app.Blogs
	Settings *app.Settings
	Origin   gophersite.Origin
	// Base is the site's web address: an http or https origin, whose path
	// is left out.
	Base *url.URL
	Mode site.Mode
	// MaxSearches is the most searches that run at once. A search over
	// it is refused at once, and never waits.
	MaxSearches int
	// Busy is called each time a search is refused for MaxSearches.
	Busy func()
	Log  *slog.Logger
}

// Handler answers Gopher requests, as gopherserver.Handler. It is safe
// for concurrent use.
type Handler struct {
	reading  *app.Reading
	search   *app.Search
	lists    *app.GopherLists
	blogs    *app.Blogs
	settings *app.Settings
	origin   gophersite.Origin
	base     url.URL
	mode     site.Mode
	// searches holds one token for each search running: a search that
	// finds it full is refused.
	searches chan struct{}
	busy     func()
	log      *slog.Logger
	lang     msg.Lang
	// onLayout, nil but in tests, runs each time a post is laid out as
	// text.
	onLayout func()
}

// New returns the Handler d describes, or an error naming each of d's
// fields that is missing or out of range.
func New(d Deps) (*Handler, error) {
	var errs []error
	for _, made := range []func() error{d.Reading.Made, d.Search.Made, d.Lists.Made, d.Blogs.Made, d.Settings.Made} {
		if err := made(); err != nil {
			errs = append(errs, err)
		}
	}
	if d.Origin.Host == "" || d.Origin.Port < 1 || d.Origin.Port > 65535 || d.Origin.Contact == "" {
		errs = append(errs, errors.New("gopherview.New was given no host, port or contact to name in its items, "+bug))
	}
	var base url.URL
	if d.Base != nil {
		base = url.URL{Scheme: d.Base.Scheme, Host: d.Base.Host}
	}
	if _, ok := gophersite.WebLinkTo(&base); !ok {
		errs = append(errs, errors.New("gopherview.New was given no http or https address for the site, "+bug))
	}
	switch d.Mode {
	case site.ModeMulti, site.ModeSingle:
	default:
		errs = append(errs, errors.New("gopherview.New was given a site mode that is none of site's modes, "+bug))
	}
	if d.MaxSearches < 1 {
		errs = append(errs, fmt.Errorf("gopherview.New was given %d searches at once, and needs at least 1, %s",
			d.MaxSearches, bug))
	}
	if d.Busy == nil {
		errs = append(errs, errors.New("gopherview.New was given nothing to call when a search is refused, "+bug))
	}
	if d.Log == nil {
		errs = append(errs, errors.New("gopherview.New was given no logger, "+bug))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &Handler{
		reading: d.Reading, search: d.Search, lists: d.Lists, blogs: d.Blogs, settings: d.Settings, origin: d.Origin,
		base: base, mode: d.Mode, searches: make(chan struct{}, d.MaxSearches), busy: d.Busy, log: d.Log,
		lang: msg.English,
	}, nil
}

// stranger is who every Gopher request asks as: nobody is more than a
// stranger over Gopher.
func stranger() app.Asking {
	return app.Asking{Who: access.Stranger{}, Via: app.SurfaceGopher}
}

// ServeGopher answers r. Every error becomes the Failure that answers
// it; a fault of the server's own is logged, without the request.
func (h *Handler) ServeGopher(ctx context.Context, r gopher.Request) gopher.Answer {
	a, err := h.answer(ctx, r)
	if err != nil {
		return h.failure(ctx, err)
	}
	return a
}

// siteFacts are the site's settings, and when they last changed, as one
// request read them.
type siteFacts struct {
	set     site.Settings
	changed time.Time
}

// answer returns the answer to r, or the error that answers it.
func (h *Handler) answer(ctx context.Context, r gopher.Request) (gopher.Answer, error) {
	set, changed, err := h.settings.SiteChanged(ctx)
	if err != nil {
		return nil, err
	}
	facts := siteFacts{set: set, changed: changed}
	place, ok := gophersite.ParseSelector(h.mode, blog.Name{}, r.Selector)
	if !fixed(place) {
		if set.MembersOnly == site.On {
			return nil, app.ErrSignInNeeded
		}
		if h.mode == site.ModeSingle {
			own, _, err := h.blogs.Single(ctx)
			if err != nil {
				return nil, err
			}
			place, ok = gophersite.ParseSelector(h.mode, own, r.Selector)
		}
	}
	if !ok {
		return nil, &app.NotFoundError{}
	}
	switch p := place.(type) {
	case gophersite.CapsFile:
		return h.caps(r.Ask, set)
	case gophersite.WebLink:
		return h.webLinkPage(r.Ask, p)
	case gophersite.Top:
		return h.top(ctx, r.Ask, p, facts)
	case gophersite.Tags:
		return h.tags(ctx, r.Ask, p)
	case gophersite.Web:
		return h.web(ctx, r, p.Address, facts)
	}
	return nil, fmt.Errorf("gophersite.ParseSelector gave the place %T, which gopherview does not know, %s", place, bug)
}

// caps answers ask with caps.txt: on a site for members only, without
// the site's name and description.
func (h *Handler) caps(ask gopher.Ask, set site.Settings) (gopher.Answer, error) {
	name, desc := set.Name.String(), set.Description.String()
	if set.MembersOnly == site.On {
		name, desc = "", ""
	}
	return fileAnswer(ask, gopher.Text{Body: gophersite.Caps(name, desc)})
}

// webLinkPage answers ask with the page that leads to l on the web.
func (h *Handler) webLinkPage(ask gopher.Ask, l gophersite.WebLink) (gopher.Answer, error) {
	return fileAnswer(ask, gopher.Document{Body: gophersite.WebLinkPage(l, gophersite.WebLinkText{
		Title: msg.GopherWebLinkTitle(h.lang), Lead: msg.GopherWebLinkLead(h.lang),
	})})
}

// fixed reports whether p is caps.txt or a web link, which answer on
// every site, before any blog's address is looked at.
func fixed(p gophersite.Place) bool {
	_, caps := p.(gophersite.CapsFile)
	_, link := p.(gophersite.WebLink)
	return caps || link
}

// web returns the answer to r for the place with the web address a.
// The addresses the web alone serves, such as feeds and the reader, are
// not found.
func (h *Handler) web(ctx context.Context, r gopher.Request, a address.Address, facts siteFacts) (gopher.Answer,
	error,
) {
	switch a := a.(type) {
	case address.BlogHome:
		return h.home(ctx, r.Ask, a)
	case address.Tag:
		return h.tag(ctx, r.Ask, a)
	case address.Archive:
		return h.archive(ctx, r.Ask, a)
	case address.Post:
		return h.post(ctx, r.Ask, a)
	case address.BlogSearch:
		return h.searchBlog(ctx, r, a, facts)
	case address.ReaderSearch:
		return h.searchSite(ctx, r, a, facts)
	case address.Root, address.BlogFeed, address.Unlock, address.Reader, address.ReaderFeed, address.Sitemap,
		address.Robots, address.Redirect:
		return nil, &app.NotFoundError{}
	}
	return nil, fmt.Errorf("gophersite gave the web address %T, which gopherview does not know, %s", a, bug)
}

// webURL returns the web address of a, on the site.
func (h *Handler) webURL(a address.Address) (*url.URL, error) {
	ref, err := url.Parse(address.Path(h.mode, a))
	if err != nil {
		return nil, fmt.Errorf("address.Path wrote a path that does not parse, %s: %w", bug, err)
	}
	return h.base.ResolveReference(ref), nil
}

// RequestKind is what a request asks for, as the metrics count it: a
// closed set. The zero RequestKind is unspecified.
type RequestKind uint8

// The kinds of request.
const (
	// KindMenu is a menu: the top menu, a blog's, its tags, a tag or its
	// archive.
	KindMenu RequestKind = iota + 1
	// KindPost is a post or a page, or a post's old address.
	KindPost
	// KindSearch is a blog's search, or the site's.
	KindSearch
	// KindAttributes is a Gopher+ request for attributes, of an item or
	// of a menu's every item.
	KindAttributes
	// KindFixed is caps.txt or a URL: selector.
	KindFixed
	// KindUnknown is a selector that names nothing Gopher serves.
	KindUnknown
)

// String returns k as the metrics name it: menu, post, search,
// attributes, fixed or unknown; "" for any other value.
func (k RequestKind) String() string {
	switch k {
	case KindMenu:
		return "menu"
	case KindPost:
		return "post"
	case KindSearch:
		return "search"
	case KindAttributes:
		return "attributes"
	case KindFixed:
		return "fixed"
	case KindUnknown:
		return "unknown"
	}
	return ""
}

// kindBlog stands for the site's one blog in single mode when a request
// is classified: the kind of a selector does not depend on the blog's
// name, and Kind reads no database to learn it.
const kindBlog = "kind"

// Kind returns the kind of r on a site in mode m, from its selector and
// what it asks for alone, reading nothing: so a request for a blog that
// does not exist, or that Gopher does not serve, is the kind of request
// it would be if it did. A request for attributes is KindAttributes
// whatever its selector names.
func Kind(m site.Mode, r gopher.Request) RequestKind {
	switch r.Ask.(type) {
	case gopher.ItemAttributes, gopher.AllAttributes:
		return KindAttributes
	case gopher.Plain, gopher.Fetch, nil:
	}
	own, err := blog.ParseName(kindBlog)
	if err != nil || m != site.ModeSingle {
		own = blog.Name{}
	}
	place, ok := gophersite.ParseSelector(m, own, r.Selector)
	if !ok {
		return KindUnknown
	}
	switch p := place.(type) {
	case gophersite.CapsFile, gophersite.WebLink:
		return KindFixed
	case gophersite.Top, gophersite.Tags:
		return KindMenu
	case gophersite.Web:
		return webKind(p.Address)
	}
	return KindUnknown
}

// webKind returns the kind of a request for the web address a.
func webKind(a address.Address) RequestKind {
	switch a.(type) {
	case address.BlogHome, address.Tag, address.Archive:
		return KindMenu
	case address.Post:
		return KindPost
	case address.BlogSearch, address.ReaderSearch:
		return KindSearch
	case address.Root, address.BlogFeed, address.Unlock, address.Reader, address.ReaderFeed, address.Sitemap,
		address.Robots, address.Redirect:
	}
	return KindUnknown
}
