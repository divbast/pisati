// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/apitoken"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/testtier"
)

type appWorld struct {
	*tokenWorld
	apps     *app.Apps
	session  app.Session
	calls    int
	metadata string
}

func (w *appWorld) Do(_ context.Context, _ *http.Request) (*http.Response, error) {
	w.calls++
	doc := w.metadata
	if doc == "" {
		doc = `{"client_id":"https://example.com/","client_name":"Pen","client_uri":"https://home.example/","redirect_uris":["https://example.com/back?x=private"]}`
	}
	return &http.Response{
		StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(strings.NewReader(doc)),
	}, nil
}

func newAppWorld(t *testing.T) *appWorld {
	t.Helper()
	w := &appWorld{tokenWorld: newTokenWorld(t)}
	w.session = w.sess(t, w.alice)
	var err error
	w.apps, err = app.NewApps(app.AppsDeps{
		Store: w.s, Tokens: w.tokens, Settings: w.settings, Log: w.log, Clients: w,
		Base: baseURL(t, httpsBase), Mode: site.ModeMulti, Clock: w.now, Rand: rand.Reader,
		Logger: slog.New(slog.NewJSONHandler(w.logs, nil)), Version: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	w.switchApps(t, site.On)
	return w
}

func (w *appWorld) switchApps(t *testing.T, on site.Switch) {
	t.Helper()
	if _, err := w.settings.ChangeSite(t.Context(), site.ModeMulti, func(s *site.Settings) error { s.Apps = on; return nil }); err != nil {
		t.Fatal(err)
	}
}

func appQuery() url.Values {
	return url.Values{
		"client_id": {"https://EXAMPLE.com"}, "redirect_uri": {"https://EXAMPLE.com/back?x=private"},
		"state": {"hello"}, "response_type": {"code"},
		"code_challenge": {strings.Repeat("A", 43)}, "code_challenge_method": {"S256"},
		"scope": {"draft media create draft profile read delete update"}, "me": {"https://BLOG.example/alice"},
	}
}

func (w *appWorld) begin(t *testing.T) app.Consent {
	t.Helper()
	c, err := w.apps.Begin(t.Context(), w.session, appQuery())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func wantAppFault(t *testing.T, err error, why app.ConsentFault) {
	t.Helper()
	if e, ok := errors.AsType[*app.ConsentPageError](err); !ok || e.Why != why {
		t.Fatalf("got %v, want page fault %v", err, why)
	}
}

func TestBeginOrder(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newAppWorld(t)
	ctx := t.Context()
	w.switchApps(t, site.Off)
	if _, ok := errors.AsType[*app.NotFoundError](second(w.apps.Begin(ctx, w.session, appQuery()))); !ok || w.calls != 0 {
		t.Fatal("fetch while off")
	}
	if _, ok := errors.AsType[*app.NotFoundError](second(w.apps.Begin(ctx, app.Session{}, nil))); !ok {
		t.Fatal("off")
	}
	w.switchApps(t, site.On)
	wantAppFault(t, second(w.apps.Begin(ctx, app.Session{}, nil)), app.AppFaultMissing)
	q := appQuery()
	q.Set("client_id", "http://example.com/")
	if err := w.apps.Shape(q); err != nil {
		t.Fatal("the transport policy ran before sign-in")
	}
	q.Set("redirect_uri", appURL+"other")
	q.Del("response_type")
	exec(t, w.s, "UPDATE blogs SET visibility='private'")
	if _, ok := errors.AsType[*app.UnauthenticatedError](second(w.apps.Begin(ctx, app.Session{}, q))); !ok {
		t.Fatal("signed out")
	}
	wantAppFault(t, second(w.apps.Begin(ctx, w.session, q)), app.AppFaultNoBlog)
	if w.calls != 0 {
		t.Fatal("early fetch")
	}
	exec(t, w.s, "UPDATE blogs SET visibility='public'")
	wantAppFault(t, second(w.apps.Begin(ctx, w.session, q)), app.AppFaultClientID)
	if w.calls != 0 {
		t.Fatal("looked up a plain HTTP client")
	}
	q.Set("client_id", appURL)
	wantAppFault(t, second(w.apps.Begin(ctx, w.session, q)), app.AppFaultRedirect)
	q.Set("redirect_uri", appQuery().Get("redirect_uri"))
	for _, state := range []string{"hello", ""} {
		if state == "" {
			q.Add("state", "again")
		}
		e, ok := errors.AsType[*app.ConsentRedirectError](second(w.apps.Begin(ctx, w.session, q)))
		if !ok {
			t.Fatal("missing return")
		}
		v := appParams(t, e.To)
		if v.Get("state") != state || v.Get("iss") != httpsBase || v.Get("error") == "" {
			t.Error("error parameters")
		}
	}
}

func TestFetchOnlyForAFreshOwner(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newAppWorld(t)
	enrol := loaded(t, w.sessions, renewWith(t, w.sessions, w.alice.acct.ID, auth.MethodEnrolment, firefoxOnMac).Value, "enrolling")
	check := func(s app.Session) {
		t.Helper()
		if _, err := w.apps.Begin(t.Context(), s, appQuery()); err == nil || w.calls != 0 {
			t.Fatal("unexpected consent or fetch")
		}
	}
	check(app.Session{})
	check(enrol)
	w.clock.set(at.Add(auth.StepUpWindow + time.Second))
	if _, ok := errors.AsType[*app.StepUpRequiredError](second(w.apps.Begin(t.Context(), w.session, appQuery()))); !ok || w.calls != 0 {
		t.Fatal("stale session")
	}
	w.clock.set(at)
	exec(t, w.s, "UPDATE blogs SET visibility='password',password_hash='set'")
	check(w.session)
	exec(t, w.s, "UPDATE blogs SET visibility='unlisted',password_hash=NULL")
	exec(t, w.s, "UPDATE users SET state='disabled'")
	check(w.session)
	exec(t, w.s, "UPDATE users SET state='active'")
	c := w.begin(t)
	if w.calls != 1 || c.App.Name != "Pen" || c.App.Host != "example.com" || c.App.ElsewhereHost != "home.example" || c.Return != "example.com/back" {
		t.Fatal("app details")
	}
}

func TestRedirectFaultsNeverRedirect(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newAppWorld(t)
	for _, to := range []string{"https://other.example/back", appURL + "other"} {
		q := appQuery()
		q.Set("redirect_uri", to)
		wantAppFault(t, second(w.apps.Begin(t.Context(), w.session, q)), app.AppFaultRedirect)
	}
}

func TestIdentityBlogs(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newAppWorld(t)
	w.perAccount(t, "5")
	for _, name := range []string{"notes", "closed", "locked", "paused"} {
		if _, err := w.blogs.Make(t.Context(), w.session, name); err != nil {
			t.Fatal(err)
		}
	}
	exec(t, w.s, "UPDATE blogs SET visibility='public' WHERE name='notes'")
	exec(t, w.s, "UPDATE blogs SET visibility='private' WHERE name='closed'")
	exec(t, w.s, "UPDATE blogs SET visibility='password',password_hash='set' WHERE name='locked'")
	exec(t, w.s, "UPDATE blogs SET standing='suspended' WHERE name='paused'")
	c := w.begin(t)
	if len(c.Blogs) != 2 || !c.Blogs[0].Hinted || c.Blogs[1].Hinted || c.Blogs[1].Name.String() != "notes" {
		t.Fatal("wrong identities")
	}
	exec(t, w.s, "UPDATE blogs SET standing='suspended'")
	wantAppFault(t, second(w.apps.Begin(t.Context(), w.session, appQuery())), app.AppFaultSuspended)
	if _, err := w.settings.ChangeSite(t.Context(), site.ModeMulti, func(s *site.Settings) error { s.MembersOnly = site.On; return nil }); err != nil {
		t.Fatal(err)
	}
	wantAppFault(t, second(w.apps.Begin(t.Context(), w.session, appQuery())), app.AppFaultNoBlog)
}

func TestHandBuiltConsent(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newAppWorld(t)
	bob := w.writer(t, "bob", account.RoleUser)
	w.perAccount(t, "2")
	b, err := w.blogs.Make(t.Context(), w.session, "closed")
	if err != nil {
		t.Fatal(err)
	}
	exec(t, w.s, "UPDATE blogs SET visibility='private' WHERE name='closed'")
	own := w.alice.blog.PublicID
	for _, d := range []app.ConsentDecision{
		{Blog: own, Scopes: []string{"update"}, Life: "90"},
		{Blog: own, Scopes: []string{"media"}, Life: "90"},
		{Blog: bob.blog.PublicID},
		{Blog: b.PublicID},
		{Blog: own, Scopes: []string{"read"}, Life: "91"},
		{Blog: own, Scopes: []string{"read"}},
	} {
		q := appQuery()
		q.Set("scope", "media read")
		c, e := w.apps.Begin(t.Context(), w.session, q)
		if e != nil {
			t.Fatal(e)
		}
		c.Blogs[0].ID = d.Blog
		c.Asked[0].Name = "update"
		d.Handle = c.Handle
		if _, e := w.apps.Approve(t.Context(), w.session, d); e == nil {
			t.Error("accepted a changed form")
		}
	}
	d := app.ConsentDecision{Handle: w.begin(t).Handle, Blog: own}
	wantAppFault(t, second(w.apps.Approve(t.Context(), w.sess(t, bob), d)), app.AppFaultEnded)
	if count(t, w.s, "SELECT count(*) FROM app_codes") != 0 {
		t.Fatal("unexpected code")
	}
}

func TestConsentRechecksOwner(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newAppWorld(t)
	for _, change := range []string{"switch", "blog", "account", "session"} {
		d := app.ConsentDecision{Handle: w.begin(t).Handle, Blog: w.alice.blog.PublicID}
		switch change {
		case "switch":
			w.switchApps(t, site.Off)
		case "blog":
			exec(t, w.s, "UPDATE blogs SET standing='suspended'")
		case "account":
			exec(t, w.s, "UPDATE users SET state='disabled'")
		case "session":
			exec(t, w.s, "DELETE FROM sessions")
		}
		if _, err := w.apps.Approve(t.Context(), w.session, d); err == nil {
			t.Errorf("approved after %s changed", change)
		}
		w.switchApps(t, site.On)
		exec(t, w.s, "UPDATE blogs SET standing='normal'")
		exec(t, w.s, "UPDATE users SET state='active'")
	}
	if count(t, w.s, "SELECT count(*) FROM app_codes") != 0 {
		t.Fatal("unexpected code")
	}
}

func TestConsentSentTwice(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newAppWorld(t)
	d := app.ConsentDecision{Handle: w.begin(t).Handle, Blog: w.alice.blog.PublicID}
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- second(w.apps.Approve(t.Context(), w.session, d)) }()
	}
	a, b := <-results, <-results
	if a != nil {
		a, b = b, a
	}
	if a != nil || count(t, w.s, "SELECT count(*) FROM app_codes") != 1 {
		t.Fatal("expected one code")
	}
	wantAppFault(t, b, app.AppFaultEnded)
}

func appParams(t *testing.T, raw string) url.Values {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal("bad redirect")
	}
	return u.Query()
}

func TestUntickedScopeIsNotGranted(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newAppWorld(t)
	c := w.begin(t)
	if len(c.Asked) != 6 || c.Asked[0].Scope != apitoken.ScopeDraft || c.Asked[1].Name != "media" || c.Asked[1].Known || !c.Profile || c.SignInOnly {
		t.Fatal("wrong requested scopes")
	}
	to, err := w.apps.Approve(t.Context(), w.session, app.ConsentDecision{Handle: c.Handle, Blog: c.Blogs[0].ID, Scopes: []string{"draft", "read"}, Life: "90"})
	if err != nil {
		t.Fatal(err)
	}
	v := appParams(t, to)
	code, ok := auth.ParseToken(v.Get("code"))
	if !ok || v.Get("state") != "hello" || v.Get("iss") != httpsBase || v.Get("x") != "private" {
		t.Fatal("wrong return")
	}
	digest := code.Digest()
	q := appQuery()
	if count(t, w.s, `SELECT count(*) FROM app_codes WHERE digest=? AND client_id=? AND redirect_uri=? AND challenge=?
 AND client_name='Pen' AND may_read=1 AND may_draft=1 AND may_update+may_delete+may_create=0
 AND life='90' AND profile=1 AND expires_at-created_at=60000`,
		digest[:], q.Get("client_id"), q.Get("redirect_uri"), q.Get("code_challenge")) != 1 {
		t.Fatal("wrong bindings")
	}
	if strings.Contains(w.logs.String(), code.Reveal()) || strings.Contains(w.logs.String(), "private") {
		t.Fatal("logged private data")
	}
}

func TestAtLimitRefuses(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newAppWorld(t)
	for range apitoken.MaxLive {
		w.make(t, w.alice, readAll("script"))
	}
	c := w.begin(t)
	if !c.AtLimit {
		t.Fatal("expected limit")
	}
	_, err := w.apps.Approve(t.Context(), w.session, app.ConsentDecision{Handle: c.Handle, Blog: c.Blogs[0].ID, Scopes: []string{"read"}, Life: "30"})
	if _, ok := errors.AsType[*app.ConflictError](err); !ok || !errors.Is(err, app.ErrTooManyTokens) {
		t.Fatal("expected conflict")
	}
}

func TestSignInOnlyMakesAScopelessCode(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newAppWorld(t)
	q := appQuery()
	q.Set("scope", "profile media")
	q.Set("client_id", "http://localhost/")
	q.Set("redirect_uri", "http://127.0.0.1:8080/return")
	q.Set("me", "not an address")
	c, err := w.apps.Begin(t.Context(), w.session, q)
	if err != nil || !c.SignInOnly || !c.Profile || !c.App.Loopback || !c.App.Unnamed || c.Blogs[0].Hinted || w.calls != 0 {
		t.Fatal("expected sign in")
	}
	if _, err := w.apps.Approve(t.Context(), w.session, app.ConsentDecision{Handle: c.Handle, Blog: c.Blogs[0].ID, Life: "90"}); err != nil {
		t.Fatal(err)
	}
	if count(t, w.s, "SELECT count(*) FROM mail_outbox") != 0 {
		t.Fatal("unexpected mail")
	}
	if count(t, w.s, "SELECT count(*) FROM app_codes WHERE life IS NULL AND profile=1") != 1 ||
		count(t, w.s, "SELECT count(*) FROM security_events WHERE kind='app-signed-in' AND detail='localhost'") != 1 ||
		trail(t, w.s, w.alice.acct.ID) != (tokenTrail{}) {
		t.Fatal("wrong sign-in trail")
	}
}

func TestWaitingRequests(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newAppWorld(t)
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		first := w.begin(t)
		secondConsent := w.begin(t)
		third := w.begin(t)
		for range 3 {
			w.begin(t)
		}
		wantAppFault(t, second(w.apps.Refuse(t.Context(), w.session, first.Handle)), app.AppFaultEnded)
		if _, err := w.apps.Refuse(t.Context(), w.session, third.Handle); err != nil {
			t.Fatal(err)
		}

		time.Sleep(10 * time.Minute)
		w.clock.set(at.Add(time.Since(start)))
		wantAppFault(t, second(w.apps.Refuse(t.Context(), w.session, secondConsent.Handle)), app.AppFaultEnded)
	})
}

// TestTokenNameKeepsTheHost: a name too long for a token's is cut in the
// app's own part, which anyone may choose, and never in its host.
func TestTokenNameKeepsTheHost(t *testing.T) {
	t.Parallel()
	host := strings.Repeat("a", apitoken.MaxNameChars) + ".example.com"
	for _, c := range []struct{ name, host, want string }{
		{"Pen", "example.com", "Pen (example.com)"},
		{strings.Repeat("é", 60), "example.com", strings.Repeat("é", apitoken.MaxNameChars-14) + " (example.com)"},
		{"Pen", host, host[len(host)-apitoken.MaxNameChars:]},
	} {
		got, err := app.AppTokenName(c.name, c.host)
		if err != nil || got.String() != c.want {
			t.Errorf("%s at %s: %q, %v; want %q", c.name, c.host, got.String(), err, c.want)
		}
	}
}

func TestRefuseSendsAccessDenied(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newAppWorld(t)
	c := w.begin(t)
	to, err := w.apps.Refuse(t.Context(), w.session, c.Handle)
	if err != nil {
		t.Fatal(err)
	}
	v := appParams(t, to)
	if v.Get("error") != "access_denied" || v.Get("state") != "hello" || v.Get("iss") != httpsBase {
		t.Fatal("wrong refusal")
	}
	wantAppFault(t, second(w.apps.Refuse(t.Context(), w.session, c.Handle)), app.AppFaultEnded)
}

func TestConsentFallsBackToHost(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newAppWorld(t)
	w.metadata = `{"client_id":"https://example.com/","client_name":"Pen\ue000",
 "redirect_uris":["https://return.example/back"]}`
	q := appQuery()
	wantAppFault(t, second(w.apps.Begin(t.Context(), w.session, q)), app.AppFaultRedirect)
	q.Set("redirect_uri", "https://return.example/back")
	for _, scope := range []string{"", "read"} {
		q.Set("scope", scope)
		c, err := w.apps.Begin(t.Context(), w.session, q)
		if err != nil {
			t.Fatal(err)
		}
		if !c.App.Unnamed || c.App.Name != "" || c.App.Host != "example.com" {
			t.Errorf("scope %q did not show the host alone", scope)
		}
		d := app.ConsentDecision{Handle: c.Handle, Blog: c.Blogs[0].ID}
		if scope != "" {
			d.Scopes = []string{scope}
			d.Life = "90"
		}
		if _, err := w.apps.Approve(t.Context(), w.session, d); err != nil {
			t.Errorf("scope %q: %v", scope, err)
		}
	}
	if w.calls != 1 {
		t.Errorf("fetched %d times", w.calls)
	}
	if count(t, w.s, "SELECT count(*) FROM app_codes WHERE client_name='' AND life IS NULL") != 1 ||
		count(t, w.s, "SELECT count(*) FROM app_codes WHERE client_name='' AND life='90' AND may_read=1") != 1 ||
		count(t, w.s, "SELECT count(*) FROM security_events WHERE kind='app-signed-in' AND detail='example.com'") != 1 {
		t.Error("missing host-only sign-in or token grant")
	}
}
