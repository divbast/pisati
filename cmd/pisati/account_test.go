// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"crypto/rand"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/config"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/store"
)

// TestServeSignedIn checks serve's site reads the sessions in the
// database it serves: a session started beside it is served the sign-in
// and security page, and signing out ends it.
func TestServeSignedIn(t *testing.T) {
	s := newSite(t)
	v := s.serve(t)
	alice := makeAccount(t, s.state, "alice", account.RoleUser, account.StateActive)
	var c http.Cookie
	withStore(t, s.state, func(db *store.Store) {
		base, err := config.ParseBaseURL(s.env["PISATI_SERVER_BASE_URL"])
		if err != nil {
			t.Fatal(err)
		}
		sessions, err := app.NewSessions(db, time.Now, rand.Reader, base, slog.New(slog.DiscardHandler))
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
