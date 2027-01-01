// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

func TestSignOut(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.account("uma", account.RoleUser)
	device := requestCookie("__Host-device", strings.Repeat("Q", 43))
	for _, tc := range []struct {
		name string
		m    auth.Method
	}{
		{"a full session", auth.MethodPasskey},
		{"an enrolment session", auth.MethodEnrolment},
		{"a recovered session not yet set up", auth.MethodPasswordRecovery},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := p.signIn(uma, tc.m, firefoxOnMac)
			other := p.signIn(uma, auth.MethodPasskey, firefoxOnMac)
			w := p.do(request{method: http.MethodPost, target: "/logout", cookies: []*http.Cookie{c, device}})
			if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" {
				t.Fatalf("POST /logout = %d to %q, want 303 to /", w.Code, w.Header().Get("Location"))
			}
			if got := w.Header().Values("Set-Cookie"); len(got) != 1 ||
				got[0] != "__Host-sid=; Path=/; Max-Age=0; HttpOnly; Secure; SameSite=Lax" {
				t.Errorf("Set-Cookie %q, want the session cookie expired, and the device cookie left alone", got)
			}
			if got := w.Header().Values("Clear-Site-Data"); len(got) != 1 || got[0] != `"cache", "storage"` {
				t.Errorf(`Clear-Site-Data %q, want "cache", "storage", which leaves the cookies`, got)
			}
			if p.loads(c.Value) {
				t.Error("the session still loads after signing out")
			}
			if !p.loads(other.Value) {
				t.Error("signing out ended the account's other session")
			}
			if got := w.Header().Get("Cross-Origin-Embedder-Policy"); got != "require-corp" {
				t.Errorf("Cross-Origin-Embedder-Policy %q, want require-corp", got)
			}
			wantCache(t, w, noStore, "signing out")
		})
	}

	t.Run("GET is the page not found, and signs no one out", func(t *testing.T) {
		c := p.signIn(uma, auth.MethodPasskey, firefoxOnMac)
		w, doc := p.page("/logout", http.StatusNotFound, c)
		if got := text(one(t, all(doc, "h1"), "headings")); got != msg.NotFoundTitle(msg.English) {
			t.Errorf("heading %q, want the 404 page's", got)
		}
		if got := w.Header().Values("Set-Cookie"); len(got) != 0 || !p.loads(c.Value) {
			t.Errorf("GET /logout set %q, or ended the session", got)
		}
	})

	t.Run("another method is the mux's 405", func(t *testing.T) {
		c := p.signIn(uma, auth.MethodPasskey, firefoxOnMac)
		w := p.do(request{method: http.MethodPut, target: "/logout", cookies: []*http.Cookie{c}})
		if w.Code != http.StatusMethodNotAllowed || !p.loads(c.Value) {
			t.Errorf("PUT /logout = %d, the session kept %t; want 405, kept", w.Code, p.loads(c.Value))
		}
	})

	t.Run("a body past the form limit is refused", func(t *testing.T) {
		c := p.signIn(uma, auth.MethodPasskey, firefoxOnMac)
		over := strings.Repeat("a", 64<<10+1)
		w := p.do(request{
			method: http.MethodPost, target: "/logout", body: over, length: int64(len(over)),
			cookies: []*http.Cookie{c},
		})
		if w.Code != http.StatusRequestEntityTooLarge || !p.loads(c.Value) {
			t.Errorf("POST /logout past the limit = %d, the session kept %t; want 413, kept", w.Code, p.loads(c.Value))
		}
	})
}

// wantSignOutAnswer fails the test unless w is sign-out's answer: 303 to the
// home page, the session cookie expired and no other cookie set, the
// site's cache and storage cleared, and kept by no cache.
func wantSignOutAnswer(t *testing.T, w *httptest.ResponseRecorder, when string) {
	t.Helper()
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" {
		t.Errorf("%s: POST /logout = %d to %q, want 303 to /", when, w.Code, w.Header().Get("Location"))
	}
	if got := w.Header().Values("Set-Cookie"); len(got) != 1 || got[0] != clearHTTPS {
		t.Errorf("%s: Set-Cookie %q, want exactly %q", when, got, clearHTTPS)
	}
	if got := w.Header().Values("Clear-Site-Data"); len(got) != 1 || got[0] != `"cache", "storage"` {
		t.Errorf(`%s: Clear-Site-Data %q, want "cache", "storage"`, when, got)
	}
	wantCache(t, w, noStore, when)
}

// TestSignOutWithoutSession checks signing out always signs out: with no
// session cookie, with one that names no session, or one whose session
// has lapsed, the answer is sign-out's, never a page to sign in first.
func TestSignOutWithoutSession(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 11, 26, 14, 5, 0, 0, time.UTC)
	clock := newTestClock(start)
	p := newPisati(t, options{clock: clock.now})
	uma := p.account("uma", account.RoleUser)
	lapsed := p.signIn(uma, auth.MethodPasskey, firefoxOnMac)
	clock.set(start.Add(auth.IdleLimit))
	for name, cookies := range map[string][]*http.Cookie{
		"no session cookie":         nil,
		"a cookie naming none":      {requestCookie("__Host-sid", unknownValue(t))},
		"a malformed cookie":        {requestCookie("__Host-sid", "not-a-session")},
		"a session that has lapsed": {lapsed},
	} {
		w := p.do(request{
			method: http.MethodPost, target: "/logout", cookies: cookies,
			header: map[string]string{"Referer": origin + "/account"},
		})
		wantSignOutAnswer(t, w, name)
	}
	if n, err := p.sessions.List(t.Context(), uma.ID); err != nil || len(n) != 0 {
		t.Errorf("uma's sessions after = %v, %v; want none", n, err)
	}
}

// TestSignOutOfARotatedSession signs out a session whose role changed:
// the middleware gives it a new ID, which signing out ends at once, so the
// answer sets one cookie, the expired one, and no session is left.
func TestSignOutOfARotatedSession(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.account("uma", account.RoleUser)
	c := p.signIn(uma, auth.MethodPasskey, firefoxOnMac)
	if err := p.accounts.SetRole(t.Context(), app.ByOperator{}, uma.Username, account.RoleTrusted); err != nil {
		t.Fatal(err)
	}
	wantSignOutAnswer(t, p.do(request{method: http.MethodPost, target: "/logout", cookies: []*http.Cookie{c}}), "a rotation due")
	if n, err := p.sessions.List(t.Context(), uma.ID); err != nil || len(n) != 0 {
		t.Errorf("uma's sessions after = %v, %v; want none", n, err)
	}
}

// TestSignOutKeepsOtherCookies checks the sign-out's answer replaces only
// the session cookie it finds set, as the middleware sets it: a cookie of
// another name, set before the site runs, stays.
func TestSignOutKeepsOtherCookies(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	site := p.h
	p.h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, requestCookie("pisati-theme", "dark"))
		site.ServeHTTP(w, r)
	})
	w := p.do(request{method: http.MethodPost, target: "/logout", cookies: []*http.Cookie{requestCookie("__Host-sid", unknownValue(t))}})
	got := w.Header().Values("Set-Cookie")
	if len(got) != 2 || !strings.HasPrefix(got[0], "pisati-theme=dark;") || got[1] != clearHTTPS {
		t.Errorf("Set-Cookie %q, want the theme cookie kept, then the session cookie expired once", got)
	}
}
