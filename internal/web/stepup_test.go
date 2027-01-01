// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/pisati-platform/pisati/internal/app"
)

// stepUp has the site answer a request of method to target, with the
// Referer referer when it is not "", with *app.StepUpRequiredError.
func stepUp(t *testing.T, p *pisati, method, target, referer string) *httptest.ResponseRecorder {
	t.Helper()
	return answerWith(t, p, method, target, referer, &app.StepUpRequiredError{})
}

// answerWith has the site answer a request of method to target, with the
// Referer referer when it is not "", with err.
func answerWith(t *testing.T, p *pisati, method, target, referer string, err error) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequestWithContext(t.Context(), method, target, nil)
	r.Host = host
	if referer != "" {
		r.Header.Set("Referer", referer)
	}
	p.site.WriteError(w, r, err)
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
		{"a control character", http.MethodPost, "/account/delete", origin + "/%09/evil.example", "/account"},
		{"an escaped control character inside", http.MethodPost, "/account/delete", origin + "/a%0Ab", "/account"},
		{"an escaped double slash", http.MethodPost, "/account/delete", origin + "/%2F%2Fevil.example", "/account"},
		{"an escaped backslash", http.MethodPost, "/account/delete", origin + "/%5Cevil.example", "/account"},
		{"a page asked for with GET is its own page, its path alone", http.MethodGet, "/account/export?token=x", origin + "/account", "/account/export"},
		{"a HEAD likewise", http.MethodHead, "/account/export?token=x", "", "/account/export"},
		{"its escapes kept", http.MethodGet, "/account/a%20b?x", "", "/account/a%20b"},
		{"a GET with two slashes", http.MethodGet, "/a//b", origin + "/login", "/account"},
		{"a GET with escaped slashes", http.MethodGet, "/a/%2F%2Fevil.example", "", "/account"},
		{"a GET with an escaped backslash", http.MethodGet, "/%5Cevil.example", "", "/account"},
		{"a GET with a control character", http.MethodGet, "/a%09b", "", "/account"},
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
		origin + "/static/x", origin + "/_/theme", origin + "/%09/evil.example", origin + "/a%0Ab",
		origin + "/" + strings.Repeat("x", 9<<10), origin + "/link/" + aToken, origin + "/%6Cink/" + aToken + "/x",
	} {
		f.Add(seed)
	}
	p := newPisati(f, options{})
	f.Fuzz(func(t *testing.T, referer string) {
		wantLocalNext(t, stepUp(t, p, http.MethodPost, "/account/delete", referer), confirmPage, referer)
		wantLocalNext(t, answerWith(t, p, http.MethodPost, "/account/delete", referer, &app.UnauthenticatedError{}),
			signInPage, referer)
	})
}

// stepUpGet has the site answer a GET for the URL u, which may be any
// that url.Parse gives, with err.
func stepUpGet(t *testing.T, p *pisati, u *url.URL, err error) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	r.Host = host
	r.URL = u
	r.RequestURI = u.RequestURI()
	p.site.WriteError(w, r, err)
	return w
}

// The pages a redirect with a next goes to.
const (
	confirmPage = "/account/confirm"
	signInPage  = "/login"
)

// wantLocalNext fails the test unless w is the redirect to page, whose one
// next is a local path with one / first, no // or \, no control
// character, no scheme or host, no query or fragment, and no token path.
func wantLocalNext(t *testing.T, w *httptest.ResponseRecorder, page, given string) {
	t.Helper()
	if w.Code != http.StatusSeeOther {
		t.Fatalf("%q: %d, want 303", given, w.Code)
	}
	loc := w.Header().Get("Location")
	rest, ok := strings.CutPrefix(loc, page+"?next=")
	if !ok || strings.ContainsAny(rest, "&#") {
		t.Fatalf("%q: Location %q is not %s with one next", given, loc, page)
	}
	next, err := url.QueryUnescape(rest)
	if err != nil {
		t.Fatalf("%q: Location %q holds a next that does not decode: %v", given, loc, err)
	}
	if !strings.HasPrefix(next, "/") || strings.Contains(next, "//") || strings.Contains(next, `\`) ||
		strings.ContainsAny(next, "?#") || !utf8.ValidString(next) {
		t.Fatalf("%q: next %q is not a local path alone, with one / first, and no // or \\", given, next)
	}
	u, err := url.Parse(next)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || u.Opaque != "" {
		t.Fatalf("%q: next %q names a scheme or a host (%v)", given, next, err)
	}
	decoded, err := url.PathUnescape(next)
	if err != nil {
		t.Fatalf("%q: next %q does not decode: %v", given, next, err)
	}
	for _, r := range next + decoded {
		if unicode.IsControl(r) {
			t.Fatalf("%q: next %q holds the control character %U", given, next, r)
		}
	}
	if strings.Contains(decoded, "//") || strings.Contains(decoded, `\`) {
		t.Fatalf("%q: next %q decodes to %q, which holds // or \\", given, next, decoded)
	}
	if underTokenPath(decoded) {
		t.Fatalf("%q: next %q leads to a path that holds a token", given, next)
	}
}

func FuzzStepUpNextGet(f *testing.F) {
	for _, seed := range []string{
		"/account/export", "/account/export?token=secret", "/a//b", "/%2F%2Fevil.example", "/%5Cevil", "/%09x",
		"/a%0Ab", "/naïve", "/a%20b?c#d", "//evil.example/x", "/\\evil", "/?next=//evil", "/" + strings.Repeat("x", 9<<10),
		"/link/" + aToken, "/%6Cink/" + aToken,
	} {
		f.Add(seed)
	}
	p := newPisati(f, options{})
	f.Fuzz(func(t *testing.T, target string) {
		u, err := url.Parse(target)
		if err != nil {
			t.Skip()
		}
		wantLocalNext(t, stepUpGet(t, p, u, &app.StepUpRequiredError{}), confirmPage, target)
		wantLocalNext(t, stepUpGet(t, p, u, &app.UnauthenticatedError{}), signInPage, target)
	})
}
