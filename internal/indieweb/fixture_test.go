// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieweb_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/indieweb"
	"github.com/pisati-platform/pisati/internal/store"
)

const (
	baseURL  = "https://blog.example"
	formType = "application/x-www-form-urlencoded"
)

type world struct {
	db       *store.Store
	security *app.SecurityLog
	t        testing.TB
	h        http.Handler
	d        indieweb.Deps
	logs     bytes.Buffer
	now      time.Time
	session  func() app.Session
}

func (*world) Do(context.Context, *http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"client_id":"https://example.com/","client_name":"Pen"}`)),
	}, nil
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func newWorld(t testing.TB, on site.Switch) *world {
	t.Helper()
	w := &world{t: t, now: time.Now()}
	clock := func() time.Time { return w.now }
	s, _ := templateDB.Store(t)
	log := slog.New(slog.NewTextHandler(&w.logs, nil))
	base, err := config.ParseBaseURL(baseURL)
	must(t, err)
	var key [32]byte
	_, err = rand.Read(key[:])
	must(t, err)
	k, err := auth.NewLogKey(key)
	must(t, err)
	security, err := app.NewSecurityLog(app.SecurityLogDeps{Store: s, Key: k, Clock: clock, Rand: rand.Reader, Logger: log})
	must(t, err)
	settings, err := app.NewSettings(s, clock, log, site.ModeMulti, base)
	must(t, err)
	_, err = settings.ChangeSite(t.Context(), site.ModeMulti, func(v *site.Settings) error { v.Apps = on; return nil })
	must(t, err)
	tokens, err := app.NewTokens(app.TokensDeps{Store: s, Log: security, Clock: clock, Rand: rand.Reader, Logger: log})
	must(t, err)
	apps, err := app.NewApps(app.AppsDeps{
		Store: s, Tokens: tokens, Settings: settings, Log: security,
		Clients: w, Base: base, Mode: site.ModeMulti, Clock: clock,
		Rand: rand.Reader, Logger: log, Version: "test",
	})
	must(t, err)
	limit, err := httpx.NewLimiter(httpx.AppEndpointLimiterOptions(), time.Now)
	must(t, err)
	w.db, w.security = s, security
	core, err := render.New(render.Config{Clock: clock})
	must(t, err)
	w.d = indieweb.Deps{
		Posts: &app.Posts{}, Tags: core.Tags,
		Apps: apps, Tokens: tokens, Base: base, Mode: site.ModeMulti,
		ByAddress: limit, ByBadToken: limit, ByToken: limit, ClientIP: httpx.NewClientIP(nil), Log: log,
		Missing: http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Cookie") != "" {
				t.Error("cookie reached missing page")
			}
			http.NotFound(rw, r)
		}),
	}
	w.h, err = indieweb.New(w.d)
	must(t, err)
	w.session = sync.OnceValue(func() app.Session { return writer(t, s, base, clock, log) })
	return w
}

func publicID(t testing.TB) string {
	var b [16]byte
	_, err := rand.Read(b[:])
	must(t, err)
	id, err := account.NewPublicID(b)
	must(t, err)
	return id.String()
}

func writer(t testing.TB, s *store.Store, base config.BaseURL, clock func() time.Time, log *slog.Logger) app.Session {
	ctx := t.Context()
	var user auth.UserID
	err := s.DB().QueryRowContext(ctx, `INSERT INTO users (public_id, username, role, state, origin, webauthn_handle, created_at)
 VALUES (?, 'alice', 'user', 'active', 'cli', ?, 1) RETURNING id`, publicID(t), []byte(publicID(t))).Scan(&user)
	must(t, err)
	_, err = s.DB().ExecContext(ctx, `INSERT INTO blogs (public_id,user_id,name,title,visibility,renderer_version,
 renderer_fingerprint,rendered_role,render_stamp,created_at)
 VALUES (?,?,'alice','Alice','public',0,'','user','old',1)`, publicID(t), user)
	must(t, err)
	sessions, err := app.NewSessions(s, clock, rand.Reader, base, app.SignInWays{}, log)
	must(t, err)
	c, err := sessions.Renew(ctx, user, auth.MethodPasskey, auth.Agent{Browser: auth.BrowserFirefox, System: auth.SystemMacOS})
	must(t, err)
	tok, ok := auth.ParseToken(c.Value)
	if !ok {
		t.Fatal("invalid session cookie")
	}
	sess, live, err := sessions.Load(ctx, tok)
	must(t, err)
	if !live {
		t.Fatal("session expired")
	}
	return sess
}

func fresh(t testing.TB) string {
	var b [32]byte
	_, err := rand.Read(b[:])
	must(t, err)
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func (w *world) grant(path string) url.Values {
	t := w.t
	t.Helper()
	verifier := fresh(t)
	digest := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"client_id": {"https://EXAMPLE.com"}, "redirect_uri": {"https://EXAMPLE.com/back"},
		"state": {"state"}, "response_type": {"code"},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(digest[:])},
		"code_challenge_method": {"S256"}, "scope": {"profile"},
	}
	var scopes []string
	if path == indieweb.TokenPath {
		q.Set("scope", "create profile")
		scopes = []string{"create"}
	}
	session := w.session()
	c, err := w.d.Apps.Begin(t.Context(), session, q)
	must(t, err)
	to, err := w.d.Apps.Approve(t.Context(), session, app.ConsentDecision{Handle: c.Handle, Blog: c.Blogs[0].ID, Scopes: scopes, Life: "90"})
	must(t, err)
	u, err := url.Parse(to)
	must(t, err)
	return url.Values{
		"client_id": q["client_id"], "redirect_uri": q["redirect_uri"],
		"grant_type": {"authorization_code"}, "code": {u.Query().Get("code")},
		"code_verifier": {verifier},
	}
}

func (w *world) call(method, path, body string, adjust ...func(*http.Request)) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(w.t.Context(), method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", formType)
	for _, f := range adjust {
		f(r)
	}
	rec := httptest.NewRecorder()
	w.h.ServeHTTP(rec, r)
	return rec
}
