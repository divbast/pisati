// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"net/http"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/access"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// landingView is what the landing page shows: the site's name and
// description, whether it offers to sign in and to sign up, and the
// reader's address, "" while the reader is off.
type landingView struct {
	name, description string
	signIn, signUp    bool
	reader            string
}

// readerView is what a page of the reader shows: its heading, the
// address of the search it offers, its entries and its paging.
type readerView struct {
	heading, search string
	entries         []readerEntryView
	paging          pagingView
}

// readerEntryView is a post in the reader: its title and address, its
// blog's title and address, its writer's line, "" outside Chorus, its
// date as shown and as RFC 3339 gives it, its summary, and its language
// and direction.
type readerEntryView struct {
	title, href, blogTitle, blogHref string
	by, date, datetime, summary      string
	lang, dir                        string
}

// chorusOn reports whether the site is in Chorus: multi mode, with the
// switch on.
func (s *Site) chorusOn(r *http.Request) bool {
	return s.mode == site.ModeMulti && s.siteSettings(r).Chorus == site.On
}

// markAllowed marks the response to r by what the read rule allowed: no
// shared cache keeps it unless the rule says one may, and no search
// engine indexes it when the rule says to hide it.
func markAllowed(r *http.Request, a access.Allowed) {
	switch {
	case a.Cache != access.CacheShared:
		markPrivate(r)
	case a.Robots == access.RobotsHide:
		markHidden(r)
	}
}

// home serves the site's landing page, in multi mode with Chorus off, or
// the site's front page in single mode before the owner has a blog. On a
// members-only site a visitor with no session is sent to sign in. To a
// visitor with no session it is a reading page, which any cache may keep,
// last changed when the site's settings, whose name and description it
// shows, last changed, or when this Pisati started, if later. A session's
// is the site's layout, which offers to sign out.
func (s *Site) home(w http.ResponseWriter, r *http.Request) {
	l := msg.English
	set, changed, err := s.siteSettingsRead(r)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	switch d := access.ReadSite(set, s.asker(r)).(type) {
	case access.SignIn:
		s.redirectToSignIn(w, r)
		return
	case access.Allowed:
		markAllowed(r, d)
	case access.Missing, access.Password:
		s.serverError(w, r, errors.New("access.ReadSite answered neither SignIn nor Allowed, which is a bug in Pisati"))
		return
	}
	accounts, err := s.settings.Get(r.Context())
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	_, signedIn := SessionFrom(r.Context())
	v := landingView{
		name: set.Name.String(), description: set.Description.String(),
		signIn: !signedIn, signUp: !signedIn && site.SignUpOpen(s.mode, accounts.Signup) != account.SignupClosed,
	}
	if set.Reader == site.On && s.mode == site.ModeMulti {
		v.reader = address.Path(s.mode, address.Reader{})
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which renderReading passes; contextcheck reads the closures they are built from as functions that drop it
	content := landing(l, v)
	if signedIn {
		p := s.page(r, "")
		s.renderPage(w, r, http.StatusOK, p, content)
		return
	}
	p := s.readingPage(r, "")
	s.renderReading(w, r, p, content, latest(s.started, changed))
}

// readerAddress serves the reader's address a, /read and its pages. In
// Chorus the reader's first page is the site's root, to which /read
// answers 303, once the read rule has let the visitor in, so that no
// address answers a visitor with no session differently.
func (s *Site) readerAddress(w http.ResponseWriter, r *http.Request, a address.Reader) {
	set, _, err := s.siteSettingsRead(r)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if set.Chorus == site.On && a.Tag == (address.TagKey{}) && a.Page.Number() == 1 {
		if _, ok := access.ReadSite(set, s.asker(r)).(access.SignIn); ok {
			s.redirectToSignIn(w, r)
			return
		}
		redirectTo(w, address.Path(s.mode, address.Root{}))
		return
	}
	s.readerPage(w, r, a)
}

// readerPage serves the reader's page a: in readingLayout, its policy
// Pisati's own, with no script, which draws no writer's HTML or CSS.
// Its canonical address is the site's root for the first page in Chorus.
// It is last changed at the page's Modified, and no cache keeps it unless
// the read rule said a shared cache may.
func (s *Site) readerPage(w http.ResponseWriter, r *http.Request, a address.Reader) {
	pg, err := s.reader.Page(r.Context(), s.asker(r), a.Tag, a.Page)
	if err != nil {
		s.readingFailed(w, r, err)
		return
	}
	markAllowed(r, pg.Allowed)
	l := msg.English
	chorus := pg.Site.Chorus == site.On
	// at is the address of the page p of this list, the root for its
	// first page in Chorus.
	at := func(p address.PageNumber) string {
		next := address.Reader{Tag: a.Tag, Page: p}
		if chorus && next == (address.Reader{}) {
			return address.Path(s.mode, address.Root{})
		}
		return address.Path(s.mode, next)
	}
	heading := msg.ReaderTitle(l)
	if pg.Tag != (address.TagKey{}) {
		heading = msg.ReaderTagHeading(l, pg.Written)
	}
	v := readerView{
		heading: heading, search: address.Path(s.mode, address.ReaderSearch{}),
		paging: pagingOf(a.Page, pg.Older, blog.FormatBlog, at),
	}
	for _, e := range pg.Entries {
		ev := s.readerEntryView(e)
		if chorus {
			ev.by = msg.ReaderBy(l, e.Writer.String())
		}
		v.entries = append(v.entries, ev)
	}
	title := heading
	if n := a.Page.Number(); n > 1 {
		title = msg.PageTitle(l, msg.PageNumber(l, n), heading)
	}
	p := s.readingPage(r, title)
	var self address.Address = a
	if chorus && a == (address.Reader{}) {
		self = address.Root{}
	}
	p.meta = s.readerMeta(pg, self)
	//nolint:contextcheck // templ's generated components take their context from Render, which renderReading passes; contextcheck reads the closures they are built from as functions that drop it
	content := readerPage(l, v)
	s.renderReading(w, r, p, content, pg.Modified)
}

// readerEntryView returns e as the reader shows it, with no writer's
// line, which only Chorus adds.
func (s *Site) readerEntryView(e app.ReaderEntry) readerEntryView {
	l := msg.English
	v := readerEntryView{
		title: e.Title, href: address.Path(s.mode, address.Post{Blog: e.Blog, Slug: e.Slug}),
		blogTitle: e.BlogTitle, blogHref: address.Path(s.mode, address.BlogHome{Blog: e.Blog}),
		date: msg.DateTimeIn(l, e.FirstPublic), datetime: e.FirstPublic.Format(time.RFC3339),
		summary: e.Summary, lang: e.Lang, dir: e.Dir.String(),
	}
	return v
}

// readerMeta returns the meta of a page of the reader at self: its
// canonical address, the reader's two feeds, and the site's name and
// description as its card.
func (s *Site) readerMeta(pg app.ReaderPage, self address.Address) pageMeta {
	l := msg.English
	name, desc := pg.Site.Name.String(), pg.Site.Description.String()
	feed := msg.ReaderFeedTitle(l, name)
	m := pageMeta{canonical: s.absolute(self), description: desc}
	m.feeds = []feedLink{
		{title: msg.FeedLinkAtom(l, feed), href: s.absolute(address.ReaderFeed{Format: address.FeedAtom}), mime: atomType},
		{title: msg.FeedLinkRSS(l, feed), href: s.absolute(address.ReaderFeed{Format: address.FeedRSS}), mime: rssType},
	}
	m.card = previewCard{kind: cardWebsite, title: name, description: desc, url: m.canonical}
	return m
}
