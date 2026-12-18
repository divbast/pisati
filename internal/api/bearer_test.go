// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package api_test

import (
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/divbast/pisati/internal/config"
	"github.com/divbast/pisati/internal/httpx"
	"github.com/divbast/pisati/internal/telemetry"
	"github.com/divbast/pisati/internal/testtier"
)

// bearerShapes are the shapes of an Authorization header, built around
// the token tok, that are not one well-formed header with the prefix, each
// by name.
func bearerShapes(tok string) map[string]http.Header {
	return map[string]http.Header{
		"sent twice":         {"Authorization": {"Bearer " + tok, "Bearer " + tok}},
		"bearer lower case":  {"Authorization": {"bearer " + tok}},
		"BEARER upper case":  {"Authorization": {"BEARER " + tok}},
		"two spaces":         {"Authorization": {"Bearer  " + tok}},
		"a space after":      {"Authorization": {"Bearer " + tok + " "}},
		"no prefix":          {"Authorization": {tok}},
		"the prefix alone":   {"Authorization": {"Bearer"}},
		"another scheme":     {"Authorization": {"Basic " + tok}},
		"a tab":              {"Authorization": {"Bearer\t" + tok}},
		"a token cut short":  {"Authorization": {"Bearer " + tok[:len(tok)-1]}},
		"a token made long":  {"Authorization": {"Bearer " + tok + "A"}},
		"no header":          {},
		"in the query alone": {},
	}
}

// TestBearerShapes: only one well-formed header with the prefix is a
// token; every other shape gets the same answer, byte for byte, as no
// header at all.
func TestBearerShapes(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newWorld(t)
	alice := w.writer("alice")
	tok := w.token(alice, "read")
	if rec := w.do(request{method: http.MethodGet, target: "/api/v1/token", token: tok}); rec.Code != http.StatusOK {
		t.Fatalf("the token itself: %d %s", rec.Code, rec.Body.String())
	}
	none := w.do(request{method: http.MethodGet, target: "/api/v1/token"})
	wantProblem(t, "no header", none, http.StatusUnauthorized, "A valid token is needed")
	for name, h := range bearerShapes(tok) {
		target := "/api/v1/token"
		if name == "in the query alone" {
			target += "?access_token=" + tok
		}
		sameAnswer(t, name, w.do(request{method: http.MethodGet, target: target, header: h}), none)
	}
}

// FuzzBearer: an Authorization header that is not the one well-formed
// header of a token gets the same answer, byte for byte, as none.
func FuzzBearer(f *testing.F) {
	testtier.Slow(f)
	w := newWorld(f)
	alice := w.writer("alice")
	tok := w.token(alice, "read")
	for _, h := range bearerShapes(tok) {
		for _, v := range h["Authorization"] {
			f.Add(v)
		}
	}
	f.Add("Bearer pisati_")
	f.Add("")
	none := w.do(request{method: http.MethodGet, target: "/api/v1/token"})
	f.Fuzz(func(t *testing.T, v string) {
		if v == "Bearer "+tok {
			t.Skip("the token itself")
		}
		got := serveTo(t, w.h, request{
			method: http.MethodGet, target: "/api/v1/token",
			header: http.Header{"Authorization": {v}},
		})
		sameAnswer(t, strconv.Quote(v), got, none)
	})
}

// TestLimits: the 101st call of a burst with one token is 429, with
// Retry-After, while another token is not slowed; the 26th call from one
// address with no usable token is 429.
func TestLimits(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	still := func() time.Time { return worldStart }
	w := newWorldLimited(t, httpx.APITokenLimiterOptions(), httpx.APIBadTokenLimiterOptions(), still)
	alice := w.writer("alice")
	one, other := w.token(alice, "read"), w.token(alice, "read")
	for i := range 100 {
		if rec := w.do(request{method: http.MethodGet, target: "/api/v1/token", token: one}); rec.Code != 200 {
			t.Fatalf("call %d of the burst: %d", i+1, rec.Code)
		}
	}
	rec := w.do(request{method: http.MethodGet, target: "/api/v1/token", token: one})
	wantProblem(t, "the 101st call", rec, http.StatusTooManyRequests, "Too many requests")
	if rec.Header().Get("Retry-After") != "1" {
		t.Errorf("the 101st call: Retry-After %q, want 1", rec.Header().Get("Retry-After"))
	}
	if rec := w.do(request{method: http.MethodGet, target: "/api/v1/token", token: other}); rec.Code != 200 {
		t.Errorf("another token after the burst: %d, want 200", rec.Code)
	}
	for i := range 25 {
		rq := request{method: http.MethodGet, target: "/api/v1/token", token: "bad" + strconv.Itoa(i)}
		if i%2 == 1 {
			rq.token = ""
		}
		wantProblem(t, "bad call "+strconv.Itoa(i+1), w.do(rq), http.StatusUnauthorized, "A valid token is needed")
	}
	rec = w.do(request{method: http.MethodGet, target: "/api/v1/token", token: "bad"})
	wantProblem(t, "the 26th bad call", rec, http.StatusTooManyRequests, "Too many requests")
	if rec.Header().Get("Retry-After") != "12" {
		t.Errorf("the 26th bad call: Retry-After %q, want 12", rec.Header().Get("Retry-After"))
	}
}

// TestRouteNameInTelemetry: a call is recorded by its operation's route
// under the API's prefix, and a path no operation takes as the prefix's.
func TestRouteNameInTelemetry(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newWorld(t)
	p, err := telemetry.NewProviders(t.Context(), config.Telemetry{}, "test", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := p.Shutdown(t.Context()); err != nil {
			t.Error(err)
		}
	})
	h := httpx.Chain(w.h, p.HTTP(time.Now, nil))
	serveTo(t, h, request{method: http.MethodGet, target: "/api/v1/posts/abc"})
	serveTo(t, h, request{method: http.MethodGet, target: "/api/v1/nothing/here"})
	scrape := serveTo(t, p.Metrics(), request{method: http.MethodGet, target: "/metrics"})
	text, err := io.ReadAll(scrape.Result().Body)
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{"/api/v1/posts/{post}", "/api/v1/"} {
		if !strings.Contains(string(text), `http_route="`+route+`"`) {
			t.Errorf("no call recorded for the route %s", route)
		}
	}
	for _, leak := range []string{"abc", "nothing", `http_route="unmatched"`} {
		if strings.Contains(string(text), leak) {
			t.Errorf("/metrics shows %q", leak)
		}
	}
}
