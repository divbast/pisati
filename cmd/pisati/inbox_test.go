// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/divbast/pisati/internal/activitypub/httpsig"
	"github.com/divbast/pisati/internal/testtier"
)

// inboxSend is a post to an inbox of a served site, as another server
// sends one.
type inboxSend struct {
	path string
	body string
	// contentType is the post's Content-Type: ActivityPub's when "".
	contentType string
	// key signs the post when its Private is not nil.
	key httpsig.Key
	// header holds headers beyond a server's.
	header map[string]string
}

// postInbox sends p to s's public listener, and returns the status and
// the Content-Type of the answer, failing the test when there was none.
func postInbox(t *testing.T, s *site, p inboxSend) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost,
		fmt.Sprintf("http://127.0.0.1:%d%s", s.public, p.path), strings.NewReader(p.body))
	if err != nil {
		t.Fatal(err)
	}
	// The site's own address, which a signature covers.
	req.Host = "blog.example"
	req.Header.Set("Content-Type", "application/activity+json")
	if p.contentType != "" {
		req.Header.Set("Content-Type", p.contentType)
	}
	if p.key.Private != nil {
		signed := req.Clone(t.Context())
		signed.URL.Host = req.Host
		if err := httpsig.SignCavage(signed, []byte(p.body), p.key, time.Now()); err != nil {
			t.Fatalf("SignCavage: %v", err)
		}
		req.Header = signed.Header
	}
	for k, v := range p.header {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", p.path, err)
	}
	_, err = io.Copy(io.Discard, resp.Body)
	if err := errors.Join(err, resp.Body.Close()); err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, resp.Header.Get("Content-Type")
}

// drop is an activity the inbox drops before it fetches its signer's key:
// a Delete of another account than its actor.
const drop = `{"@context":"https://www.w3.org/ns/activitystreams","id":"https://social.example/d/1","type":"Delete",` +
	`"actor":"https://social.example/users/u","object":"https://social.example/users/other"}`

// remoteKey returns a key of an account on host, which no server serves.
func remoteKey(t *testing.T, host string) httpsig.Key {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return httpsig.Key{ID: "https://" + host + "/users/u#main-key", Private: k}
}

// TestInboxStatusesThroughServe: pisati serve's inboxes, through every
// layer before them, take a post from another server, which carries
// neither Sec-Fetch-Site nor Origin, and answer it as the inbox does,
// while a post from a browser on another site is refused, and both
// inboxes are missing routes while federation is off.
func TestInboxStatusesThroughServe(t *testing.T) {
	testtier.Slow(t)
	s := httpsSite(t)
	s.mustRun(t, "federation", "block", "blocked.example")
	key, blocked := remoteKey(t, "social.example"), remoteKey(t, "blocked.example")
	follow := `{"@context":"https://www.w3.org/ns/activitystreams","id":"https://blocked.example/f/1","type":"Follow",` +
		`"actor":"https://blocked.example/users/u","object":"https://blog.example/actor"}`
	paths := []string{"/inbox", "/users/aaaaaaaaaaaaaaaaaaaaaaaaaa/inbox"}

	off := s.serve(t)
	for _, path := range paths {
		if status, ct := postInbox(t, s, inboxSend{path: path, body: drop, key: key}); status != http.StatusNotFound ||
			!strings.HasPrefix(ct, "text/html") {
			t.Errorf("POST %s, federation off = %d %q, want the 404 page", path, status, ct)
		}
	}
	off.stop()

	s.mustRun(t, "settings", "set", "federation", "on")
	s.serve(t)
	for _, path := range paths {
		for _, tc := range []struct {
			what   string
			send   inboxSend
			status int
		}{
			{"a dropped activity", inboxSend{body: drop, key: key}, http.StatusAccepted},
			{"an unsigned one", inboxSend{body: drop}, http.StatusUnauthorized},
			{"a blocked server's", inboxSend{body: follow, key: blocked}, http.StatusForbidden},
			{"an HTML body", inboxSend{body: "<p>hi</p>", contentType: "text/html", key: key}, http.StatusUnsupportedMediaType},
			{"a body that is not JSON", inboxSend{body: "not JSON", key: key}, http.StatusBadRequest},
			{"257 KiB", inboxSend{body: drop + strings.Repeat(" ", 256<<10), key: key}, http.StatusRequestEntityTooLarge},
			{"one from a browser on another site", inboxSend{
				body: drop, key: key, header: map[string]string{"Sec-Fetch-Site": "cross-site"},
			}, http.StatusForbidden},
			{"one from another origin", inboxSend{
				body: drop, key: key, header: map[string]string{"Origin": "https://elsewhere.example"},
			}, http.StatusForbidden},
		} {
			tc.send.path = path
			if status, _ := postInbox(t, s, tc.send); status != tc.status {
				t.Errorf("%s to %s = %d, want %d", tc.what, path, status, tc.status)
			}
		}
	}
}

// TestFederationRoutesSkipThePageLimiter: pisati serve's posts to the
// inboxes spend from the inboxes' limiter alone: 200 of them from one
// address pass, past the page limiter's 40, the next ones are refused, by
// the inbox limiter, and a page after them is not. A request to a
// federation path that no federation route takes, by its method, spends
// from the page limiter: a GET of an inbox, a PUT of an actor.
func TestFederationRoutesSkipThePageLimiter(t *testing.T) {
	testtier.Slow(t)
	s := httpsSite(t)
	s.mustRun(t, "settings", "set", "federation", "on")
	s.serve(t)
	send := func() int {
		status, _ := postInbox(t, s, inboxSend{path: "/inbox", body: drop})
		return status
	}
	for i := range 200 {
		// The inbox answers each: it has no signature.
		if status := send(); status != http.StatusUnauthorized {
			t.Fatalf("post %d to the inbox = %d, want 401 from the inbox, within its limiter's 200", i+1, status)
		}
	}
	refused := false
	for range 100 {
		if send() == http.StatusTooManyRequests {
			refused = true
			break
		}
	}
	if !refused {
		t.Error("300 posts to the inbox from one address passed, want the inbox limiter to refuse some")
	}
	status, _ := get(t, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/no/such/page", s.public))
	if status == http.StatusTooManyRequests {
		t.Error("a page after the posts to the inbox was refused, 429, want the page limiter unspent by them")
	}
	// A GET of an inbox, which no federation route takes, spends from the
	// page limiter: its burst of 40 runs out.
	refused = false
	for range 50 {
		if status, _ := get(t, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/inbox", s.public)); status == http.StatusTooManyRequests {
			refused = true
			break
		}
	}
	if !refused {
		t.Error("50 GETs of the inbox passed, want the page limiter to refuse some")
	}
	// Same-origin, so that the cross-origin check lets it on.
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPut, fmt.Sprintf("http://127.0.0.1:%d/actor", s.public), http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Errorf("a PUT of the site's actor, once the page limiter ran out = %d, want 429", resp.StatusCode)
	}
}
