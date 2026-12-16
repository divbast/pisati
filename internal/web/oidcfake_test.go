// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"maps"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"
)

// fakeClientID and fakeSecret are what the web tests' fake provider
// knows Pisati by.
const (
	fakeClientID = "pisati"
	fakeSecret   = "web-fake-secret"
)

// webProvider is an OpenID Connect provider for the web tests, on
// loopback, in the standard library alone: discovery, its ES256 key, an
// authorize endpoint that signs its one user in at once, and a token
// endpoint that exchanges each code once for the PKCE verifier its
// challenge was made from.
type webProvider struct {
	srv    *httptest.Server
	key    *ecdsa.PrivateKey
	issuer string

	mu     sync.Mutex
	claims map[string]any
	grants map[string]url.Values
}

// newWebProvider starts one, closed when the test ends.
func newWebProvider(t testing.TB) *webProvider {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	p := &webProvider{key: key, claims: map[string]any{}, grants: map[string]url.Values{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		p.json(w, http.StatusOK, map[string]any{
			"issuer": p.issuer, "authorization_endpoint": p.issuer + "/authorize", "token_endpoint": p.issuer + "/token",
			"jwks_uri": p.issuer + "/keys", "response_types_supported": []string{"code"},
			"id_token_signing_alg_values_supported":          []string{"ES256"},
			"authorization_response_iss_parameter_supported": true,
		})
	})
	mux.HandleFunc("GET /keys", func(w http.ResponseWriter, _ *http.Request) {
		// An uncompressed point: 0x04, then X and Y, 32 bytes each.
		point, err := key.PublicKey.Bytes()
		if err != nil {
			panic(err)
		}
		x, y := point[1:33], point[33:65]
		p.json(w, http.StatusOK, map[string]any{"keys": []map[string]any{{
			"kty": "EC", "crv": "P-256", "kid": "k", "alg": "ES256", "use": "sig",
			"x": base64.RawURLEncoding.EncodeToString(x), "y": base64.RawURLEncoding.EncodeToString(y),
		}}})
	})
	mux.HandleFunc("GET /authorize", p.authorize)
	mux.HandleFunc("POST /token", p.token)
	p.srv = httptest.NewServer(mux)
	t.Cleanup(p.srv.Close)
	p.issuer = p.srv.URL
	return p
}

// set sets the claims the next sign-ins' ID tokens hold, beside the
// ones every token holds.
func (p *webProvider) set(claims map[string]any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.claims = maps.Clone(claims)
}

func (p *webProvider) json(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		panic(err)
	}
}

func (p *webProvider) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	code := base64.RawURLEncoding.EncodeToString(b)
	p.mu.Lock()
	p.grants[code] = q
	p.mu.Unlock()
	to, err := url.Parse(q.Get("redirect_uri"))
	if err != nil {
		http.Error(w, "bad redirect_uri", http.StatusBadRequest)
		return
	}
	to.RawQuery = url.Values{"code": {code}, "state": {q.Get("state")}, "iss": {p.issuer}}.Encode()
	// Written by hand: the fake sends its browser back to wherever the
	// request named, as a test asks it to.
	w.Header().Set("Location", to.String())
	w.WriteHeader(http.StatusFound)
}

func (p *webProvider) token(w http.ResponseWriter, r *http.Request) {
	if id, secret, ok := r.BasicAuth(); !ok || id != fakeClientID || secret != fakeSecret {
		p.json(w, http.StatusUnauthorized, map[string]any{"error": "invalid_client"})
		return
	}
	if err := r.ParseForm(); err != nil {
		p.json(w, http.StatusBadRequest, map[string]any{"error": "invalid_request"})
		return
	}
	p.mu.Lock()
	q, ok := p.grants[r.PostForm.Get("code")]
	delete(p.grants, r.PostForm.Get("code"))
	claims := maps.Clone(p.claims)
	p.mu.Unlock()
	sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
	if !ok || base64.RawURLEncoding.EncodeToString(sum[:]) != q.Get("code_challenge") {
		p.json(w, http.StatusBadRequest, map[string]any{"error": "invalid_grant"})
		return
	}
	now := time.Now()
	all := map[string]any{
		"iss": p.issuer, "aud": fakeClientID, "sub": "web-subject", "exp": now.Add(time.Hour).Unix(), "iat": now.Unix(),
		"nonce": q.Get("nonce"),
	}
	maps.Copy(all, claims)
	p.json(w, http.StatusOK, map[string]any{
		"access_token": "web-access-token", "token_type": "Bearer", "id_token": p.sign(all),
	})
}

// sign returns claims as a compact JWS, signed ES256 with the
// provider's key.
func (p *webProvider) sign(claims map[string]any) string {
	enc := func(v any) string {
		b, err := json.Marshal(v)
		if err != nil {
			panic(err)
		}
		return base64.RawURLEncoding.EncodeToString(b)
	}
	signing := enc(map[string]string{"alg": "ES256", "kid": "k", "typ": "JWT"}) + "." + enc(claims)
	sum := sha256.Sum256([]byte(signing))
	r, s, err := ecdsa.Sign(rand.Reader, p.key, sum[:])
	if err != nil {
		panic(err)
	}
	sig := append(fill(r), fill(s)...)
	return signing + "." + base64.RawURLEncoding.EncodeToString(sig)
}

// fill returns n in 32 bytes, as JWS writes each half of an ES256
// signature.
func fill(n *big.Int) []byte {
	return n.FillBytes(make([]byte, 32))
}

// follow goes to the authorize URL auth, as the redirect page sends the
// browser, and returns the callback the provider sends it back to, as a
// path and query on the site.
func (p *webProvider) follow(t *testing.T, auth string) string {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, auth, nil)
	if err != nil {
		t.Fatal(err)
	}
	c := &http.Client{
		// The fake server's own transport: httptest.Server.Close closes the
		// idle connections of http.DefaultTransport, which a parallel test's
		// request may be about to use.
		Transport:     p.srv.Client().Transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatal(err)
	}
	to, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	return to.RequestURI()
}
