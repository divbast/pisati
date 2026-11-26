// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/divbast/pisati/internal/app"
)

// stepUp has the site answer a request of method to target, with the
// Referer referer when it is not "", with *app.StepUpRequired.
func stepUp(t *testing.T, p *pisati, method, target, referer string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequestWithContext(t.Context(), method, target, nil)
	r.Host = host
	if referer != "" {
		r.Header.Set("Referer", referer)
	}
	p.site.WriteError(w, r, &app.StepUpRequired{})
	return w
}

func TestWriteErrorStepUpRequired(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	for _, tc := range []struct {
		name, method, target, referer, next string
	}{
		{"the page that sent the form", http.MethodPost, "/account/delete", origin + "/account/delete", "/account/delete"},
		{"its query and fragment left out", http.MethodPost, "/account/delete", origin + "/account/delete?step=2#form", "/account/delete"},
		{"a page that exists", http.MethodPost, "/account/passkeys/remove", origin + "/login", "/login"},
		{"the home page", http.MethodPost, "/account/passkeys/remove", origin + "/", "/"},
		{"no Referer", http.MethodPost, "/account/delete", "", "/account"},
		{"a foreign Referer", http.MethodPost, "/account/delete", "https://evil.example/account/delete", "/account"},
		{"another scheme", http.MethodPost, "/account/delete", "http://blog.example.org/account/delete", "/account"},
		{"another port", http.MethodPost, "/account/delete", "https://blog.example.org:8443/account/delete", "/account"},
		{"a host that ends like this one", http.MethodPost, "/account/delete", "https://evilblog.example.org/account/delete", "/account"},
		{"user information", http.MethodPost, "/account/delete", "https://someone@blog.example.org/account/delete", "/account"},
		{"a path alone", http.MethodPost, "/account/delete", "/account/delete", "/account"},
		{"no path", http.MethodPost, "/account/delete", origin, "/account"},
		{"two slashes", http.MethodPost, "/account/delete", origin + "//evil.example/x", "/account"},
		{"two slashes inside", http.MethodPost, "/account/delete", origin + "/a//b", "/account"},
		{"a backslash", http.MethodPost, "/account/delete", origin + "/\\evil.example", "/account"},
		{"a route that takes no GET", http.MethodPost, "/_/theme", origin + "/_/theme", "/account"},
		{"another route that takes no GET", http.MethodPost, "/account/delete", origin + "/_/csp-report", "/account"},
		{"a static file", http.MethodPost, "/account/delete", origin + "/static/main.css", "/account"},
		{"no URL at all", http.MethodPost, "/account/delete", "::not a url", "/account"},
		{"a page asked for with GET is its own page", http.MethodGet, "/account/export?as=zip", origin + "/account", "/account/export?as=zip"},
		{"a GET that the rule refuses", http.MethodGet, "/a//b", origin + "/login", "/account"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			w := stepUp(t, p, tc.method, tc.target, tc.referer)
			if w.Code != http.StatusSeeOther {
				t.Fatalf("status %d, want 303", w.Code)
			}
			want := "/account/confirm?" + url.Values{"next": {tc.next}}.Encode()
			if got := w.Header().Get("Location"); got != want {
				t.Errorf("Location %q, want %q", got, want)
			}
			if got := w.Header().Get("Cache-Control"); got != noStore {
				t.Errorf("Cache-Control %q, want no-store", got)
			}
			if w.Body.Len() != 0 {
				t.Errorf("the redirect has a body: %q", w.Body.String())
			}
			if recs := p.records(); len(recs) != 0 {
				t.Errorf("logged %v, want nothing for an error the visitor can act on", recs)
			}
		})
	}

	// The test of the brief, in its words.
	w := stepUp(t, p, http.MethodPost, "/account/delete", origin+"/account/delete")
	if got := w.Header().Get("Location"); got != "/account/confirm?next=%2Faccount%2Fdelete" {
		t.Errorf("Location %q, want /account/confirm?next=%%2Faccount%%2Fdelete", got)
	}
}

func FuzzStepUpNext(f *testing.F) {
	for _, seed := range []string{
		origin + "/account/delete", origin + "/", origin, origin + "//evil.example", origin + "/\\evil", origin + "/%2F%2Fx",
		origin + "/%5Cx", origin + "/a/../b", origin + "/naïve", origin + "/a b", origin + "/\t/x", "https://evil.example/x",
		"//blog.example.org/x", "/x", "", "https:///x", "https://blog.example.org@evil.example/x", origin + ":443/x",
		origin + "/static/x", origin + "/_/theme", origin + "/" + strings.Repeat("x", 9<<10),
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, referer string) {
		p := newPisati(t, options{})
		w := stepUp(t, p, http.MethodPost, "/account/delete", referer)
		if w.Code != http.StatusSeeOther {
			t.Fatalf("Referer %q: %d, want 303", referer, w.Code)
		}
		loc := w.Header().Get("Location")
		rest, ok := strings.CutPrefix(loc, "/account/confirm?next=")
		if !ok || strings.ContainsAny(rest, "&#") {
			t.Fatalf("Referer %q: Location %q is not the confirm page with one next", referer, loc)
		}
		next, err := url.QueryUnescape(rest)
		if err != nil {
			t.Fatalf("Referer %q: Location %q holds a next that does not decode: %v", referer, loc, err)
		}
		if !strings.HasPrefix(next, "/") || strings.Contains(next, "//") || strings.Contains(next, `\`) ||
			!utf8.ValidString(next) {
			t.Fatalf("Referer %q: next %q is not a local path with one / first, and no // or \\", referer, next)
		}
		u, err := url.Parse(next)
		if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || u.Opaque != "" {
			t.Fatalf("Referer %q: next %q names a scheme or a host (%v)", referer, next, err)
		}
		for _, r := range next {
			if r < 0x20 || r == 0x7f {
				t.Fatalf("Referer %q: next %q holds the control character %U", referer, next, r)
			}
		}
	})
}
