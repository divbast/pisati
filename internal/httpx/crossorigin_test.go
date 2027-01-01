// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package httpx_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/httpx"
)

func TestCrossOriginRefusesForeignPost(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, method, host string
		header             map[string]string
		want               int
	}{
		{
			name: "cross-site", method: http.MethodPost, host: "blog.example",
			header: map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://foreign.example"},
			want:   http.StatusForbidden,
		},
		{
			name: "same-site", method: http.MethodPost, host: "blog.example",
			header: map[string]string{"Sec-Fetch-Site": "same-site", "Origin": "https://other.blog.example"},
			want:   http.StatusForbidden,
		},
		{
			name: "foreign origin, no Sec-Fetch-Site", method: http.MethodPut, host: "blog.example",
			header: map[string]string{"Origin": "https://foreign.example"},
			want:   http.StatusForbidden,
		},
		{
			name: "same-origin", method: http.MethodPost, host: "blog.example",
			header: map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": "https://blog.example"},
			want:   http.StatusOK,
		},
		{
			// Behind a reverse proxy that passes another Host, the base
			// URL's origin is still trusted.
			name: "the base URL's origin, another Host", method: http.MethodPost, host: "127.0.0.1:8080",
			header: map[string]string{"Origin": "https://blog.example"},
			want:   http.StatusOK,
		},
		{
			name: "no browser headers, POST", method: http.MethodPost, host: "blog.example",
			want: http.StatusForbidden,
		},
		{
			name: "no browser headers, DELETE", method: http.MethodDelete, host: "blog.example",
			want: http.StatusForbidden,
		},
		{
			name: "no browser headers, PUT", method: http.MethodPut, host: "blog.example",
			want: http.StatusForbidden,
		},
		{
			name: "no browser headers, PATCH", method: http.MethodPatch, host: "blog.example",
			want: http.StatusForbidden,
		},
		{
			name: "no browser headers, OPTIONS", method: http.MethodOptions, host: "blog.example",
			want: http.StatusOK,
		},
		{
			name: "no browser headers, GET", method: http.MethodGet, host: "blog.example",
			want: http.StatusOK,
		},
		{
			name: "no browser headers, HEAD", method: http.MethodHead, host: "blog.example",
			want: http.StatusOK,
		},
		{
			name: "Sec-Fetch-Site alone, same-origin", method: http.MethodPost, host: "blog.example",
			header: map[string]string{"Sec-Fetch-Site": "same-origin"},
			want:   http.StatusOK,
		},
		{
			name: "Origin alone, its own host", method: http.MethodPost, host: "blog.example",
			header: map[string]string{"Origin": "https://blog.example"},
			want:   http.StatusOK,
		},
		{
			name: "cross-site GET", method: http.MethodGet, host: "blog.example",
			header: map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://foreign.example"},
			want:   http.StatusOK,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			served := false
			h := httpx.Chain(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { served = true }),
				httpx.CrossOrigin(baseURL(t, "https://blog.example"), refuser{}, nil))
			req := httptest.NewRequestWithContext(t.Context(), tt.method, "/_/theme", http.NoBody)
			req.Host = tt.host
			for k, v := range tt.header {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != tt.want {
				t.Errorf("%s with %v = %d, want %d", tt.method, tt.header, rec.Code, tt.want)
			}
			if served != (tt.want == http.StatusOK) {
				t.Errorf("%s with %v reached the handler: %t, want %t", tt.method, tt.header, served, tt.want == http.StatusOK)
			}
			if want := refusedBody(httpx.RefusedCrossOrigin); tt.want == http.StatusForbidden && rec.Body.String() != want {
				t.Errorf("refused with the body %q, want the Refuser's %q", rec.Body.String(), want)
			}
		})
	}

	t.Run("zero base URL", func(t *testing.T) {
		t.Parallel()

		defer func() {
			if recover() == nil {
				t.Error("CrossOrigin(the zero BaseURL) returned, want a panic: only a bug passes it")
			}
		}()
		var zero config.BaseURL
		httpx.CrossOrigin(zero, refuser{}, nil)
	})
}

func TestCrossOriginRefusalIsNotStored(t *testing.T) {
	t.Parallel()

	h := httpx.CrossOrigin(baseURL(t, "https://blog.example"), refuser{}, nil)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("a refused request reached the handler")
	}))
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/_/theme", http.NoBody)
	req.Host = "blog.example"
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.Header.Set("Origin", "https://foreign.example")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("a cross-site POST = %d, want 403", rec.Code)
	}
	// The refusal answers this request alone: no cache may keep it.
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("the 403 has Cache-Control %q, want no-store", cc)
	}
}

// TestCrossOriginLetsServersPost: a POST that headerless names, which
// another server sends with neither Sec-Fetch-Site nor Origin, passes; a
// browser's cross-site one to the same path, any other method with
// neither header, and a POST headerless does not name, are refused as
// before.
func TestCrossOriginLetsServersPost(t *testing.T) {
	t.Parallel()

	inbox := func(r *http.Request) bool { return r.Method == http.MethodPost && r.URL.Path == "/inbox" }
	for _, tt := range []struct {
		name, method, path string
		header             map[string]string
		want               int
	}{
		{name: "a server's POST", method: http.MethodPost, path: "/inbox", want: http.StatusOK},
		{
			name: "cross-site", method: http.MethodPost, path: "/inbox",
			header: map[string]string{"Sec-Fetch-Site": "cross-site"}, want: http.StatusForbidden,
		},
		{
			name: "cross-site with Origin", method: http.MethodPost, path: "/inbox",
			header: map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://foreign.example"},
			want:   http.StatusForbidden,
		},
		{
			name: "a foreign Origin alone", method: http.MethodPost, path: "/inbox",
			header: map[string]string{"Origin": "https://foreign.example"}, want: http.StatusForbidden,
		},
		{
			name: "same-origin", method: http.MethodPost, path: "/inbox",
			header: map[string]string{"Sec-Fetch-Site": "same-origin"}, want: http.StatusOK,
		},
		{name: "PUT", method: http.MethodPut, path: "/inbox", want: http.StatusForbidden},
		{name: "DELETE", method: http.MethodDelete, path: "/inbox", want: http.StatusForbidden},
		{name: "another path", method: http.MethodPost, path: "/_/theme", want: http.StatusForbidden},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			served := false
			h := httpx.CrossOrigin(baseURL(t, "https://blog.example"), refuser{}, inbox)(
				http.HandlerFunc(func(http.ResponseWriter, *http.Request) { served = true }))
			req := httptest.NewRequestWithContext(t.Context(), tt.method, tt.path, http.NoBody)
			req.Host = "blog.example"
			for k, v := range tt.header {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tt.want || served != (tt.want == http.StatusOK) {
				t.Errorf("%s %s with %v = %d, reached %t; want %d", tt.method, tt.path, tt.header, rec.Code, served, tt.want)
			}
		})
	}
}

// TestCrossOriginHeaderlessMethods: a PUT or a DELETE with neither
// Sec-Fetch-Site nor Origin passes where headerless holds, as a program
// sends one to the API, and is refused where it does not; with another
// origin's Origin it is refused in both.
func TestCrossOriginHeaderlessMethods(t *testing.T) {
	t.Parallel()

	api := func(r *http.Request) bool { return r.URL.Path == "/api/v1/x" }
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		for _, tt := range []struct {
			path, origin string
			want         int
		}{
			{path: "/api/v1/x", want: http.StatusOK},
			{path: "/account", want: http.StatusForbidden},
			{path: "/api/v1/x", origin: "https://evil.example", want: http.StatusForbidden},
			{path: "/account", origin: "https://evil.example", want: http.StatusForbidden},
		} {
			served := false
			h := httpx.CrossOrigin(baseURL(t, "https://blog.example"), refuser{}, api)(
				http.HandlerFunc(func(http.ResponseWriter, *http.Request) { served = true }))
			req := httptest.NewRequestWithContext(t.Context(), method, tt.path, http.NoBody)
			req.Host = "blog.example"
			if tt.origin != "" {
				req.Header.Set("Origin", tt.origin)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tt.want || served != (tt.want == http.StatusOK) {
				t.Errorf("%s %s, Origin %q = %d, reached %t; want %d", method, tt.path, tt.origin, rec.Code, served,
					tt.want)
			}
		}
	}
}
