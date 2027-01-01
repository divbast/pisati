// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"crypto/rand"
	"fmt"
	"net/http/httptest"
	"regexp"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// TestBearerOnTheWebsiteIsNothing: a request to each of the site's
// routes that carries a valid token of the API, and no cookie, gets the
// answer a visitor with neither gets: no page reads Authorization.
func TestBearerOnTheWebsiteIsNothing(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	tokens, err := app.NewTokens(app.TokensDeps{
		Store: p.store, Log: p.deps.SecurityLog, Clock: p.clock, Rand: rand.Reader, Logger: p.log,
	})
	if err != nil {
		t.Fatalf("NewTokens: %v", err)
	}
	made, err := tokens.Make(t.Context(), p.session(uma.cookie), app.TokenRequest{
		Name: "script", Scopes: []string{"read", "create", "update", "delete"}, AllBlogs: true, Life: "90",
	})
	if err != nil {
		t.Fatalf("Make: %v", err)
	}
	if _, err := tokens.Caller(t.Context(), made.Secret.Reveal()); err != nil {
		t.Fatalf("the token does not work: %v", err)
	}
	bearer := map[string]string{"Authorization": "Bearer " + made.Secret.Reveal()}
	// Each request comes from an address of its own, so that no limiter
	// keyed by address tells the two apart.
	for i, pat := range p.site.Patterns() {
		method, path := filled(pat)
		what := fmt.Sprintf("%s %s", method, path)
		visitor := p.do(request{method: method, target: path, remote: fmt.Sprintf("10.0.%d.1:4000", i)})
		program := p.do(request{method: method, target: path, header: bearer, remote: fmt.Sprintf("10.0.%d.2:4000", i)})
		sameAnswer(t, what, unDrawn(program), unDrawn(visitor))
	}
}

// freshValue matches what a page draws afresh for each request, beyond its
// CSP nonce: a passkey challenge or a flow's cookie, 32 random bytes in
// unpadded base64url. A token of the API is longer, with its prefix, and
// so is never taken for one. A run of exactly 43 such characters is
// taken, with no base64url character either side: \b would miss one that
// starts or ends with -, as one in 32 does, beside = or ;.
var freshValue = regexp.MustCompile(`(^|[^A-Za-z0-9_-])[A-Za-z0-9_-]{43}([^A-Za-z0-9_-]|$)`)

// unDrawn returns w as unNonced does, with every value drawn afresh for
// the request replaced.
func unDrawn(w *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	w = unNonced(w)
	out := httptest.NewRecorder()
	out.Code = w.Code
	for k, vs := range w.Header() {
		for _, v := range vs {
			out.Header().Add(k, freshValue.ReplaceAllString(v, "${1}drawn${2}"))
		}
	}
	out.Body.WriteString(freshValue.ReplaceAllString(w.Body.String(), "${1}drawn${2}"))
	return out
}
