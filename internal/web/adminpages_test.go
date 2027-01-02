// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	sitecfg "github.com/pisati-platform/pisati/internal/core/site"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// TestPageConflictShowsBoth: a site page saves from the version the form
// holds; a form that holds an older one comes back as a conflict, with the
// text that was saved and the text that was typed, both, and saves
// nothing; the pages are there for a multi-user site alone, and a name that
// is none is not found.
func TestPageConflictShowsBoth(t *testing.T) {
	t.Parallel()

	l := msg.English
	p := newPisati(t, options{})
	olive := p.signIn(p.account("olive", account.RoleOwner), auth.MethodPasskey, firefoxOnMac)

	_, doc := p.page("/admin/pages/about", http.StatusOK, olive)
	if !strings.Contains(text(doc), msg.AdminPageHint(l, "/about")) {
		t.Errorf("the editor does not say %q:\n%s", msg.AdminPageHint(l, "/about"), text(doc))
	}
	wantRedirect(t, p.adminPost("/admin/pages/about", "/admin/pages/about",
		url.Values{"text": {"First words."}, "version": {"0"}}, olive), "/admin/pages/about?done=page", "a first save")

	w := p.adminPost("/admin/pages/about", "/admin/pages/about", url.Values{"text": {"Mine."}, "version": {"0"}}, olive)
	if w.Code != http.StatusConflict {
		t.Fatalf("a save from an old version = %d, want 409", w.Code)
	}
	doc = parse(t, w)
	if !strings.Contains(text(doc), msg.AdminPageConflict(l)) {
		t.Errorf("the page does not say %q", msg.AdminPageConflict(l))
	}
	if got := valueOf(t, doc, "their-text"); got != "First words." {
		t.Errorf("their text is %q, want the saved text", got)
	}
	if got := valueOf(t, doc, "text"); got != "Mine." {
		t.Errorf("your text is %q, want what was typed", got)
	}
	if got := p.count(`SELECT count(*) FROM site_pages WHERE markdown = 'First words.'`); got != 1 {
		t.Errorf("the saved page changed")
	}

	if w := p.do(request{target: "/admin/pages/other", cookies: []*http.Cookie{olive}}); w.Code != http.StatusNotFound {
		t.Errorf("a page that is none = %d, want 404", w.Code)
	}
	single := newPisati(t, options{mode: sitecfg.ModeSingle})
	c := single.signIn(single.account("sol", account.RoleOwner), auth.MethodPasskey, firefoxOnMac)
	if w := single.do(request{target: "/admin/pages/about", cookies: []*http.Cookie{c}}); w.Code != http.StatusNotFound {
		t.Errorf("a single-user site's page = %d, want 404", w.Code)
	}
}

// TestSitePageTooLong: a text over the limit is refused, saying the limit,
// and nothing is saved.
func TestSitePageTooLong(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	olive := p.signIn(p.account("olive", account.RoleOwner), auth.MethodPasskey, firefoxOnMac)
	w := p.adminPost("/admin/pages/about", "/admin/pages/about",
		url.Values{"text": {strings.Repeat("a", post.MaxTextBytes+1)}, "version": {"0"}}, olive)
	if w.Code != http.StatusOK {
		t.Fatalf("a text over the limit = %d, want the editor again", w.Code)
	}
	wantAtFault(t, parse(t, w), msg.PostTextTooLong(msg.English), "text")
	if n := p.count(`SELECT count(*) FROM site_pages`); n != 0 {
		t.Errorf("%d pages were saved, want none", n)
	}
}
