// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/httpx"
	"github.com/divbast/pisati/internal/web"
)

// sessionCookieOf returns the value of the one session cookie w sets, or
// false when it sets none. It fails the test when w sets another cookie.
func sessionCookieOf(t *testing.T, w *httptest.ResponseRecorder) (*http.Cookie, bool) {
	t.Helper()
	cookies := w.Result().Cookies()
	switch {
	case len(cookies) == 0:
		return nil, false
	case len(cookies) > 1 || cookies[0].Name != "__Host-pisati":
		t.Fatalf("Set-Cookie %q, want the session cookie alone", w.Header().Values("Set-Cookie"))
	}
	return cookies[0], true
}

// wantRedirect fails the test unless w is a 303 to location, kept by no
// cache.
func wantRedirect(t *testing.T, w *httptest.ResponseRecorder, location, when string) {
	t.Helper()
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != location {
		t.Errorf("%s: %d to %q, want 303 to %q", when, w.Code, w.Header().Get("Location"), location)
	}
	wantCache(t, w, noStore, when)
}

func TestAccessByScope(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.account("uma", account.RoleUser)
	for _, tc := range []struct {
		name     string
		m        auth.Method
		status   int
		location string
	}{
		{"a full session", auth.MethodPasskey, http.StatusOK, ""},
		{"an enrolment session", auth.MethodEnrolment, http.StatusSeeOther, "/enrol"},
		{"a recovered session not yet set up", auth.MethodPasswordRecovery, http.StatusSeeOther, "/enrol"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := p.do(request{target: "/account", cookies: []*http.Cookie{p.signIn(uma, tc.m, firefoxOnMac)}})
			if w.Code != tc.status || w.Header().Get("Location") != tc.location {
				t.Errorf("GET /account = %d to %q, want %d to %q", w.Code, w.Header().Get("Location"), tc.status, tc.location)
			}
			wantCache(t, w, noStore, tc.name)
		})
	}
	wantRedirect(t, p.do(request{target: "/account"}), "/login?next=%2Faccount", "no session")
	wantRedirect(t, p.do(request{target: "/account?tab=sessions"}), "/login?next=%2Faccount", "no session, with a query")
	wantRedirect(t, p.do(request{method: http.MethodHead, target: "/account"}), "/login?next=%2Faccount", "a HEAD with no session")
}

func TestRuleBackToRequiredLimitsSessions(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	p.setRule(account.MFARelaxed)
	uma := p.account("uma", account.RoleUser)
	if _, err := p.store.DB().ExecContext(t.Context(), `UPDATE users SET password_hash = 'stored' WHERE id = ?`, uma.ID); err != nil {
		t.Fatal(err)
	}
	c := p.signIn(uma, auth.MethodPassword, firefoxOnMac)
	if w := p.do(request{target: "/account", cookies: []*http.Cookie{c}}); w.Code != http.StatusOK {
		t.Fatalf("a password alone under the relaxed rule: GET /account = %d, want 200", w.Code)
	}

	p.setRule(account.MFARequired)
	w := p.do(request{target: "/account", cookies: []*http.Cookie{c}})
	wantRedirect(t, w, "/enrol", "the rule required again")
	if _, set := sessionCookieOf(t, w); set {
		t.Error("the answer sets a session cookie, want the session kept as it is")
	}
	if !p.loads(c.Value) {
		t.Error("the session is gone, want it kept, to set up a second factor")
	}
}

func TestPromotedPasswordOnlyMustEnrol(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	p.setRule(account.MFARelaxed)
	uma := p.account("uma", account.RoleUser)
	if _, err := p.store.DB().ExecContext(t.Context(), `UPDATE users SET password_hash = 'stored' WHERE id = ?`, uma.ID); err != nil {
		t.Fatal(err)
	}
	c := p.signIn(uma, auth.MethodPassword, firefoxOnMac)
	if w := p.do(request{target: "/account", cookies: []*http.Cookie{c}}); w.Code != http.StatusOK {
		t.Fatalf("a password alone under the relaxed rule: GET /account = %d, want 200", w.Code)
	}

	if err := p.accounts.SetRole(t.Context(), app.ActorOperatorCLI, uma.Username, account.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	w := p.do(request{target: "/account", cookies: []*http.Cookie{c}})
	wantRedirect(t, w, "/enrol", "promoted to admin")
	next, set := sessionCookieOf(t, w)
	if !set || next.Value == c.Value {
		t.Fatal("the promoted session's answer sets no new session ID")
	}
	if p.loads(c.Value) || !p.loads(next.Value) {
		t.Error("the old ID still loads, or the new one does not: want the session kept, under its new ID")
	}
}

func TestRoleChangeRotatesOnNextRequest(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.account("uma", account.RoleUser)
	c := p.signIn(uma, auth.MethodPasskey, firefoxOnMac)
	w := p.do(request{target: "/account", cookies: []*http.Cookie{c}})
	if _, set := sessionCookieOf(t, w); set || w.Code != http.StatusOK {
		t.Fatalf("before the role change: %d, a session cookie set %t; want 200 and none", w.Code, set)
	}

	if err := p.accounts.SetRole(t.Context(), app.ActorOperatorCLI, uma.Username, account.RoleTrusted); err != nil {
		t.Fatal(err)
	}
	w = p.do(request{target: "/account", cookies: []*http.Cookie{c}})
	next, set := sessionCookieOf(t, w)
	if w.Code != http.StatusOK || !set {
		t.Fatalf("after the role change: %d, a session cookie set %t; want 200 and a new one", w.Code, set)
	}
	if next.Value == c.Value || !next.HttpOnly || !next.Secure || next.Path != "/" || next.SameSite != http.SameSiteLaxMode ||
		next.MaxAge <= 0 {
		t.Errorf("the new cookie %s, want a new value with the session cookie's attributes", next.String())
	}
	if p.loads(c.Value) {
		t.Error("the old value still loads a session")
	}
	if !p.loads(next.Value) {
		t.Error("the new value loads no session")
	}
	wantCache(t, w, noStore, "the rotated answer")

	// The page was served by the session under its new ID: "This
	// browser" marks it.
	doc := parse(t, w)
	if n := strings.Count(text(doc), "This browser"); n != 1 {
		t.Errorf("This browser shows %d times, want once", n)
	}

	w = p.do(request{target: "/account", cookies: []*http.Cookie{requestCookie(next.Name, next.Value)}})
	if _, set := sessionCookieOf(t, w); set || w.Code != http.StatusOK {
		t.Errorf("the request after: %d, a session cookie set %t; want 200 and none", w.Code, set)
	}
}

// TestRotatedSessionHandedOn checks the handler of a request whose
// session the middleware gave a new ID sees the session under that ID:
// its role seen is the account's, and no rotation is due.
func TestRotatedSessionHandedOn(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	mux := http.NewServeMux()
	var seen app.Session
	p.site.Route(mux, "GET /probe", &web.SignedIn{}, httpx.NotIsolated, 0, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen, _ = web.SessionFrom(r.Context())
		w.WriteHeader(http.StatusNoContent)
	}))
	h := web.SessionMiddleware(p.sessions, p.log)(mux)
	uma := p.account("uma", account.RoleUser)
	c := p.signIn(uma, auth.MethodPasskey, firefoxOnMac)
	if err := p.accounts.SetRole(t.Context(), app.ActorOperatorCLI, uma.Username, account.RoleTrusted); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/probe", nil)
	r.AddCookie(c)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if _, set := sessionCookieOf(t, w); !set || w.Code != http.StatusNoContent {
		t.Fatalf("%d, a session cookie set %t; want the handler's 204 and a new cookie", w.Code, set)
	}
	if seen.RotateDue() || seen.Account().Role != account.RoleTrusted {
		t.Errorf("the handler saw a session with a rotation due %t, of the role %s; want none due, trusted",
			seen.RotateDue(), seen.Account().Role)
	}
}

// TestRotationFails has the database refuse to give the session a new
// ID: the request is answered 500, its handler never called, with the
// failure logged once, and the cookie kept.
func TestRotationFails(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.account("uma", account.RoleUser)
	c := p.signIn(uma, auth.MethodPasskey, firefoxOnMac)
	if err := p.accounts.SetRole(t.Context(), app.ActorOperatorCLI, uma.Username, account.RoleTrusted); err != nil {
		t.Fatal(err)
	}
	if _, err := p.store.DB().ExecContext(t.Context(), `CREATE TRIGGER refuse_rotation BEFORE UPDATE OF id_hash ON sessions
		BEGIN SELECT RAISE(ABORT, 'rotation refused'); END`); err != nil {
		t.Fatal(err)
	}
	w := p.do(request{target: "/account", cookies: []*http.Cookie{c}})
	if w.Code != http.StatusInternalServerError {
		t.Errorf("status %d, want 500", w.Code)
	}
	if _, set := sessionCookieOf(t, w); set {
		t.Error("the failed rotation set a cookie")
	}
	wantCache(t, w, noStore, "the failed rotation")
	var failed int
	for _, rec := range p.records() {
		if rec["msg"] == "session not given a new ID, so the request was answered with status 500" && rec["level"] == "ERROR" {
			failed++
		}
		if strings.Contains(p.logs.String(), c.Value) {
			t.Error("the log holds the cookie value")
		}
	}
	if failed != 1 {
		t.Errorf("logged the failure %d times, want once:\n%s", failed, p.logs.String())
	}
	if !p.loads(c.Value) {
		t.Error("the session is gone, want it as it was")
	}
}

// TestRotationLostToAnotherRequest has another request give the session
// a new ID between this request's load and its rotation: this one is
// served with no session, and leaves the cookie to the other's answer.
func TestRotationLostToAnotherRequest(t *testing.T) {
	t.Parallel()

	clock := newTestClock(time.Date(2026, 11, 26, 14, 5, 0, 0, time.UTC))
	p := newPisati(t, options{clock: clock.now})
	uma := p.account("uma", account.RoleUser)
	c := p.signIn(uma, auth.MethodPasskey, firefoxOnMac)
	if err := p.accounts.SetRole(t.Context(), app.ActorOperatorCLI, uma.Username, account.RoleTrusted); err != nil {
		t.Fatal(err)
	}
	other := func() {
		clock.onRead.Store(nil)
		if _, err := p.store.DB().ExecContext(t.Context(), `UPDATE sessions SET id_hash = x'00ff' WHERE user_id = ?`, uma.ID); err != nil {
			t.Error(err)
		}
	}
	// The load reads the clock once; the rotation's reading comes next.
	reads := 0
	countReads := func() {
		reads++
		if reads == 2 {
			other()
		}
	}
	clock.onRead.Store(&countReads)
	w := p.do(request{target: "/account", cookies: []*http.Cookie{c}})
	wantRedirect(t, w, "/login?next=%2Faccount", "a rotation another request won")
	if got := w.Header().Values("Set-Cookie"); len(got) != 0 {
		t.Errorf("Set-Cookie %q, want none: the other request's answer sets the cookie", got)
	}
}

func TestLapsedPostReturnsToPage(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	mux := http.NewServeMux()
	reached := false
	p.site.Route(mux, "POST /account/delete", &web.SignedIn{}, httpx.Isolated, httpx.FormLimit,
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			reached = true
			w.WriteHeader(http.StatusNoContent)
		}))
	h := web.SessionMiddleware(p.sessions, p.log)(mux)
	post := func(target, referer string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, target, strings.NewReader("confirm=uma"))
		r.Host = host
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if referer != "" {
			r.Header.Set("Referer", referer)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for _, tc := range []struct{ name, referer, location string }{
		{"the page that sent the form", origin + "/account/delete", "/login?next=%2Faccount%2Fdelete"},
		{"its query left out", origin + "/account/delete?step=2", "/login?next=%2Faccount%2Fdelete"},
		{"another page of the site", origin + "/", "/login?next=%2F"},
		{"a foreign Referer", "https://evil.example/account/delete", "/login?next=%2Faccount"},
		{"no Referer", "", "/login?next=%2Faccount"},
		{"a form's target, which takes no GET", origin + "/logout", "/login?next=%2Faccount"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := post("/account/delete", tc.referer)
			if w.Code != http.StatusSeeOther || w.Header().Get("Location") != tc.location {
				t.Errorf("%d to %q, want 303 to %q", w.Code, w.Header().Get("Location"), tc.location)
			}
		})
	}
	if reached {
		t.Error("a POST with no session reached its handler")
	}

	// Through the site, a lapsed sign-out comes back the same way.
	w := p.do(request{method: http.MethodPost, target: "/logout", header: map[string]string{"Referer": origin + "/account"}})
	wantRedirect(t, w, "/login?next=%2Faccount", "a sign-out with no session")
}

func TestAccountPageSessions(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 11, 26, 14, 5, 0, 0, time.UTC)
	clock := newTestClock(start)
	p := newPisati(t, options{clock: clock.now})
	uma := p.account("uma", account.RoleUser)
	vic := p.account("vic", account.RoleUser)
	p.signIn(uma, auth.MethodPasskey, firefoxOnMac)
	p.signIn(vic, auth.MethodPasskey, auth.Agent{Browser: auth.BrowserOpera, System: auth.SystemAndroid})
	clock.set(start.Add(time.Hour))
	this := p.signIn(uma, auth.MethodPasskey, auth.Agent{Browser: auth.BrowserChrome, System: auth.SystemWindows})
	clock.set(start.Add(2 * time.Hour))

	w := p.do(request{target: "/account", cookies: []*http.Cookie{this}, remote: "192.0.2.77:4242"})
	if w.Code != http.StatusOK {
		t.Fatalf("GET /account = %d, want 200", w.Code)
	}
	doc := parse(t, w)
	if got := text(one(t, all(doc, "h1"), "headings")); got != "Sign-in and security" {
		t.Errorf("heading %q, want Sign-in and security", got)
	}
	if got := text(one(t, all(doc, "title"), "titles")); got != "Sign-in and security · Pisati" {
		t.Errorf("title %q", got)
	}
	section := one(t, byAttr(doc, "section", "aria-labelledby", "sessions-heading"), "sessions sections")
	if got := text(one(t, byAttr(section, "h2", "id", "sessions-heading"), "sessions headings")); got != "Where you're signed in" {
		t.Errorf("the sessions heading %q, want Where you're signed in", got)
	}
	items := all(one(t, all(section, "ul"), "lists of sessions"), "li")
	if len(items) != 2 {
		t.Fatalf("%d sessions listed, want uma's 2", len(items))
	}
	for i, want := range [][]string{
		{"Chrome on Windows", "This browser", "Signed in 26 November 2026, 15:05 UTC", "Last used 26 November 2026, 16:05 UTC"},
		{"Firefox on macOS", "Signed in 26 November 2026, 14:05 UTC", "Last used 26 November 2026, 14:05 UTC"},
	} {
		var got []string
		for _, line := range all(items[i], "p") {
			got = append(got, text(line))
		}
		if !slices.Equal(got, want) {
			t.Errorf("session %d reads %q, want %q", i, got, want)
		}
	}
	if current := byAttr(section, "li", "aria-current", "true"); len(current) != 1 || current[0] != items[0] {
		t.Error("the current session is not marked aria-current, or another is")
	}
	form := one(t, byAttr(doc, "form", "action", "/logout"), "sign-out forms")
	if m, _ := attr(form, "method"); m != "post" {
		t.Errorf("the sign-out form's method %q, want post", m)
	}
	if got := text(one(t, all(form, "button"), "sign-out buttons")); got != "Sign out" {
		t.Errorf("the sign-out button %q, want Sign out", got)
	}

	body := w.Body.String()
	for _, leak := range []string{"192.0.2.", "Opera", "Android", "Mozilla", "127.0.0.1"} {
		if strings.Contains(body, leak) {
			t.Errorf("the page holds %q", leak)
		}
	}
	if got := w.Header().Get("Cross-Origin-Embedder-Policy"); got != "require-corp" {
		t.Errorf("Cross-Origin-Embedder-Policy %q, want require-corp", got)
	}
	wantCache(t, w, noStore, "the account page")
	wantNoInlineCode(t, doc, body)
}
