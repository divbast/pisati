// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
)

// TestCachePolicy holds each row of the caching table to a response of
// the site's: what a shared cache may keep, and for whom.
func TestCachePolicy(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	live := p.sessions
	signedIn := []*http.Cookie{p.signIn(p.account("uma", account.RoleUser), auth.MethodPasskey, firefoxOnMac)}
	stale := []*http.Cookie{requestCookie(live.CookieName(), unknownValue(t))}
	staticFile := "/static/" + script

	tests := []struct {
		name   string
		req    request
		status int
		want   string
		// cleared is whether the response clears the stale session cookie.
		cleared bool
	}{
		// A signed-out visitor's pages, and every 404, may be kept by any
		// cache for 5 minutes, apart for each set of cookies.
		{name: "the home page", req: request{target: "/"}, status: http.StatusOK, want: publicPage},
		{name: "HEAD of a page", req: request{method: http.MethodHead, target: "/"}, status: http.StatusOK, want: publicPage},
		{name: "a page not found", req: request{target: "/no/such/page"}, status: http.StatusNotFound, want: publicPage},
		{name: "a static file not found", req: request{target: "/static/assets/gone-0000.js"}, status: http.StatusNotFound, want: publicPage},

		// The build's files keep their own caching, for every visitor.
		{name: "a static file", req: request{target: staticFile}, status: http.StatusOK, want: immutable},
		{name: "a static file, signed in", req: request{target: staticFile, cookies: signedIn}, status: http.StatusOK, want: immutable},

		// The sign-in's pages, whose answers depend on the site's settings
		// and the browser's flow, are kept by no cache, signed out too.
		{name: "the sign-in page", req: request{target: "/login"}, status: http.StatusOK, want: noStore},
		{name: "HEAD of the sign-in page", req: request{method: http.MethodHead, target: "/login"}, status: http.StatusOK, want: noStore},
		{name: "the second step without a flow", req: request{target: "/login/code"}, status: http.StatusSeeOther, want: noStore},

		// A signed-in visitor's answers are theirs alone.
		{name: "a page, signed in", req: request{target: "/", cookies: signedIn}, status: http.StatusOK, want: noStore},
		{name: "a 404, signed in", req: request{target: "/no/such/page", cookies: signedIn}, status: http.StatusNotFound, want: noStore},

		// An answer that sets or clears a cookie is never kept, even one
		// that would otherwise be public or immutable.
		{name: "a page clearing a stale session", req: request{target: "/", cookies: stale}, status: http.StatusOK, want: noStore, cleared: true},
		{name: "a 404 clearing a stale session", req: request{target: "/no/such/page", cookies: stale}, status: http.StatusNotFound, want: noStore, cleared: true},
		{name: "a static file clearing a stale session", req: request{target: staticFile, cookies: stale}, status: http.StatusOK, want: noStore, cleared: true},
		{name: "the theme switch", req: request{method: http.MethodPost, target: "/_/theme", body: "theme=dark&next=%2F"}, status: http.StatusSeeOther, want: noStore},

		// Every other status.
		{name: "a 303 setting no cookie", req: request{method: http.MethodPost, target: "/_/theme", body: "theme=x&next=%2F"}, status: http.StatusSeeOther, want: noStore},
		{name: "the mux's 307", req: request{target: "//login"}, status: http.StatusTemporaryRedirect, want: noStore},
		{name: "a 204", req: chromeUpload(chromeReports), status: http.StatusNoContent, want: noStore},
		{name: "a 400", req: request{method: http.MethodPost, target: "/_/theme", body: "next=%zz"}, status: http.StatusBadRequest, want: noStore},
		{name: "the mux's 405", req: request{method: http.MethodPost, target: "/no/such/page"}, status: http.StatusMethodNotAllowed, want: noStore},
		{name: "a 413", req: request{target: "/", body: "x", length: 1}, status: http.StatusRequestEntityTooLarge, want: noStore},
		{
			name: "a 416", req: request{target: staticFile, header: map[string]string{"Range": "bytes=100000-"}},
			status: http.StatusRequestedRangeNotSatisfiable, want: noStore,
		},
		{name: "a wrong sign-in", req: request{method: http.MethodPost, target: "/login", body: "username=a&password=b"}, status: http.StatusOK, want: noStore},
	}
	for _, tt := range tests {
		w := p.do(tt.req)
		if w.Code != tt.status {
			t.Errorf("%s: %d, want %d", tt.name, w.Code, tt.status)
			continue
		}
		wantCache(t, w, tt.want, tt.name)
		cleared := false
		for _, c := range w.Header().Values("Set-Cookie") {
			cleared = cleared || strings.HasPrefix(c, live.CookieName()+"=;")
		}
		if cleared != tt.cleared {
			t.Errorf("%s: the stale session cookie cleared: %t, want %t", tt.name, cleared, tt.cleared)
		}
		if tt.want == noStore && strings.Contains(strings.Join(w.Header().Values("Vary"), ","), "Cookie") {
			t.Errorf("%s: Vary: Cookie on an answer no cache keeps", tt.name)
		}
	}
}

// TestCachePolicyKeepsOnlyTheStaticFilesOwn holds the policy to its table
// whatever Cache-Control a response already carries when its header is
// written: only the build's files keep their own. Every other route's
// handler is, to the policy, like this middleware, which sets one before
// the site runs.
func TestCachePolicyKeepsOnlyTheStaticFilesOwn(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	signedIn := []*http.Cookie{p.signIn(p.account("uma", account.RoleUser), auth.MethodPasskey, firefoxOnMac)}
	site := p.h
	p.h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=86400")
		site.ServeHTTP(w, r)
	})

	for _, tt := range []struct {
		name string
		req  request
		want string
	}{
		{name: "a page, signed in", req: request{target: "/", cookies: signedIn}, want: noStore},
		{name: "a page, signed out", req: request{target: "/"}, want: publicPage},
		{name: "a 404, signed out", req: request{target: "/no/such/page"}, want: publicPage},
		{name: "the theme switch", req: request{method: http.MethodPost, target: "/_/theme", body: "theme=dark&next=%2F"}, want: noStore},
		{name: "a static file", req: request{target: "/static/" + script}, want: immutable},
		{name: "a static file, signed in", req: request{target: "/static/" + script, cookies: signedIn}, want: immutable},
		// The static handler sets no Cache-Control of its own on a miss, so
		// what was there before it ran is not its to keep.
		{name: "a static file not found", req: request{target: "/static/assets/gone-0000.js"}, want: publicPage},
		{name: "a static file not found, signed in", req: request{target: "/static/assets/gone-0000.js", cookies: signedIn}, want: noStore},
		{name: "a static file's range not satisfiable", req: request{target: "/static/" + script, header: map[string]string{"Range": "bytes=100000-"}}, want: noStore},
	} {
		wantCache(t, p.do(tt.req), tt.want, tt.name)
	}
}

// TestRobotsTag holds the pages no search engine should keep to
// X-Robots-Tag: noindex, nofollow: every response to a signed-in visitor,
// and every page its route marks as holding a token or a flow, signed out
// too. Public pages carry none.
func TestRobotsTag(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	signedIn := []*http.Cookie{p.signIn(p.account("uma", account.RoleUser), auth.MethodPasskey, firefoxOnMac)}
	_, _, link := p.created(t, "ursa")
	_, invite := p.operatorInvite(1)

	tests := []struct {
		name string
		req  request
		want string
	}{
		{name: "the home page, signed out", req: request{target: "/"}},
		{name: "a page not found, signed out", req: request{target: "/no/such/page"}},
		{name: "the sign-in page", req: request{target: "/login"}, want: "noindex, nofollow"},
		{name: "the second step without a flow", req: request{target: "/login/code"}, want: "noindex, nofollow"},
		{name: "the home page, signed in", req: request{target: "/", cookies: signedIn}, want: "noindex, nofollow"},
		{name: "the account page, signed in", req: request{target: "/account", cookies: signedIn}, want: "noindex, nofollow"},
		{name: "a 404, signed in", req: request{target: "/no/such/page", cookies: signedIn}, want: "noindex, nofollow"},
		{name: "a one-time link's page", req: request{target: link}, want: "noindex, nofollow"},
		{name: "a one-time link that does not work", req: request{target: "/link/" + aToken}, want: "noindex, nofollow"},
		{name: "the setup page", req: request{target: "/setup"}, want: "noindex, nofollow"},
		{name: "the sign-up page", req: request{target: "/signup"}, want: "noindex, nofollow"},
		{name: "an invite's page", req: request{target: "/invite/" + invite.Reveal()}, want: "noindex, nofollow"},
		{name: "an invite that does not work", req: request{target: "/invite/" + aToken}, want: "noindex, nofollow"},
		{name: "the invites page", req: request{target: "/account/invites", cookies: signedIn}, want: "noindex, nofollow"},
	}
	for _, tt := range tests {
		w := p.do(tt.req)
		if got := w.Header().Get("X-Robots-Tag"); got != tt.want {
			t.Errorf("%s: X-Robots-Tag %q, want %q", tt.name, got, tt.want)
		}
	}
}
