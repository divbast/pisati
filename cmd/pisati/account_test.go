// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"crypto/rand"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// TestServeSignedIn checks serve's site reads the sessions in the
// database it serves: a session started beside it is served the sign-in
// and security page, and signing out ends it.
func TestServeSignedIn(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	withSetupToken(t, s)
	v := s.serve(t)
	alice := makeAccount(t, s, "alice", account.RoleUser, account.StateActive)
	var c http.Cookie
	withStore(t, s.state, func(db *store.Store) {
		base, err := config.ParseBaseURL(s.env["PISATI_SERVER_BASE_URL"])
		if err != nil {
			t.Fatal(err)
		}
		sessions, err := app.NewSessions(db, time.Now, rand.Reader, base, app.SignInWays{}, slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		if c, err = sessions.Renew(t.Context(), alice.ID, auth.MethodPasskey,
			auth.Agent{Browser: auth.BrowserFirefox, System: auth.SystemLinux}); err != nil {
			t.Fatal(err)
		}
	})
	public := fmt.Sprintf("http://127.0.0.1:%d", s.public)
	// The tests' client, but that it shows each redirect, rather than
	// following it.
	shows := &http.Client{
		Transport: client.Transport,
		Timeout:   client.Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	// request sends method to path, with the session's cookie when
	// cookie is set, and returns the answer's status, Location and body.
	request := func(method, path string, cookie bool) (int, string, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, public+path, http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		if cookie {
			req.AddCookie(&c)
		}
		if method == http.MethodPost {
			req.Header.Set("Origin", s.env["PISATI_SERVER_BASE_URL"])
			req.Header.Set("Sec-Fetch-Site", "same-origin")
		}
		resp, err := shows.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if cerr := resp.Body.Close(); err != nil || cerr != nil {
			t.Fatal(err, cerr)
		}
		return resp.StatusCode, resp.Header.Get("Location"), string(body)
	}

	status, _, body := request(http.MethodGet, "/account", true)
	if status != http.StatusOK || !strings.Contains(body, "Sign-in and security") || !strings.Contains(body, "Firefox on Linux") {
		t.Errorf("GET /account signed in = %d; want 200 and the sign-in and security page, with the session:\n%s",
			status, body)
	}
	if status, location, _ := request(http.MethodGet, "/account", false); status != http.StatusSeeOther ||
		location != "/login?next=%2Faccount" {
		t.Errorf("GET /account signed out = %d to %q, want 303 to /login?next=%%2Faccount", status, location)
	}
	if status, location, _ := request(http.MethodPost, "/logout", true); status != http.StatusSeeOther || location != "/" {
		t.Errorf("POST /logout = %d to %q, want 303 to /", status, location)
	}
	if status, _, _ := request(http.MethodGet, "/account", true); status != http.StatusSeeOther {
		t.Errorf("GET /account after signing out = %d, want 303 to sign in", status)
	}
	if code := v.stop(); code != 0 {
		t.Errorf("serve exited %d:\n%s", code, v.stderr.String())
	}
}

// signInAnswer is what sendSignIn gets back: its status, Location and
// Retry-After, the session and device cookies it sets, if any, and its
// body.
type signInAnswer struct {
	status                     int
	location, retryAfter, body string
	session, device            *http.Cookie
}

// sendSignIn sends method to target with c, with body as a form and
// cookie when it is not nil, a POST from origin, and returns the answer.
func sendSignIn(t *testing.T, c *http.Client, target, origin, method string, body url.Values,
	cookie *http.Cookie,
) signInAnswer {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, target, strings.NewReader(body.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	if method == http.MethodPost {
		req.Header.Set("Origin", origin)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if cerr := resp.Body.Close(); err != nil || cerr != nil {
		t.Fatal(err, cerr)
	}
	a := signInAnswer{
		status: resp.StatusCode, location: resp.Header.Get("Location"), retryAfter: resp.Header.Get("Retry-After"),
		body: string(b),
	}
	for _, c := range resp.Cookies() {
		switch {
		case c.Value == "":
		case c.Name == "pisati-sid":
			a.session = c
		case c.Name == "pisati-device":
			a.device = c
		}
	}
	return a
}

// TestServeSignsInWithAPassword checks serve's site signs in with the
// password an account holds, through its own hasher: a wrong password
// gets the sign-in page again, and the right one a session, which, as the
// account has no second factor, is sent to set one up.
func TestServeSignsInWithAPassword(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	withSetupToken(t, s)
	v := s.serve(t)
	alice := makeAccount(t, s, "alice", account.RoleUser, account.StateActive)
	const typed = "correct horse battery staple"
	p, err := auth.ParsePassword(typed)
	if err != nil {
		t.Fatal(err)
	}
	var salt auth.Salt
	if _, err := rand.Read(salt[:]); err != nil {
		t.Fatal(err)
	}
	// Under the pepper serve made as it started, with the least params the
	// hash takes, so that the first check is quick: the hasher verifies
	// with the params a hash was made with, and then hashes the password
	// again with today's.
	var hash auth.Hash
	withKeyring(t, s, filepath.Join(s.state, "keys", "main.key"), func(db *store.Store, k *crypto.Keyring) {
		pepper, err := app.LoadPepper(t.Context(), db, k, rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		if hash, err = auth.HashPassword(p, pepper, salt, auth.Params{Memory: 8, Time: 1, Threads: 1}); err != nil {
			t.Fatal(err)
		}
	})
	execIn(t, s.state, `UPDATE users SET password_hash = ? WHERE id = ?`, hash.PHC(), alice.ID)

	public := fmt.Sprintf("http://127.0.0.1:%d", s.public)
	shows := &http.Client{
		Transport: client.Transport,
		Timeout:   client.Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	// send sends method to path, with body as a form and cookie when it is
	// not nil, and returns the answer.
	send := func(method, path string, body url.Values, cookie *http.Cookie) signInAnswer {
		t.Helper()
		return sendSignIn(t, shows, public+path, s.env["PISATI_SERVER_BASE_URL"], method, body, cookie)
	}
	form := func(password string) url.Values {
		f := url.Values{}
		f.Set("username", "alice")
		f.Set("password", password)
		return f
	}

	if a := send(http.MethodPost, "/login", form(typed+"!"), nil); a.status != http.StatusOK ||
		!strings.Contains(a.body, "The username or password is wrong.") || a.session != nil {
		t.Errorf("a wrong password = %d; want 200 and the page saying so, and no session:\n%s", a.status, a.body)
	}
	a := send(http.MethodPost, "/login", form(typed), nil)
	if a.status != http.StatusSeeOther || a.location != "/account" || a.session == nil {
		t.Fatalf("the right password = %d to %q, session cookie %t; want 303 to /account with one", a.status,
			a.location, a.session != nil)
	}
	if a.device == nil || a.device.MaxAge != 365*24*60*60 || !a.device.HttpOnly {
		t.Errorf("the right password set the device cookie %t; want one for a year, HttpOnly", a.device != nil)
	}
	var rehashed string
	withStore(t, s.state, func(db *store.Store) {
		if err := db.DB().QueryRowContext(t.Context(), `SELECT password_hash FROM users WHERE id = ?`, alice.ID).
			Scan(&rehashed); err != nil {
			t.Fatal(err)
		}
	})
	if !strings.HasPrefix(rehashed, "$argon2id$v=19$m=65536,t=3,p=4,pepper=1$") {
		t.Errorf("after the right password, the stored hash is %s; want it made again with today's params",
			strings.SplitAfterN(rehashed, "$", 5)[3])
	}
	if got := send(http.MethodGet, "/account", nil, a.session); got.status != http.StatusSeeOther ||
		got.location != "/enrol" {
		t.Errorf("GET /account with the new session = %d to %q; want 303 to /enrol, to set up a second factor",
			got.status, got.location)
	}

	// Two sign-in steps so far, from one address: 23 more, at the second
	// step with no flow, which hashes nothing and passes the same limiter,
	// then the sign-in's own limiter refuses the 26th.
	for i := range 23 {
		code := url.Values{}
		code.Set("code", "123456")
		if got := send(http.MethodPost, "/login/code", code, nil); got.status != http.StatusOK {
			t.Fatalf("sign-in step number %d = %d, want 200", i+3, got.status)
		}
	}
	// serve reads the real clock, so the bucket may have refilled part of
	// a token meanwhile: the wait is at most the 12 s one token takes.
	got := send(http.MethodPost, "/login", form(typed), nil)
	if wait, err := strconv.Atoi(got.retryAfter); got.status != http.StatusTooManyRequests || err != nil || wait < 1 ||
		wait > 12 {
		t.Errorf("the 26th sign-in step = %d, Retry-After %q; want 429, and a wait of 1 to 12 seconds", got.status,
			got.retryAfter)
	}
	if code := v.stop(); code != 0 {
		t.Errorf("serve exited %d:\n%s", code, v.stderr.String())
	}
}
