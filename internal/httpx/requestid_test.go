// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package httpx_test

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/httpx"
)

func TestRequestID(t *testing.T) {
	t.Parallel()

	var seen string
	var found bool
	h := httpx.Chain(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		seen, found = httpx.RequestIDFrom(r.Context())
	}), httpx.RequestID())

	hex128 := regexp.MustCompile(`^[0-9a-f]{32}$`)
	ids := map[string]bool{}
	for range 100 {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", http.NoBody)
		req.Header.Set("X-Request-ID", "chosen-by-the-client")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		got := rec.Result().Header.Get("X-Request-ID")
		if !found || seen != got {
			t.Fatalf("RequestIDFrom = %q, %t; want the response's X-Request-ID %q, true", seen, found, got)
		}
		if !hex128.MatchString(got) {
			t.Fatalf("X-Request-ID = %q, want 128 bits as 32 lower-case hex digits", got)
		}
		if ids[got] {
			t.Fatalf("X-Request-ID %q given to two requests", got)
		}
		ids[got] = true
	}

	if id, ok := httpx.RequestIDFrom(t.Context()); ok || id != "" {
		t.Errorf("RequestIDFrom(a context RequestID never saw) = %q, %t; want \"\", false", id, ok)
	}
}

// TestLogRequestIDs: a line logged with a request's context carries the
// request's ID, and one logged with no request's context carries none.
func TestLogRequestIDs(t *testing.T) {
	t.Parallel()
	var logged bytes.Buffer
	log := slog.New(httpx.LogRequestIDs(slog.NewJSONHandler(&logged, nil))).With("k", "v")
	h := httpx.Chain(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		log.InfoContext(r.Context(), "in a request")
	}), httpx.RequestID())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", http.NoBody))
	log.InfoContext(t.Context(), "outside")
	lines := strings.Split(strings.TrimSpace(logged.String()), "\n")
	want := `"msg":"in a request","k":"v","request_id":"` + rec.Result().Header.Get("X-Request-ID") + `"`
	if len(lines) != 2 || !strings.Contains(lines[0], want) || strings.Contains(lines[1], "request_id") {
		t.Errorf("logged %s, want the first line to hold %s and the second no request_id", logged.String(), want)
	}
}
