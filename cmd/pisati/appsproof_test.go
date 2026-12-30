// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"golang.org/x/oauth2"

	"github.com/divbast/pisati/internal/api"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/embed"
	"github.com/divbast/pisati/internal/indieauth"
	"github.com/divbast/pisati/internal/indieweb"
	"github.com/divbast/pisati/internal/outbound"
	"github.com/divbast/pisati/internal/testtier"
)

const consentPage = "/_/indieauth/consent"

type appProof struct {
	*proof
	base, blog, all string
	writer          account.Account
	cookie          *http.Cookie
	connects        atomic.Int32
}

func appFixture(t *testing.T, p *proof, writer account.Account) *appProof {
	t.Helper()
	a := &appProof{proof: p, writer: writer, base: p.s.env["PISATI_SERVER_BASE_URL"]}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if _, err := io.WriteString(w, `{"client_id":"https://example.com/","client_name":"Pen","redirect_uris":["https://example.com/back"]}`); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(srv.Close)
	p.s.configureServe = func(h *Host) {
		h.appTransport = func(o *outbound.Options) {
			o.RootCAs = x509.NewCertPool()
			o.RootCAs.AddCert(srv.Certificate())
			o.Lookup = func(context.Context, string) ([]netip.Addr, error) {
				return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
			}
			o.Connect = func(ctx context.Context, network string, _ netip.AddrPort) (net.Conn, error) {
				a.connects.Add(1)
				return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
			}
		}
	}
	withTokenDesk(t, p.s, writer, func(d tokenDesk) { a.cookie, a.all = d.cookie, d.make(everything()) })
	return a
}

func (a *appProof) start() {
	a.t.Helper()
	a.serve()
	a.blog = a.makeBlogs(a.cookie, a.all, "notes")["notes"]
}

func newAppProof(t *testing.T) *appProof {
	t.Helper()
	p := newProof(t)
	p.s.mustRun(t, "settings", "set", "apps", "on")
	a := appFixture(t, p, p.owner)
	a.start()
	return a
}

func (a *appProof) check(r answer, want int) answer {
	a.t.Helper()
	if r.status != want {
		a.t.Fatalf("status %d, want %d", r.status, want)
	}
	return r
}

func (a *appProof) discover() indieauth.Metadata {
	a.t.Helper()
	home := a.check(a.page("GET", "/notes/", nil, nil), 200)
	links := home.header.Values("Link")
	for rel, path := range map[string]string{"indieauth-metadata": indieweb.MetadataPath, "micropub": indieweb.MicropubPath} {
		if !slices.Contains(links, fmt.Sprintf("<%s>; rel=%q", a.base+path, rel)) {
			a.t.Fatal("missing or wrong link", rel)
		}
	}
	m := a.check(a.page("GET", indieweb.MetadataPath, nil, nil), 200)
	var d indieauth.Metadata
	if json.Unmarshal([]byte(m.body), &d) != nil || d.Issuer != a.base ||
		d.AuthorizationEndpoint != a.base+indieweb.AuthorizePath || d.TokenEndpoint != a.base+indieweb.TokenPath ||
		d.RevocationEndpoint != a.base+indieweb.RevokePath {
		a.t.Fatal("unexpected metadata")
	}
	return d
}

type grant struct{ code, verifier, token string }

// pen is a public client that sends its identifier in the form.
func pen(authURL, tokenURL string, scopes []string) oauth2.Config {
	return oauth2.Config{
		ClientID: "https://example.com/", RedirectURL: "https://example.com/back", Scopes: scopes,
		Endpoint: oauth2.Endpoint{AuthURL: authURL, TokenURL: tokenURL, AuthStyle: oauth2.AuthStyleInParams},
	}
}

// appRequest returns a fresh authorization URL, state and PKCE verifier.
func appRequest(c oauth2.Config) (target, state, verifier string) {
	state, verifier = oauth2.GenerateVerifier(), oauth2.GenerateVerifier()
	return c.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier)), state, verifier
}

// exchangeCode sends the code and the original verifier through the site's client.
func exchangeCode(ctx context.Context, client *http.Client, c oauth2.Config, code, verifier string) (*oauth2.Token, error) {
	return c.Exchange(context.WithValue(ctx, oauth2.HTTPClient, client), code, oauth2.VerifierOption(verifier))
}

func (a *appProof) approve(c oauth2.Config) grant {
	a.t.Helper()
	target, state, verifier := appRequest(c)
	g := grant{verifier: verifier}
	path := strings.TrimPrefix(target, a.base)
	login := a.check(a.browser("GET", path, nil, nil), 303)
	if login.header.Get("Location") != "/login?next="+url.QueryEscape(path) {
		a.t.Fatal("sign-in lost the authorization request")
	}
	// Complete sign-in with the same passkey session fixture as the API.
	withTokenDesk(a.t, a.s, a.writer, func(d tokenDesk) { a.cookie = d.cookie })
	page := a.check(a.browser("GET", path, a.cookie, nil), 200)
	handle := regexp.MustCompile(`name="handle" value="([^"]+)"`).FindStringSubmatch(page.body)
	if !hasFrameAncestors(page.header, "'none'") {
		a.t.Fatal("consent allows framing")
	}
	if len(handle) != 2 || !strings.Contains(page.body, "Pen") || a.connects.Load() == 0 {
		a.t.Fatal("missing consent for Pen")
	}
	_, query, _ := strings.Cut(path, "?")
	form := url.Values{"handle": {handle[1]}, "request": {query}, "decision": {"allow"}, "blog": {a.blog}, "scope": c.Scopes, "life": {"90"}}
	back := a.check(a.browser("POST", consentPage, a.cookie, form), 200)
	refresh := regexp.MustCompile(`<meta http-equiv="refresh" content="0;url=([^"]+)"`).FindStringSubmatch(back.body)
	if len(refresh) != 2 || !strings.Contains(refresh[1], "&amp;") || !strings.Contains(back.body, `<a href="`+refresh[1]+`">Continue</a>`) || back.header.Get("Location") != "" {
		a.t.Fatal("invalid callback page")
	}
	u, err := url.Parse(html.UnescapeString(refresh[1]))
	if err != nil || u.Scheme+"://"+u.Host+u.Path != c.RedirectURL || u.Query().Get("state") != state ||
		u.Query().Get("iss") != a.base || u.Query().Get("code") == "" {
		a.t.Fatal("invalid callback")
	}
	g.code = u.Query().Get("code")
	return g
}

func (a *appProof) authorize(scopes ...string) grant {
	a.t.Helper()
	d := a.discover()
	c := pen(d.AuthorizationEndpoint, d.TokenEndpoint, scopes)
	g := a.approve(c)
	tok, err := exchangeCode(a.t.Context(), appBrowser(), c, g.code, g.verifier)
	if err != nil || tok.AccessToken == "" || tok.Extra("me") != a.base+"/notes/" {
		a.t.Fatal("token exchange failed or identified the wrong blog")
	}
	g.token = tok.AccessToken
	return g
}

func (a *appProof) mp(token, body string, status int) answer {
	a.t.Helper()
	c := apiCall{
		method: "POST", path: indieweb.MicropubPath, body: body,
		header: map[string]string{"Content-Type": "application/x-www-form-urlencoded"},
	}
	if token != "" {
		c.header["Authorization"] = "Bearer " + token
	}
	if strings.HasPrefix(body, "?") {
		c.method, c.path, c.body = "GET", c.path+body, ""
	} else if strings.HasPrefix(body, "{") {
		c.header["Content-Type"] = "application/json"
	}
	return a.check(a.do(c), status)
}

func mpUpdate(at string) string {
	return fmt.Sprintf(`{"action":"update","url":%q,"replace":{"content":["new text"]}}`, at)
}
func mpSource(at string) string { return "?q=source&url=" + url.QueryEscape(at) }
func mpDelete(at string) string { return "action=delete&url=" + url.QueryEscape(at) }

func (a *appProof) revoke(token string) {
	a.t.Helper()
	r := a.check(a.page("POST", indieweb.RevokePath, nil, url.Values{"token": {token}}), 200)
	if r.body != "" {
		a.t.Fatal("revocation answered with a body")
	}
}

func TestAppFlowEndToEnd(t *testing.T) {
	testtier.Slow(t)
	a := newAppProof(t)
	g := a.authorize("read", "create", "update", "delete")
	at := a.mp(g.token, "h=entry&content=first", 201).header.Get("Location")
	a.mp(g.token, mpUpdate(at), 204)
	if !strings.Contains(a.mp(g.token, mpSource(at), 200).body, "new text") {
		t.Fatal("edit not saved")
	}
	a.mp(g.token, mpDelete(at), 204)
	a.mp(g.token, mpSource(at), 400)
	a.revoke(g.token)
	a.mp(g.token, "?q=config", 401)
	d := a.discover()
	c := pen(d.AuthorizationEndpoint, d.TokenEndpoint, []string{"read"})
	other := a.approve(c)
	c.RedirectURL += "changed"
	_, err := exchangeCode(t.Context(), appBrowser(), c, other.code, other.verifier)
	if e, ok := errors.AsType[*oauth2.RetrieveError](err); !ok || e.Response.StatusCode != http.StatusBadRequest || e.ErrorCode != "invalid_grant" {
		t.Fatal("accepted a different redirect")
	}
}

// Stop before the redirect to the app, whose address is outside this site.
func appBrowser() *http.Client {
	return &http.Client{
		Transport: client.Transport, Timeout: client.Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func (a *appProof) browser(method, path string, cookie *http.Cookie, f url.Values) answer {
	a.t.Helper()
	return callWith(a.t, a.s, apiCall{
		method: method, path: path, cookie: cookie, body: f.Encode(),
		header: map[string]string{"Sec-Fetch-Site": "same-origin", "Content-Type": "application/x-www-form-urlencoded"},
	}, appBrowser())
}

func TestAppTokenReachesOneBlog(t *testing.T) {
	testtier.Slow(t)
	a := newAppProof(t)
	out := a.makeBlogs(a.cookie, a.all, "other")["other"]
	token := a.authorize("read", "create", "update", "delete").token
	id := a.create(a.all, out)
	published := a.check(a.do(apiCall{
		method: "POST", path: api.Prefix + "/blogs/" + out + "/posts",
		body:   `{"kind":"post","title":"Example","text":"x","action":"publish","slug":"example"}`,
		header: map[string]string{"Authorization": "Bearer " + a.all, "Content-Type": "application/json"},
	}), 201)
	var public struct {
		URL string `json:"url"`
	}
	if json.Unmarshal([]byte(published.body), &public) != nil || public.URL != a.base+"/other/example" {
		t.Fatal("missing public post")
	}
	db := openStore(t, a.s.state)
	before := written(t, db)
	for _, op := range apiOperations(t) {
		if op.names == "" {
			r := a.check(a.api(op, token, ""), 200)
			if strings.Contains(r.body, out) || !strings.Contains(r.body, a.blog) {
				t.Error(op.name, "returned the other blog")
			}
			wantOnlyReached(t, op.name, op, r, a.blog, "")
			continue
		}
		target := out
		if op.names == "post" {
			target = id
		}
		r := a.check(a.api(op, token, target), 404)
		if r.body != a.check(a.api(op, token, someID), 404).body {
			t.Error(op.name, "distinguishes the other blog")
		}
		if written(t, db) != before {
			t.Fatal(op.name, "changed the store")
		}
	}
	missing := a.mp(token, mpSource(a.base+"/notes/missing"), 400)
	for _, at := range []string{public.URL, a.base + "/other/_post/" + id, a.base + "/notes/_post/" + id} {
		for _, body := range []string{mpSource(at), mpUpdate(at), mpDelete(at)} {
			if a.mp(token, body, 400).body != missing.body || written(t, db) != before {
				t.Fatal("Micropub distinguished or changed the other blog")
			}
		}
	}
}

// TestDraftTokenPublishesNothing: whatever an app with a draft token sends,
// each post is a draft. The site is at a local address, which never
// federates, and sends no mail: that a draft queues work for neither is
// proven in internal/indieweb.
func TestDraftTokenPublishesNothing(t *testing.T) {
	testtier.Slow(t)
	a := newAppProof(t)
	token := a.authorize("draft").token
	db := openStore(t, a.s.state)
	from := lastJob(t, db)
	drafts := 0
	check := func() {
		t.Helper()
		if count(t, db, "SELECT count(*) FROM posts") != drafts || count(t, db, "SELECT count(*) FROM posts WHERE state='draft'") != drafts {
			t.Fatal("expected only drafts")
		}
		for _, kind := range jobsSince(t, db, from) {
			if kind != "index-post" {
				t.Fatal("unexpected draft job", kind)
			}
		}
	}
	for _, body := range []string{
		"h=entry&content=default", "h=entry&content=now&post-status=published",
		`{"type":["h-entry"],"properties":{"content":["later"],"published":["2099-01-01T00:00:00Z"],"post-status":["published"]}}`,
	} {
		at := a.mp(token, body, 201).header.Get("Location")
		drafts++
		check()
		before := written(t, db)
		a.mp(token, fmt.Sprintf(`{"action":"update","url":%q,"replace":{"post-status":["published"]}}`, at), 401)
		if written(t, db) != before {
			t.Fatal("draft update refusal changed the store")
		}
		check()
	}
	header := map[string]string{"Authorization": "Bearer " + token, "Content-Type": "application/json"}
	create := api.Prefix + "/blogs/" + a.blog + "/posts"
	var post apiPost
	r := a.check(a.do(apiCall{method: "POST", path: create, body: createBody, header: header}), 201)
	if json.Unmarshal([]byte(r.body), &post) != nil || post.ID == "" {
		t.Fatal("missing draft")
	}
	drafts++
	check()
	for _, date := range []string{"", `,"date":"2099-01-01T00:00:00Z"`} {
		for _, kind := range []string{"page", "post"} {
			body := fmt.Sprintf(`"kind":%q,"title":"T","text":"x","action":"publish"%s}`, kind, date)
			for _, c := range []apiCall{
				{method: "POST", path: create, header: header, body: "{" + body},
				{method: "PUT", path: api.Prefix + "/posts/" + post.ID, header: header, body: `{"version":1,` + body},
			} {
				before := written(t, db)
				a.check(a.do(c), 403)
				if written(t, db) != before {
					t.Fatal("publication refusal changed the store")
				}
				check()
			}
		}
	}
}

func TestAppTokenLife(t *testing.T) {
	testtier.Slow(t)
	for _, why := range []string{"expired", "revoked", "reset", "disable", "delete", "suspended", "switch"} {
		t.Run(why, func(t *testing.T) {
			p := newProof(t)
			p.s.mustRun(t, "settings", "set", "apps", "on")
			a := appFixture(t, p, makeAccount(t, p.s, "alice", account.RoleUser, account.StateActive))
			a.start()
			token := a.authorize("read", "create", "update", "delete").token
			at := a.mp(token, "h=entry&content=test", 201).header.Get("Location")
			switch why {
			case "expired":
				execIn(t, p.s.state, "UPDATE api_tokens SET created_at=1, expires_at=2 WHERE app_client_id IS NOT NULL")
			case "revoked":
				a.revoke(token)
			case "disable", "delete", "reset":
				args := []string{"user", why, "alice"}
				if why == "reset" {
					args = append(args, "--now", "--methods")
				}
				p.s.mustRun(t, args...)
			case "suspended":
				execIn(t, p.s.state, "UPDATE blogs SET standing='suspended' WHERE public_id=?", a.blog)
				a.mp(token, mpSource(at), 200)
				a.mp(token, "h=entry&content=next", 409)
				a.mp(token, mpUpdate(at), 409)
				a.mp(token, mpDelete(at), 204)
				return
			case "switch":
				p.s.mustRun(t, "settings", "set", "apps", "off")
				a.mp(token, "?q=config", 404)
				a.check(a.do(apiCall{method: "GET", path: api.Prefix + "/token", header: map[string]string{"Authorization": "Bearer " + token}}), 401)
				p.s.mustRun(t, "settings", "set", "apps", "on")
				a.mp(token, "?q=config", 200)
				a.check(a.do(apiCall{method: "GET", path: api.Prefix + "/token", header: map[string]string{"Authorization": "Bearer " + token}}), 200)
				return
			}
			missing := a.mp(newSecretText(t), "?q=config", 401)
			for _, body := range []string{"?q=config", "?q=syndicate-to", mpSource(at), "h=entry&content=next", mpUpdate(at), mpDelete(at)} {
				if a.mp(token, body, 401).body != missing.body {
					t.Error("different refusal for", why)
				}
			}
		})
	}
}

func TestMicropubAndWebsiteAgree(t *testing.T) {
	testtier.Slow(t)
	a := newAppProof(t)
	pad := a.makeBlogs(a.cookie, a.all, "by-pad")["by-pad"]
	token := a.authorize("create").token
	db := openStore(t, a.s.state)
	const title, text = "Same input", "Some *text*, and a [link](https://example.org)."
	from := lastJob(t, db)
	a.mp(token, url.Values{"h": {"entry"}, "name": {title}, "content": {text}}.Encode(), 201)
	jobs := jobsSince(t, db, from)
	from = lastJob(t, db)
	var key [16]byte
	if _, err := rand.Read(key[:]); err != nil {
		t.Fatal(err)
	}
	a.check(a.page("POST", "/blogs/"+pad+"/write", a.cookie, url.Values{
		"post-title": {title}, "text": {text}, "kind": {"post"}, "font": {"serif"}, "dir": {"auto"}, "lang": {"en"},
		"slug": {""}, "date": {""}, "menu": {""}, "blog": {""}, "draft": {hex.EncodeToString(key[:])}, "do": {"publish"},
	}), 200)
	if len(jobs) == 0 || !slices.Equal(jobs, jobsSince(t, db, from)) {
		t.Error("jobs differ or are missing")
	}
	stored := func(blog string) string {
		var id string
		if err := db.DB().QueryRowContext(t.Context(), `SELECT p.public_id FROM posts p
			JOIN blogs b ON b.id=p.blog_id WHERE b.public_id=?`, blog).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return storedOf(t, db, id)
	}
	if stored(a.blog) != stored(pad) {
		t.Fatal("stored posts differ")
	}
}

func appRoutes() []route {
	return []route{
		{"GET", indieweb.MetadataPath},
		{"GET", indieweb.AuthorizePath},
		{"POST", consentPage},
		{"POST", indieweb.AuthorizePath},
		{"POST", indieweb.TokenPath},
		{"POST", indieweb.RevokePath},
		{"GET", indieweb.MicropubPath},
		{"POST", indieweb.MicropubPath},
		{"GET", embed.OEmbedPath},
		{"GET", embed.CardPrefix + "/notes/post"},
	}
}

func TestOnlyTheCardMayBeFramed(t *testing.T) {
	testtier.Slow(t)
	a := newAppProof(t)
	for _, r := range append(apiRoutes(t), appRoutes()...) {
		resp := a.browser(r.method, r.path, nil, nil)
		want := "'none'"
		if strings.HasPrefix(r.path, embed.CardPrefix+"/") {
			want = "*"
		}
		if !hasFrameAncestors(resp.header, want) {
			t.Error(r, "want exactly one frame-ancestors directive with", want)
		}
	}
}

func TestNoCORSOnAppEndpoints(t *testing.T) {
	testtier.Slow(t)
	a := newAppProof(t)
	for _, r := range appRoutes() {
		for _, method := range []string{"OPTIONS", r.method} {
			resp := callWith(t, a.s, apiCall{method: method, path: r.path, header: map[string]string{
				"Origin":                         "https://another.example",
				"Access-Control-Request-Method":  r.method,
				"Access-Control-Request-Headers": "authorization, content-type",
			}}, appBrowser())
			for k := range resp.header {
				if strings.HasPrefix(k, "Access-Control-") {
					t.Error(method, r.path, "sent", k)
				}
			}
		}
	}
}

func TestDefaultInstallFetchesNothing(t *testing.T) {
	testtier.Slow(t)
	s := newAPISite(t)
	owner := makeAccount(t, s, "olga", account.RoleOwner, account.StateActive)
	execIn(t, s.state, "UPDATE users SET enrolled_at=1 WHERE id=?", owner.ID)
	p := &proof{t: t, s: s, owner: owner}
	a := appFixture(t, p, owner)
	a.start()
	c := pen(indieweb.AuthorizePath, indieweb.TokenPath, []string{"read"})
	path, _, _ := appRequest(c)
	r := a.check(a.browser("GET", path, a.cookie, nil), 404)
	missing := a.browser("GET", "/.missing", a.cookie, nil)
	// The theme form returns to the requested path.
	next := regexp.MustCompile(`name="next" value="[^"]*"`)
	if next.ReplaceAllString(stableBody(r), "") != next.ReplaceAllString(stableBody(missing), "") || a.connects.Load() != 0 {
		t.Fatal("default authorization fetched or differed from a missing page")
	}
}

// Only arm this reader after consent so the panic happens inside a write.
type failingDraw struct{ next atomic.Pointer[string] }

func (d *failingDraw) Read(b []byte) (int, error) {
	if v := d.next.Swap(nil); v != nil {
		panic(*v)
	}
	return rand.Read(b)
}

func TestSecretsNeverShown(t *testing.T) {
	testtier.Slow(t)
	collector := &otlpCollector{}
	srv := httptest.NewServer(collector)
	t.Cleanup(srv.Close)
	p := newProof(t)
	p.s.mustRun(t, "settings", "set", "apps", "on")
	p.s.env["PISATI_TELEMETRY_OTLP_ENDPOINT"] = srv.URL
	p.s.env["PISATI_LOG_LEVEL"] = "debug"
	a := appFixture(t, p, p.owner)
	configure := p.s.configureServe
	draw := &failingDraw{}
	p.s.configureServe = func(h *Host) {
		configure(h)
		h.Rand = draw
	}
	a.start()
	g := a.authorize("create")
	code, ok := auth.ParseToken(g.code)
	if !ok {
		t.Fatal("invalid code")
	}
	look := needles(t, g.token)
	look["code"], look["verifier"] = g.code, g.verifier
	for k, d := range map[string][32]byte{"code": code.Digest(), "verifier": sha256.Sum256([]byte(g.verifier))} {
		for name, v := range digestForms(d) {
			look[k+" "+name] = v
		}
	}
	for name, n := range look {
		if !slices.Contains(found("planted: "+n+"\n", look), name) {
			t.Fatal("search missed", name)
		}
	}
	form := "h=entry&content=one&access_token=" + url.QueryEscape(g.token)
	made := a.mp("", form, 201)
	refused := a.mp(g.token, form, 400)
	draw.next.Store(&g.token)
	failed := a.mp("", form, 500)
	if draw.next.Load() != nil {
		t.Fatal("panic was never reached")
	}
	for _, resp := range []answer{made, refused, failed} {
		if in := found(fmt.Sprint(resp.header)+resp.body, look); len(in) > 0 {
			t.Error("response contains", in)
		}
	}
	a.revoke(g.token)
	checkOutputs(p, a.cookie, collector, look, indieweb.MicropubPath)
}

func hasFrameAncestors(h http.Header, source string) bool {
	found := false
	for _, field := range h.Values("Content-Security-Policy") {
		for policy := range strings.SplitSeq(field, ",") {
			for directive := range strings.SplitSeq(policy, ";") {
				fields := strings.Fields(directive)
				if len(fields) == 0 || !strings.EqualFold(fields[0], "frame-ancestors") {
					continue
				}
				if found || len(fields) != 2 || fields[1] != source {
					return false
				}
				found = true
			}
		}
	}
	return found
}

func TestFrameAncestorsAcrossPolicies(t *testing.T) {
	t.Parallel()
	const first = "frame-ancestors 'none'; default-src 'none'"
	const second = "FRAME-ANCESTORS *"
	for name, fields := range map[string][]string{
		"combined": {first + ", " + second},
		"separate": {first, second},
	} {
		if hasFrameAncestors(http.Header{"Content-Security-Policy": fields}, "'none'") {
			t.Errorf("%s policies hid a second frame-ancestors directive", name)
		}
	}
}
