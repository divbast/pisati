// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// apiPolicy is the Content-Security-Policy every answer under /api/v1
// carries.
const apiPolicy = "default-src 'none'; frame-ancestors 'none'"

// sitePolicy starts the Content-Security-Policy of the site's pages.
const sitePolicy = "default-src 'none'; script-src"

// apiCaller is an account of a site, signed in with a passkey just now,
// with a token of the API that may do everything to all its blogs.
type apiCaller struct {
	acct account.Account
	// cookie is the session's cookie as a browser sends it, and token
	// the token as a program sends it.
	cookie *http.Cookie
	token  string
}

// newAPISite returns a site as newSite does, which a first pisati serve
// has made the data keys of, as a session and a token need.
func newAPISite(t *testing.T) *site {
	t.Helper()
	s := newSite(t)
	if code := s.serve(t).stop(); code != 0 {
		t.Fatalf("serve exited %d", code)
	}
	return s
}

// makeAPICaller makes the account name in s's database, signs it in, and
// makes its token, as the website does.
func makeAPICaller(t *testing.T, s *site, name string) apiCaller {
	t.Helper()
	c := apiCaller{acct: makeAccount(t, s, name, account.RoleUser, account.StateActive)}
	withTokenDesk(t, s, c.acct, func(d tokenDesk) {
		c.cookie = d.cookie
		c.token = d.make(app.TokenRequest{
			Name: "script", Scopes: []string{"read", "create", "update", "delete"}, AllBlogs: true, Life: "90",
		})
	})
	return c
}

// tokenDesk is an account of a site signed in with a passkey just now,
// by the clock of the site, and the site's tokens, which it makes and
// revokes as the website does.
type tokenDesk struct {
	t      *testing.T
	sess   app.Session
	tokens *app.Tokens
	// cookie is the session's cookie as a browser sends it.
	cookie *http.Cookie
}

// make makes the token r asks for, and returns it as a program sends it.
func (d tokenDesk) make(r app.TokenRequest) string {
	d.t.Helper()
	made, err := d.tokens.Make(d.t.Context(), d.sess, r)
	if err != nil {
		d.t.Fatalf("Make: %v", err)
	}
	return made.Secret.Reveal()
}

// revoke revokes every token of the account named name.
func (d tokenDesk) revoke(name string) {
	d.t.Helper()
	list, err := d.tokens.List(d.t.Context(), d.sess)
	if err != nil {
		d.t.Fatalf("List: %v", err)
	}
	for _, tok := range list.Tokens {
		if tok.Name.String() != name {
			continue
		}
		if err := d.tokens.Revoke(d.t.Context(), d.sess, tok.PublicID); err != nil {
			d.t.Fatalf("Revoke: %v", err)
		}
	}
}

// withTokenDesk signs acct in, in s's database, and runs f with its desk.
// A pisati serve may run beside it.
func withTokenDesk(t *testing.T, s *site, acct account.Account, f func(d tokenDesk)) {
	t.Helper()
	withStore(t, s.state, func(db *store.Store) {
		ctx := t.Context()
		h, _, _ := s.host()
		cfg, creds, err := loadConfig(ctx, h)
		if err != nil {
			t.Fatal(err)
		}
		log := slog.New(slog.DiscardHandler)
		sessions, err := app.NewSessions(db, h.Clock, h.Rand, cfg.Server.BaseURL, signInWays(cfg), log)
		if err != nil {
			t.Fatal(err)
		}
		cookie, err := sessions.Renew(ctx, acct.ID, auth.MethodPasskey,
			auth.Agent{Browser: auth.BrowserFirefox, System: auth.SystemMacOS})
		if err != nil {
			t.Fatalf("Renew: %v", err)
		}
		tok, ok := auth.ParseToken(cookie.Value)
		if !ok {
			t.Fatal("the session's cookie holds no token")
		}
		sess, live, err := sessions.Load(ctx, tok)
		if err != nil || !live {
			t.Fatalf("Load: %t, %v", live, err)
		}
		logKey, _, err := accountsLogKey(ctx, h, db, cfg, creds, log)
		if err != nil {
			t.Fatal(err)
		}
		securityLog, err := commandSecurityLog(db, nil, false, logKey, cfg, h, log)
		if err != nil {
			t.Fatal(err)
		}
		tokens, err := app.NewTokens(app.TokensDeps{Store: db, Log: securityLog, Clock: h.Clock, Rand: h.Rand, Logger: log})
		if err != nil {
			t.Fatal(err)
		}
		// AddCookie sends the name and value alone; the attributes are as
		// the site sets them.
		f(tokenDesk{t: t, sess: sess, tokens: tokens, cookie: &http.Cookie{
			Name: cookie.Name, Value: cookie.Value, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode,
		}})
	})
}

// apiCall is one request to the public listener.
type apiCall struct {
	method, path, body string
	header             map[string]string
	cookie             *http.Cookie
}

// answer is what the public listener answered.
type answer struct {
	status int
	header http.Header
	body   string
}

// call sends c to s's public listener and returns the answer.
func call(t *testing.T, s *site, c apiCall) answer {
	t.Helper()
	return callWith(t, s, c, client)
}

func callWith(t *testing.T, s *site, c apiCall, httpClient *http.Client) answer {
	t.Helper()
	var body io.Reader = http.NoBody
	if c.body != "" {
		body = strings.NewReader(c.body)
	}
	req, err := http.NewRequestWithContext(t.Context(), c.method, fmt.Sprintf("http://127.0.0.1:%d%s", s.public, c.path),
		body)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range c.header {
		req.Header.Set(k, v)
	}
	if c.cookie != nil {
		req.AddCookie(c.cookie)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", c.method, c.path, err)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err := errors.Join(err, resp.Body.Close()); err != nil {
		t.Fatalf("%s %s: %v", c.method, c.path, err)
	}
	return answer{status: resp.StatusCode, header: resp.Header, body: string(b)}
}

// someID is a public ID no blog or post has.
const someID = "aaaaaaaaaaaaaaaaaaaaaaaaaa"

// route is a method and a path.
type route struct{ method, path string }

// apiRoutes returns every operation of the API, on someID, then its
// document, its prefix and a path under it no route takes, each by its
// method.
func apiRoutes(t *testing.T) []route {
	t.Helper()
	var out []route
	for _, op := range apiOperations(t) {
		out = append(out, route{op.method, op.path(someID)})
	}
	return append(out, route{http.MethodGet, "/api/v1/openapi.yaml"}, route{http.MethodGet, "/api/v1"},
		route{http.MethodGet, "/api/v1/nothing-here"})
}

// wantAPIAnswer fails the test unless a carries the headers every answer
// under /api/v1 carries, and no cookie.
func wantAPIAnswer(t *testing.T, what string, a answer) {
	t.Helper()
	for name, want := range map[string]string{
		"Cache-Control": "no-store", "X-Content-Type-Options": "nosniff", "Content-Security-Policy": apiPolicy,
	} {
		if got := a.header.Values(name); len(got) != 1 || got[0] != want {
			t.Errorf("%s: %s %q, want %q", what, name, got, want)
		}
	}
	if got := a.header.Values("Set-Cookie"); len(got) != 0 {
		t.Errorf("%s: Set-Cookie %q, want none", what, got)
	}
}

// wantProblemAnswer fails the test unless a is a problem of status, with
// the API's headers.
func wantProblemAnswer(t *testing.T, what string, a answer, status int) {
	t.Helper()
	wantAPIAnswer(t, what, a)
	if a.status != status || a.header.Get("Content-Type") != "application/problem+json" ||
		!strings.Contains(a.body, fmt.Sprintf(`"status":%d`, status)) {
		t.Errorf("%s: %d %q %s, want a problem of %d", what, a.status, a.header.Get("Content-Type"), a.body, status)
	}
}

// wantSitePage fails the test unless a is the site's HTML page of status,
// with the site's policy.
func wantSitePage(t *testing.T, what string, a answer, status int) {
	t.Helper()
	if a.status != status || !strings.HasPrefix(a.header.Get("Content-Type"), "text/html") ||
		!strings.HasPrefix(a.header.Get("Content-Security-Policy"), sitePolicy) {
		t.Errorf("%s: %d %q, policy %q, want the site's page of %d", what, a.status, a.header.Get("Content-Type"),
			a.header.Get("Content-Security-Policy"), status)
	}
}

// lastSeen returns when the session of c was last seen, in Unix
// milliseconds, as the database at s holds it.
func lastSeen(t *testing.T, s *site, c apiCaller) int {
	t.Helper()
	return query(t, s.state, `SELECT last_seen_at FROM sessions WHERE user_id = ?`, c.acct.ID)
}

// TestAPINeverSeesTheSession: under /api/v1, a session's cookie is never
// read, renewed or set: every operation answers a request that carries a
// live session's cookie and no token as one with neither, 401, and a path
// no operation takes 404, with no Set-Cookie, and the session's last use doesn't move, though the same
// cookie on a page of the site moves it.
func TestAPINeverSeesTheSession(t *testing.T) {
	testtier.Slow(t)
	s := newAPISite(t)
	c := makeAPICaller(t, s, "uma")
	// Seen 10 minutes ago: past the interval after which a request with
	// the cookie touches it, and well within the session's idle limit.
	seen := int(time.Now().Add(-10 * time.Minute).UnixMilli())
	execIn(t, s.state, `UPDATE sessions SET last_seen_at = ? WHERE user_id = ?`, seen, c.acct.ID)
	v := s.serve(t)
	for _, r := range apiRoutes(t) {
		if r.path == "/api/v1/openapi.yaml" {
			continue
		}
		rq := apiCall{method: r.method, path: r.path, cookie: c.cookie}
		if r.method == http.MethodPost || r.method == http.MethodPut {
			rq.body, rq.header = "{}", map[string]string{"Content-Type": "application/json"}
		}
		// A path no operation takes is not found before any token is
		// asked for.
		want := http.StatusUnauthorized
		if r.path == "/api/v1" || r.path == "/api/v1/nothing-here" {
			want = http.StatusNotFound
		}
		wantProblemAnswer(t, r.method+" "+r.path+" with a session's cookie", call(t, s, rq), want)
	}
	a := call(t, s, apiCall{
		method: http.MethodGet, path: "/api/v1/token", cookie: c.cookie,
		header: map[string]string{"Authorization": "Bearer " + c.token},
	})
	if a.status != http.StatusOK {
		t.Errorf("GET /api/v1/token with the token = %d %s, want 200", a.status, a.body)
	}
	wantAPIAnswer(t, "GET /api/v1/token with the token and a session's cookie", a)
	if code := v.stop(); code != 0 {
		t.Fatalf("serve exited %d", code)
	}
	if got := lastSeen(t, s, c); got != seen {
		t.Errorf("the session was last seen at %d after the API's calls, want %d, as before them", got, seen)
	}
	v = s.serve(t)
	call(t, s, apiCall{method: http.MethodGet, path: "/", cookie: c.cookie})
	if code := v.stop(); code != 0 {
		t.Fatalf("serve exited %d", code)
	}
	if got := lastSeen(t, s, c); got <= seen {
		t.Errorf("the session was last seen at %d after a page of the site, want later than %d", got, seen)
	}
}

// TestOuterRefusalsAreProblems: under /api/v1, the refusals made before
// the API's own handler, by the cross-site guard and the page limiter,
// and a body past the API's limit, are problems with the API's headers;
// the same refusals on a page of the site are the site's pages, with its
// policy.
func TestOuterRefusalsAreProblems(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.stopClock()
	s.serve(t)
	crossSite := map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"}
	a := call(t, s, apiCall{method: http.MethodPost, path: "/api/v1/blogs/" + someID + "/posts", header: crossSite})
	wantProblemAnswer(t, "a cross-site POST under /api/v1", a, http.StatusForbidden)
	if !strings.Contains(a.body, "Requests from other sites are refused") {
		t.Errorf("a cross-site POST under /api/v1: %s, want its title", a.body)
	}
	wantSitePage(t, "a cross-site POST to a page",
		call(t, s, apiCall{method: http.MethodPost, path: "/login", header: crossSite}), http.StatusForbidden)

	// Each waits for the answer before it sends its body, which the
	// server answers without reading.
	big := strings.Repeat("a", 1<<20+1)
	wantProblemAnswer(t, "a body past the limit under /api/v1", call(t, s, apiCall{
		method: http.MethodPost, path: "/api/v1/blogs/" + someID + "/posts", body: big,
		header: map[string]string{"Content-Type": "application/json", "Expect": "100-continue"},
	}), http.StatusRequestEntityTooLarge)
	wantSitePage(t, "a body past the limit to a page", call(t, s, apiCall{
		method: http.MethodPost, path: "/login", body: big,
		header: map[string]string{
			"Content-Type": "application/x-www-form-urlencoded", "Sec-Fetch-Site": "same-origin", "Expect": "100-continue",
		},
	}), http.StatusRequestEntityTooLarge)

	// The document needs no token, so no limiter of the API's own stands
	// before the page limiter's refusal.
	doc := apiCall{method: http.MethodGet, path: "/api/v1/openapi.yaml"}
	wantAPIAnswer(t, "the API's document", call(t, s, doc))
	var refused answer
	untilRefused(t, func() int {
		refused = call(t, s, doc)
		return refused.status
	})
	wantProblemAnswer(t, "the page limiter under /api/v1", refused, http.StatusTooManyRequests)
	if refused.header.Get("Retry-After") == "" {
		t.Error("the page limiter's refusal under /api/v1 carries no Retry-After")
	}
	// The same address has spent the page limiter's burst.
	wantSitePage(t, "the page limiter on a page", call(t, s, apiCall{method: http.MethodGet, path: "/"}),
		http.StatusTooManyRequests)
}

// TestAPIOffIsAMissingPage: while the site has the API off, every path
// under /api/v1, by every method, with a token or none, is answered as
// the same request to a path no route takes.
func TestAPIOffIsAMissingPage(t *testing.T) {
	testtier.Slow(t)
	s := newAPISite(t)
	c := makeAPICaller(t, s, "uma")
	s.mustRun(t, "settings", "set", "api", "off")
	// Each request names an address of its own, through the proxy the
	// tests are, so that the page limiter refuses none of them.
	s.env["PISATI_SERVER_TRUSTED_PROXIES"] = "127.0.0.1/32"
	s.serve(t)
	n := 0
	from := func() string {
		n++
		return fmt.Sprintf("10.1.%d.%d", n/250, n%250+1)
	}
	methods := []string{
		http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodOptions,
	}
	for _, r := range apiRoutes(t) {
		for _, m := range methods {
			for _, token := range []string{"", c.token} {
				// A browser's request, so that the cross-site guard lets
				// each method through to /.missing as well.
				h := func() map[string]string {
					out := map[string]string{"Sec-Fetch-Site": "same-origin", "X-Forwarded-For": from()}
					if token != "" {
						out["Authorization"] = "Bearer " + token
					}
					return out
				}
				what := fmt.Sprintf("%s %s, token %t", m, r.path, token != "")
				got := call(t, s, apiCall{method: m, path: r.path, header: h()})
				want := call(t, s, apiCall{method: m, path: "/.missing", header: h()})
				if got.status != http.StatusNotFound && got.status != http.StatusMethodNotAllowed {
					t.Errorf("%s: %d, want a missing page's 404 or 405", what, got.status)
				}
				sameServed(t, what, got, want)
			}
		}
	}
}

// nonce matches a CSP nonce, in a policy or an attribute.
var nonce = regexp.MustCompile(`nonce(-|=")[A-Za-z0-9+/=_-]+`)

// sameServed fails the test unless a and b have the same status, headers
// and body, but for what each request draws afresh: its CSP nonce, its
// Date and its request's ID, which the error pages show.
func sameServed(t *testing.T, what string, a, b answer) {
	t.Helper()
	if a.status != b.status {
		t.Errorf("%s: status %d, want %d", what, a.status, b.status)
	}
	if stableBody(a) != stableBody(b) {
		t.Errorf("%s: the body differs:\n%s\n---\n%s", what, a.body, b.body)
	}
	for k := range a.header {
		if _, ok := b.header[k]; !ok {
			t.Errorf("%s: the header %s, which the missing page lacks", what, k)
		}
	}
	for k, want := range b.header {
		if k == "Date" || k == "X-Request-Id" {
			continue
		}
		got := a.header[k]
		if !slices.Equal(stripNonces(got), stripNonces(want)) {
			t.Errorf("%s: the header %s is %q, want %q", what, k, got, want)
		}
	}
}

// stripNonces returns vs with every CSP nonce dropped.
func stripNonces(vs []string) []string {
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = nonce.ReplaceAllString(v, "nonce")
	}
	return out
}

func stableBody(x answer) string {
	body := nonce.ReplaceAllString(x.body, "nonce")
	if id := x.header.Get("X-Request-Id"); id != "" {
		body = strings.ReplaceAll(body, id, "request-id")
	}
	return body
}
