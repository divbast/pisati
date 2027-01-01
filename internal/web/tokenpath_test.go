// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/web"
)

// aToken is a value of a token's form: 43 characters of base64url, as a
// link carries one, made of a phrase, so that it is plainly no secret.
var aToken = base64.RawURLEncoding.EncodeToString([]byte("for the token paths tests only!!"))

// underTokenPath reports whether p, a path as a browser reads one,
// decoded, lies under the prefix of one of TokenPaths once cleaned, as a
// next must never.
func underTokenPath(p string) bool {
	clean := path.Clean(p)
	return slices.ContainsFunc(web.TokenPaths(), func(tp string) bool {
		prefix := tp[:strings.LastIndexByte(tp, '/')+1]
		return len(clean) > len(prefix) && strings.HasPrefix(clean, prefix)
	})
}

// themeNext returns the next of the theme form on doc, the page a switch
// of theme comes back to.
func themeNext(t *testing.T, doc *html.Node) string {
	t.Helper()
	form := one(t, byAttr(doc, "form", "action", "/_/theme"), "theme forms")
	next, ok := attr(one(t, byAttr(form, "input", "name", "next"), "next fields"), "value")
	if !ok {
		t.Fatal("the theme form's next has no value")
	}
	return next
}

// TestTokenPathsHidden holds every answer to a path under a token path's
// prefix, whatever gives it, to what a token page sends: no cache keeps
// it, no search engine either, its page leads no request to carry its
// URL, and its theme form comes back to the home page, never to it.
func TestTokenPathsHidden(t *testing.T) {
	t.Parallel()

	if got := web.TokenPaths(); !slices.Equal(got, []string{
		"/link/{token}", "/invite/{token}", "/share/{token}", "/_/email/{token}", "/_/email-report/{token}",
		"/login/reset/{token}", "/_/reply-to/{token}", "/_/subscription/{token}", "/_/unsubscribe/{token}",
	}) {
		t.Errorf("TokenPaths() = %q, want the one-time link's, the invite's, the share link's, the two mailed "+
			"links of an account's address, the password reset's, the reply-to address's, the subscription's and the unsubscribe link's", got)
	}
	p := newPisati(t, options{})
	for _, target := range []string{
		"/link/" + aToken + "/more", "/link/" + aToken + "/", "/invite/" + aToken, "/%6Cink/" + aToken + "/x",
		"/share/" + aToken,
	} {
		w, doc := p.page(target, http.StatusNotFound)
		if got := w.Header().Get("Referrer-Policy"); got != "no-referrer" {
			t.Errorf("GET %s: Referrer-Policy %q, want no-referrer", target, got)
		}
		wantCache(t, w, noStore, "GET "+target)
		if got := w.Header().Get("X-Robots-Tag"); got != "noindex, nofollow" {
			t.Errorf("GET %s: X-Robots-Tag %q, want noindex, nofollow", target, got)
		}
		if next := themeNext(t, doc); next != "/" {
			t.Errorf("GET %s: the theme form comes back to %q, want /", target, next)
		}
		if strings.Contains(w.Body.String(), aToken) {
			t.Errorf("GET %s: the page holds the token", target)
		}
	}
	// The mux would send these to their cleaned path, the token in its
	// Location.
	for _, target := range []string{
		"/a/../link/" + aToken, "/link//" + aToken, "/./invite/" + aToken, "/a/../share/" + aToken,
	} {
		w, _ := p.page(target, http.StatusNotFound)
		if w.Header().Get("Location") != "" || w.Header().Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("GET %s: Location %q, Referrer-Policy %q; want the 404 page, with no-referrer", target,
				w.Header().Get("Location"), w.Header().Get("Referrer-Policy"))
		}
	}
	w := p.do(request{method: http.MethodPut, target: "/link/" + aToken})
	if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("PUT /link/<token> = %d, Referrer-Policy %q; want the mux's 405, with no-referrer", w.Code,
			w.Header().Get("Referrer-Policy"))
	}
	wantCache(t, w, noStore, "PUT /link/<token>")

	// A path that only starts alike is no token path.
	w, doc := p.page("/linked/"+aToken, http.StatusNotFound)
	if got := w.Header().Get("Referrer-Policy"); got != "strict-origin-when-cross-origin" {
		t.Errorf("GET /linked/<x>: Referrer-Policy %q, want the site's own", got)
	}
	wantCache(t, w, publicPage, "GET /linked/<x>")
	if next := themeNext(t, doc); next != "/linked/"+aToken {
		t.Errorf("GET /linked/<x>: the theme form comes back to %q, want the page", next)
	}
}

// TestNoRedirectToATokenPath holds every next to never lead to a path
// that holds a token: the theme switch's, the sign-in's and a step-up's
// go to their fallback instead.
func TestNoRedirectToATokenPath(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	for _, next := range []string{
		"/link/" + aToken, "/link/" + aToken + "?x=1", "/%6Cink/" + aToken, "/a/../link/" + aToken, "/link%2F" + aToken,
		"/invite/" + aToken + "#top", "/link//../" + aToken, "/invite//%2E%2E/" + aToken, "/link/" + aToken + "%zz",
		"/link%2F" + aToken + "%",
		"/share/" + aToken, "/a/../share/" + aToken,
	} {
		if w := switchTheme(p, "dark", next); w.Header().Get("Location") != "/" {
			t.Errorf("the theme switch to %q went to %q, want /", next, w.Header().Get("Location"))
		}
		_, doc := p.page("/login?next="+url.QueryEscape(next), http.StatusOK)
		if fields := byAttr(doc, "input", "name", "next"); len(fields) > 1 {
			t.Errorf("the sign-in page for the next %q carries %d next fields, want the theme form's alone", next, len(fields))
		}
	}
	if w := switchTheme(p, "dark", "/linked/"+aToken); w.Header().Get("Location") != "/linked/"+aToken {
		t.Errorf("the theme switch to /linked/<x> went to %q, want there", w.Header().Get("Location"))
	}
}

// TestNoRedirectToTheCallback holds every next to never lead to the
// provider's callback, whose query holds the provider's answer, however
// it is written: the theme switch goes home instead.
func TestNoRedirectToTheCallback(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	for _, next := range []string{
		"/oidc/callback?code=c&state=s&iss=i", "/oidc/%63allback?code=c", "/a/../oidc/callback?code=c",
		"/oidc//../oidc/callback?code=c", "/oidc%2Fcallback?code=c", "/oidc/callback/", "/oidc/callback#top",
	} {
		if w := switchTheme(p, "dark", next); w.Header().Get("Location") != "/" {
			t.Errorf("the theme switch to %q went to %q, want /", next, w.Header().Get("Location"))
		}
	}
	if w := switchTheme(p, "dark", "/oidc/callbacks"); w.Header().Get("Location") != "/oidc/callbacks" {
		t.Errorf("the theme switch to /oidc/callbacks went to %q, want there", w.Header().Get("Location"))
	}
}

// TestRouteHidesItsToken holds a route whose pattern holds a token to log
// its pattern's path, with no mask by prefix, both as an answer and as a
// panic's record, and to send what a token page sends.
func TestRouteHidesItsToken(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	mux := http.NewServeMux()
	p.site.Route(mux, "GET /link/{token}", &web.Public{}, httpx.Isolated, 0, http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Has("panic") {
				panic("a handler that holds " + r.URL.Path)
			}
			w.WriteHeader(http.StatusOK)
		}))
	h := httpx.Chain(web.CachePolicy(mux), httpx.RequestID(), httpx.Recover(p.log, httpx.PathMask{}),
		httpx.AccessLog(p.log, time.Now, httpx.PathMask{}))

	for _, target := range []string{"/link/" + aToken, "/link/" + aToken + "?panic=1"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil))
		if got := w.Header().Get("Referrer-Policy"); w.Code == http.StatusOK && got != "no-referrer" {
			t.Errorf("GET %s: Referrer-Policy %q, want no-referrer", target, got)
		}
		wantCache(t, w, noStore, "GET "+target)
	}
	records := p.records()
	var paths []string
	for _, rec := range records {
		paths = append(paths, fmt.Sprint(rec["msg"], " ", rec["path"]))
	}
	want := []string{"request answered /link/{token}", "request handler crashed with a panic /link/{token}"}
	if !slices.Equal(paths, want) {
		t.Errorf("logged %q, want %q", paths, want)
	}
	if strings.Contains(p.logs.String(), aToken) {
		t.Errorf("the log holds the token: %s", p.logs)
	}

	defer func() {
		if recover() == nil {
			t.Error("Route took a token in a path TokenPaths does not name, want a panic: it is a bug")
		}
	}()
	p.site.Route(http.NewServeMux(), "GET /x/{token}", &web.Public{}, httpx.NotIsolated, 0, http.NotFoundHandler())
}
