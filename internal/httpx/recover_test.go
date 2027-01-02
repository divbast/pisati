// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package httpx_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptrace"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/httpx"
)

// representation is what a handler may set for the response it means to
// send, none of which fits the 500 that replaces it.
var representation = map[string]string{
	"Set-Cookie":          "sid=renewed; Path=/; HttpOnly",
	"ETag":                `"v1"`,
	"Last-Modified":       "Mon, 23 Nov 2026 00:00:00 GMT",
	"Expires":             "Tue, 23 Nov 2027 00:00:00 GMT",
	"Content-Disposition": "attachment; filename=post.html",
	"Content-Encoding":    "gzip",
	"Content-Language":    "en",
	"Content-Location":    "/posts/hello",
	"Content-Range":       "bytes 0-999/1000",
	"Accept-Ranges":       "bytes",
	"Content-Digest":      "sha-256=:AAAA:",
	"Repr-Digest":         "sha-256=:AAAA:",
	"Link":                `</next>; rel="next"`,
	"Refresh":             "0; url=/elsewhere",
	"Location":            "/elsewhere",
}

// panicky serves the paths TestRecoverReturns500AndKeepsServing asks for.
func panicky(t *testing.T) http.Handler {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ok", func(w http.ResponseWriter, _ *http.Request) {
		if _, err := io.WriteString(w, "ok"); err != nil {
			t.Errorf("writing /ok: %v", err)
		}
	})
	mux.HandleFunc("GET /value", func(w http.ResponseWriter, _ *http.Request) {
		// Headers for a response the handler never gets to send.
		for k, v := range representation {
			w.Header().Set(k, v)
		}
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("Content-Length", "1000")
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		panic("the request's own words")
	})
	mux.HandleFunc("GET /runtime", func(w http.ResponseWriter, r *http.Request) {
		digits := "0123"
		w.Header().Set("X-Digit", digits[len(r.URL.Path):]) // "/runtime" is longer
	})
	mux.HandleFunc("GET /partial", func(w http.ResponseWriter, _ *http.Request) {
		if _, err := io.WriteString(w, "partial"); err != nil {
			t.Errorf("writing /partial: %v", err)
		}
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("flushing /partial: %v", err)
		}
		panic("after the response began")
	})
	mux.HandleFunc("GET /abort", func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	})
	return mux
}

func TestRecoverReturns500AndKeepsServing(t *testing.T) {
	t.Parallel()

	t.Run("before the response", func(t *testing.T) {
		t.Parallel()

		for _, tt := range []struct{ path, panic string }{
			{path: "/value", panic: "a value of type string"},
			{path: "/runtime", panic: "runtime error: slice bounds out of range [8:4]"},
		} {
			t.Run(tt.path, func(t *testing.T) {
				t.Parallel()

				recoverBeforeResponse(t, tt.path, tt.panic)
			})
		}
	})
	t.Run("after the response began", testRecoverAfterResponseBegan)
	t.Run("http.ErrAbortHandler", testRecoverAbortHandler)
}

// recoverBeforeResponse checks a panic before the response began, which
// the handler at path raises with the value described by panicText: the
// generic 500, the log record, and that the connection serves on.
func recoverBeforeResponse(t *testing.T, path, panicText string) {
	t.Helper()

	log, buf := newLog()
	// In the order Pisati chains them: the 500 is written past
	// SecurityHeaders' writer.
	srv := serve(t, httpx.Chain(panicky(t), httpx.RequestID(), httpx.Recover(log, httpx.PathMask{}),
		httpx.SecurityHeaders(baseURL(t, "http://localhost:8080"), config.HSTSHostOnly, config.Dev{})))

	var reused []bool
	trace := &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) {
		reused = append(reused, info.Reused)
	}}
	req := request(t, srv, http.MethodGet, path, http.NoBody).WithContext(httptrace.WithClientTrace(t.Context(), trace))
	// So that the client shows a Content-Encoding rather than
	// decoding by it.
	req.Header.Set("Accept-Encoding", "identity")
	status, header, body := send(t, srv, req)
	if status != http.StatusInternalServerError || body != "Internal Server Error\n" {
		t.Errorf("GET %s = %d %q, want 500 with the generic body", path, status, body)
	}
	if got := header.Get("Content-Type"); got != "text/plain; charset=utf-8" {
		t.Errorf("GET %s Content-Type = %q, want text/plain; charset=utf-8", path, got)
	}
	if got := header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("GET %s Cache-Control = %q, want no-store", path, got)
	}
	for k := range representation {
		if got := header.Values(k); len(got) != 0 {
			t.Errorf("GET %s has %s %q, which the handler set for the response it never sent", path, k, got)
		}
	}
	csp := header.Get("Content-Security-Policy")
	if want := strictCSP(nonceIn(csp)); csp != want || header.Get("Cross-Origin-Opener-Policy") != "same-origin" {
		t.Errorf("GET %s has Content-Security-Policy %q and COOP %q, want the strict policy and the other security headers",
			path, csp, header.Get("Cross-Origin-Opener-Policy"))
	}

	records := buf.records(t)
	if len(records) != 1 {
		t.Fatalf("logged %d records, want 1: %s", len(records), buf)
	}
	rec := records[0]
	if rec["level"] != "ERROR" || rec["msg"] != "request handler crashed with a panic" {
		t.Errorf("logged %v %q, want ERROR \"request handler crashed with a panic\"", rec["level"], rec["msg"])
	}
	if id := header.Get("X-Request-ID"); id == "" || rec["request_id"] != id {
		t.Errorf("logged request_id %v, want the response's X-Request-ID %q", rec["request_id"], id)
	}
	if rec["method"] != http.MethodGet || rec["path"] != path || rec["panic"] != panicText {
		t.Errorf("logged method %v, path %v, panic %v; want GET, %s, %q", rec["method"], rec["path"], rec["panic"], path, panicText)
	}
	if stack, ok := rec["stack"].(string); !ok || !strings.Contains(stack, "recover_test.go") {
		t.Errorf("logged the stack %v, want the handler's frames", rec["stack"])
	}
	if strings.Contains(buf.String(), "the request's own words") {
		t.Errorf("logged the value the handler panicked with: %s", buf)
	}

	status, _, body = send(t, srv, request(t, srv, http.MethodGet, "/ok", http.NoBody).
		WithContext(httptrace.WithClientTrace(t.Context(), trace)))
	if status != http.StatusOK || body != "ok" {
		t.Errorf("GET /ok after the panic = %d %q, want 200 \"ok\"", status, body)
	}
	if len(reused) != 2 || !reused[1] {
		t.Errorf("connections reused: %v, want the second request on the first's connection", reused)
	}
}

// testRecoverAfterResponseBegan checks a panic after the response began:
// the client gets the cut-off 200, and the panic is logged once.
func testRecoverAfterResponseBegan(t *testing.T) {
	t.Parallel()

	log, buf := newLog()
	srv := serve(t, httpx.Chain(panicky(t), httpx.RequestID(), httpx.Recover(log, httpx.PathMask{})))
	resp, err := srv.Client().Do(request(t, srv, http.MethodGet, "/partial", http.NoBody))
	if err != nil {
		t.Fatalf("GET /partial: %v", err)
	}
	body, err := io.ReadAll(resp.Body)
	if cerr := resp.Body.Close(); cerr != nil {
		t.Errorf("closing the body: %v", cerr)
	}
	if resp.StatusCode != http.StatusOK || string(body) != "partial" || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("GET /partial = %d %q, %v; want the 200 it began, cut off with io.ErrUnexpectedEOF", resp.StatusCode, body, err)
	}
	if records := buf.records(t); len(records) != 1 || records[0]["msg"] != "request handler crashed with a panic" {
		t.Errorf("logged %s, want the one panic", buf)
	}
}

// testRecoverAbortHandler checks that http.ErrAbortHandler cuts the
// connection and logs nothing.
func testRecoverAbortHandler(t *testing.T) {
	t.Parallel()

	log, buf := newLog()
	srv := serve(t, httpx.Chain(panicky(t), httpx.RequestID(), httpx.Recover(log, httpx.PathMask{})))
	resp, err := srv.Client().Do(request(t, srv, http.MethodGet, "/abort", http.NoBody))
	if err == nil {
		t.Errorf("GET /abort = %d, want the connection cut", resp.StatusCode)
		if cerr := resp.Body.Close(); cerr != nil {
			t.Errorf("closing the body: %v", cerr)
		}
	}
	if s := buf.String(); s != "" {
		t.Errorf("logged %s, want nothing: the handler chose to abort", s)
	}
}
