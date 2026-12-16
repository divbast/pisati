// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc/oidctest"
)

// fakeClientSecret is the client secret the fake provider gives Pisati.
const fakeClientSecret = "fake-client-secret"

// fakeClientID is the client ID the fake provider knows Pisati by.
const fakeClientID = "pisati"

// grant is what one sign-in at the fake provider gave: the authorize
// request's parameters, and the claims its ID token holds, once its code
// is exchanged.
type grant struct {
	params url.Values
	claims map[string]any
	used   bool
}

// fakeProvider is an OpenID Connect provider for the tests, on loopback:
// go-oidc's oidctest.Server answers its discovery and its keys, signing
// ES256; this type adds the authorize and token endpoints, settable
// claims, a code that works once, and RFC 9207's iss when asked to. It
// never leaves the machine.
type fakeProvider struct {
	srv    *httptest.Server
	key    *ecdsa.PrivateKey
	issuer string
	keys   *oidctest.Server

	mu sync.Mutex
	// claims are what the next sign-in's ID token holds beside iss, aud,
	// sub, exp, iat and nonce; sub is "subject-1" unless claims sets it.
	claims map[string]any
	// issParam is whether discovery advertises RFC 9207's iss, and
	// sendIss whether the authorize endpoint sends it, and what.
	issParam bool
	sendIss  string
	// down answers discovery with 503.
	down bool
	// discoveries counts the discovery documents served, tokens the
	// codes exchanged.
	discoveries, tokens int
	grants              map[string]*grant
	// tamper changes each token response before it is sent.
	tamper func(claims map[string]any)
	// signer, when set, signs the ID token in place of key.
	signer *ecdsa.PrivateKey
	// document, when set, changes each discovery document before it is
	// sent.
	document func(doc map[string]any)
}

// newFakeProvider starts a fake provider on loopback, closed when the
// test ends.
func newFakeProvider(t testing.TB) *fakeProvider {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	p := &fakeProvider{key: key, claims: map[string]any{}, grants: map[string]*grant{}, issParam: true}
	p.keys = &oidctest.Server{
		PublicKeys: []oidctest.PublicKey{{PublicKey: key.Public(), KeyID: "fake-key", Algorithm: "ES256"}},
		Algorithms: []string{"ES256"},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", p.discovery)
	mux.Handle("GET /keys", p.keys)
	mux.HandleFunc("GET /authorize", p.authorize)
	mux.HandleFunc("POST /token", p.token)
	p.srv = httptest.NewServer(mux)
	t.Cleanup(p.srv.Close)
	p.issuer = p.srv.URL
	p.keys.SetIssuer(p.issuer)
	return p
}

// set sets the claims the next sign-ins' ID tokens hold.
func (p *fakeProvider) set(claims map[string]any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.claims = maps.Clone(claims)
}

// with changes the provider under its lock.
func (p *fakeProvider) with(f func(p *fakeProvider)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	f(p)
}

// counts returns the discovery documents served and the codes exchanged.
func (p *fakeProvider) counts() (discoveries, tokens int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.discoveries, p.tokens
}

func (p *fakeProvider) discovery(w http.ResponseWriter, _ *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.down {
		http.Error(w, "down", http.StatusServiceUnavailable)
		return
	}
	p.discoveries++
	doc := map[string]any{
		"issuer":                                p.issuer,
		"authorization_endpoint":                p.issuer + "/authorize",
		"token_endpoint":                        p.issuer + "/token",
		"jwks_uri":                              p.issuer + "/keys",
		"response_types_supported":              []string{"code"},
		"subject_types_supported":               []string{"public"},
		"id_token_signing_alg_values_supported": []string{"ES256"},
		"code_challenge_methods_supported":      []string{"S256"},
		"token_endpoint_auth_methods_supported": []string{"client_secret_basic"},
	}
	if p.issParam {
		doc["authorization_response_iss_parameter_supported"] = true
	}
	if p.document != nil {
		p.document(doc)
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(doc); err != nil {
		panic(err)
	}
}

// authorize answers an authorize request as a provider that has just
// signed its user in: with a redirect to its redirect_uri, holding a new
// code, the state, and iss.
func (p *fakeProvider) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	code := p.newCode(q)
	to, err := url.Parse(q.Get("redirect_uri"))
	if err != nil {
		http.Error(w, "bad redirect_uri", http.StatusBadRequest)
		return
	}
	back := url.Values{"code": {code}, "state": {q.Get("state")}}
	p.mu.Lock()
	switch {
	case p.sendIss != "":
		back.Set("iss", p.sendIss)
	case p.issParam:
		back.Set("iss", p.issuer)
	}
	p.mu.Unlock()
	to.RawQuery = back.Encode()
	// Written by hand: the fake sends its browser back to wherever the
	// request named, as a test asks it to.
	w.Header().Set("Location", to.String())
	w.WriteHeader(http.StatusFound)
}

// newCode records a sign-in of the authorize request whose parameters
// are params, with the claims the provider holds now, and returns its
// code.
func (p *fakeProvider) newCode(params url.Values) string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	code := base64.RawURLEncoding.EncodeToString(b)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.grants[code] = &grant{params: params, claims: maps.Clone(p.claims)}
	return code
}

// token exchanges a code once, for a client that authenticates with the
// client secret and gives the verifier whose S256 is the challenge.
func (p *fakeProvider) token(w http.ResponseWriter, r *http.Request) {
	refuse := func(e string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		if _, err := io.WriteString(w, `{"error":"`+e+`"}`); err != nil {
			panic(err)
		}
	}
	id, secret, ok := r.BasicAuth()
	if !ok || id != fakeClientID || subtle.ConstantTimeCompare([]byte(secret), []byte(fakeClientSecret)) != 1 {
		refuse("invalid_client")
		return
	}
	if err := r.ParseForm(); err != nil {
		refuse("invalid_request")
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	g, ok := p.grants[r.PostForm.Get("code")]
	if !ok || g.used || r.PostForm.Get("grant_type") != "authorization_code" ||
		r.PostForm.Get("redirect_uri") != g.params.Get("redirect_uri") {
		refuse("invalid_grant")
		return
	}
	g.used = true
	sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
	if base64.RawURLEncoding.EncodeToString(sum[:]) != g.params.Get("code_challenge") ||
		g.params.Get("code_challenge_method") != "S256" {
		refuse("invalid_grant")
		return
	}
	p.tokens++
	now := time.Now()
	claims := map[string]any{
		"iss": p.issuer, "aud": fakeClientID, "sub": "subject-1", "exp": now.Add(time.Hour).Unix(),
		"iat": now.Unix(), "nonce": g.params.Get("nonce"),
	}
	maps.Copy(claims, g.claims)
	if p.tamper != nil {
		p.tamper(claims)
	}
	body, err := json.Marshal(claims)
	if err != nil {
		panic(err)
	}
	signer := p.key
	if p.signer != nil {
		signer = p.signer
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(map[string]any{
		"access_token": "fake-access-token", "refresh_token": "fake-refresh-token", "token_type": "Bearer",
		"expires_in": strconv.Itoa(300), "id_token": oidctest.SignIDToken(signer, "fake-key", "ES256", string(body)),
	}); err != nil {
		panic(err)
	}
}

// follow sends the browser to the authorize URL auth, as the redirect page
// does, and returns the query of the callback the provider sends it back
// with.
func (p *fakeProvider) follow(t testing.TB, auth string) url.Values {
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
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("the authorize endpoint answered %d, want 302", resp.StatusCode)
	}
	to, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	return to.Query()
}
