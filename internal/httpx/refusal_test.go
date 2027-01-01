// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package httpx_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/httpx"
)

func TestRefusalStatus(t *testing.T) {
	t.Parallel()

	for why, want := range map[httpx.Refusal]int{
		httpx.RefusedCrossOrigin: http.StatusForbidden,
		httpx.RefusedTooLarge:    http.StatusRequestEntityTooLarge,
		httpx.RefusedTooMany:     http.StatusTooManyRequests,
		0:                        0,
		httpx.RefusedTooMany + 1: 0,
	} {
		if got := why.Status(); got != want {
			t.Errorf("Refusal(%d).Status() = %d, want %d", why, got, want)
		}
	}
}

// TestNoRefuserIsABug: each middleware that refuses a request panics
// when it is given nothing to answer the refusal with.
func TestNoRefuserIsABug(t *testing.T) {
	t.Parallel()

	l, err := httpx.NewLimiter(httpx.PageLimiterOptions(), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	for name, build := range map[string]func(){
		"Limiter.Middleware": func() { l.Middleware(httpx.NewClientIP(nil), nil) },
		"CrossOrigin":        func() { httpx.CrossOrigin(baseURL(t, "https://blog.example"), nil, nil) },
		"BodyLimit":          func() { httpx.BodyLimit(httpx.FormLimit, nil) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s with no Refuser returned, want a panic: only a bug passes none", name)
				}
			}()
			build()
		}()
	}
}
