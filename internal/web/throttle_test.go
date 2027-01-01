// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
)

// deviceCookie is the device cookie, as the site serves it over https.
const deviceCookie = "__Host-device"

// wrongPhrase is a password of the right form that no test account has.
const wrongPhrase = "wrong horse battery staple"

// throttledAt is when the throttle tests' clocks start.
var throttledAt = time.Date(2026, time.November, 27, 9, 0, 0, 0, time.UTC)

// wantHeldBack fails the test unless w is the page heading the step that
// the throttle held back, with 429, a Retry-After of seconds, stored by
// no cache, whose alert is says, and returns its document.
func wantHeldBack(t *testing.T, w *httptest.ResponseRecorder, title, seconds, says string) *html.Node {
	t.Helper()
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != seconds {
		t.Fatalf("the held-back step = %d, Retry-After %q; want 429, %s; body:\n%s", w.Code,
			w.Header().Get("Retry-After"), seconds, w.Body.String())
	}
	doc := parse(t, w)
	if got := heading(t, doc); got != title {
		t.Errorf("the held-back step's heading is %q, want %q", got, title)
	}
	alerts := byAttr(doc, "p", "role", "alert")
	if got := text(one(t, alerts, "alerts")); got != says {
		t.Errorf("the held-back step's alert says %q, want %q", got, says)
	}
	wantCache(t, w, noStore, "the held-back step")
	wantIsolated(t, w, "the held-back step")
	wantNoSessionSet(t, w, "the held-back step")
	return doc
}

// attributesOf returns c's attributes, but its value, which is a secret,
// for a test's message; "no cookie" for nil.
func attributesOf(c *http.Cookie) string {
	if c == nil {
		return "no cookie"
	}
	return fmt.Sprintf("%s, Max-Age %d, HttpOnly %t, Secure %t, SameSite %v, Path %q", c.Name, c.MaxAge, c.HttpOnly,
		c.Secure, c.SameSite, c.Path)
}

// TestThrottledPageSaysSeconds: a sign-in the throttle holds back gets
// the sign-in page again, saying how many seconds to wait, in the plural
// form the count takes, alike for a name that has an account and one that
// has none.
func TestThrottledPageSaysSeconds(t *testing.T) {
	t.Parallel()

	clock := newTestClock(throttledAt)
	p := newPisati(t, options{clock: clock.now})
	p.password(p.account("alice", account.RoleUser), phrase)
	for _, name := range []string{"alice", "zoe"} {
		for range 6 {
			if w := p.post("/login", fields(name, wrongPhrase, "")); w.Code != http.StatusOK {
				t.Fatalf("a free wrong password of %s = %d, want 200", name, w.Code)
			}
		}
	}
	page := func(w *httptest.ResponseRecorder, typed string) string {
		t.Helper()
		body := strings.ReplaceAll(w.Body.String(), nonceOf(t, w), "NONCE")
		return strings.ReplaceAll(body, `value="`+html.EscapeString(typed)+`"`, `value="NAME"`)
	}
	alice := p.post("/login", fields("alice", phrase, ""))
	doc := wantHeldBack(t, alice, "Sign in", "2", "Too many tries. Try again in 2 seconds.")
	if v, _ := attr(one(t, byAttr(doc, "input", "name", "username"), "username fields"), "value"); v != "alice" {
		t.Errorf("the username field holds %q, want alice, as typed", v)
	}
	if _, ok := attr(one(t, byAttr(doc, "input", "name", "password"), "password fields"), "value"); ok {
		t.Error("the password field has a value")
	}
	zoe := p.post("/login", fields("zoe", phrase, ""))
	wantHeldBack(t, zoe, "Sign in", "2", "Too many tries. Try again in 2 seconds.")
	if a, z := page(alice, "alice"), page(zoe, "zoe"); a != z {
		t.Errorf("a name with no account is held back with another page:\n%s\nwant:\n%s", z, a)
	}

	clock.set(throttledAt.Add(time.Second))
	wantHeldBack(t, p.post("/login", fields("alice", phrase, "")), "Sign in", "1", "Too many tries. Try again in 1 second.")
	clock.set(throttledAt.Add(1500 * time.Millisecond))
	wantHeldBack(t, p.post("/login", fields("alice", phrase, "")), "Sign in", "1", "Too many tries. Try again in 1 second.")
}

// TestThrottledCodeKeepsTheStep: a code the throttle holds back gets the
// second step's page again, saying how long to wait, and the step is kept
// for the code once the wait has passed.
func TestThrottledCodeKeepsTheStep(t *testing.T) {
	t.Parallel()

	clock := newTestClock(throttledAt)
	p := newPisati(t, options{clock: clock.now})
	alice, key := p.withCode("alice")
	flow := p.toCode("alice", "")
	for range 5 {
		p.submitCode(p.otherCode(), "", flow)
	}
	flow = p.toCode("alice", "", flow)
	p.submitCode(p.otherCode(), "", flow)

	w := p.submitCode(p.code(key), "", flow)
	wantHeldBack(t, w, "Enter your code", "2", "Too many tries. Try again in 2 seconds.")
	if _, set := setCookie(t, w, flowCookie); set {
		t.Errorf("the held-back code touched the flow cookie: %q", w.Header().Values("Set-Cookie"))
	}
	clock.set(throttledAt.Add(2 * time.Second))
	p.wantSignedIn(p.submitCode(p.code(key), "", flow), alice, "/account")
}

// TestSignInLimiterPerIP: every step of a sign-in passes one limiter per
// address, 25 requests in 5 minutes: the 26th is refused with 429, and
// another address is not.
func TestSignInLimiterPerIP(t *testing.T) {
	t.Parallel()

	clock := newTestClock(throttledAt)
	p := newPisati(t, options{clock: clock.now})
	const one, other = "192.0.2.1:1234", "198.51.100.7:4321"
	post := func(target string, form url.Values, remote string) *httptest.ResponseRecorder {
		t.Helper()
		return p.do(request{method: http.MethodPost, target: target, body: form.Encode(), remote: remote})
	}
	for i := range 25 {
		// A name each, so that no account's throttle is what answers.
		if w := post("/login", fields("someone"+strconv.Itoa(i), phrase, ""), one); w.Code != http.StatusOK {
			t.Fatalf("sign-in number %d from one address = %d, want 200", i+1, w.Code)
		}
	}
	// The code an enrolling session proves its account's second factor
	// with is a step too, for a visitor with that session, and so is the
	// app's form, which may check the current password; and a step-up,
	// and each form of the account's page that checks the current
	// credential, for a full session.
	enrolling := p.signIn(p.account("rae", account.RoleUser), auth.MethodEnrolment, firefoxOnMac)
	full := p.signIn(p.account("sam", account.RoleUser), auth.MethodPasswordTOTP, firefoxOnMac)
	for target, session := range map[string]*http.Cookie{
		"/login": enrolling, "/login/code": enrolling, "/enrol/prove": enrolling, "/enrol/totp": enrolling,
		"/account/confirm": full, "/account/password": full, "/account/password/remove": full, "/account/totp": full,
		"/account/totp/remove": full, "/account/recovery-codes": full,
	} {
		form := url.Values{"username": {"someone"}, "password": {phrase}, "code": {"123456"}}
		w := p.do(request{
			method: http.MethodPost, target: target, body: form.Encode(), remote: one,
			cookies: []*http.Cookie{session},
		})
		if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "12" ||
			w.Header().Get("Cache-Control") != noStore {
			t.Errorf("POST %s after 25 from one address = %d, Retry-After %q, Cache-Control %q; want 429, 12, no-store",
				target, w.Code, w.Header().Get("Retry-After"), w.Header().Get("Cache-Control"))
		}
	}
	if w := post("/login", fields("someone", phrase, ""), other); w.Code != http.StatusOK {
		t.Errorf("a sign-in from another address = %d, want 200", w.Code)
	}
	if w := p.do(request{target: "/login", remote: one}); w.Code != http.StatusOK {
		t.Errorf("GET /login from the address refused = %d, want 200: the page is no step", w.Code)
	}
}

// TestSignInLimitedByTheDay: at the pace the 5-minute limit allows, a
// step every 12 s from one address, the day's limit refuses once its 200
// and what it gained meanwhile are spent, with its own wait, longer than
// the 12 s of the 5-minute one; another address passes.
func TestSignInLimitedByTheDay(t *testing.T) {
	t.Parallel()

	clock := newTestClock(throttledAt)
	p := newPisati(t, options{clock: clock.now})
	const one, other = "192.0.2.1:1234", "198.51.100.7:4321"
	step := func(remote string) *httptest.ResponseRecorder {
		t.Helper()
		// The second step with no flow, which hashes nothing.
		return p.do(request{
			method: http.MethodPost, target: "/login/code", body: url.Values{"code": {"123456"}}.Encode(),
			remote: remote,
		})
	}
	served := 0
	var w *httptest.ResponseRecorder
	for range 400 {
		if w = step(one); w.Code != http.StatusOK {
			break
		}
		served++
		clock.set(clock.now().Add(12 * time.Second))
	}
	retry, err := strconv.Atoi(w.Header().Get("Retry-After"))
	if w.Code != http.StatusTooManyRequests || err != nil || retry <= 12 || w.Header().Get("Cache-Control") != noStore {
		t.Fatalf("after %d steps, the refusal = %d, Retry-After %q, Cache-Control %q; want 429, the day's wait, no-store",
			served, w.Code, w.Header().Get("Retry-After"), w.Header().Get("Cache-Control"))
	}
	if served < 200 || served > 210 {
		t.Errorf("%d steps were served before the day's limit refused, want 200 and what it gained in about 40 minutes",
			served)
	}
	if w := step(other); w.Code != http.StatusOK {
		t.Errorf("a step from another address = %d, want 200", w.Code)
	}
}

// TestSignInSetsDeviceCookie: a sign-in sets the device cookie, and the
// browser's next sign-in, which sends it back, gets a new token in its
// place; a sign-in to another account adds that account's token beside
// it, at the second step too, so a wrong code from that browser counts on
// its own counter. Over https, a cookie of the name without its prefix is
// not read, and no cookie's value is ever logged.
func TestSignInSetsDeviceCookie(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	alice := p.account("alice", account.RoleUser)
	p.password(alice, phrase)
	w := p.post("/login", fields("alice", phrase, ""))
	p.wantSignedIn(w, alice, "/account")
	c, ok := setCookie(t, w, deviceCookie)
	if !ok || c.MaxAge != 365*24*60*60 || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" {
		t.Fatalf("the sign-in's device cookie: set %t; want one for a year, HttpOnly, Secure, Lax, at /: %s", ok,
			attributesOf(c))
	}

	again := p.post("/login", fields("alice", phrase, ""), requestCookie(c.Name, c.Value))
	p.wantSignedIn(again, alice, "/account")
	next, ok := setCookie(t, again, deviceCookie)
	if !ok || next.Value == c.Value || next.MaxAge != c.MaxAge {
		t.Fatalf("the next sign-in's device cookie: set %t, a new token %t; want a new one for a year: %s", ok,
			ok && next.Value != c.Value, attributesOf(next))
	}

	// The browser signs in to bob too, through both steps, and gets a new
	// cookie again; then its own wrong codes and passwords count on its
	// counter at bob, and nothing on any name's.
	bob, key := p.withCode("bob")
	flow := p.toCode("bob", "", requestCookie(next.Name, next.Value))
	signedIn := p.submitCode(p.code(key), "", flow, requestCookie(next.Name, next.Value))
	p.wantSignedIn(signedIn, bob, "/account")
	last, ok := setCookie(t, signedIn, deviceCookie)
	parts := strings.Split(last.Value, ".")
	if !ok || len(parts) != 2 || parts[0] != next.Value {
		t.Fatalf("the second step's sign-in set the device cookie %t, with %d tokens; want alice's, as it was, then "+
			"bob's new one", ok, len(parts))
	}
	device := requestCookie(last.Name, last.Value)
	tok, _ := auth.ParseToken(parts[1])
	d := tok.Digest()
	flow = p.toCode("bob", "", device)
	p.submitCode(p.otherCode(), "", flow, device)
	p.post("/login", fields("bob", wrongPhrase, ""), device)
	if n := countRows(t, p, `SELECT failures FROM device_cookies WHERE token_hash = ? AND user_id = ?`, d[:], bob.ID); n != 2 {
		t.Errorf("bob's browser's counter holds %d failures after a wrong code and a wrong password, want 2", n)
	}
	if n := countRows(t, p, `SELECT count(*) FROM name_failures`); n != 0 {
		t.Errorf("%d names have counters, want none: the browser judged both", n)
	}
	p.post("/login", fields("bob", wrongPhrase, ""), requestCookie("pisati-device", last.Value))
	if n := countRows(t, p, `SELECT count(*) FROM name_failures`); n != 1 {
		t.Errorf("after a wrong password with the unprefixed cookie, %d names have counters, want bob's", n)
	}
	for _, v := range append([]string{c.Value, next.Value}, parts...) {
		if strings.Contains(p.logs.String(), v) {
			t.Error("the log holds a device cookie's token")
		}
	}
}
