// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
)

// TestAdminHistoryPage: the history says each change as who did what to what,
// the newest first, with the reason and the values it changed: by an
// admin, naming the blog by a link, and by the command line; and shows 50
// entries a page, with a link to the older ones.
func TestAdminHistoryPage(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	olive := p.signIn(p.account("olive", account.RoleAdmin), auth.MethodPasskey, firefoxOnMac)
	p.writer("harbour", account.RoleUser)
	wantRedirect(t, p.adminPost("/admin/blogs/harbour/standing", "/admin/blogs/harbour",
		url.Values{"standing": {"suspended"}, "reason": {"Spam links"}}, olive), "/admin/blogs/harbour?done=standing", "suspending")
	before := p.settingsOf()["signup-mode"]
	if _, err := p.settings.Apply(t.Context(), app.ByOperator{}, []app.SettingChange{{Name: "signup-mode", Value: "approval"}}); err != nil {
		t.Fatal(err)
	}

	_, doc := p.page("/admin/history", http.StatusOK, olive)
	page := text(doc)
	for _, want := range []string{
		`olive suspended the blog harbour: "Spam links"`,
		`the command line changed signup-mode from "` + before + `" to "approval"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the history does not say %q:\n%s", want, page)
		}
	}
	if strings.Index(page, "the command line") > strings.Index(page, "olive suspended") {
		t.Error("the history does not list the newest change first")
	}
	if len(byAttr(doc, "a", "href", "/admin/blogs/harbour")) != 1 {
		t.Error("the entry does not link to the blog it names")
	}

	have := p.count(`SELECT count(*) FROM admin_history`)
	for range 52 {
		p.exec(`INSERT INTO admin_history (at, by_kind, kind, target_kind, target_name, old_value, new_value)
			VALUES (1, 'operator-cli', 'setting-changed', 'setting', 'reader', 'off', 'on')`)
	}
	_, doc = p.page("/admin/history", http.StatusOK, olive)
	if got := entriesOn(doc); got != app.HistoryShown {
		t.Errorf("the first page shows %d entries, want %d", got, app.HistoryShown)
	}
	older := oldestOn(doc)
	if older == "" {
		t.Fatal("the first page has no link to the older entries")
	}
	_, doc = p.page("/admin/history?before="+older, http.StatusOK, olive)
	if got := entriesOn(doc); got != have+2 {
		t.Errorf("the second page shows %d entries, want the %d that are left", got, have+2)
	}
	if w := p.do(request{target: "/admin/history?before=x", cookies: []*http.Cookie{olive}}); w.Code != http.StatusBadRequest {
		t.Errorf("a page that is none = %d, want 400", w.Code)
	}
}

// entriesOn returns how many entries the history of doc lists.
func entriesOn(doc *html.Node) int {
	lists := byAttr(doc, "ul", "class", "admin-list")
	if len(lists) == 0 {
		return 0
	}
	return len(all(lists[0], "li"))
}

// oldestOn returns the number the first page's link to the older entries
// ends in: the ID of the oldest entry it shows.
func oldestOn(doc *html.Node) string {
	for _, a := range all(doc, "a") {
		if href, _ := attr(a, "href"); strings.HasPrefix(href, "/admin/history?before=") {
			return strings.TrimPrefix(href, "/admin/history?before=")
		}
	}
	return ""
}
