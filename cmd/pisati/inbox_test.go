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

	"github.com/pisati-platform/pisati/internal/activitypub/httpsig"
	"github.com/pisati-platform/pisati/internal/testtier"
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
			// The inbox refuses a body this large on its Content-Length
			// alone, and closes the connection without reading it. The
			// client waits for that answer before it sends the body, so
			// no write of the body can meet a closed connection.
			{"257 KiB", inboxSend{
				body: drop + strings.Repeat(" ", 256<<10), key: key, header: map[string]string{"Expect": "100-continue"},
			}, http.StatusRequestEntityTooLarge},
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
// inboxes spend from the inboxes' limiter alone: posts from one address
// are sent until the first is refused, and every one before it passed,
// past the page limiter's 40 and the inbox limiter's 200, and a page
// after them is not refused. A request to a federation path that no
// federation route takes, by its method, spends from the page limiter: a
// GET of an inbox, a PUT of an actor. Each loop runs until the first
// refusal, bounded far above the bursts, so that slow requests, which let
// a limiter refill, only make it run longer.
func TestFederationRoutesSkipThePageLimiter(t *testing.T) {
	testtier.Slow(t)
	s := httpsSite(t)
	s.mustRun(t, "settings", "set", "federation", "on")
	s.serve(t)
	passed := untilRefused(t, func() int {
		status, _ := postInbox(t, s, inboxSend{path: "/inbox", body: drop})
		// The inbox answers each it lets on: it has no signature.
		if status != http.StatusTooManyRequests && status != http.StatusUnauthorized {
			t.Fatalf("a post to the inbox = %d, want 401 from the inbox", status)
		}
		return status
	})
	// The page limiter would have refused the 41st; the inbox limiter
	// refuses none of its first 200.
	if passed < 200 {
		t.Errorf("the inbox refused post %d, want none of the first 200 refused", passed+1)
	}
	status, _ := get(t, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/no/such/page", s.public))
	if status == http.StatusTooManyRequests {
		t.Error("a page after the posts to the inbox was refused, 429, want the page limiter unspent by them")
	}
	// A GET of an inbox, which no federation route takes, spends from the
	// page limiter: it refuses one, and none of the first 39 after the page.
	inboxGET := fmt.Sprintf("http://127.0.0.1:%d/inbox", s.public)
	gets := untilRefused(t, func() int {
		status, _ := get(t, http.MethodGet, inboxGET)
		return status
	})
	if gets < 39 {
		t.Errorf("GET %d of the inbox was refused, want none of the first 39 refused", gets+1)
	}
	// A PUT of the site's actor sent once the page limiter refused is
	// refused too. A token the limiter gained between them lets it pass,
	// so the limiter is spent again and the PUT sent again.
	put := func() int {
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
		return resp.StatusCode
	}
	for range 20 {
		if put() == http.StatusTooManyRequests {
			return
		}
		untilRefused(t, func() int {
			status, _ := get(t, http.MethodGet, inboxGET)
			return status
		})
	}
	t.Error("20 PUTs of the site's actor, each once the page limiter ran out, passed, want 429")
}

// untilRefused calls send until it answers 429, at most 2,000 times, far
// past any limiter's burst, and returns how many times it did not. It
// fails the test when none was refused.
func untilRefused(t *testing.T, send func() int) int {
	t.Helper()
	const most = 2000
	for n := range most {
		if send() == http.StatusTooManyRequests {
			return n
		}
	}
	t.Fatalf("%d requests from one address passed, want a limiter to refuse some", most)
	return most
}
