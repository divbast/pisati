// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"net/http"
	"net/url"
	"strconv"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// adminHistoryView is what a page of the history shows: its entries, the
// newest first, and the path of the page of older ones, "" for none.
type adminHistoryView struct {
	entries []app.Entry
	older   string
	// links is whether an entry links to the page of the account or blog
	// it names, which a multi-user site has.
	links bool
}

// adminHistoryPage serves a page of the history, app.HistoryShown entries
// at a time, the newest first, each as who did what to what, with when. An
// account or blog an entry names that is there still is linked. A before
// that is none is 400.
func (s *Site) adminHistoryPage(w http.ResponseWriter, r *http.Request) {
	var before int64
	if q := r.URL.Query().Get(string(beforeField)); q != "" {
		var err error
		if before, err = strconv.ParseInt(q, 10, 64); err != nil || before < 1 {
			s.WriteError(w, r, &app.InvalidError{Field: beforeField, Reason: app.Malformed})
			return
		}
	}
	o, ok := s.adminOverview(w, r)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	page, err := s.adminHistory.Page(r.Context(), sess, before)
	if err != nil {
		s.adminFailed(w, r, err)
		return
	}
	v := adminHistoryView{entries: page.Entries, links: s.mode == site.ModeMulti}
	if page.Older != 0 {
		v.older = adminHistoryPath + "?" + url.Values{string(beforeField): {strconv.FormatInt(page.Older, 10)}}.Encode()
	}
	l := msg.English
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.renderAdmin(w, r, msg.AdminNavHistory(l), adminHistoryPath, o, adminHistoryContent(l, v))
}

// historyLink returns the address of the panel's page of what e names, an
// account or a blog that is there still, and "" for anything else.
func historyLink(e app.Entry) string {
	if !e.Target.Exists {
		return ""
	}
	switch e.Target.Kind {
	case app.TargetAccount:
		if u, err := account.ParseUsername(e.Target.Name); err == nil {
			return adminAccountPath(u)
		}
	case app.TargetBlog:
		if n, err := blog.ParseName(e.Target.Name); err == nil {
			return adminBlogPath(n)
		}
	case app.TargetReport, app.TargetSetting, app.TargetServer, app.TargetInvite, app.TargetMessage, app.TargetPage,
		app.TargetSite:
	}
	return ""
}
