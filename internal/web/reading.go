// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/a-h/templ"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/access"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/federation"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/embed"
	"github.com/pisati-platform/pisati/internal/indieweb"
	"github.com/pisati-platform/pisati/internal/telemetry"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// busyRetrySeconds is how long the page that answers a request whose
// posts are still being drawn asks the reader to wait: Retry-After, in
// seconds.
const busyRetrySeconds = 5

// The media types of a blog's two feeds, as their links name them.
const (
	atomType = "application/atom+xml"
	rssType  = "application/rss+xml"
)

// reading serves every reading address, GET / and GET /{$}: it reads the
// path as address.Parse does, in the site's mode, with the one blog's
// name in single mode, tells telemetry the address's own pattern, never
// the path, and serves the address's page. A path that is no address is
// the 404 page.
//
// On a site with many accounts, /about and /privacy are the site's own
// pages once they have text (servedSitePage); without, they are
// addresses like any other.
//
// In single mode before the owner has a blog, the site's root is the
// site's own front page, as in multi mode, and every other path is
// missing.
func (s *Site) reading(w http.ResponseWriter, r *http.Request) {
	if s.servedSitePage(w, r) {
		return
	}
	var own blog.Name
	if s.mode == site.ModeSingle {
		name, ok, err := s.blogs.Single(r.Context())
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		if !ok && r.URL.Path == "/" {
			s.home(w, r)
			return
		}
		own = name
	}
	a, ok := address.Parse(s.mode, own, r.URL.EscapedPath())
	if !ok {
		s.notFound(w, r)
		return
	}
	telemetry.RecordRouteAs(r, a.Pattern(s.mode))
	s.serveAddress(w, r, a)
}

// serveAddress serves the page of a, the address r's path is.
func (s *Site) serveAddress(w http.ResponseWriter, r *http.Request, a address.Address) {
	switch a := a.(type) {
	case address.Root:
		s.rootPage(w, r)
	case address.Reader:
		s.readerAddress(w, r, a)
	case address.BlogHome:
		s.blogHomePage(w, r, a)
	case address.Post:
		s.blogPost(w, r, a)
	case address.Tag:
		s.blogTagPage(w, r, a)
	case address.Archive:
		s.blogArchivePage(w, r, a)
	case address.Redirect:
		s.redirectToOneForm(w, r, a)
	case address.Unlock:
		s.unlockForm(w, r, a)
	case address.BlogFeed:
		s.blogFeed(w, r, a)
	case address.ReaderFeed:
		s.readerFeed(w, r, a)
	case address.Sitemap:
		s.sitemapFile(w, r, a)
	case address.Robots:
		s.robotsFile(w, r)
	case address.BlogSearch:
		s.searchLimited(w, r, func(w http.ResponseWriter, r *http.Request) { s.blogSearch(w, r, a) })
	case address.ReaderSearch:
		s.searchLimited(w, r, s.readerSearch)
	default:
		s.serverError(w, r, errors.New("address.Parse gave an address web does not know, which is a bug in Pisati"))
	}
}

// rootPage serves the site's root: the reader when the site shows it
// there, and the site's front page otherwise.
func (s *Site) rootPage(w http.ResponseWriter, r *http.Request) {
	if s.chorusOn(r) {
		s.readerPage(w, r, address.Reader{})
		return
	}
	s.home(w, r)
}

// redirectToOneForm answers r, a request for another form of an
// address, with 301 to the address's one form, as Parse gives it. On a
// members-only site a visitor with no session is sent to sign in first,
// as from every other address, so that no address answers them
// differently.
func (s *Site) redirectToOneForm(w http.ResponseWriter, r *http.Request, a address.Redirect) {
	switch access.ReadSite(s.siteSettings(r), s.asker(r)).(type) {
	case access.SignIn:
		s.redirectToSignIn(w, r)
		return
	case access.Allowed:
	case access.Missing, access.Password:
		s.serverError(w, r, errors.New("access.ReadSite decided a blog's answer for the site, which is a bug in Pisati"))
		return
	default:
		s.serverError(w, r, errors.New("access.ReadSite decided what web does not know, which is a bug in Pisati"))
		return
	}
	movedTo(w, address.Path(s.mode, a.To))
}

// asker returns who asks r: the session's asker, a Stranger with none.
func (s *Site) asker(r *http.Request) access.Asker {
	if sess, ok := SessionFrom(r.Context()); ok {
		return sess.Asker()
	}
	return access.Stranger{}
}

// movedTo answers with 301 Moved Permanently to path, a page of the site:
// another form of the address asked for, or a post's address now.
func movedTo(w http.ResponseWriter, path string) {
	w.Header().Set("Location", path)
	w.WriteHeader(http.StatusMovedPermanently)
}

// asking returns who asks r to read the blog named b: the session's
// asker, a Stranger with none, and the unlock of b the browser holds, the
// zero Token for none or one that is not a token.
func (s *Site) asking(r *http.Request, b blog.Name) app.Asking {
	a := app.Asking{Who: s.asker(r)}
	if c, err := r.Cookie(s.unlockCookieName(b)); err == nil {
		if t, ok := auth.ParseToken(c.Value); ok {
			a.Unlock = t
		}
	}
	return a
}

// unlockCookieName returns the name of the cookie that holds a browser's
// unlock of the blog named b: __Host-pisati-unlock-<b> over https, and
// pisati-unlock-<b> over plain http on localhost, where a __Host- cookie
// cannot be set. A blog's name is a cookie name's letters alone.
func (s *Site) unlockCookieName(b blog.Name) string {
	const stem = "pisati-unlock-"
	if s.secure {
		return "__Host-" + stem + b.String()
	}
	return stem + b.String()
}

// readingFailed answers r with what err, a reading use case's outcome
// that is not a page, says: *app.MovedError, 301 to where the page is now;
// app.ErrSignInNeeded, the visitor sent to sign in; *app.LockedError, the
// reader sent to the blog's unlock form, which sends them back once they
// have typed its password; app.ErrRenderBusy, 503 and the page that asks
// them to reload, kept by no cache; and every other error as WriteError
// answers it, *app.NotFoundError with the 404 page.
func (s *Site) readingFailed(w http.ResponseWriter, r *http.Request, err error) {
	if m, ok := errors.AsType[*app.MovedError](err); ok {
		movedTo(w, address.Path(s.mode, m.To))
		return
	}
	if l, ok := errors.AsType[*app.LockedError](err); ok {
		next, ok := parseLocalPath(r.URL.RequestURI())
		if !ok {
			next = localPath{path: address.Path(s.mode, address.BlogHome{Blog: l.Blog})}
		}
		unlock := address.Path(s.mode, address.Unlock{Blog: l.Blog})
		redirectTo(w, unlock+"?"+url.Values{string(nextField): {next.String()}}.Encode())
		return
	}
	switch {
	case errors.Is(err, app.ErrSignInNeeded):
		s.redirectToSignIn(w, r)
	case errors.Is(err, app.ErrRenderBusy):
		l := msg.English
		w.Header().Set("Retry-After", strconv.Itoa(busyRetrySeconds))
		s.problem(w, r, http.StatusServiceUnavailable, msg.BusyTitle(l), msg.BusyBody(l))
	default:
		s.WriteError(w, r, err)
	}
}

// blogHomePage serves a page of a blog's home.
func (s *Site) blogHomePage(w http.ResponseWriter, r *http.Request, a address.BlogHome) {
	s.serveHome(w, r, a, followView{}, http.StatusOK)
}

// serveHome serves a page of a blog's home answered with status, its
// Follow form in the state follow says: the form's own answer shows the
// home again with its problem said first.
func (s *Site) serveHome(w http.ResponseWriter, r *http.Request, a address.BlogHome, follow followView, status int) {
	pg, err := s.read.Home(r.Context(), s.asking(r, a.Blog), a.Blog, a.Page)
	if err != nil {
		s.readingFailed(w, r, err)
		return
	}
	l := msg.English
	f := pg.Frame
	title := f.Blog.Blog.Settings.Title.String()
	if n := a.Page.Number(); n > 1 {
		title = msg.PageTitle(l, msg.PageNumber(l, n), title)
	}
	paging := pagingOf(a.Page, pg.Older, f.Blog.Blog.Settings.Format, func(p address.PageNumber) string {
		return address.Path(s.mode, address.BlogHome{Blog: a.Blog, Page: p})
	})
	view := s.frameViewOf(r, f.Blog, frameHeading)
	view.follow = follow
	//nolint:contextcheck // templ's generated components take their context from Render, which renderReading passes; contextcheck reads the closures they are built from as functions that drop it
	content := blogHome(l, view, s.postViews(f, pg.Posts), paging)
	s.serveBlogPage(w, r, blogPageOf{
		frame: f, address: a, title: title, renders: rendersOf(pg.Posts), meta: s.listMeta(f, a), status: status,
	}, content)
}

// blogTagPage serves a page of a blog's posts with one tag.
func (s *Site) blogTagPage(w http.ResponseWriter, r *http.Request, a address.Tag) {
	pg, err := s.read.Tag(r.Context(), s.asking(r, a.Blog), a.Blog, a.Tag, a.Page)
	if err != nil {
		s.readingFailed(w, r, err)
		return
	}
	l := msg.English
	f := pg.Frame
	heading := msg.TagHeading(l, pg.Written)
	title := msg.PageTitle(l, heading, f.Blog.Blog.Settings.Title.String())
	if n := a.Page.Number(); n > 1 {
		title = msg.PageTitle(l, msg.PageNumber(l, n), title)
	}
	paging := pagingOf(a.Page, pg.Older, f.Blog.Blog.Settings.Format, func(p address.PageNumber) string {
		return address.Path(s.mode, address.Tag{Blog: a.Blog, Tag: a.Tag, Page: p})
	})
	//nolint:contextcheck // templ's generated components take their context from Render, which renderReading passes; contextcheck reads the closures they are built from as functions that drop it
	content := blogTag(l, s.frameViewOf(r, f.Blog, framePlain), heading, s.postViews(f, pg.Posts), paging)
	s.serveBlogPage(w, r, blogPageOf{
		frame: f, address: a, title: title, renders: rendersOf(pg.Posts), meta: s.listMeta(f, a),
	}, content)
}

// blogArchivePage serves a page of a blog's archive.
func (s *Site) blogArchivePage(w http.ResponseWriter, r *http.Request, a address.Archive) {
	pg, err := s.read.Archive(r.Context(), s.asking(r, a.Blog), a.Blog, a.Page)
	if err != nil {
		s.readingFailed(w, r, err)
		return
	}
	l := msg.English
	f := pg.Frame
	title := msg.PageTitle(l, msg.ArchiveHeading(l), f.Blog.Blog.Settings.Title.String())
	if n := a.Page.Number(); n > 1 {
		title = msg.PageTitle(l, msg.PageNumber(l, n), title)
	}
	paging := pagingOf(a.Page, pg.Older, f.Blog.Blog.Settings.Format, func(p address.PageNumber) string {
		return address.Path(s.mode, address.Archive{Blog: a.Blog, Page: p})
	})
	//nolint:contextcheck // templ's generated components take their context from Render, which renderReading passes; contextcheck reads the closures they are built from as functions that drop it
	content := blogArchive(l, s.frameViewOf(r, f.Blog, framePlain), s.archiveViews(a.Blog, pg.Years), paging)
	s.serveBlogPage(w, r, blogPageOf{frame: f, address: a, title: title, meta: s.listMeta(f, a)}, content)
}

// blogPost serves a post's or a page's own page.
func (s *Site) blogPost(w http.ResponseWriter, r *http.Request, a address.Post) {
	pg, err := s.read.Post(r.Context(), s.asking(r, a.Blog), a.Blog, a.Slug)
	if err != nil {
		s.readingFailed(w, r, err)
		return
	}
	l := msg.English
	f, p := pg.Frame, pg.Post
	var nav postNavView
	for _, n := range []struct {
		to   *menuItem
		from app.Neighbour
	}{{&nav.previous, pg.Previous}, {&nav.next, pg.Next}} {
		if n.from == (app.Neighbour{}) {
			continue
		}
		*n.to = titledItem(l, n.from.Title, n.from.Lang, n.from.Dir,
			address.Path(s.mode, address.Post{Blog: a.Blog, Slug: n.from.Slug}))
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which renderReading passes; contextcheck reads the closures they are built from as functions that drop it
	content := blogPostPage(l, s.frameViewOf(r, f.Blog, framePlain), s.postViewOf(f, p, postOwnPage), nav)
	page := blogPageOf{
		frame: f, address: a, title: displayTitle(p), renders: []app.PostRender{p.Render}, signature: signatureOn(p),
		meta: s.postMeta(f, a, p),
	}
	page.ownerLinks = []ownerLink{{text: msg.EditThisPost(l), href: padPath(p.ID)}}
	s.serveBlogPage(w, r, page, content)
}

// rendersOf returns the render of each of posts.
func rendersOf(posts []app.PublicPost) []app.PostRender {
	out := make([]app.PostRender, 0, len(posts))
	for _, p := range posts {
		out = append(out, p.Render)
	}
	return out
}

// blogPageOf is what serveBlogPage serves a blog's page by, beside its
// content: the frame the use case read; the page's address; its title, as
// readingPage takes it; the renders it shows, and whether it shows the
// blog's signature, which its policies follow; its meta, for a public or
// unlisted blog; and the links the blog's owner alone sees, besides the
// posts list's.
type blogPageOf struct {
	frame      app.Frame
	address    address.Address
	title      string
	renders    []app.PostRender
	signature  bool
	meta       pageMeta
	ownerLinks []ownerLink
	// status is the status the page is answered with, 0 for 200, which
	// is served as a document, with its validators.
	status int
}

// serveBlogPage answers r with a blog's page, content, in readingLayout:
// its policies widened for everything it shows together (widenForAll),
// the maths stylesheet when a post draws maths and the blog's CSS file
// linked after Pisati's own, and its meta, rel="me" included, only for a
// public or unlisted blog. No cache keeps it unless the read rule said
// a shared cache may, and no search engine indexes it when the rule says
// to hide it. Its blog's owner sees, outside the frame, the link to the
// blog's posts and the page's own links. It is last changed at the
// frame's Modified.
func (s *Site) serveBlogPage(w http.ResponseWriter, r *http.Request, b blogPageOf, content templ.Component) {
	f := b.frame
	if err := widenForAll(r, shownTexts{blog: f.Blog, renders: b.renders, signature: b.signature}); err != nil {
		s.serverError(w, r, err)
		return
	}
	markAllowed(r, f.Allowed)
	l := msg.English
	p := s.readingPage(r, b.title)
	p.blogPage = true
	for _, rd := range b.renders {
		if rd.Maths {
			p.styles = append(p.styles, s.maths.stylesheet())
			break
		}
	}
	p.styles = append(p.styles, asset{url: blogCSSURL(f.Blog.CSS), integrity: blogCSSIntegrity(f.Blog.CSS)})
	if shownToAll(f) {
		p.meta = b.meta
		for _, link := range p.meta.links {
			w.Header().Add("Link", link.header())
		}
		if u, ok := f.Blog.Blog.Settings.Verification.URL(); ok {
			p.relMe = u
		}
	}
	if s.isOwner(r, f) {
		p.meta.ownerLinks = slices.Concat(b.ownerLinks, []ownerLink{{
			text: msg.OpenPostsList(l), href: "/blogs/" + f.Blog.Blog.PublicID.String(),
		}})
	}
	if b.status != 0 && b.status != http.StatusOK {
		s.renderPage(w, r, b.status, p, content)
		return
	}
	s.renderReading(w, r, p, content, f.Modified)
}

// shownToAll reports whether the blog of f is one anyone with its address
// may read, public or unlisted, whose pages say what they are to feed
// readers, search engines and link previews.
func shownToAll(f app.Frame) bool {
	switch f.Facts.Visibility {
	case blog.VisibilityPublic, blog.VisibilityUnlisted:
		return true
	case blog.VisibilityPassword, blog.VisibilityPrivate:
	}
	return false
}

// isOwner reports whether r comes from the writer of the blog of f, in a
// full session.
func (s *Site) isOwner(r *http.Request, f app.Frame) bool {
	sess, ok := SessionFrom(r.Context())
	if !ok {
		return false
	}
	m, ok := sess.Asker().(access.Member)
	return ok && m.User == f.Facts.Owner
}

// absolute returns the address a, of this site, as an absolute URL.
func (s *Site) absolute(a address.Address) string {
	return s.origin + address.Path(s.mode, a)
}

func discoverable(f app.Frame) bool {
	_, allowed := access.ReadBlog(f.Site, f.Facts, access.Stranger{}).(access.Allowed)
	return allowed
}

// blogMeta returns the meta every page of the blog of f carries, for the
// page at a: its canonical address, and its blog's two feeds while the
// blog has feeds.
func (s *Site) blogMeta(f app.Frame, a address.Address) pageMeta {
	l := msg.English
	b := f.Blog.Blog
	m := pageMeta{canonical: s.absolute(a)}
	if discoverable(f) && f.Site.Apps == site.On {
		m.links = []relLink{
			{rel: "indieauth-metadata", href: s.origin + indieweb.MetadataPath},
			{rel: "authorization_endpoint", href: s.origin + indieweb.AuthorizePath},
			{rel: "token_endpoint", href: s.origin + indieweb.TokenPath},
			{rel: "micropub", href: s.origin + indieweb.MicropubPath},
		}
	}
	if h := f.Blog.Handle; h != "" {
		if addrs, err := federation.NewAddresses(s.origin); err == nil {
			m.alternate = addrs.Actor(b.PublicID)
		}
	}
	if access.HasFeeds(f.Site, f.Facts) {
		title := b.Settings.Title.String()
		m.feeds = []feedLink{
			{title: msg.FeedLinkAtom(l, title), href: s.absolute(address.BlogFeed{Blog: b.Name, Format: address.FeedAtom}), mime: atomType},
			{title: msg.FeedLinkRSS(l, title), href: s.absolute(address.BlogFeed{Blog: b.Name, Format: address.FeedRSS}), mime: rssType},
		}
	}
	return m
}

// listMeta returns the meta of a page of the blog of f that lists its
// posts, at a: blogMeta's, with the blog's title and description as its
// card.
func (s *Site) listMeta(f app.Frame, a address.Address) pageMeta {
	m := s.blogMeta(f, a)
	set := f.Blog.Blog.Settings
	m.description = f.Blog.DescriptionText
	m.card = previewCard{kind: cardWebsite, title: set.Title.String(), description: m.description, url: m.canonical}
	return m
}

// postMeta returns the meta of the post p's own page, of the blog of f,
// at a: blogMeta's, with the post's display title, summary and dates as
// its card.
func (s *Site) postMeta(f app.Frame, a address.Address, p app.PublicPost) pageMeta {
	m := s.blogMeta(f, a)
	if discoverable(f) {
		m.links = append(m.links, relLink{rel: "alternate", mime: "application/json+oembed", href: s.origin + embed.OEmbedPath + "?url=" + url.QueryEscape(m.canonical) + "&format=json"})
	}

	m.creator = f.Blog.Handle
	if p.Object != "" {
		m.alternate = p.Object
	}
	m.description = p.Summary
	m.card = previewCard{
		kind: cardArticle, title: displayTitle(p), description: p.Summary, url: m.canonical,
		published: p.FirstPublic, modified: p.Changed,
	}
	return m
}

// latest returns the latest of times.
func latest(times ...time.Time) time.Time {
	var out time.Time
	for _, t := range times {
		if t.After(out) {
			out = t
		}
	}
	return out
}
