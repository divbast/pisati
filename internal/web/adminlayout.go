// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"net/http"
	"net/url"

	"github.com/a-h/templ"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/web/msg"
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
// the blogs and the invites, the search, the federation, the settings, the
// messages, the history and, on a multi-user site, the site's pages.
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
	items = append(items,
		adminNavItem{text: msg.AdminSearchNav(l), href: adminSearchPath},
		adminNavItem{text: msg.AdminNavFederation(l), href: adminFederationPath},
		adminNavItem{text: msg.AdminNavSettings(l), href: adminSettingsPath},
		adminNavItem{text: msg.AdminNavMessages(l), href: adminMessagesPath},
		adminNavItem{text: msg.AdminNavHistory(l), href: adminHistoryPath},
	)
	if multi {
		items = append(items, adminNavItem{text: msg.AdminNavPages(l), href: adminPagesPath})
	}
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

// adminOverviewKeeping returns what the panel's overview counts, as
// adminOverview does, but for a session that has not confirmed it is its
// user in the last 10 minutes, for which it returns the zero Overview and
// stale true: for the pages of long text, which keep what was typed and
// say so, in place of sending the browser to confirm it. It returns ok
// false once it has answered with the use case's other refusals.
func (s *Site) adminOverviewKeeping(w http.ResponseWriter, r *http.Request) (o app.Overview, stale, ok bool) {
	sess, _ := SessionFrom(r.Context())
	o, err := s.panel.Overview(r.Context(), sess)
	if _, lapsed := errors.AsType[*app.StepUpRequiredError](err); lapsed {
		return app.Overview{}, true, true
	}
	if err != nil {
		s.adminFailed(w, r, err)
		return app.Overview{}, false, false
	}
	return o, false, true
}

// staleLink returns the address, from path, of the confirm page that comes
// back to path, a page of the panel.
func staleLink(path string) string {
	return confirmPath + "?" + url.Values{string(nextField): {path}}.Encode()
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
