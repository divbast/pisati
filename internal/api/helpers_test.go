// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package api_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/riverqueue/river"

	"github.com/pisati-platform/pisati/internal/api"
	"github.com/pisati-platform/pisati/internal/api/apigen"
	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/maths"
	"github.com/pisati-platform/pisati/internal/store"
)

// webBase is every world's address.
const webBase = "https://blog.example"

// worldStart is when every world's clock starts.
var worldStart = time.Date(2026, time.December, 16, 12, 0, 0, 0, time.UTC)

// testEngine is the maths engine the worlds' renderers draw with, made
// once: compiling Temml is the slow part, and the engine holds nothing of
// a site.
var testEngine = sync.OnceValues(func() (*maths.Engine, error) {
	o := maths.DefaultOptions(2)
	o.CallTimeout, o.Budget = 30*time.Second, time.Minute
	return maths.NewEngine(o)
})

// clock is a world's clock.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) read() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// missingPage is what the site's missing page answers in these tests.
const missingPage = "the site's missing page"

// missing answers as the site's missing page does, in these tests.
var missing = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	//nolint:errcheck // a failed write means the client has gone, and nothing is left to answer it
	w.Write([]byte(missingPage))
})

// world is a site with the use cases the API calls, and the API over
// them, on a database of its own.
type world struct {
	t        testing.TB
	s        *store.Store
	clock    *clock
	sessions *app.Sessions
	accounts *app.Accounts
	settings *app.Settings
	blogs    *app.Blogs
	posts    *app.Posts
	tokens   *app.Tokens
	deps     api.Deps
	h        http.Handler
	// light is a world with no maths engine, posts or blogs.
	light bool
}

// roomy are limiter options no test reaches.
func roomy() httpx.LimiterOptions {
	return httpx.LimiterOptions{Rate: 1e8, Burst: 1 << 20, MaxEntries: 1 << 16, Idle: time.Hour}
}

// newWorld returns a world whose limits no test reaches.
func newWorld(t testing.TB) *world {
	t.Helper()
	return buildWorld(t, roomy(), roomy(), time.Now, fullWorld)
}

// newLightWorld returns a world whose limits no test reaches, light as
// newLightWorldLimited's.
func newLightWorld(t testing.TB) *world {
	t.Helper()
	return newLightWorldLimited(t, roomy(), roomy(), time.Now)
}

// newLightWorldLimited returns a world whose API limits calls with a
// token by byToken and calls without a usable one by byAddress, both on
// limit's clock. It is light: it has no maths engine, whose compile is
// the slow part of a world, and so no posts or blogs. Its Posts and Blogs
// are never made, so a call that reaches either is a bug in the test, and
// its writers have no blog. It is for the tests of what the API answers
// before any use case runs.
func newLightWorldLimited(t testing.TB, byToken, byAddress httpx.LimiterOptions, limit func() time.Time) *world {
	t.Helper()
	return buildWorld(t, byToken, byAddress, limit, lightWorld)
}

// weight is how much of a site a world builds.
type weight uint8

const (
	// fullWorld builds every use case the API calls.
	fullWorld weight = iota + 1
	// lightWorld builds no maths engine, and so no posts or blogs.
	lightWorld
)

// buildWorld returns a world of weight k whose API limits calls with a
// token by byToken and calls without a usable one by byAddress, both on
// limit's clock.
func buildWorld(t testing.TB, byToken, byAddress httpx.LimiterOptions, limit func() time.Time, k weight) *world {
	t.Helper()
	must := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	s, _ := templateDB.Store(t)
	w := &world{t: t, s: s, clock: &clock{now: worldStart}, light: k == lightWorld}
	log := slog.New(slog.DiscardHandler)
	base, err := config.ParseBaseURL(webBase)
	must("ParseBaseURL", err)
	ways := app.SignInWays{}
	w.sessions, err = app.NewSessions(s, w.clock.read, rand.Reader, base, ways, log)
	must("NewSessions", err)
	var key [32]byte
	_, err = rand.Read(key[:])
	must("rand", err)
	logKey, err := auth.NewLogKey(key)
	must("NewLogKey", err)
	securityLog, err := app.NewSecurityLog(app.SecurityLogDeps{
		Store: s, Key: logKey, Clock: w.clock.read, Rand: rand.Reader, Logger: log,
	})
	must("NewSecurityLog", err)
	core, err := render.New(render.Config{MathsParser: maths.NewParser(), Clock: time.Now})
	must("render.New", err)
	w.accounts, err = app.NewAccounts(app.AccountsDeps{
		Store: s, Sessions: w.sessions, Log: securityLog, Clock: w.clock.read, Rand: rand.Reader, Logger: log,
		Ways: ways, Jobs: noJobs{}, Core: core, Keyring: newKeyring(t, s), Mode: site.ModeMulti,
	})
	must("NewAccounts", err)
	w.settings, err = app.NewSettings(s, w.clock.read, log, site.ModeMulti, base)
	must("NewSettings", err)
	w.tokens, err = app.NewTokens(app.TokensDeps{
		Store: s, Log: securityLog, Clock: w.clock.read, Rand: rand.Reader, Logger: log,
	})
	must("NewTokens", err)
	w.posts, w.blogs = &app.Posts{}, &app.Blogs{}
	if k == fullWorld {
		w.makeUseCases(core, securityLog, base)
	}
	byTokenL, err := httpx.NewLimiter(byToken, limit)
	must("NewLimiter", err)
	byAddressL, err := httpx.NewLimiter(byAddress, limit)
	must("NewLimiter", err)
	w.deps = api.Deps{
		Posts: w.posts, Blogs: w.blogs, Tokens: w.tokens, Settings: w.settings, Base: base, Mode: site.ModeMulti,
		ByToken: byTokenL, ByAddress: byAddressL, ClientIP: httpx.NewClientIP(nil), Log: log, Missing: missing,
	}
	w.h, err = api.New(w.deps)
	must("api.New", err)
	return w
}

// newKeyring returns the keyring of s under a new main key.
func newKeyring(t testing.TB, s *store.Store) *crypto.Keyring {
	t.Helper()
	path := filepath.Join(t.TempDir(), "main.key")
	key := base64.StdEncoding.AppendEncode(nil, bytes.Repeat([]byte{7}, 32))
	if err := os.WriteFile(path, append(key, '\n'), 0o400); err != nil {
		t.Fatal(err)
	}
	m, err := crypto.LoadMainKey(t.Context(), config.FromFile{Path: path}, nil, nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("LoadMainKey: %v", err)
	}
	k, err := crypto.OpenKeyring(t.Context(), s, m, app.SealedFields()...)
	if err != nil {
		t.Fatalf("OpenKeyring: %v", err)
	}
	return k
}

// makeUseCases makes w's Blogs and Posts, over a maths engine.
func (w *world) makeUseCases(core *render.Renderer, securityLog *app.SecurityLog, base config.BaseURL) {
	w.t.Helper()
	must := func(what string, err error) {
		w.t.Helper()
		if err != nil {
			w.t.Fatalf("%s: %v", what, err)
		}
	}
	s, log := w.s, slog.New(slog.DiscardHandler)
	engine, err := testEngine()
	must("NewEngine", err)
	renderer, err := app.NewRenderer(app.RendererDeps{
		Store: s, Core: core, Engine: engine, Log: log, Clock: time.Now, Mode: site.ModeMulti,
	})
	must("NewRenderer", err)
	w.blogs, err = app.NewBlogs(app.BlogsDeps{
		Store: s, Renderer: renderer, Hasher: noHasher{}, Jobs: noJobs{}, Zones: time.LoadLocation,
		Clock: w.clock.read, Rand: rand.Reader, Log: log, Mode: site.ModeMulti,
	})
	must("NewBlogs", err)
	shares, err := app.NewShares(app.SharesDeps{Store: s, Log: securityLog, Clock: w.clock.read, Rand: rand.Reader})
	must("NewShares", err)
	w.posts, err = app.NewPosts(app.PostsDeps{
		Store: s, Renderer: renderer, Blogs: w.blogs, Shares: shares, Jobs: noJobs{}, Clock: w.clock.read,
		Rand: rand.Reader, Base: base,
	})
	must("NewPosts", err)
}

// writer is an account the tests call the API for: its account, its
// session's cookie value, and its first blog, none in a light world.
type writer struct {
	acct  account.Account
	value string
	blog  blog.Blog
}

// writer makes the active account name, signed in with a passkey just
// now, and, but in a light world, its first blog, named after it.
func (w *world) writer(name string) writer {
	w.t.Helper()
	u, err := account.ParseUsername(name)
	if err != nil {
		w.t.Fatal(err)
	}
	a, err := w.accounts.Create(w.t.Context(), app.ActorOperatorCLI, app.NewAccount{
		Username: u, Role: account.RoleUser, State: account.StateActive, Origin: app.OriginCLI,
	})
	if err != nil {
		w.t.Fatalf("Create(%s): %v", name, err)
	}
	c, err := w.sessions.Renew(w.t.Context(), a.ID, auth.MethodPasskey,
		auth.Agent{Browser: auth.BrowserFirefox, System: auth.SystemMacOS})
	if err != nil {
		w.t.Fatalf("Renew: %v", err)
	}
	wr := writer{acct: a, value: c.Value}
	if w.light {
		return wr
	}
	if wr.blog, err = w.blogs.Make(w.t.Context(), w.session(wr), name); err != nil {
		w.t.Fatalf("Make(%s): %v", name, err)
	}
	return wr
}

// session returns wr's live session.
func (w *world) session(wr writer) app.Session {
	w.t.Helper()
	tok, ok := auth.ParseToken(wr.value)
	if !ok {
		w.t.Fatal("the session cookie holds no token")
	}
	s, live, err := w.sessions.Load(w.t.Context(), tok)
	if err != nil || !live {
		w.t.Fatalf("Load: %t, %v", live, err)
	}
	return s
}

// token makes a token of wr that reaches all its blogs and may do what
// scopes name, and returns it as a program would send it.
func (w *world) token(wr writer, scopes ...string) string {
	w.t.Helper()
	m, err := w.tokens.Make(w.t.Context(), w.session(wr), app.TokenRequest{
		Name: "script", Scopes: scopes, AllBlogs: true, Life: "90",
	})
	if err != nil {
		w.t.Fatalf("Make token: %v", err)
	}
	return m.Secret.Reveal()
}

// every is every scope a token may have.
var every = []string{"read", "create", "update", "delete", "draft"}

// request is one call of the API.
type request struct {
	method, target, token, body string
	header                      http.Header
	// chunked sends the body with no Content-Length.
	chunked bool
}

// do sends rq to the world's API and returns the answer.
func (w *world) do(rq request) *httptest.ResponseRecorder {
	w.t.Helper()
	return serveTo(w.t, w.h, rq)
}

// serveTo sends rq to h and returns the answer.
func serveTo(t testing.TB, h http.Handler, rq request) *httptest.ResponseRecorder {
	t.Helper()
	var body io.Reader
	if rq.body != "" {
		body = strings.NewReader(rq.body)
	}
	r := httptest.NewRequestWithContext(t.Context(), rq.method, rq.target, body)
	if rq.chunked {
		r.ContentLength = -1
		r.Body = io.NopCloser(body)
	}
	if rq.body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	maps.Copy(r.Header, rq.header)
	if rq.token != "" {
		r.Header.Set("Authorization", "Bearer "+rq.token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

// wantAPIHeaders fails the test unless the answer carries the headers
// every answer under the API carries, and no CORS header and no cookie.
func wantAPIHeaders(t testing.TB, what string, rec *httptest.ResponseRecorder) {
	t.Helper()
	h := rec.Result().Header
	for name, want := range map[string]string{
		"Cache-Control":           "no-store",
		"X-Content-Type-Options":  "nosniff",
		"Content-Security-Policy": "default-src 'none'; frame-ancestors 'none'",
	} {
		if got := h.Get(name); got != want {
			t.Errorf("%s: %s = %q, want %q", what, name, got, want)
		}
	}
	for name := range h {
		if strings.HasPrefix(name, "Access-Control-") || name == "Set-Cookie" {
			t.Errorf("%s: the answer carries %s", what, name)
		}
	}
}

// wantProblem fails the test unless the answer is a problem of status
// titled title, with the API's headers, and returns it.
func wantProblem(t testing.TB, what string, rec *httptest.ResponseRecorder, status int, title string) apigen.Problem {
	t.Helper()
	wantAPIHeaders(t, what, rec)
	if rec.Code != status {
		t.Errorf("%s: status %d, want %d; body %s", what, rec.Code, status, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "application/problem+json" {
		t.Errorf("%s: Content-Type %q, want application/problem+json", what, got)
	}
	var p apigen.Problem
	if err := p.UnmarshalJSON(rec.Body.Bytes()); err != nil {
		t.Errorf("%s: the body is not a problem: %v: %s", what, err, rec.Body.String())
		return p
	}
	if p.Type != "about:blank" || p.Title != title || p.Status != status {
		t.Errorf("%s: problem %q %q %d, want about:blank %q %d", what, p.Type, p.Title, p.Status, title, status)
	}
	return p
}

// decoder is a generated type that decodes and checks itself.
type decoder interface {
	UnmarshalJSON(data []byte) error
	Validate() error
}

// wantDecoded fails the test unless the answer has status, the API's
// headers and a body into decodes strictly.
func wantDecoded(t testing.TB, what string, rec *httptest.ResponseRecorder, status int, into decoder) {
	t.Helper()
	wantAPIHeaders(t, what, rec)
	if rec.Code != status {
		t.Fatalf("%s: status %d, want %d; body %s", what, rec.Code, status, rec.Body.String())
	}
	if err := into.UnmarshalJSON(rec.Body.Bytes()); err != nil {
		t.Fatalf("%s: %v: %s", what, err, rec.Body.String())
	}
	if err := into.Validate(); err != nil {
		t.Fatalf("%s: %v: %s", what, err, rec.Body.String())
	}
}

// create makes a post in wr's blog through the API with body, and
// returns it.
func (w *world) create(wr writer, token, body string) apigen.Post {
	w.t.Helper()
	var p apigen.Post
	wantDecoded(w.t, "create", w.do(request{
		method: http.MethodPost, target: "/api/v1/blogs/" + wr.blog.PublicID.String() + "/posts", token: token,
		body: body,
	}), http.StatusCreated, &p)
	return p
}

// exec runs a statement on the world's database.
func (w *world) exec(query string, args ...any) {
	w.t.Helper()
	if _, err := w.s.DB().ExecContext(w.t.Context(), query, args...); err != nil {
		w.t.Fatalf("exec: %v", err)
	}
}

// noJobs is a Jobs that queues nothing.
type noJobs struct{}

func (noJobs) InsertTx(context.Context, *sql.Tx, river.JobArgs) (bool, error) { return true, nil }

func (noJobs) InsertTxAt(context.Context, *sql.Tx, river.JobArgs, time.Time) (bool, error) {
	return true, nil
}

// noHasher is a Hasher no test of the API reaches.
type noHasher struct{}

func (noHasher) Verify(context.Context, auth.Password, auth.Hash) (auth.Verdict, error) {
	return auth.Mismatch{}, nil
}

func (noHasher) Hash(context.Context, auth.Password) (auth.Hash, error) { return auth.Hash{}, nil }

// sameAnswer fails the test unless a and b are the same answer, byte for
// byte: status, headers and body.
func sameAnswer(t testing.TB, what string, a, b *httptest.ResponseRecorder) {
	t.Helper()
	if a.Code != b.Code || !bytes.Equal(a.Body.Bytes(), b.Body.Bytes()) {
		t.Errorf("%s: %d %s, want %d %s", what, a.Code, a.Body.String(), b.Code, b.Body.String())
	}
	ha, hb := a.Result().Header, b.Result().Header
	if len(ha) != len(hb) {
		t.Errorf("%s: headers %v, want %v", what, ha, hb)
		return
	}
	for k := range ha {
		if strings.Join(ha[k], "\x00") != strings.Join(hb[k], "\x00") {
			t.Errorf("%s: %s = %q, want %q", what, k, ha[k], hb[k])
		}
	}
}
