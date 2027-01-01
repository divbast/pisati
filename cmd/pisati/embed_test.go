// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/testtier"
)

func TestEmbedNeverSeesTheSession(t *testing.T) {
	testtier.Slow(t)
	s := newAPISite(t)
	c := makeAPICaller(t, s, "ida")
	seen := int(time.Now().Add(-10 * time.Minute).UnixMilli())
	execIn(t, s.state, `UPDATE sessions SET last_seen_at = ? WHERE user_id = ?`, seen, c.acct.ID)
	v := s.serve(t)
	fetch := func(path string) answer {
		a := call(t, s, apiCall{method: http.MethodGet, path: path, cookie: c.cookie})
		if a.header.Get("Set-Cookie") != "" {
			t.Error(path, "set a cookie")
		}
		return a
	}
	data := fetch("/_/oembed")
	if data.status != 404 || data.header.Get("Content-Security-Policy") != apiPolicy {
		t.Error(data.status, data.header)
	}
	card := fetch("/_/embed/uma/missing")
	if card.status != 404 || !strings.Contains(card.header.Get("Content-Security-Policy"), "frame-ancestors *") {
		t.Error(card.status, card.header)
	}
	// A source checkout can have no built assets yet.
	if link := regexp.MustCompile(`href="(/static/[^"]+\.css)"`).FindStringSubmatch(card.body); link != nil {
		css := fetch(link[1])
		if css.status != 200 || css.header.Get("Access-Control-Allow-Origin") != "*" || !strings.Contains(css.header.Get("Cache-Control"), "immutable") {
			t.Error(css.status, css.header)
		}
	}
	if code := v.stop(); code != 0 {
		t.Fatalf("serve exited %d", code)
	}
	if got := lastSeen(t, s, c); got != seen {
		t.Errorf("last use moved from %d to %d", seen, got)
	}
}
