// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"encoding/base64"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/httpx"
)

// TestNoSecretLogged signs in with a known name, password and code, as
// serve's chain serves a browser, with every middleware that logs, at
// debug level, and through every record this task's logging adds: wrong
// passwords and codes, a sign-in, a change of browser, a bad session
// cookie, and a sign-out. No record holds a name typed, a password, a
// code, or a cookie's value.
func TestNoSecretLogged(t *testing.T) {
	t.Parallel()

	clock := newTestClock(time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC))
	p := newPisati(t, options{clock: clock.now, level: slog.LevelDebug})
	h := httpx.Chain(p.h, httpx.RequestID(), httpx.Recover(p.log, httpx.PathMask{}), httpx.AccessLog(p.log, clock.now, httpx.PathMask{}))
	const (
		name    = "zephyrine"
		phrase  = "a known passphrase for the log test"
		wrong   = "not the passphrase at all"
		unknown = "stranger-name"
	)
	z := p.account(name, account.RoleUser)
	p.password(z, phrase)
	var raw [20]byte
	for i := range raw {
		raw[i] = byte(i + 1)
	}
	key, err := auth.NewTOTPKey(raw)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := p.keys.Seal(key.Raw(), app.TOTPField().Assoc(int64(z.ID)))
	if err != nil {
		t.Fatal(err)
	}
	p.exec(`UPDATE users SET totp_secret = ?, totp_last_step = ?, enrolled_at = 1 WHERE id = ?`, sealed,
		int64(auth.StepOf(clock.now()))-1, z.ID)
	recovery := p.recoveryCodes(z)[0].Reveal()
	code := p.code(key)
	n, err := strconv.Atoi(code)
	if err != nil {
		t.Fatal(err)
	}
	wrongCode := fmt.Sprintf("%06d", (n+1)%1_000_000)

	var cookies []string
	send := func(method, target, body, ua string, sent ...*http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequestWithContext(t.Context(), method, target, strings.NewReader(body))
		r.Host = host
		r.Header.Set("User-Agent", ua)
		if method == http.MethodPost {
			r.Header.Set("Sec-Fetch-Site", "same-origin")
			r.Header.Set("Origin", origin)
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		for _, c := range sent {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		for _, c := range w.Result().Cookies() {
			if c.Value != "" {
				cookies = append(cookies, c.Value)
			}
		}
		return w
	}
	form := func(fields ...string) string {
		v := make([]string, 0, len(fields)/2)
		for i := 0; i+1 < len(fields); i += 2 {
			v = append(v, fields[i]+"="+strings.ReplaceAll(fields[i+1], " ", "+"))
		}
		return strings.Join(v, "&")
	}

	send(http.MethodPost, "/login", form("username", name, "password", wrong), firefoxMacUA)
	send(http.MethodPost, "/login", form("username", unknown, "password", phrase), firefoxMacUA)
	w := send(http.MethodPost, "/login", form("username", name, "password", phrase), firefoxMacUA)
	flow, ok := setCookie(t, w, flowCookie)
	if !ok {
		t.Fatalf("the right password set no flow cookie: %d", w.Code)
	}
	send(http.MethodPost, "/login/code", form("code", wrongCode), firefoxMacUA, requestCookie(flow.Name, flow.Value))
	w = send(http.MethodPost, "/login/code", form("code", code), firefoxMacUA, requestCookie(flow.Name, flow.Value))
	sess, ok := setCookie(t, w, sessionCookie)
	if !ok || w.Code != http.StatusSeeOther {
		t.Fatalf("the right code = %d, set a session %t; want 303 and one", w.Code, ok)
	}
	signedIn := requestCookie(sess.Name, sess.Value)
	send(http.MethodGet, "/account", "", chromeWindows, signedIn)
	tampered := forged(sess.Value)
	send(http.MethodGet, "/", "", firefoxMacUA, requestCookie(sessionCookie, tampered))
	send(http.MethodPost, "/logout", "", firefoxMacUA, signedIn)
	// A recovery code in place of the code, from another browser.
	w = send(http.MethodPost, "/login", form("username", name, "password", phrase), chromeWindows)
	flow, ok = setCookie(t, w, flowCookie)
	if !ok {
		t.Fatalf("the right password again set no flow cookie: %d", w.Code)
	}
	if w = send(http.MethodPost, "/login/code", form("code", recovery), chromeWindows, requestCookie(flow.Name, flow.Value)); w.Code != http.StatusSeeOther {
		t.Fatalf("the recovery code = %d, want 303", w.Code)
	}
	// A name's guesses past its free ones, the last held back.
	for range 7 {
		w = send(http.MethodPost, "/login", form("username", unknown, "password", wrong), firefoxMacUA)
	}
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("the seventh guess = %d, want 429", w.Code)
	}
	cookies = append(cookies, tampered)

	records := p.records()
	// The records this test is about are there, so that none is missed.
	for _, msg := range []string{
		"sign-in refused, and counted as a failed try for its name or its browser",
		"sign-in held back, as too many tries failed before it, and told to wait", "session started", agentChanged,
		badCookies, "session ended", "request answered",
	} {
		if !slices.ContainsFunc(records, func(r map[string]any) bool { return r["msg"] == msg }) {
			t.Errorf("no record %q was logged", msg)
		}
	}
	digits := func(s string) *regexp.Regexp { return regexp.MustCompile(`(^|\D)` + s + `(\D|$)`) }
	codes := []*regexp.Regexp{digits(code), digits(wrongCode)}
	words := append([]string{
		name, unknown, phrase, wrong, strings.ReplaceAll(phrase, " ", "+"), recovery,
		strings.ReplaceAll(recovery, "-", ""),
	}, cookies...)
	for _, r := range records {
		for k, v := range r {
			if k == "time" {
				continue
			}
			s := fmt.Sprint(v)
			for _, word := range words {
				if strings.Contains(s, word) {
					t.Errorf("the record %v holds %q, in %s", r, word, k)
				}
			}
			for _, re := range codes {
				if re.MatchString(s) {
					t.Errorf("the record %v holds a code, in %s", r, k)
				}
			}
		}
	}
}

// forged returns value, a session token as its cookie spells it, with
// each of its last two characters replaced by one it is not, so that it
// is still the spelling of a token, and never the token itself.
func forged(value string) string {
	n := len(value)
	// The last character of 32 bytes in unpadded base64 holds 4 bits, so
	// it takes A or E, which leave the others clear.
	other := func(c, a, b byte) string {
		if c == a {
			return string(b)
		}
		return string(a)
	}
	return value[:n-2] + other(value[n-2], 'A', 'B') + other(value[n-1], 'A', 'E')
}

// TestForgedNeverTheToken: the cookie TestNoSecretLogged forges differs
// from the token it is forged from, whatever that token's last two
// characters are, the ones it replaces among them, and is still the
// spelling of a token.
func TestForgedNeverTheToken(t *testing.T) {
	t.Parallel()

	head := strings.Repeat("x", 41)
	for _, tail := range []string{"AA", "AE", "BA", "QM", "_w"} {
		value := head + tail
		got := forged(value)
		if got == value || got[:len(head)] != head {
			t.Errorf("forged(...%s) = ...%s, want the same head and another tail", tail, got[len(head):])
		}
		if b, err := base64.RawURLEncoding.Strict().DecodeString(got); err != nil || len(b) != 32 {
			t.Errorf("forged(...%s) = ...%s, which spells no token: %d bytes, %v", tail, got[len(head):], len(b), err)
		}
	}
}
