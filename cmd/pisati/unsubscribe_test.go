// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"fmt"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/testtier"
)

// TestOneClickUnsubscribeMeetsThePageLimiter: pisati serve lets a mail
// client's one-click unsubscribe POST through with neither Sec-Fetch-Site
// nor Origin, but it still spends from the page limiter: posts from one
// address are answered 200 until the first is refused, 429, and that
// happens within the page limiter's burst of 40, and the 10 a second it
// refills while they are sent.
func TestOneClickUnsubscribeMeetsThePageLimiter(t *testing.T) {
	testtier.Slow(t)
	s := httpsSite(t)
	s.serve(t)
	target := fmt.Sprintf("http://127.0.0.1:%d/_/unsubscribe/%s", s.public, strings.Repeat("A", 64))
	start := time.Now()
	passed := untilRefused(t, func() int {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, target,
			strings.NewReader("List-Unsubscribe=One-Click"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if err := resp.Body.Close(); err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("a one-click POST = %d, want 200 until the page limiter refuses one", resp.StatusCode)
		}
		return resp.StatusCode
	})
	took := time.Since(start)
	if most := 40 + int(math.Ceil(10*took.Seconds())); passed > most {
		t.Errorf("the page limiter let %d one-click POSTs through in %v, want at most %d: its burst of 40, and 10 "+
			"a second", passed, took, most)
	}
}
