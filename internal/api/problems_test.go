// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package api_test

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/api"
	"github.com/pisati-platform/pisati/internal/core/apitoken"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// problemCase is a call and the problem it is answered with.
type problemCase struct {
	name   string
	rq     request
	status int
	title  string
}

// TestProblemBeforeUseCase: a call the API refuses before any use case
// runs (no token that works, a body or parameter the document refuses, a
// path or method no operation takes, a body too large or not JSON, a
// handler that panics) is answered as a problem with its status and
// title, the API's headers and no CORS header; and a revoked token gets
// the same answer, byte for byte, as no token.
func TestProblemBeforeUseCase(t *testing.T) {
	t.Parallel()
	w := newLightWorld(t)
	alice := w.writer("alice")
	all := w.token(alice, every...)
	revoked := w.token(alice, "read")
	gone, err := w.tokens.Caller(t.Context(), revoked)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.tokens.Revoke(t.Context(), w.session(alice), w.tokens.Info(gone).PublicID); err != nil {
		t.Fatal(err)
	}
	// No operation runs for any of these, so the blog need not exist.
	posts := "/api/v1/blogs/anyblog/posts"
	unauthenticated := "A valid token is needed"
	for _, c := range []problemCase{
		{"no token", request{method: http.MethodGet, target: "/api/v1/token"}, 401, unauthenticated},
		{
			"a malformed token",
			request{method: http.MethodGet, target: "/api/v1/token", token: "nope"},
			401,
			unauthenticated,
		},
		{
			"a revoked token",
			request{method: http.MethodGet, target: "/api/v1/token", token: revoked},
			401,
			unauthenticated,
		},
		{"no such path", request{method: http.MethodGet, target: "/api/v1/nothing", token: all}, 404, "Not found"},
		{"a wrong type", request{
			method: http.MethodPost, target: posts, token: all, body: `{"kind": "post", "title": 5, "text": "x"}`,
		}, 400, "The request is not valid"},
		{
			"a value out of range",
			request{method: http.MethodGet, target: posts + "?limit=101", token: all},
			400,
			"The request is not valid",
		},
		{"too large", request{
			method: http.MethodPost, target: posts, token: all, body: `{"text": "` + strings.Repeat("a", 1<<20) + `"}`,
		}, 413, "The request is too large"},
		{
			"a wrong method",
			request{method: http.MethodPatch, target: "/api/v1/blogs", token: all},
			405,
			"Method not allowed",
		},
		{"OPTIONS from another site", request{
			method: http.MethodOptions, target: "/api/v1/blogs", token: all,
			header: http.Header{"Origin": {"https://elsewhere.example"}},
		}, 405, "Method not allowed"},
		{"not JSON", request{
			method: http.MethodPost, target: posts, token: all, body: "x",
			header: http.Header{"Content-Type": {"text/plain"}},
		}, 415, "The body must be JSON"},
	} {
		wantProblem(t, c.name, w.do(c.rq), c.status, c.title)
	}
	none := w.do(request{method: http.MethodGet, target: "/api/v1/token"})
	if got := none.Header().Get("WWW-Authenticate"); got != "Bearer" {
		t.Errorf("401: WWW-Authenticate %q, want Bearer", got)
	}
	sameAnswer(t, "a revoked token", w.do(request{method: http.MethodGet, target: "/api/v1/token", token: revoked}),
		none)
	if got := w.do(request{method: http.MethodPatch, target: "/api/v1/blogs", token: all}).Header().Get("Allow"); got !=
		"GET" {
		t.Errorf("405: Allow %q, want GET", got)
	}
	var logged bytes.Buffer
	d := w.deps
	d.Log = slog.New(slog.NewJSONHandler(&logged, nil))
	h, err := api.NewPanicking(d)
	if err != nil {
		t.Fatal(err)
	}
	wantProblem(t, "a panic", serveTo(t, h, request{method: http.MethodGet, target: "/api/v1/token", token: all}),
		500, "Something went wrong on the server")
	wantNeverLogged(t, logged.String(), all, "request handler crashed with a panic")
}

// wantNeverLogged fails the test unless log, which holds the line
// logged, holds none of the spellings of token: the token, its 43
// characters alone, and its digest in hex and in each base64. The search
// is proved on a planted line first, and the log is checked to hold
// logged, so that finding none means none is there.
func wantNeverLogged(t *testing.T, log, token, logged string) {
	t.Helper()
	secret, ok := apitoken.ParseSecret(token)
	if !ok {
		t.Fatal("the token does not read back")
	}
	d := secret.Digest()
	spellings := map[string]string{
		"the token":                   token,
		"its 43 characters":           strings.TrimPrefix(token, apitoken.Prefix),
		"its digest in hex":           hex.EncodeToString(d[:]),
		"its digest in base64":        base64.StdEncoding.EncodeToString(d[:]),
		"its digest in raw base64url": base64.RawURLEncoding.EncodeToString(d[:]),
	}
	holds := func(text string) []string {
		var in []string
		for name, s := range spellings {
			if strings.Contains(text, s) {
				in = append(in, name)
			}
		}
		return in
	}
	for name, s := range spellings {
		if got := holds("planted: " + s + "\n"); !slices.Contains(got, name) {
			t.Fatalf("the search does not find %s on a planted line", name)
		}
	}
	if !strings.Contains(log, logged) {
		t.Fatalf("%q is not logged, so the search proves nothing: %s", logged, log)
	}
	if in := holds(log); len(in) != 0 {
		t.Errorf("the log of %q holds %v", logged, in)
	}
}

// TestProblemForEveryCase: each row of the design's table of errors that
// a use case answers is a problem with its status and title, the API's
// headers and no CORS header; a path ID that is no ID is checked for scope
// as any other is, then not found; and another account's blog gets the
// same answer, byte for byte, as a blog that does not exist.
func TestProblemForEveryCase(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newWorld(t)
	alice := w.writer("alice")
	bob := w.writer("bob")
	all := w.token(alice, every...)
	readOnly := w.token(alice, "read")
	posts := "/api/v1/blogs/" + alice.blog.PublicID.String() + "/posts"
	p := w.create(alice, all, createExample)
	postAt := "/api/v1/posts/" + string(p.ID)
	if rec := w.do(request{
		method: http.MethodPut, target: postAt, token: all,
		body: `{"version": 1, "kind": "post", "title": "T", "text": "v2", "action": "save"}`,
	}); rec.Code != 200 {
		t.Fatalf("save: %d %s", rec.Code, rec.Body.String())
	}
	bobsBlog := "/api/v1/blogs/" + bob.blog.PublicID.String()
	for _, c := range []problemCase{
		{
			"no scope",
			request{method: http.MethodPost, target: posts, token: readOnly, body: createExample},
			403,
			"This token may not do that",
		},
		{
			"no scope, for no ID",
			request{method: http.MethodDelete, target: "/api/v1/posts/nopost", token: readOnly},
			403, "This token may not do that",
		},
		{"another account's blog", request{method: http.MethodGet, target: bobsBlog, token: all}, 404, "Not found"},
		{"no such post", request{method: http.MethodGet, target: "/api/v1/posts/nopost", token: all}, 404, "Not found"},
		{"a stale version", request{
			method: http.MethodPut, target: postAt, token: all,
			body: `{"version": 1, "kind": "post", "title": "T", "text": "v3", "action": "save"}`,
		}, 409, "The post has changed since that version"},
		{"unpublish a draft", request{
			method: http.MethodPut, target: postAt, token: all,
			body: `{"version": 2, "kind": "post", "title": "T", "text": "v2", "action": "unpublish"}`,
		}, 409, "The post is a draft already"},
		{
			"a cursor of another list",
			request{method: http.MethodGet, target: posts + "?cursor=abc", token: all},
			400,
			"The request is not valid",
		},
	} {
		wantProblem(t, c.name, w.do(c.rq), c.status, c.title)
	}
	got := wantProblem(t, "a value the use case refuses", w.do(request{
		method: http.MethodPost, target: posts, token: all,
		body: `{"kind": "page", "title": "T", "text": "x", "menu": 51}`,
	}), 422, "Some values were refused")
	if len(got.Errors) != 1 || got.Errors[0].Field != "menu" || got.Errors[0].Message != "Use a whole number from 1 to 50." {
		t.Errorf("422: errors %+v", got.Errors)
	}
	sameAnswer(t, "another account's blog", w.do(request{method: http.MethodGet, target: bobsBlog, token: all}),
		w.do(request{method: http.MethodGet, target: "/api/v1/blogs/noblog", token: all}))
	wantRefusalLogged(t, w, readOnly, request{method: http.MethodDelete, target: "/api/v1/posts/nopost"},
		"WARN", "a call was refused, as its token may not do that", "/api/v1/posts/{post}")
	wantRefusalLogged(t, w, all, request{method: http.MethodGet, target: bobsBlog},
		"INFO", "a call was refused, as its token reaches no such blog or post", "/api/v1/blogs/{blog}")
}

// wantRefusalLogged fails the test unless rq, sent with token, logs one
// line msg at level, naming the token by its public ID, the route and the
// request's ID, and holding none of the token's spellings.
func wantRefusalLogged(t *testing.T, w *world, token string, rq request, level, msg, route string) {
	t.Helper()
	var logged bytes.Buffer
	d := w.deps
	d.Log = slog.New(slog.NewJSONHandler(&logged, nil))
	h, err := api.New(d)
	if err != nil {
		t.Fatal(err)
	}
	rq.token = token
	serveTo(t, h, rq)
	c, err := w.tokens.Caller(t.Context(), token)
	if err != nil {
		t.Fatal(err)
	}
	var line struct {
		Level     string  `json:"level"`
		Msg       string  `json:"msg"`
		Token     string  `json:"token"`
		Route     string  `json:"route"`
		RequestID *string `json:"request_id"`
	}
	if err := json.Unmarshal(logged.Bytes(), &line); err != nil {
		t.Fatalf("%s: the log is not one line: %v: %s", msg, err, logged.String())
	}
	if line.Level != level || line.Msg != msg || line.Token != w.tokens.Info(c).PublicID.String() ||
		line.Route != route || line.RequestID == nil {
		t.Errorf("logged %s, want %s %q naming the token's public ID, %s and the request's ID", logged.String(),
			level, msg, route)
	}
	wantNeverLogged(t, logged.String(), token, msg)
}

// TestRefusalsAreProblems: each refusal the outer chain makes under the
// API is a problem, with the limiter's Retry-After on a 429, while the
// site's refusals elsewhere are its own.
func TestRefusalsAreProblems(t *testing.T) {
	t.Parallel()
	refuse := api.Refusals(stubSite{})
	for why, title := range map[httpx.Refusal]string{
		httpx.RefusedCrossOrigin: "Requests from other sites are refused",
		httpx.RefusedTooLarge:    "The request is too large",
		httpx.RefusedTooMany:     "Too many requests",
	} {
		rec := httptest.NewRecorder()
		rec.Header().Set("Retry-After", "7")
		refuse.Refuse(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/token", nil), why)
		wantProblem(t, "refusal "+title, rec, why.Status(), title)
		if why == httpx.RefusedTooMany && rec.Header().Get("Retry-After") != "7" {
			t.Errorf("429 refusal: Retry-After %q, want the limiter's 7", rec.Header().Get("Retry-After"))
		}
		site := httptest.NewRecorder()
		refuse.Refuse(site, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1x", nil), why)
		if site.Body.String() != "the site's page" {
			t.Errorf("a refusal outside the API: %q, want the site's page", site.Body.String())
		}
	}
}

// TestProblemForBlogLimits: a post or page past its blog's limit, and a
// change to a suspended blog, are each a 409 with its own title.
func TestProblemForBlogLimits(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newWorld(t)
	alice := w.writer("alice")
	all := w.token(alice, every...)
	posts := "/api/v1/blogs/" + alice.blog.PublicID.String() + "/posts"
	p := w.create(alice, all, createExample)
	postAt := "/api/v1/posts/" + string(p.ID)
	blogRow := "(SELECT id FROM blogs WHERE public_id = '" + alice.blog.PublicID.String() + "')"
	insert := func(kind string, n int) {
		t.Helper()
		menu := "NULL"
		if kind == "page" {
			menu = "1"
		}
		w.exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
			INSERT INTO posts (public_id, blog_id, kind, state, slug, menu_place, lang, dir, created_at, updated_at)
			SELECT ? || '-' || i, `+blogRow+`, ?, 'draft', ? || '-' || i, `+menu+`, 'en', 'auto', 1, 1 FROM n`,
			n, kind, kind, kind)
	}
	insert("page", post.MaxPages)
	wantProblem(t, "a page past the limit", w.do(request{
		method: http.MethodPost, target: posts, token: all,
		body: `{"kind": "page", "title": "T", "text": "x", "menu": 2}`,
	}), 409, "This blog has as many pages as it may have")
	insert("post", post.MaxPosts-post.MaxPages-1)
	wantProblem(t, "a post past the limit", w.do(request{
		method: http.MethodPost, target: posts, token: all,
		body: createExample,
	}), 409, "This blog has as many posts as it may have")
	w.exec(`UPDATE blogs SET standing = 'suspended' WHERE public_id = ?`, alice.blog.PublicID.String())
	wantProblem(t, "a suspended blog", w.do(request{
		method: http.MethodPut, target: postAt, token: all,
		body: `{"version": 1, "kind": "post", "title": "T", "text": "v3", "action": "save"}`,
	}), 409, "This blog is suspended, so it can't be changed")
}

// stubSite is the site's refuser in these tests: it answers each refusal
// with its status and a page.
type stubSite struct{}

func (stubSite) Refuse(w http.ResponseWriter, _ *http.Request, why httpx.Refusal) {
	w.WriteHeader(why.Status())
	//nolint:errcheck // a failed write means the client has gone, and nothing is left to answer it
	w.Write([]byte("the site's page"))
}

// TestNoCookieEverSet: no answer of any operation has a cookie, though
// the call brings one, and a cookie alone is no token.
func TestNoCookieEverSet(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newWorld(t)
	alice := w.writer("alice")
	tok := w.token(alice, every...)
	cookie := http.Header{"Cookie": {"pisati_session=" + alice.value}}
	p := w.create(alice, tok, createExample)
	blog := "/api/v1/blogs/" + alice.blog.PublicID.String()
	for _, rq := range []request{
		{method: http.MethodGet, target: "/api/v1/token"},
		{method: http.MethodGet, target: "/api/v1/blogs"},
		{method: http.MethodGet, target: blog},
		{method: http.MethodGet, target: blog + "/posts"},
		{method: http.MethodPost, target: blog + "/posts", body: createExample},
		{method: http.MethodGet, target: "/api/v1/posts/" + string(p.ID)},
		{method: http.MethodPut, target: "/api/v1/posts/" + string(p.ID), body: saveExample},
		{method: http.MethodDelete, target: "/api/v1/posts/" + string(p.ID)},
		{method: http.MethodGet, target: "/api/v1/openapi.yaml"},
	} {
		rq.token, rq.header = tok, cookie
		wantAPIHeaders(t, rq.method+" "+rq.target, w.do(rq))
	}
	// The cookie alone is no token.
	wantProblem(t, "a cookie alone", w.do(request{method: http.MethodGet, target: "/api/v1/token", header: cookie}),
		401, "A valid token is needed")
}
