// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"context"
	"errors"
	"net/http"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/telemetry"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// The paths of the site's own pages.
const (
	aboutPath   = "/about"
	privacyPath = "/privacy"
)

// footerLink is a link in the footer of the site's own pages: what it
// shows and where it goes.
type footerLink struct{ text, href string }

// sitePageAt returns the page the path names, and true, on a site in
// multi mode; no page on a site in single mode, whose root holds the one
// blog's own addresses.
func sitePageAt(m site.Mode, path string) (app.SitePage, bool) {
	if m != site.ModeMulti {
		return 0, false
	}
	switch path {
	case aboutPath:
		return app.PageAbout, true
	case privacyPath:
		return app.PagePrivacy, true
	}
	return 0, false
}

// footerLinks returns the links of the footer of the site's own pages for
// the answer to r: one to each of the About and Privacy pages that
// exists. Pages that cannot be read are logged, and the footer shows no
// link, on an answer no cache keeps (markPrivate).
func (s *Site) footerLinks(r *http.Request) []footerLink {
	about, privacy, err := s.sitePages.Linked(r.Context())
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			s.log.ErrorContext(r.Context(), "the site's pages could not be looked up, so the footer links to none", "error", err)
		}
		markPrivate(r)
		return nil
	}
	l := msg.English
	var links []footerLink
	if about {
		links = append(links, footerLink{text: msg.SitePageAbout(l), href: aboutPath})
	}
	if privacy {
		links = append(links, footerLink{text: msg.SitePagePrivacy(l), href: privacyPath})
	}
	return links
}

// servedSitePage serves r with the About or Privacy page its path names,
// and says whether it did: false for any other path, and for a page with no
// text, which is answered as every address that is not a page, so that
// nothing tells whether it exists but the footer's link. The page is drawn
// as a user's post is, and anyone may read it, a visitor with no session
// of a members-only site too; its policies are those the post's render
// needs (widenForAll).
func (s *Site) servedSitePage(w http.ResponseWriter, r *http.Request) bool {
	which, ok := sitePageAt(s.mode, r.URL.Path)
	if !ok {
		return false
	}
	page, found, err := s.sitePages.Public(r.Context(), which)
	if err != nil {
		telemetry.RecordRouteAs(r, r.URL.Path)
		s.serverError(w, r, err)
		return true
	}
	if !found {
		return false
	}
	telemetry.RecordRouteAs(r, r.URL.Path)
	l := msg.English
	title := msg.SitePageAbout(l)
	if which == app.PagePrivacy {
		title = msg.SitePagePrivacy(l)
	}
	err = widenForAll(r, shownTexts{renders: []app.PostRender{{
		Trust: render.TrustOf(account.RoleUser), Styles: page.NeedsStyles, Frames: page.FrameOrigins,
		Media: page.MediaOrigins,
	}}})
	if err != nil {
		s.serverError(w, r, err)
		return true
	}
	_, changed := s.siteSettingsChanged(r)
	p := s.readingPage(r, title)
	//nolint:contextcheck // templ's generated components take their context from Render, which renderReading passes; contextcheck reads the closures they are built from as functions that drop it
	s.renderReading(w, r, p, sitePageContent(title, page.HTML), latest(s.started, changed, page.Updated))
	return true
}
