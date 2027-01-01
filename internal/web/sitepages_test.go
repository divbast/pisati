// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	sitecfg "github.com/pisati-platform/pisati/internal/core/site"
)

// savePage saves text as the page which, a page that does not exist yet,
// by the operator.
func (p *pisati) savePage(which app.SitePage, text string) {
	p.t.Helper()
	if err := p.sitePages.Save(p.t.Context(), app.ByOperator{}, which, text, 0); err != nil {
		p.t.Fatalf("Save: %v", err)
	}
}

// TestSitePageMembersOnlyReadable: /about and /privacy show to a visitor
// with no session on a members-only site, drawn as a user's post, with the
// post's policy: frames from its embed hosts alone. A page with no text is
// the 404 page.
func TestSitePageMembersOnlyReadable(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	p.savePage(app.PageAbout, "Hello there\n\n<script>alert(1)</script>\n\n"+
		`<iframe src="https://player.vimeo.com/video/1"></iframe>`+"\n")
	p.changeSite(func(s *sitecfg.Settings) { s.MembersOnly = sitecfg.On })
	w, _ := p.page("/about", http.StatusOK)
	body := w.Body.String()
	if !strings.Contains(body, "Hello there") || !strings.Contains(body, "https://player.vimeo.com/video/1") ||
		strings.Contains(body, "alert(1)") {
		t.Errorf("/about is not the page drawn as a post:\n%s", body)
	}
	csp := w.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "frame-src https://player.vimeo.com") || strings.Contains(csp, "script-src 'self' 'nonce") {
		t.Errorf("/about has the policy %q, want frames from the page's host and no script", csp)
	}
	p.page("/privacy", http.StatusNotFound)
}

// TestFooterLinks: the footer of the site's own pages links to each of the
// pages that exists, and to none that doesn't; a blog's page has none.
func TestFooterLinks(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	p.setBlog(uma, "Uma", nil)
	links := func(target string) (about, privacy bool) {
		w, _ := p.page(target, http.StatusOK)
		body := w.Body.String()
		return strings.Contains(body, `href="/about"`), strings.Contains(body, `href="/privacy"`)
	}
	for _, target := range []string{"/", "/login"} {
		if about, privacy := links(target); about || privacy {
			t.Errorf("%s links to the pages %t, %t before any exists", target, about, privacy)
		}
	}
	p.savePage(app.PageAbout, "About us")
	for _, target := range []string{"/", "/login"} {
		if about, privacy := links(target); !about || privacy {
			t.Errorf("%s links to the pages %t, %t, want the About page alone", target, about, privacy)
		}
	}
	p.savePage(app.PagePrivacy, "Our privacy")
	for target, want := range map[string]bool{"/": true, "/login": true, "/about": true, "/uma/": false} {
		if about, privacy := links(target); (about && privacy) != want || (!want && (about || privacy)) {
			t.Errorf("%s links to the pages %t, %t, want both: %t", target, about, privacy, want)
		}
	}
}
