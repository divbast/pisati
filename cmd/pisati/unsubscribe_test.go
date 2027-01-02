// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/testtier"
)

// TestOneClickUnsubscribeMeetsThePageLimiter: pisati serve lets a mail
// client's one-click unsubscribe POST through with neither Sec-Fetch-Site
// nor Origin, but it still spends from the page limiter: posts from one
// address are answered 200 until the first is refused, 429, after the
// page limiter's burst of 40. The clock stands still, so it refills none.
func TestOneClickUnsubscribeMeetsThePageLimiter(t *testing.T) {
	testtier.Slow(t)
	s := httpsSite(t)
	s.stopClock()
	s.serve(t)
	target := fmt.Sprintf("http://127.0.0.1:%d/_/unsubscribe/%s", s.public, strings.Repeat("A", 64))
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
	if passed != 40 {
		t.Errorf("the page limiter let %d one-click POSTs through, want its burst of 40", passed)
	}
}
