// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// The site's pages the panel edits, by their names in the path, and the
// field their text is typed in.
const (
	adminPagesPath = "/admin/pages/about"
	pageAbout      = "about"
	pagePrivacy    = "privacy"
	pageValue      = "page"
)

// adminPageView is what a site page's editor shows: the page, its text as
// the admin typed it or as it is, and the version the text is based on;
// what was wrong with it, "" for nothing; the text another admin saved
// first, when they did; and whether the admin's confirmation lapsed since
// they typed it.
type adminPageView struct {
	which   app.SitePage
	text    string
	version int64
	problem string
	theirs  string
	clash   bool
	// keep is whether the page keeps the text a lapsed confirmation would lose.
	keep  bool
	stale bool
}

// pageNamed returns the page r's path names, or false once it has answered
// 404, for a name that is none of the site's pages.
func (s *Site) pageNamed(w http.ResponseWriter, r *http.Request) (app.SitePage, bool) {
	switch r.PathValue(pageValue) {
	case pageAbout:
		return app.PageAbout, true
	case pagePrivacy:
		return app.PagePrivacy, true
	}
	s.notFound(w, r)
	return 0, false
}

// adminPagePath returns the path of the editor of the page which.
func adminPagePath(which app.SitePage) string { return "/admin/pages/" + which.String() }

// adminSitePage serves the editor of the page the path names, About or
// Privacy: a text area holding its text, empty for a page that does not
// exist, with the version the save is based on.
//
//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
func (s *Site) adminSitePage(w http.ResponseWriter, r *http.Request) {
	which, ok := s.pageNamed(w, r)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	text, err := s.sitePages.Edit(r.Context(), sess, which)
	if err != nil {
		s.adminFailed(w, r, err)
		return
	}
	s.showSitePage(w, r, http.StatusOK, adminPageView{which: which, text: text.Markdown, version: text.Version})
}

// showSitePage answers with status and the editor v describes. A session
// that has not confirmed it is its user lately is sent to confirm it,
// unless v.keep: then the page keeps what v holds, and says so.
func (s *Site) showSitePage(w http.ResponseWriter, r *http.Request, status int, v adminPageView) {
	var o app.Overview
	var ok bool
	if v.keep {
		o, v.stale, ok = s.adminOverviewKeeping(w, r)
	} else {
		o, ok = s.adminOverview(w, r)
	}
	if !ok {
		return
	}
	l := msg.English
	s.renderAdminWith(w, r, status, s.page(r, pageName(l, v.which)), adminPagesPath, o, adminPageContent(l, v))
}

// keepSitePage answers with status and the editor v describes, which keeps
// what v holds when the admin's confirmation lapsed since they typed it.
func (s *Site) keepSitePage(w http.ResponseWriter, r *http.Request, status int, v adminPageView) {
	v.keep = true
	s.showSitePage(w, r, status, v)
}

// pageName returns the name of the page which.
func pageName(l msg.Lang, which app.SitePage) string {
	if which == app.PagePrivacy {
		return msg.AdminPagePrivacy(l)
	}
	return msg.AdminPageAbout(l)
}

// adminSaveSitePage answers the form of the editor: the text it holds is
// saved as the page, based on the version the form holds, through
// app.SitePages.Save by the admin of the session, and the browser goes back
// to the editor, saying so. A page someone else saved since is the editor
// again, 409, with their text and the admin's, the form based on theirs; a
// text that is too long, or that does not draw, and a session that has not
// confirmed it is its user in the last 10 minutes, are the editor again
// with what was typed kept, saying so; nothing is saved. A version that is
// no number is 400.
//
//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
func (s *Site) adminSaveSitePage(w http.ResponseWriter, r *http.Request) {
	which, ok := s.pageNamed(w, r)
	if !ok {
		return
	}
	form, ok := s.readForm(w, r, app.FieldText, versionField)
	if !ok {
		return
	}
	based, err := strconv.ParseInt(form.Get(string(versionField)), 10, 64)
	if err != nil || based < 0 {
		s.WriteError(w, r, &app.InvalidError{Field: versionField, Reason: app.Malformed})
		return
	}
	typed := form.Get(string(app.FieldText))
	v := adminPageView{which: which, text: typed, version: based}
	sess, _ := SessionFrom(r.Context())
	err = s.sitePages.Save(r.Context(), app.ByAdmin{Session: sess}, which, typed, based)
	if err == nil {
		redirectDone(w, adminPagePath(which), donePage)
		return
	}
	if stale, ok := errors.AsType[*app.SitePageStaleError](err); ok {
		v.clash, v.theirs, v.version = true, stale.Theirs.Markdown, stale.Theirs.Version
		s.keepSitePage(w, r, http.StatusConflict, v)
		return
	}
	if inv, ok := errors.AsType[*app.InvalidError](err); ok && inv.Field == app.FieldText {
		v.problem = msg.InvalidReason(msg.English, inv.Reason)
		if inv.Reason == app.TooLong {
			v.problem = msg.PostTextTooLong(msg.English)
		}
		s.keepSitePage(w, r, http.StatusOK, v)
		return
	}
	if _, lapsed := errors.AsType[*app.StepUpRequiredError](err); lapsed {
		s.keepSitePage(w, r, http.StatusOK, v)
		return
	}
	s.adminFailed(w, r, err)
}

// yoursLabel returns the label of the editor's text: the admin's text, when
// someone else's is shown beside it, else the page's name.
func yoursLabel(l msg.Lang, v adminPageView) string {
	if v.clash {
		return msg.AdminPageYours(l)
	}
	return pageName(l, v.which)
}
