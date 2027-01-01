// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieweb_test

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pisati-platform/pisati/internal/core/apitoken"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/indieauth"
	"github.com/pisati-platform/pisati/internal/indieweb"
	"github.com/pisati-platform/pisati/internal/testtier"
)

func TestMetadataDocument(t *testing.T) {
	testtier.Slow(t)
	a := newWorld(t, site.On).call("GET", indieweb.MetadataPath, "")
	var m struct {
		indieauth.Metadata
		TokenMethods []string `json:"token_endpoint_auth_methods_supported"`
		Methods      []string `json:"code_challenge_methods_supported"`
	}
	must(t, json.Unmarshal(a.Body.Bytes(), &m))
	if a.Code != 200 ||
		a.Header().Get("Cache-Control") != "public, max-age=300" ||
		a.Header().Get("Content-Type") != "application/json" ||
		m.Issuer != baseURL ||
		m.Issuer+"/.well-known/oauth-authorization-server" != baseURL+indieweb.MetadataPath ||
		m.AuthorizationEndpoint != baseURL+"/_/indieauth/authorize" ||
		m.TokenEndpoint != baseURL+"/_/indieauth/token" ||
		m.RevocationEndpoint != baseURL+"/_/indieauth/revoke" ||
		!slices.Equal(m.TokenMethods, []string{"none"}) ||
		!slices.Equal(m.Methods, []string{"S256"}) ||
		!slices.Equal(m.Scopes, []string{"read", "create", "update", "delete", "draft"}) {
		t.Fatalf("wrong metadata %v", m)
	}
}

func (w *world) token() string {
	a := w.call("POST", indieweb.TokenPath, w.grant(indieweb.TokenPath).Encode())
	var out struct {
		Value   string            `json:"access_token"`
		Type    string            `json:"token_type"`
		Seconds int               `json:"expires_in"`
		Me      string            `json:"me"`
		Scope   string            `json:"scope"`
		Profile indieauth.Profile `json:"profile"`
	}
	must(w.t, json.Unmarshal(a.Body.Bytes(), &out))
	if a.Header().Get("Cache-Control") != "no-store" || a.Header().Get("Pragma") != "no-cache" {
		w.t.Error("missing token cache directives")
	}
	if a.Code != 200 || out.Type != "Bearer" || out.Seconds != 90*86400 || out.Me != baseURL+"/alice/" || out.Profile.URL != out.Me || out.Scope != "create" {
		w.t.Fatal("wrong token answer", a.Code)
	}
	_, err := w.d.Tokens.Caller(w.t.Context(), out.Value)
	must(w.t, err)
	return out.Value
}

func TestTokenEndpointHappyPath(t *testing.T) {
	testtier.Slow(t)
	w := newWorld(t, site.On)
	v := w.token()
	if strings.Contains(w.logs.String(), v) {
		t.Fatal("logged token")
	}
}

func TestExchangeHappyPath(t *testing.T) {
	testtier.Slow(t)
	w := newWorld(t, site.On)
	a := w.call("POST", indieweb.AuthorizePath, w.grant(indieweb.AuthorizePath).Encode())
	var p indieauth.ProfileAnswer
	must(t, json.Unmarshal(a.Body.Bytes(), &p))
	if a.Code != 200 ||
		p.Me != baseURL+"/alice/" ||
		p.Profile == nil ||
		p.Profile.Name != "Alice" ||
		p.Profile.URL != p.Me ||
		strings.Contains(a.Body.String(), "access_token") {
		t.Fatal("wrong profile")
	}
}

func same(t *testing.T, a, b *httptest.ResponseRecorder) {
	t.Helper()
	if a.Code != b.Code || !reflect.DeepEqual(a.Header(), b.Header()) || a.Body.String() != b.Body.String() {
		t.Fatalf("answers differ (%d, %d)", a.Code, b.Code)
	}
}

func TestBadCodesAreTheSameBytes(t *testing.T) {
	testtier.Slow(t)
	w := newWorld(t, site.On)
	var first *httptest.ResponseRecorder
	for _, path := range []string{indieweb.TokenPath, indieweb.AuthorizePath} {
		for _, why := range []string{"unknown", "used", "late", "client_id", "redirect_uri", "code_verifier", "missing"} {
			q := w.grant(path)
			switch why {
			case "unknown":
				q.Set("code", fresh(t))
			case "used":
				if w.call("POST", path, q.Encode()).Code != 200 {
					t.Fatal("first use failed")
				}
			case "late":
				w.now = w.now.Add(time.Minute)
			case "missing":
				q.Del("code_verifier")
			case "code_verifier":
				q.Set(why, fresh(t))
			case "client_id", "redirect_uri":
				q.Set(why, strings.ToLower(q.Get(why)))
			}
			a := w.call("POST", path, q.Encode())
			wantError(t, a, 400, "invalid_grant")
			if first == nil {
				first = a
			}
			same(t, a, first)
			if strings.Contains(w.logs.String(), q.Get("code")) {
				t.Fatal("logged code")
			}
		}
	}
}

func wantError(t *testing.T, a *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	var e indieauth.EndpointError
	if a.Code != status ||
		a.Header().Get("Content-Type") != "application/json" ||
		json.Unmarshal(a.Body.Bytes(), &e) != nil ||
		string(e.Code) != code ||
		e.Description == "" {
		t.Fatalf("got %d %s, want %d %s", a.Code, e.Code, status, code)
	}
}

func TestEndpointErrors(t *testing.T) {
	testtier.Slow(t)
	w := newWorld(t, site.On)
	for _, p := range []string{indieweb.TokenPath, indieweb.AuthorizePath, indieweb.RevokePath} {
		wantError(t, w.call("POST", p, "token="+fresh(t), func(r *http.Request) { r.Header.Set("Content-Type", "application/json") }), 400, "invalid_request")
		wantError(t, w.call("POST", p+"?token="+fresh(t), ""), 400, "invalid_request")
		large := strings.Repeat("a", int(httpx.FormLimit)+1)
		wantError(t, w.call("POST", p, large), 413, "invalid_request")
		wantError(t, w.call("POST", p, large, func(r *http.Request) { r.ContentLength = -1 }), 413, "invalid_request")
		if p != indieweb.AuthorizePath {
			wantError(t, w.call("GET", p, ""), 405, "invalid_request")
		}
		if p != indieweb.RevokePath {
			wantError(t, w.call("POST", p, "grant_type=password"), 400, "unsupported_grant_type")
		}
	}
}

func TestRevocationSaysNothing(t *testing.T) {
	testtier.Slow(t)
	w := newWorld(t, site.On)
	token := w.token()
	a := w.call("POST", indieweb.RevokePath, "token="+token)
	if a.Code != 200 || a.Body.Len() != 0 {
		t.Fatal("wrong revocation response")
	}
	if _, err := w.d.Tokens.Caller(t.Context(), token); err == nil {
		t.Fatal("still live")
	}
	for _, v := range []string{apitoken.Prefix + fresh(t), fresh(t), token} {
		same(t, a, w.call("POST", indieweb.RevokePath, "token="+v))
	}
}

func TestLimits(t *testing.T) {
	testtier.Slow(t)
	w := newWorld(t, site.On)
	synctest.Test(t, func(t *testing.T) {
		for i := range 25 {
			a := w.call("POST", []string{indieweb.RevokePath, indieweb.TokenPath, indieweb.AuthorizePath}[i%3], "")
			if a.Code != 400 {
				t.Fatal(a.Code)
			}
		}
		a := w.call("POST", indieweb.RevokePath, "")
		wantError(t, a, 429, "temporarily_unavailable")
		if a.Header().Get("Retry-After") != "12" {
			t.Fatal("wrong wait")
		}
	})
}

var paths = []string{indieweb.MetadataPath, indieweb.RevokePath, indieweb.TokenPath, indieweb.AuthorizePath, indieweb.MicropubPath}

func TestNoCookieNoCORS(t *testing.T) {
	testtier.Slow(t)
	w := newWorld(t, site.On)
	for _, p := range paths {
		for _, m := range []string{"GET", "POST", "OPTIONS"} {
			if p == indieweb.AuthorizePath && m != "POST" {
				continue
			}
			a := w.call(m, p, "", func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") })
			h := a.Result().Header
			if h.Get("Content-Security-Policy") != httpx.DataOnlyPolicy ||
				h.Get("X-Content-Type-Options") != "nosniff" ||
				a.Code != 200 && h.Get("Cache-Control") != "no-store" {
				t.Fatal("missing response headers")
			}
			for name := range h {
				if name == "Set-Cookie" || strings.HasPrefix(name, "Access-Control-") {
					t.Fatal(name)
				}
			}
			if p == indieweb.MicropubPath && m != "OPTIONS" {
				wantError(t, a, 401, "unauthorized")
			}
		}
	}
}

func TestOffIsMissing(t *testing.T) {
	testtier.Slow(t)
	w := newWorld(t, site.Off)
	for _, p := range paths {
		for _, m := range []string{"GET", "POST", "OPTIONS"} {
			a := w.call(m, p, "", func(r *http.Request) { r.Header.Set("Cookie", "pisati-theme=dark") })
			b := httptest.NewRecorder()
			w.d.Missing.ServeHTTP(b, httptest.NewRequestWithContext(t.Context(), m, "/.missing", nil))
			same(t, a, b)
		}
	}
}

type failedBody struct{ credential string }

func (b failedBody) Read([]byte) (int, error) { panic(errors.New(b.credential)) }

func TestPanicStaysPrivate(t *testing.T) {
	testtier.Slow(t)
	w := newWorld(t, site.On)
	credential := fresh(t)
	a := w.call("POST", indieweb.TokenPath, "", func(r *http.Request) { r.Body = io.NopCloser(failedBody{credential}) })
	wantError(t, a, 500, "server_error")
	logs := w.logs.String()
	if strings.Contains(logs+a.Body.String(), credential) || !strings.Contains(logs, indieweb.TokenPath) || !strings.Contains(logs, "a value of type *errors.errorString") {
		t.Fatal("unsafe or missing diagnostics")
	}
}

func TestAppRoutes(t *testing.T) {
	for _, p := range append(slices.Clone(paths), "/_/indieauth/consent", "/_/micropub/", "/") {
		for _, method := range []string{"GET", "POST", "OPTIONS", "PUT"} {
			r := httptest.NewRequestWithContext(t.Context(), method, p, nil)
			want := slices.Contains(paths, p) && (p != indieweb.AuthorizePath || method == "POST")
			if indieweb.Under(r) != want {
				t.Errorf("wrong dispatch for %s %s", method, p)
			}
		}
	}
}

func TestOuterRefusals(t *testing.T) {
	for _, p := range paths {
		for _, why := range []httpx.Refusal{httpx.RefusedTooLarge, httpx.RefusedTooMany, httpx.RefusedCrossOrigin} {
			r := httptest.NewRequestWithContext(t.Context(), "POST", p, nil)
			a := httptest.NewRecorder()
			a.Header().Set("Set-Cookie", "theme=dark")
			a.Header().Set("Access-Control-Allow-Origin", "*")
			indieweb.Refusals(nil).Refuse(a, r, why)
			code := "invalid_request"
			if why == httpx.RefusedTooMany {
				code = "temporarily_unavailable"
			}
			if p == indieweb.MicropubPath && why == httpx.RefusedCrossOrigin {
				code = "forbidden"
			}
			wantError(t, a, why.Status(), code)
			h := a.Result().Header
			if h.Get("Set-Cookie") != "" || h.Get("Access-Control-Allow-Origin") != "" || h.Get("Content-Security-Policy") != httpx.DataOnlyPolicy {
				t.Fatal("wrong refusal headers")
			}
		}
	}
}
