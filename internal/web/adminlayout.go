// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"net/http"

	"github.com/a-h/templ"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/site"
	"github.com/divbast/pisati/internal/web/msg"
)

// adminNavItem is a link of the panel's nav: its text, where it goes, and
// whether it is the page shown.
type adminNavItem struct {
	text, href string
	current    bool
}

// adminNav returns the panel's nav, as o counts what waits, with here,
// the path of the page shown, marked: the overview, the sign-ups on a
// multi-user site, the reports, then, on a multi-user site, the accounts,
// the blogs and the invites, and the search.
func (s *Site) adminNav(l msg.Lang, o app.Overview, here string) []adminNavItem {
	multi := s.mode == site.ModeMulti
	items := []adminNavItem{{text: msg.AdminOverview(l), href: adminPath}}
	if multi {
		items = append(items, adminNavItem{text: msg.AdminNavSignups(l, o.Signups), href: adminSignupsPath})
	}
	items = append(items, adminNavItem{text: msg.AdminNavReports(l, o.OpenReports), href: adminReportsPath})
	if multi {
		items = append(items,
			adminNavItem{text: msg.AdminAccounts(l), href: adminAccountsPath},
			adminNavItem{text: msg.AdminBlogsHeading(l), href: adminBlogsPath},
			adminNavItem{text: msg.InvitesTitle(l), href: adminInvitesPath},
		)
	}
	items = append(items, adminNavItem{text: msg.AdminSearchNav(l), href: adminSearchPath})
	for i := range items {
		items[i].current = items[i].href == here
	}
	return items
}

// adminOverview returns what the panel's overview counts, as r's session
// reads it, or false once it has answered with the use case's refusal.
func (s *Site) adminOverview(w http.ResponseWriter, r *http.Request) (app.Overview, bool) {
	sess, _ := SessionFrom(r.Context())
	o, err := s.panel.Overview(r.Context(), sess)
	if err != nil {
		s.adminFailed(w, r, err)
		return app.Overview{}, false
	}
	return o, true
}

// renderAdmin answers 200 with a page of the panel, titled title: the
// nav, as o counts what waits, with here marked; the line of the change
// r's query names, if any; then content.
func (s *Site) renderAdmin(w http.ResponseWriter, r *http.Request, title, here string, o app.Overview,
	content templ.Component,
) {
	s.renderAdminWith(w, r, http.StatusOK, s.page(r, title), here, o, content)
}

// renderAdminWith answers with status and the panel's page p, drawn as
// renderAdmin draws it: for a page that links more stylesheets than
// Pisati's own, or is answered with another status.
func (s *Site) renderAdminWith(w http.ResponseWriter, r *http.Request, status int, p page, here string,
	o app.Overview, content templ.Component,
) {
	l := msg.English
	s.renderPage(w, r, status, p, adminShell(l, s.adminNav(l, o, here), doneLine(l, r), content))
}
