// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"crypto/rand"
	"encoding/base64"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/config"
	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/crypto"
	"github.com/divbast/pisati/internal/web"
)

// newFlows returns Flows on a store of their own, served from base, with
// a keyring opened with a main key of its own.
func newFlows(t *testing.T, base string) *app.Flows {
	t.Helper()
	s := newStore(t)
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "main.key")
	if err := os.WriteFile(path, append(base64.StdEncoding.AppendEncode(nil, key), '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	m, err := crypto.LoadMainKey(t.Context(), config.FromFile{Path: path}, nil, nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	k, err := crypto.OpenKeyring(t.Context(), s, m, app.SealedFields()...)
	if err != nil {
		t.Fatal(err)
	}
	flows, err := app.NewFlows(s, k, baseURL(t, base), time.Now, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return flows
}

func TestFlowToken(t *testing.T) {
	for _, tc := range []struct {
		base, name, other string
	}{
		{origin, "__Host-pisati-flow", "pisati-flow"},
		{"http://localhost:8080", "pisati-flow", "__Host-pisati-flow"},
	} {
		t.Run(tc.base, func(t *testing.T) {
			flows := newFlows(t, tc.base)
			started, err := flows.Start(t.Context(), auth.Token{}, app.FlowSecondStep, app.ForNoUser(),
				&app.SecondStepState{First: app.FirstProvider})
			if err != nil {
				t.Fatal(err)
			}
			if started.Name != tc.name {
				t.Fatalf("the flow cookie is %s, want %s", started.Name, tc.name)
			}
			request := func(cookies ...*http.Cookie) *http.Request {
				r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, tc.base+"/login/code", nil)
				for _, c := range cookies {
					r.AddCookie(c)
				}
				return r
			}

			tok, ok := web.FlowToken(request(requestCookie(tc.name, started.Value)), flows)
			if !ok || tok.Reveal() != started.Value {
				t.Fatalf("FlowToken of the flow cookie = %t, want its token", ok)
			}
			if _, found, err := flows.Load(t.Context(), tok, app.FlowSecondStep); err != nil || !found {
				t.Errorf("the token FlowToken read loads %t, %v; want the flow", found, err)
			}
			// Beside a cookie of the other name, the right one is read.
			tok, ok = web.FlowToken(request(requestCookie(tc.other, "x"),
				requestCookie(tc.name, started.Value)), flows)
			if !ok || tok.Reveal() != started.Value {
				t.Errorf("FlowToken beside a cookie named %s = %t, want the flow's token", tc.other, ok)
			}

			for what, r := range map[string]*http.Request{
				"no cookie":                     request(),
				"the session cookie alone":      request(requestCookie("__Host-pisati", started.Value)),
				"a cookie of the other name":    request(requestCookie(tc.other, started.Value)),
				"a value of 42 characters":      request(requestCookie(tc.name, started.Value[:42])),
				"a value that is not base64url": request(requestCookie(tc.name, "!"+started.Value[1:])),
				"an empty value":                request(requestCookie(tc.name, "")),
			} {
				if _, ok := web.FlowToken(r, flows); ok {
					t.Errorf("FlowToken with %s gave a token", what)
				}
			}
		})
	}
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, origin+"/", nil)
	r.AddCookie(requestCookie("", "x"))
	for name, flows := range map[string]*app.Flows{"the zero Flows": new(app.Flows), "nil": nil} {
		if _, ok := web.FlowToken(r, flows); ok {
			t.Errorf("FlowToken with %s gave a token", name)
		}
	}
}
