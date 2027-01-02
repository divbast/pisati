// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/indieauth"
	"github.com/pisati-platform/pisati/internal/indieweb"
	"github.com/pisati-platform/pisati/internal/testtier"
)

func appPost(path string) apiCall {
	return apiCall{
		method: http.MethodPost, path: path, body: "grant_type=password",
		header: map[string]string{"Content-Type": "application/x-www-form-urlencoded"},
	}
}

func wantOAuth(t *testing.T, path string, a answer, status int, code indieauth.ErrorCode) {
	t.Helper()
	wantAPIAnswer(t, path, a)
	var e indieauth.EndpointError
	if a.status != status || a.header.Get("Content-Type") != "application/json" ||
		json.Unmarshal([]byte(a.body), &e) != nil || e.Code != code {
		t.Errorf("%s returned %d %s, want %d %s", path, a.status, e.Code, status, code)
	}
}

func TestProgramsMayPostWithoutHeaders(t *testing.T) {
	testtier.Slow(t)
	s := newAPISite(t)
	s.mustRun(t, "settings", "set", "apps", "on")
	s.stopClock()
	s.serve(t)
	for _, path := range []string{indieweb.TokenPath, indieweb.AuthorizePath, indieweb.RevokePath} {
		rq := appPost(path)
		code := indieauth.ErrUnsupportedGrantType
		if path == indieweb.RevokePath {
			code = indieauth.ErrInvalidRequest
		}
		wantOAuth(t, path, call(t, s, rq), http.StatusBadRequest, code)
		rq.header["Origin"] = "https://evil.example"
		wantOAuth(t, path, call(t, s, rq), http.StatusForbidden, indieauth.ErrInvalidRequest)
	}
	wantSitePage(t, "the consent form", call(t, s, appPost("/_/indieauth/consent")), http.StatusForbidden)
	doc := apiCall{method: http.MethodGet, path: indieweb.MetadataPath}
	if a := call(t, s, doc); a.status != http.StatusOK {
		t.Fatalf("metadata returned %d", a.status)
	}
	var refused answer
	untilRefused(t, func() int { refused = call(t, s, doc); return refused.status })
	wantOAuth(t, doc.path, refused, http.StatusTooManyRequests, indieauth.ErrTemporarilyUnavailable)
	if refused.header.Get("Retry-After") == "" {
		t.Fatal("missing Retry-After")
	}
}

func TestEndpointsNeverSeeTheSession(t *testing.T) {
	testtier.Slow(t)
	s := newAPISite(t)
	c := makeAPICaller(t, s, "uma")
	seen := int(time.Now().Add(-10 * time.Minute).UnixMilli())
	execIn(t, s.state, `UPDATE sessions SET last_seen_at = ? WHERE user_id = ?`, seen, c.acct.ID)
	v := s.serve(t)
	theme := map[string]string{"Cookie": "pisati-theme=dark"}
	sameServed(t, "disabled metadata with a theme", call(t, s, apiCall{method: http.MethodGet, path: indieweb.MetadataPath, header: theme}),
		call(t, s, apiCall{method: http.MethodGet, path: "/.missing"}))
	if v.stop() != 0 {
		t.Fatal("serve failed")
	}
	s.mustRun(t, "settings", "set", "apps", "on")
	v = s.serve(t)
	for _, rq := range []apiCall{
		{method: http.MethodGet, path: indieweb.MetadataPath},
		appPost(indieweb.TokenPath), appPost(indieweb.AuthorizePath), appPost(indieweb.RevokePath),
		{method: http.MethodGet, path: indieweb.MicropubPath},
		appPost(indieweb.MicropubPath),
	} {
		without := call(t, s, rq)
		rq.cookie = c.cookie
		with := call(t, s, rq)
		if with.header.Get("Set-Cookie") != "" || with.header.Get("Content-Security-Policy") != apiPolicy {
			t.Errorf("unexpected headers on %s", rq.path)
		}
		sameServed(t, rq.path, with, without)
	}
	if v.stop() != 0 {
		t.Fatal("serve failed")
	}
	if lastSeen(t, s, c) != seen {
		t.Error("app requests touched the session")
	}
}
