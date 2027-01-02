// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/outbound"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// oidcWorld is a sign-in world with an OIDC provider: the fake one, on
// loopback, which its OIDC reaches through outbound's client with the
// issuer's host exempt.
type oidcWorld struct {
	*signInWorld
	dir      string
	fake     *fakeProvider
	oidc     *app.OIDC
	settings *app.Settings
	// oidcLogs holds what the OIDC use case logs, at every level.
	oidcLogs *logBuffer
	// drawn is what the OIDC's random source gave, in order.
	drawn *recordingRand
	// cookies are the cookie values of the sessions fresh made, by their
	// public IDs.
	cookies map[account.PublicID]string
}

// recordingRand is crypto/rand's Reader, keeping every byte it gives.
type recordingRand struct {
	mu   chan struct{}
	seen []byte
}

func newRecordingRand() *recordingRand {
	r := &recordingRand{mu: make(chan struct{}, 1)}
	r.mu <- struct{}{}
	return r
}

func (r *recordingRand) Read(p []byte) (int, error) {
	n, err := rand.Read(p)
	<-r.mu
	r.seen = append(r.seen, p[:n]...)
	r.mu <- struct{}{}
	return n, err
}

// last returns the last n bytes it gave.
func (r *recordingRand) last(n int) []byte {
	<-r.mu
	defer func() { r.mu <- struct{}{} }()
	return bytes.Clone(r.seen[len(r.seen)-n:])
}

// trustMFA is the amr value the world's provider settings trust.
const trustMFA = "mfa"

// newOIDCWorld returns a sign-in world on a new store, its clock a fake
// one at the real time, as the fake provider's tokens are, with an OIDC
// on the fake provider, trusting the amr value mfa, its settings
// changed by change, when not nil.
func newOIDCWorld(t testing.TB, change func(*config.OIDC)) *oidcWorld {
	t.Helper()
	s, dir := newStore(t)
	c := newFakeClock(time.Now().Truncate(time.Millisecond))
	fake := newFakeProvider(t)
	issuer, err := config.ParseOptionalIssuer(fake.issuer)
	if err != nil {
		t.Fatal(err)
	}
	w := &oidcWorld{
		signInWorld: newSignInWorldWays(t, s, c.now, newCheapVerifier(t), app.SignInWays{Provider: issuer}), dir: dir,
		fake: fake, oidcLogs: &logBuffer{}, drawn: newRecordingRand(), cookies: map[account.PublicID]string{},
	}
	w.clock = c
	if w.settings, err = app.NewSettings(s, c.now, slog.New(slog.DiscardHandler), site.ModeMulti, baseURL(t, httpsBase)); err != nil {
		t.Fatal(err)
	}
	cfg := w.providerConfig(t)
	if change != nil {
		change(&cfg)
	}
	if w.oidc, err = app.NewOIDC(t.Context(), w.oidcDeps(t, cfg)); err != nil {
		t.Fatalf("NewOIDC: %v", err)
	}
	return w
}

// providerConfig returns the provider settings of the fake provider.
func (w *oidcWorld) providerConfig(t testing.TB) config.OIDC {
	t.Helper()
	issuer, err := config.ParseOptionalIssuer(w.fake.issuer)
	if err != nil {
		t.Fatal(err)
	}
	return config.OIDC{
		Issuer: issuer, ClientID: fakeClientID, ClientSecret: config.FromFile{Path: "/unused"},
		Scopes: []string{"openid", "profile"}, Name: "Example ID", MFAAMR: []string{trustMFA},
	}
}

// oidcDeps returns what the world's OIDC is made from, with cfg.
func (w *oidcWorld) oidcDeps(t testing.TB, cfg config.OIDC) app.OIDCDeps {
	t.Helper()
	secret, err := config.NewSecret([]byte(fakeClientSecret))
	if err != nil {
		t.Fatal(err)
	}
	issuer, _ := cfg.Issuer.Get()
	ex, err := outbound.NewExemptHost(&issuer)
	if err != nil {
		t.Fatal(err)
	}
	o := outbound.DefaultOptions()
	o.Exempt = ex
	client, err := outbound.New(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.CloseIdleConnections)
	passkeys, err := app.NewPasskeys(app.PasskeyDeps{
		Store: w.s, Credentials: w.creds, Flows: w.flows, Sessions: w.sessions, Log: w.log, Throttle: w.throttle,
		SignIn: w.signIn, Base: baseURL(t, httpsBase), Clock: w.now, Rand: rand.Reader, Ways: w.ways,
	})
	if err != nil {
		t.Fatal(err)
	}
	return app.OIDCDeps{
		Config: cfg, Secret: secret, Base: baseURL(t, httpsBase), Client: client.HTTPClient(), Store: w.s,
		Accounts: w.accounts, Flows: w.flows, Sessions: w.sessions, Log: w.log, SignIn: w.signIn, Passkeys: passkeys,
		Logger: slog.New(slog.NewJSONHandler(w.oidcLogs, nil)), Clock: w.now, Rand: w.drawn,
	}
}

// mode sets the site's sign-up mode to m.
func (w *oidcWorld) mode(t testing.TB, m account.SignupMode) {
	t.Helper()
	if _, err := w.settings.Change(t.Context(), func(s *account.Settings) error {
		s.Signup = m
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// start begins a flow of r with the provider, failing the test unless it
// goes to the provider, and returns the authorize URL and the flow's
// token.
func (w *oidcWorld) start(t testing.TB, r app.ProviderRequest) (*url.URL, auth.Token) {
	t.Helper()
	if r.Agent == (auth.Agent{}) {
		r.Agent = firefoxOnMac
	}
	res, err := w.oidc.Start(t.Context(), r)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	gone, ok := res.(*app.GoToProvider)
	if !ok {
		t.Fatalf("Start = %T, want *GoToProvider", res)
	}
	u, err := url.Parse(gone.URL)
	if err != nil {
		t.Fatal(err)
	}
	return u, token(t, gone.Flow.Value)
}

// admitEvery admits every new account, as a callback's NewAccount.
func admitEvery() (time.Duration, bool) { return 0, true }

// callback brings the provider's answer q back for flow, from a browser
// with session sess, the zero Session for none.
func (w *oidcWorld) callback(t *testing.T, flow auth.Token, q url.Values, sess app.Session) app.ProviderOutcome {
	t.Helper()
	out, err := w.oidc.Callback(t.Context(), app.ProviderCallback{
		Flow: flow, Query: q, Agent: firefoxOnMac, Session: sess, NewAccount: admitEvery,
	})
	if err != nil {
		t.Fatalf("Callback: %v", err)
	}
	return out
}

// signIn signs in with the provider, whose next ID token holds claims,
// from a browser with no session, and returns what the callback came to.
func (w *oidcWorld) providerSignIn(t *testing.T, claims map[string]any) app.Result {
	t.Helper()
	w.fake.set(claims)
	u, flow := w.start(t, app.ProviderRequest{Purpose: app.PurposeSignIn})
	return w.callback(t, flow, w.fake.follow(t, u.String()), app.Session{}).Result
}

// sessionOf returns the session the cookie c names.
func (w *oidcWorld) sessionOf(t *testing.T, c http.Cookie) app.Session {
	t.Helper()
	return loaded(t, w.sessions, c.Value, "the provider's sign-in")
}

// signedIn fails the test unless r is a sign-in, and returns its session.
func (w *oidcWorld) signedIn(t *testing.T, r app.Result) (app.Session, *app.SignedIn) {
	t.Helper()
	in, ok := r.(*app.SignedIn)
	if !ok {
		t.Fatalf("the sign-in came to %T, want *SignedIn", r)
	}
	return w.sessionOf(t, in.Session), in
}

// sessions counts the sessions in the database.
func (w *oidcWorld) sessionCount(t *testing.T) int {
	t.Helper()
	var n int
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM sessions`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// s256 returns the S256 challenge of verifier, as RFC 7636 §4.2 makes it.
func s256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func TestNewOIDCRefusesMissingDeps(t *testing.T) {
	t.Parallel()
	_, err := app.NewOIDC(t.Context(), app.OIDCDeps{})
	if err == nil {
		t.Fatal("NewOIDC with nothing made an OIDC")
	}
	for _, field := range []string{
		"Config.Issuer", "Config.ClientID", "Config.Name", "Secret", "Base", "Client", "Store",
		"Accounts", "Flows", "Sessions", "Log", "SignIn", "Passkeys", "Logger", "Clock", "Rand",
	} {
		if !strings.Contains(err.Error(), "OIDCDeps."+field+":") {
			t.Errorf("NewOIDC's error does not name %s: %v", field, err)
		}
	}
	var none *app.OIDC
	if none.Offered() || none.Name() != "" {
		t.Error("a nil OIDC offers a provider")
	}
	if _, err := none.Start(t.Context(), app.ProviderRequest{Purpose: app.PurposeSignIn}); !isNotFound(err) {
		t.Errorf("a nil OIDC's Start: %v, want *NotFoundError", err)
	}
}

func TestAuthorizeRequest(t *testing.T) {
	t.Parallel()
	w := newOIDCWorld(t, nil)
	u, _ := w.start(t, app.ProviderRequest{Purpose: app.PurposeSignIn})
	drawn := w.drawn.last(3 * 32)
	want := url.Values{
		"response_type":         {"code"},
		"client_id":             {fakeClientID},
		"redirect_uri":          {httpsBase + "/oidc/callback"},
		"scope":                 {"openid profile"},
		"state":                 {base64.RawURLEncoding.EncodeToString(drawn[:32])},
		"nonce":                 {base64.RawURLEncoding.EncodeToString(drawn[32:64])},
		"code_challenge":        {s256(base64.RawURLEncoding.EncodeToString(drawn[64:]))},
		"code_challenge_method": {"S256"},
	}
	got := u.Query()
	for key := range got {
		if _, ok := want[key]; !ok {
			t.Errorf("the authorize request has %s=%q, which it should not", key, got[key])
		}
	}
	for key, v := range want {
		if !slices.Equal(got[key], v) {
			t.Errorf("the authorize request's %s = %q, want %q", key, got[key], v)
		}
	}
	if base := u.Scheme + "://" + u.Host + u.Path; base != w.fake.issuer+"/authorize" {
		t.Errorf("the authorize request goes to %s, want the discovery document's endpoint", base)
	}
	// Each flow draws its own.
	u2, _ := w.start(t, app.ProviderRequest{Purpose: app.PurposeSignIn})
	for _, key := range []string{"state", "nonce", "code_challenge"} {
		if u2.Query().Get(key) == got.Get(key) {
			t.Errorf("two flows share their %s", key)
		}
	}

	t.Run("openid is always asked for", func(t *testing.T) {
		w := newOIDCWorld(t, func(c *config.OIDC) { c.Scopes = []string{"email"} })
		u, _ := w.start(t, app.ProviderRequest{Purpose: app.PurposeSignIn})
		if got := u.Query().Get("scope"); got != "openid email" {
			t.Errorf("scope = %q, want openid email", got)
		}
	})
}

// wrongState returns state with its first character replaced by one it
// is not, x, or y when it is x: one character off, and so never the
// state itself, whatever the draw.
func wrongState(state string) string {
	first := "x"
	if strings.HasPrefix(state, "x") {
		first = "y"
	}
	return first + state[1:]
}

func TestCallbackRefuses(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	other, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name  string
		class string
		// before changes the provider before the sign-in; answer changes
		// the answer the browser brings back.
		before func(p *fakeProvider)
		answer func(q url.Values)
	}{
		{name: "a wrong state", class: "state", answer: func(q url.Values) { q.Set("state", wrongState(q.Get("state"))) }},
		{name: "no state", class: "state", answer: func(q url.Values) { q.Del("state") }},
		{name: "two states", class: "state", answer: func(q url.Values) { q.Add("state", q.Get("state")) }},
		{name: "no code", class: "code", answer: func(q url.Values) { q.Del("code") }},
		{name: "an error", class: "provider-error", answer: func(q url.Values) { q.Set("error", "access_denied") }},
		{name: "a wrong iss", class: "issuer", answer: func(q url.Values) { q.Set("iss", "https://other.example") }},
		{name: "no iss, where it is advertised", class: "issuer", answer: func(q url.Values) { q.Del("iss") }},
		{name: "a bad signature", class: "token", before: func(p *fakeProvider) { p.signer = other }},
		{name: "another audience", class: "token", before: func(p *fakeProvider) {
			p.tamper = func(c map[string]any) { c["aud"] = "someone-else" }
		}},
		{name: "an expired token", class: "token", before: func(p *fakeProvider) {
			p.tamper = func(c map[string]any) { c["exp"] = time.Now().Add(-time.Minute).Unix() }
		}},
		{name: "another issuer", class: "token", before: func(p *fakeProvider) {
			p.tamper = func(c map[string]any) { c["iss"] = "https://other.example" }
		}},
		{name: "another authorized party", class: "token", before: func(p *fakeProvider) {
			p.tamper = func(c map[string]any) { c["azp"] = "someone-else" }
		}},
		{name: "two audiences and no authorized party", class: "token", before: func(p *fakeProvider) {
			p.tamper = func(c map[string]any) { c["aud"] = []string{fakeClientID, "someone-else"} }
		}},
		{name: "no subject", class: "token", before: func(p *fakeProvider) {
			p.tamper = func(c map[string]any) { delete(c, "sub") }
		}},
		{name: "a nonce of another flow", class: "nonce", before: func(p *fakeProvider) {
			p.tamper = func(c map[string]any) { c["nonce"] = "another-flow-nonce" }
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newOIDCWorld(t, nil)
			if tt.before != nil {
				w.fake.with(tt.before)
			}
			u, flow := w.start(t, app.ProviderRequest{Purpose: app.PurposeSignIn})
			q := w.fake.follow(t, u.String())
			if tt.answer != nil {
				tt.answer(q)
			}
			out := w.callback(t, flow, q, app.Session{})
			if _, failed := out.Result.(*app.ProviderFailed); !failed {
				t.Fatalf("the callback came to %T, want *ProviderFailed", out.Result)
			}
			if n := w.sessionCount(t); n != 0 {
				t.Errorf("%d sessions, want none", n)
			}
			wantProviderRefused(t, w, tt.class, q)
		})
	}

	t.Run("a code exchanged twice", func(t *testing.T) {
		w := newOIDCWorld(t, nil)
		w.mode(t, account.SignupOpen)
		w.fake.set(map[string]any{"preferred_username": "quinn"})
		u, flow := w.start(t, app.ProviderRequest{Purpose: app.PurposeSignIn})
		q := w.fake.follow(t, u.String())
		w.signedIn(t, w.callback(t, flow, q, app.Session{}).Result)
		// The same flow again: spent.
		if out := w.callback(t, flow, q, app.Session{}); !isFailed(out.Result) {
			t.Errorf("the same callback again came to %T, want *ProviderFailed", out.Result)
		}
		// The same code, in a new flow of the browser's: its state passes,
		// and the provider refuses the code.
		u2, flow2 := w.start(t, app.ProviderRequest{Purpose: app.PurposeSignIn})
		q2 := w.fake.follow(t, u2.String())
		q2.Set("code", q.Get("code"))
		if out := w.callback(t, flow2, q2, app.Session{}); !isFailed(out.Result) {
			t.Errorf("a code used again came to %T, want *ProviderFailed", out.Result)
		}
		if n := w.sessionCount(t); n != 1 {
			t.Errorf("%d sessions, want the first sign-in's alone", n)
		}
		if !strings.Contains(w.oidcLogs.String(), `"class":"exchange"`) {
			t.Errorf("no refusal of the exchange logged: %s", w.oidcLogs)
		}
	})

	t.Run("a flow answered twice", func(t *testing.T) {
		w := newOIDCWorld(t, nil)
		w.mode(t, account.SignupOpen)
		w.fake.set(map[string]any{"preferred_username": "rhea"})
		u, flow := w.start(t, app.ProviderRequest{Purpose: app.PurposeSignIn})
		w.signedIn(t, w.callback(t, flow, w.fake.follow(t, u.String()), app.Session{}).Result)
		// The provider answers the same request again, with a new code it
		// would exchange: the flow's state, nonce and verifier are used
		// once, so the browser's flow refuses it.
		again := w.fake.follow(t, u.String())
		if out := w.callback(t, flow, again, app.Session{}); !isFailed(out.Result) {
			t.Errorf("a second answer to one flow came to %T, want *ProviderFailed", out.Result)
		}
		if n := w.sessionCount(t); n != 1 {
			t.Errorf("%d sessions, want the first answer's alone", n)
		}
	})

	t.Run("no flow", func(t *testing.T) {
		w := newOIDCWorld(t, nil)
		u, _ := w.start(t, app.ProviderRequest{Purpose: app.PurposeSignIn})
		q := w.fake.follow(t, u.String())
		if out := w.callback(t, auth.Token{}, q, app.Session{}); !isFailed(out.Result) || out.Purpose != app.PurposeSignIn {
			t.Errorf("a callback with no flow came to %T for %s, want *ProviderFailed for a sign-in", out.Result,
				out.Purpose)
		}
	})
}

// isFailed reports whether r is a *ProviderFailed.
func isFailed(r app.Result) bool {
	_, ok := r.(*app.ProviderFailed)
	return ok
}

// wantProviderRefused fails the test unless the world's OIDC logged exactly one
// refusal, of class, and nothing the answer q held.
func wantProviderRefused(t *testing.T, w *oidcWorld, class string, q url.Values) {
	t.Helper()
	logs := w.oidcLogs.String()
	if n := strings.Count(logs, `"msg":"sign-in with the OIDC provider refused`); n != 1 {
		t.Errorf("%d refusals logged, want 1: %s", n, logs)
	}
	if !strings.Contains(logs, `"class":"`+class+`"`) || !strings.Contains(logs, `"level":"WARN"`) {
		t.Errorf("the refusal is not a warning of the class %s: %s", class, logs)
	}
	wantNoProviderValues(t, w, q)
}

// wantNoProviderValues fails the test if any log of the world holds a
// value of q or a token of the fake provider's.
func wantNoProviderValues(t *testing.T, w *oidcWorld, q url.Values) {
	t.Helper()
	all := w.oidcLogs.String() + w.logs.String() + w.sessionLogs.String()
	for _, key := range []string{"code", "state", "iss"} {
		if v := q.Get(key); len(v) > 8 && strings.Contains(all, v) {
			t.Errorf("a log holds the answer's %s", key)
		}
	}
	for _, v := range []string{"fake-access-token", "fake-refresh-token", "eyJ", fakeClientSecret} {
		if strings.Contains(all, v) {
			t.Errorf("a log holds %q", v)
		}
	}
}

func TestIssNotRequiredUnlessAdvertised(t *testing.T) {
	t.Parallel()
	w := newOIDCWorld(t, nil)
	w.mode(t, account.SignupOpen)
	w.fake.with(func(p *fakeProvider) { p.issParam = false })
	if _, in := w.signedIn(t, w.providerSignIn(t, map[string]any{"preferred_username": "pat"})); in.Scope != account.ScopeEnrol {
		t.Errorf("a sign-in with no iss, from a provider that does not send it: scope %d", in.Scope)
	}
	w2 := newOIDCWorld(t, nil)
	w2.fake.with(func(p *fakeProvider) { p.issParam, p.sendIss = false, "https://other.example" })
	if r := w2.providerSignIn(t, nil); !isFailed(r) {
		t.Errorf("a wrong iss from a provider that does not advertise it came to %T, want *ProviderFailed", r)
	}
}

func TestFirstSignInFollowsMode(t *testing.T) {
	t.Parallel()
	t.Run("open makes an active account", func(t *testing.T) {
		w := newOIDCWorld(t, nil)
		w.mode(t, account.SignupOpen)
		sess, _ := w.signedIn(t, w.providerSignIn(t, map[string]any{"preferred_username": "alice"}))
		a := sess.Account()
		if a.State != account.StateActive || a.Username.String() != "alice" || a.Methods.Providers != 1 {
			t.Errorf("the account made: %+v, want alice, active, with the provider linked", a)
		}
	})

	t.Run("an invite makes an active account, while sign-up is closed", func(t *testing.T) {
		w := newOIDCWorld(t, nil)
		w.mode(t, account.SignupClosed)
		invite := w.invite(t)
		w.fake.set(map[string]any{"preferred_username": "bob"})
		u, flow := w.start(t, app.ProviderRequest{Purpose: app.PurposeSignIn, Invite: invite})
		sess, _ := w.signedIn(t, w.callback(t, flow, w.fake.follow(t, u.String()), app.Session{}).Result)
		if a := sess.Account(); a.State != account.StateActive || a.Username.String() != "bob" {
			t.Errorf("the account made: %+v, want bob, active", a)
		}
		// Its one use is taken.
		w.fake.set(map[string]any{"sub": "subject-2", "preferred_username": "carol"})
		u, flow = w.start(t, app.ProviderRequest{Purpose: app.PurposeSignIn, Invite: invite})
		if r := w.callback(t, flow, w.fake.follow(t, u.String()), app.Session{}).Result; !isFailed(r) {
			t.Errorf("an invite used up came to %T, want *ProviderFailed", r)
		}
	})

	t.Run("approval makes a pending account", func(t *testing.T) {
		w := newOIDCWorld(t, nil)
		w.mode(t, account.SignupApproval)
		r := w.providerSignIn(t, map[string]any{"preferred_username": "dave"})
		choose, ok := r.(*app.ChooseUsername)
		if !ok {
			t.Fatalf("a first sign-in in approval mode came to %T, want *ChooseUsername, for its note", r)
		}
		flow := token(t, choose.Flow.Value)
		choice, live, err := w.oidc.Choice(t.Context(), flow)
		if err != nil || !live || !choice.Note || choice.Suggested.String() != "dave" {
			t.Fatalf("Choice = %+v, %t, %v; want the note asked for, dave suggested", choice, live, err)
		}
		_, err = w.oidc.ChooseUsername(t.Context(), app.ProviderUsername{Flow: flow, Username: "dave", Agent: firefoxOnMac})
		if inv, ok := errors.AsType[*app.InvalidError](err); !ok || inv.Field != app.FieldNote {
			t.Fatalf("no note: %v, want *InvalidError of the note", err)
		}
		r, err = w.oidc.ChooseUsername(t.Context(), app.ProviderUsername{
			Flow: flow, Username: "dave", Note: "I write about birds.", Agent: firefoxOnMac,
		})
		if err != nil {
			t.Fatal(err)
		}
		sess, in := w.signedIn(t, r)
		if a := sess.Account(); a.State != account.StatePending || in.Scope != account.ScopeEnrol {
			t.Errorf("the account made: %+v, scope %d; want pending, enrolling", a, in.Scope)
		}
	})

	t.Run("approval with the provider's second factor ends at the waiting page", func(t *testing.T) {
		w := newOIDCWorld(t, nil)
		w.mode(t, account.SignupApproval)
		choose, ok := w.providerSignIn(t, map[string]any{"preferred_username": "erin", "amr": []string{trustMFA}}).(*app.ChooseUsername)
		if !ok {
			t.Fatal("no username to choose")
		}
		r, err := w.oidc.ChooseUsername(t.Context(), app.ProviderUsername{
			Flow: token(t, choose.Flow.Value), Username: "erin", Note: "Hello.", Agent: firefoxOnMac,
		})
		if _, waiting := r.(*app.Waiting); err != nil || !waiting {
			t.Errorf("ChooseUsername = %T, %v; want *Waiting", r, err)
		}
		if n := w.sessionCount(t); n != 0 {
			t.Errorf("%d sessions, want none", n)
		}
	})

	t.Run("closed refuses", func(t *testing.T) {
		w := newOIDCWorld(t, nil)
		w.mode(t, account.SignupClosed)
		if r := w.providerSignIn(t, map[string]any{"preferred_username": "frank"}); !isRefused(r) {
			t.Errorf("a first sign-in while closed came to %T, want *SignupRefused", r)
		}
		if _, found, err := w.accounts.Find(t.Context(), username(t, "frank")); err != nil || found {
			t.Errorf("Find(frank) = %t, %v; want no account", found, err)
		}
	})
}

// TestSingleModeRefusesProviderSignUp: in single mode a first sign-in
// through the provider makes no account, whatever the sign-up mode says.
func TestSingleModeRefusesProviderSignUp(t *testing.T) {
	t.Parallel()
	w := newOIDCWorld(t, nil)
	w.mode(t, account.SignupOpen)
	d := w.oidcDeps(t, w.providerConfig(t))
	d.Mode = site.ModeSingle
	var err error
	if w.oidc, err = app.NewOIDC(t.Context(), d); err != nil {
		t.Fatalf("NewOIDC: %v", err)
	}
	if r := w.providerSignIn(t, map[string]any{"preferred_username": "frank"}); !isRefused(r) {
		t.Errorf("a first sign-in in single mode came to %T, want *SignupRefused", r)
	}
	if _, found, err := w.accounts.Find(t.Context(), username(t, "frank")); err != nil || found {
		t.Errorf("Find(frank) = %t, %v; want no account", found, err)
	}
}

// isRefused reports whether r is a *SignupRefused.
func isRefused(r app.Result) bool {
	_, ok := r.(*app.SignupRefused)
	return ok
}

// invite makes an invite with one use, as the operator does, and
// returns its token.
func (w *oidcWorld) invite(t *testing.T) auth.Token {
	t.Helper()
	invites, err := app.NewInvites(app.InvitesDeps{Store: w.s, Logger: slog.New(slog.DiscardHandler), Clock: w.now, Rand: rand.Reader})
	if err != nil {
		t.Fatal(err)
	}
	_, tok, err := invites.Make(t.Context(), &app.MakerOperator{}, app.InviteSpec{Expiry: app.Expiry7Days, Uses: 1})
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func TestUsernameFromProvider(t *testing.T) {
	t.Parallel()
	w := newOIDCWorld(t, nil)
	w.mode(t, account.SignupOpen)
	w.account(t, "taken", account.RoleUser, account.StateActive)
	for i, preferred := range []any{"taken", "Not A Name!", "admin", nil} {
		claims := map[string]any{"sub": "subject-" + strings.ReplaceAll(fmtAny(preferred), " ", "-")}
		if preferred != nil {
			claims["preferred_username"] = preferred
		}
		r := w.providerSignIn(t, claims)
		choose, ok := r.(*app.ChooseUsername)
		if !ok {
			t.Errorf("preferred_username %v came to %T, want *ChooseUsername", preferred, r)
			continue
		}
		flow := token(t, choose.Flow.Value)
		_, err := w.oidc.ChooseUsername(t.Context(), app.ProviderUsername{Flow: flow, Username: "taken", Agent: firefoxOnMac})
		if inv, ok := errors.AsType[*app.InvalidError](err); !ok || inv.Field != app.FieldUsername || inv.Reason != app.Taken {
			t.Errorf("a taken name chosen: %v, want *InvalidError of the username, taken", err)
		}
		name := "chosen-" + string(rune('a'+i))
		r, err = w.oidc.ChooseUsername(t.Context(), app.ProviderUsername{Flow: flow, Username: name, Agent: firefoxOnMac})
		if err != nil {
			t.Fatal(err)
		}
		if sess, _ := w.signedIn(t, r); sess.Account().Username.String() != name {
			t.Errorf("the account made is %s, want %s", sess.Account().Username, name)
		}
		if again, err := w.oidc.ChooseUsername(t.Context(), app.ProviderUsername{Flow: flow, Username: "another", Agent: firefoxOnMac}); err != nil {
			t.Fatal(err)
		} else if _, over := again.(*app.StartOver); !over {
			t.Errorf("the flow chosen again came to %T, want *StartOver", again)
		}
	}
}

// fmtAny spells v for a subject.
func fmtAny(v any) string {
	s, ok := v.(string)
	if !ok || s == "" {
		return "none"
	}
	return s
}

func TestKeyedByIssuerSubject(t *testing.T) {
	t.Parallel()
	w := newOIDCWorld(t, nil)
	w.mode(t, account.SignupOpen)
	first, _ := w.signedIn(t, w.providerSignIn(t, map[string]any{
		"sub": "s-1", "email": "x@example.org",
		"preferred_username": "first",
	}))
	again, _ := w.signedIn(t, w.providerSignIn(t, map[string]any{
		"sub": "s-1", "email": "other@example.org",
		"preferred_username": "renamed",
	}))
	if first.Account().ID != again.Account().ID {
		t.Error("the same subject signed in to another account")
	}
	other, _ := w.signedIn(t, w.providerSignIn(t, map[string]any{
		"sub": "s-2", "email": "x@example.org",
		"preferred_username": "second",
	}))
	if other.Account().ID == first.Account().ID {
		t.Error("another subject with the same email signed in to the same account")
	}
}

func TestProviderMFA(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	t.Run("a trusted amr signs in fully", func(t *testing.T) {
		w := newOIDCWorld(t, nil)
		w.mode(t, account.SignupOpen)
		sess, in := w.signedIn(t, w.providerSignIn(t, map[string]any{"amr": []string{"pwd", trustMFA}, "preferred_username": "rae"}))
		if sess.Method() != auth.MethodProviderMFA || in.Scope != account.ScopeFull || in.Device.Name == "" {
			t.Errorf("method %s, scope %d, device %q; want provider+mfa, full, a device cookie", sess.Method(), in.Scope,
				in.Device.Name)
		}
	})

	t.Run("a trusted acr signs in fully", func(t *testing.T) {
		w := newOIDCWorld(t, func(c *config.OIDC) { c.MFAACR = []string{"urn:loa:2"} })
		w.mode(t, account.SignupOpen)
		if sess, _ := w.signedIn(t, w.providerSignIn(t, map[string]any{"acr": "urn:loa:2", "preferred_username": "sam"})); sess.Method() != auth.MethodProviderMFA {
			t.Errorf("method %s, want provider+mfa", sess.Method())
		}
	})

	t.Run("no trusted value and no factor of Pisati's enrols one", func(t *testing.T) {
		w := newOIDCWorld(t, nil)
		w.mode(t, account.SignupOpen)
		sess, in := w.signedIn(t, w.providerSignIn(t, map[string]any{"amr": []string{"pwd"}, "acr": "urn:loa:1", "preferred_username": "tia"}))
		if sess.Method() != auth.MethodProvider || in.Scope != account.ScopeEnrol {
			t.Errorf("method %s, scope %d; want provider, enrolling", sess.Method(), in.Scope)
		}
	})

	t.Run("with TOTP, the second step", func(t *testing.T) {
		w := newOIDCWorld(t, nil)
		w.mode(t, account.SignupOpen)
		first, _ := w.signedIn(t, w.providerSignIn(t, map[string]any{"preferred_username": "uma"}))
		key := w.totp(t, first.Account().ID)
		r := w.providerSignIn(t, nil)
		need, ok := r.(*app.NeedSecondFactor)
		if !ok {
			t.Fatalf("a sign-in of an account with TOTP came to %T, want *NeedSecondFactor", r)
		}
		res, err := w.signIn.SecondFactor(t.Context(), app.CodeAttempt{
			Code: w.totpCode(t, key), Flow: token(t, need.Flow.Value), Agent: firefoxOnMac,
		})
		if err != nil {
			t.Fatal(err)
		}
		if sess, in := w.signedIn(t, res); sess.Method() != auth.MethodProviderTOTP || in.Scope != account.ScopeFull {
			t.Errorf("method %s, scope %d; want provider+totp, full", sess.Method(), in.Scope)
		}
	})

	t.Run("a pending or turned-off account is refused as a failed check", func(t *testing.T) {
		w := newOIDCWorld(t, nil)
		w.mode(t, account.SignupOpen)
		sess, _ := w.signedIn(t, w.providerSignIn(t, map[string]any{"preferred_username": "gina", "amr": []string{trustMFA}}))
		if err := w.accounts.Disable(t.Context(), app.ByOperator{}, sess.Account().Username); err != nil {
			t.Fatal(err)
		}
		before := w.oidcLogs.String()
		if r := w.providerSignIn(t, map[string]any{"amr": []string{trustMFA}}); !isFailed(r) {
			t.Errorf("a turned-off account's sign-in came to %T, want *ProviderFailed", r)
		}
		if after := strings.TrimPrefix(w.oidcLogs.String(), before); !strings.Contains(after, `"msg":"sign-in with the OIDC provider refused`) {
			t.Errorf("no refusal logged: %s", after)
		}
	})
}

// fresh returns a session of the account a, signed in with a passkey
// now, so that it may make a sensitive change.
func (w *oidcWorld) fresh(t *testing.T, a account.Account) app.Session {
	t.Helper()
	c := renewWith(t, w.sessions, a.ID, auth.MethodPasskey, firefoxOnMac)
	sess := w.sessionOf(t, c)
	w.cookies[sess.PublicID()] = c.Value
	return sess
}

// linkTo links the provider's account of the next ID token, holding
// claims, to the account of sess, and returns what the callback came to.
func (w *oidcWorld) linkTo(t *testing.T, sess app.Session, current string, claims map[string]any) app.Result {
	t.Helper()
	w.fake.set(claims)
	u, flow := w.start(t, app.ProviderRequest{
		Purpose: app.PurposeLink, Session: sess, Current: &app.TypedCurrent{Value: current},
	})
	out := w.callback(t, flow, w.fake.follow(t, u.String()), sess)
	if out.Purpose != app.PurposeLink {
		t.Errorf("the callback's purpose is %s, want link", out.Purpose)
	}
	return out.Result
}

// events returns the kinds of the account user's security events, oldest
// first.
func (w *oidcWorld) events(t *testing.T, user auth.UserID) []string {
	t.Helper()
	rows, err := w.s.DB().QueryContext(t.Context(), `SELECT kind FROM security_events WHERE user_id = ? ORDER BY seq`, user)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			t.Error(err)
		}
	}()
	var kinds []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			t.Fatal(err)
		}
		kinds = append(kinds, k)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return kinds
}

// notices counts the account user's notices of kind.
func (w *oidcWorld) notices(t *testing.T, user auth.UserID, kind string) int {
	t.Helper()
	var n int
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM notices WHERE user_id = ? AND kind = ?`, user,
		kind).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestLinkUnlink(t *testing.T) {
	t.Parallel()
	w := newOIDCWorld(t, nil)
	a := w.account(t, "hana", account.RoleUser, account.StateActive)
	w.password(t, a.ID, "a long enough password for hana")
	w.totp(t, a.ID)
	sess := w.fresh(t, a)

	r := w.linkTo(t, sess, "a long enough password for hana", map[string]any{"sub": "hana-at-provider"})
	linked, ok := r.(*app.Linked)
	if !ok || linked.Session.Name == "" {
		t.Fatalf("the link came to %T, want *Linked with the session's new cookie", r)
	}
	wantNoSession(t, w.sessions, cookieValueOf(t, sess, w), "the session before the link")
	now := w.sessionOf(t, linked.Session)
	if on, err := w.oidc.Linked(t.Context(), a.ID); err != nil || !on || now.Account().Methods.Providers != 1 {
		t.Errorf("Linked = %t, %v, %d providers; want the account linked", on, err, now.Account().Methods.Providers)
	}
	if kinds := w.events(t, a.ID); !slices.Contains(kinds, "provider-linked") {
		t.Errorf("the account's events are %q, want provider-linked among them", kinds)
	}
	if n := w.notices(t, a.ID, "method-changed"); n != 1 {
		t.Errorf("%d notices that the methods changed, want 1", n)
	}
	// The provider's account now signs in to hana.
	if sess, _ := w.signedIn(t, w.providerSignIn(t, map[string]any{"sub": "hana-at-provider", "amr": []string{trustMFA}})); sess.Account().ID != a.ID {
		t.Error("the linked provider account signed in to another account")
	}

	t.Run("a provider account linked to another account is in use", func(t *testing.T) {
		b := w.account(t, "ian", account.RoleUser, account.StateActive)
		w.password(t, b.ID, "a long enough password for ian")
		w.totp(t, b.ID)
		if r := w.linkTo(t, w.fresh(t, b), "a long enough password for ian",
			map[string]any{"sub": "hana-at-provider"}); !isInUse(r) {
			t.Errorf("a link of hana's provider account to ian came to %T, want *ProviderInUse", r)
		}
	})

	t.Run("a link needs a step-up", func(t *testing.T) {
		b := w.account(t, "jo", account.RoleUser, account.StateActive)
		stale := w.sessionOf(t, renewWith(t, w.sessions, b.ID, auth.MethodPasskey, firefoxOnMac))
		w.clock.set(w.now().Add(auth.StepUpWindow + time.Second))
		_, err := w.oidc.Start(t.Context(), app.ProviderRequest{Purpose: app.PurposeLink, Session: stale, Agent: firefoxOnMac})
		if !isStepUpRequired(err) {
			t.Errorf("a link by a stale session: %v, want *StepUpRequiredError", err)
		}
		w.clock.set(time.Now())
	})

	t.Run("unlink", func(t *testing.T) {
		c, err := w.oidc.Unlink(t.Context(), w.fresh(t, a), &app.TypedCurrent{Value: "a long enough password for hana"},
			app.DeviceCookie{})
		if err != nil || c.Name == "" {
			t.Fatalf("Unlink = %q, %v; want the session's new cookie", c.Name, err)
		}
		if on, err := w.oidc.Linked(t.Context(), a.ID); err != nil || on {
			t.Errorf("Linked after Unlink = %t, %v; want false", on, err)
		}
		if kinds := w.events(t, a.ID); !slices.Contains(kinds, "provider-unlinked") {
			t.Errorf("the account's events are %q, want provider-unlinked among them", kinds)
		}
		if _, err := w.oidc.Unlink(t.Context(), w.fresh(t, a), &app.TypedCurrent{Value: "a long enough password for hana"},
			app.DeviceCookie{}); !isNotFound(err) {
			t.Errorf("Unlink of an account not linked: %v, want *NotFoundError", err)
		}
	})

	t.Run("unlink never leaves an account without a way to sign in", func(t *testing.T) {
		w.mode(t, account.SignupOpen)
		sess, _ := w.signedIn(t, w.providerSignIn(t, map[string]any{
			"sub": "only-provider", "preferred_username": "kai",
			"amr": []string{trustMFA},
		}))
		_, err := w.oidc.Unlink(t.Context(), sess, &app.TypedCurrent{}, app.DeviceCookie{})
		if !isConflict(err) || !errors.Is(err, account.ErrLastMethod) {
			t.Errorf("Unlink of an account's only way to sign in: %v, want a *ConflictError of ErrLastMethod", err)
		}
	})
}

// cookieValueOf returns the cookie value of sess, a session fresh made.
func cookieValueOf(t *testing.T, sess app.Session, w *oidcWorld) string {
	t.Helper()
	return w.cookies[sess.PublicID()]
}

// isInUse reports whether r is a *ProviderInUse.
func isInUse(r app.Result) bool {
	_, ok := r.(*app.ProviderInUse)
	return ok
}

func TestProviderStepUp(t *testing.T) {
	t.Parallel()
	w := newOIDCWorld(t, nil)
	w.mode(t, account.SignupOpen)
	first, _ := w.signedIn(t, w.providerSignIn(t, map[string]any{
		"sub": "lee", "preferred_username": "lee",
		"amr": []string{trustMFA},
	}))
	sess := w.fresh(t, first.Account())

	stepUp := func(t *testing.T, sess app.Session, claims map[string]any) (url.Values, app.Result) {
		t.Helper()
		w.fake.set(claims)
		u, flow := w.start(t, app.ProviderRequest{Purpose: app.PurposeStepUp, Session: sess})
		out := w.callback(t, flow, w.fake.follow(t, u.String()), sess)
		if out.Purpose != app.PurposeStepUp {
			t.Errorf("the callback's purpose is %s, want step-up", out.Purpose)
		}
		return u.Query(), out.Result
	}

	q, r := stepUp(t, sess, map[string]any{"sub": "lee", "amr": []string{trustMFA}, "auth_time": w.now().Unix()})
	if q.Get("prompt") != "login" || q.Get("max_age") != "0" {
		t.Errorf("a step-up asked with prompt=%q max_age=%q, want login and 0", q.Get("prompt"), q.Get("max_age"))
	}
	now, in := w.signedIn(t, r)
	if !now.Fresh(w.now()) || now.Method() != auth.MethodProviderMFA || in.Device.Name == "" {
		t.Errorf("after the step-up: fresh %t, method %s, device %q; want fresh, provider+mfa, a device cookie",
			now.Fresh(w.now()), now.Method(), in.Device.Name)
	}
	if now.PublicID() != sess.PublicID() {
		t.Error("the step-up started another session, want the same one with a new ID")
	}
	wantNoSession(t, w.sessions, cookieValueOf(t, sess, w), "the session's ID before the step-up")

	for name, at := range map[string]any{
		"an auth_time 61 s before the step-up began": w.now().Add(-61 * time.Second).Unix(),
		"no auth_time": nil,
	} {
		t.Run(name, func(t *testing.T) {
			claims := map[string]any{"sub": "lee", "amr": []string{trustMFA}}
			if at != nil {
				claims["auth_time"] = at
			}
			if _, r := stepUp(t, w.fresh(t, first.Account()), claims); !isFailed(r) {
				t.Errorf("came to %T, want *ProviderFailed", r)
			}
			if !strings.Contains(w.oidcLogs.String(), `"class":"auth-time"`) {
				t.Error("no refusal of the auth_time logged")
			}
		})
	}

	t.Run("an auth_time 60 s before it began is fresh", func(t *testing.T) {
		_, r := stepUp(t, w.fresh(t, first.Account()), map[string]any{
			"sub": "lee", "amr": []string{trustMFA},
			"auth_time": w.now().Add(-60 * time.Second).Unix(),
		})
		w.signedIn(t, r)
	})

	t.Run("another provider account is refused", func(t *testing.T) {
		_, r := stepUp(t, w.fresh(t, first.Account()), map[string]any{
			"sub": "not-lee", "amr": []string{trustMFA},
			"auth_time": w.now().Unix(),
		})
		if !isFailed(r) {
			t.Errorf("came to %T, want *ProviderFailed", r)
		}
	})

	t.Run("an account not linked steps up otherwise", func(t *testing.T) {
		b := w.account(t, "mo", account.RoleUser, account.StateActive)
		_, err := w.oidc.Start(t.Context(), app.ProviderRequest{
			Purpose: app.PurposeStepUp, Session: w.fresh(t, b),
			Agent: firefoxOnMac,
		})
		if !isForbidden(err) {
			t.Errorf("a step-up of an account not linked: %v, want *ForbiddenError", err)
		}
	})

	t.Run("without the provider's second factor, the account's own follows", func(t *testing.T) {
		w.totp(t, first.Account().ID)
		_, r := stepUp(t, w.fresh(t, first.Account()), map[string]any{"sub": "lee", "auth_time": w.now().Unix()})
		if _, need := r.(*app.NeedSecondFactor); !need {
			t.Errorf("came to %T, want *NeedSecondFactor", r)
		}
	})
}

func TestDiscoveryCachedAndLazy(t *testing.T) {
	t.Parallel()
	w := newOIDCWorld(t, nil)
	w.mode(t, account.SignupOpen)
	// The OIDC was made while nothing asked the provider.
	if d, _ := w.fake.counts(); d != 0 {
		t.Fatalf("%d discovery documents fetched before any flow, want none", d)
	}
	w.fake.with(func(p *fakeProvider) { p.down = true })
	res, err := w.oidc.Start(t.Context(), app.ProviderRequest{Purpose: app.PurposeSignIn, Agent: firefoxOnMac})
	if _, unreachable := res.(*app.ProviderUnreachable); err != nil || !unreachable {
		t.Fatalf("Start while the provider is down = %T, %v; want *ProviderUnreachable", res, err)
	}
	if !strings.Contains(w.oidcLogs.String(), `"msg":"the OIDC provider could not be reached`) {
		t.Errorf("no record that the provider could not be reached: %s", w.oidcLogs)
	}
	w.fake.with(func(p *fakeProvider) { p.down = false })
	for i := range 3 {
		w.signedIn(t, w.providerSignIn(t, map[string]any{
			"sub":                "user-" + string(rune('a'+i)),
			"preferred_username": "user-" + string(rune('a'+i)),
		}))
	}
	if d, tokens := w.fake.counts(); d != 1 || tokens != 3 {
		t.Errorf("%d discovery documents and %d tokens for three sign-ins, want 1 and 3", d, tokens)
	}
}

// TestDiscoveryWaiterLeaves holds a flow that waits for another's
// discovery of the provider to return as its own request ends, while
// that discovery is still in flight.
func TestDiscoveryWaiterLeaves(t *testing.T) {
	w := newOIDCWorld(t, nil)
	asked, release := make(chan struct{}), make(chan struct{})
	w.fake.with(func(p *fakeProvider) {
		p.document = func(map[string]any) {
			close(asked)
			<-release
		}
	})
	first := make(chan error, 1)
	go func() {
		_, err := w.oidc.Start(context.WithoutCancel(t.Context()), app.ProviderRequest{Purpose: app.PurposeSignIn, Agent: firefoxOnMac})
		first <- err
	}()
	<-asked
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	waiter := make(chan error, 1)
	go func() {
		_, err := w.oidc.Start(ctx, app.ProviderRequest{Purpose: app.PurposeSignIn, Agent: firefoxOnMac})
		waiter <- err
	}()
	select {
	case err := <-waiter:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("the waiter's Start = %v, want its context's end", err)
		}
	case <-time.After(2 * time.Second):
		t.Error("the waiter's Start did not return when its context ended, while a discovery was in flight")
	}
	close(release)
	if err := <-first; err != nil {
		t.Errorf("the first Start = %v", err)
	}
	if d, _ := w.fake.counts(); d != 1 {
		t.Errorf("%d discovery documents fetched, want 1", d)
	}
}

// TestProviderEventsHoldTheName holds each event of the provider to keep
// the provider's name as it was when it was written, MAC'd with the rest
// of the event, so that a name changed in the database breaks the chain.
func TestProviderEventsHoldTheName(t *testing.T) {
	t.Parallel()
	w := newOIDCWorld(t, nil)
	w.mode(t, account.SignupOpen)
	sess, _ := w.signedIn(t, w.providerSignIn(t, map[string]any{"preferred_username": "noa", "amr": []string{trustMFA}}))
	user, _ := sess.User()
	events, err := w.log.All(t.Context(), user)
	if err != nil {
		t.Fatal(err)
	}
	named := 0
	for _, e := range events {
		name, ok := e.Detail.Provider()
		switch {
		case e.Kind == app.EventProviderLinked || e.Kind == app.EventSignedIn:
			if !ok || name != "Example ID" {
				t.Errorf("the %s event names the provider %q, %t; want Example ID", e.Kind, name, ok)
			}
			named++
		case ok:
			t.Errorf("the %s event names the provider %q, want none", e.Kind, name)
		}
	}
	if named != 2 {
		t.Errorf("%d events name the provider, want the link and the sign-in", named)
	}
	exec(t, w.s, `UPDATE security_events SET detail = 'Other ID' WHERE user_id = ? AND kind = 'provider-linked'`, user)
	if n, err := w.log.CheckChains(t.Context()); err != nil || n != 1 {
		t.Errorf("CheckChains after the name was changed in the database = %d, %v; want the chain broken", n, err)
	}
}

// TestNewProviderEndsOldLinks: once an answer of the site's provider has
// passed its checks, and not before, every link to another provider is
// deleted, which each account's log tells of once; a link to the site's
// own stays.
func TestNewProviderEndsOldLinks(t *testing.T) {
	t.Parallel()
	w := newOIDCWorld(t, nil)
	w.mode(t, account.SignupOpen)
	alice := w.account(t, "alice", account.RoleUser, account.StateActive)
	bob := w.account(t, "bob", account.RoleUser, account.StateActive)
	const old = "https://old.example"
	own, _ := w.providerConfig(t).Issuer.Get()
	for _, link := range []struct {
		user            auth.UserID
		issuer, subject string
	}{{alice.ID, old, "alice-there"}, {bob.ID, old, "bob-there"}, {bob.ID, own.String(), "bob-here"}} {
		exec(t, w.s, `INSERT INTO oidc_identities (user_id, issuer, subject, created_at) VALUES (?, ?, ?, 1)`, link.user,
			link.issuer, link.subject)
	}
	wantLinks := func(when string, oldLinks, bobs int) {
		t.Helper()
		if n := count(t, w.s, `SELECT count(*) FROM oidc_identities WHERE issuer = ?`, old); n != oldLinks {
			t.Errorf("%s: %d links at the old provider, want %d", when, n, oldLinks)
		}
		if n := count(t, w.s, `SELECT count(*) FROM oidc_identities WHERE user_id = ?`, bob.ID); n != bobs {
			t.Errorf("%s: bob has %d links, want %d", when, n, bobs)
		}
	}

	u, flow := w.start(t, app.ProviderRequest{Purpose: app.PurposeSignIn})
	wantLinks("a sign-in begun", 2, 2)
	q := w.fake.follow(t, u.String())
	q.Set("state", wrongState(q.Get("state")))
	if r := w.callback(t, flow, q, app.Session{}).Result; !isFailed(r) {
		t.Fatalf("an answer with a wrong state came to %T", r)
	}
	wantLinks("an answer refused", 2, 2)

	for _, when := range []string{"the first answer that passes", "the second"} {
		w.providerSignIn(t, map[string]any{"sub": "someone-else"})
		wantLinks(when, 0, 1)
		if n := count(t, w.s, `SELECT count(DISTINCT user_id) FROM security_events WHERE kind = 'provider-replaced'
			AND detail = 'Example ID' AND actor = 'operator-cli'`); n != 2 {
			t.Errorf("%s: %d accounts' logs tell of it, want 2", when, n)
		}
		if n := count(t, w.s, `SELECT count(*) FROM security_events WHERE kind = 'provider-replaced'`); n != 2 {
			t.Errorf("%s: %d events tell of it, want 2", when, n)
		}
	}
}

func TestProviderKeepsNoToken(t *testing.T) {
	t.Parallel()
	w := newOIDCWorld(t, nil)
	w.mode(t, account.SignupOpen)
	var idToken []byte
	w.fake.with(func(p *fakeProvider) {
		p.tamper = func(c map[string]any) {
			c["marker"], c["preferred_username"] = "an-id-token-marker-value", "vic"
		}
	})
	u, flow := w.start(t, app.ProviderRequest{Purpose: app.PurposeSignIn})
	q := w.fake.follow(t, u.String())
	w.signedIn(t, w.callback(t, flow, q, app.Session{}).Result)
	idToken = []byte("an-id-token-marker-value")
	wantNowhere(t, w.dir, "the database after a provider sign-in", []byte("fake-access-token"), []byte("fake-refresh-token"),
		[]byte(q.Get("code")), []byte(q.Get("state")), idToken)
	wantNoProviderValues(t, w, q)
	var kept int
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM oidc_identities WHERE issuer = ? AND subject = ?`,
		w.fake.issuer, "subject-1").Scan(&kept); err != nil || kept != 1 {
		t.Errorf("%d links of the issuer and subject, %v; want 1", kept, err)
	}
}

func TestProviderSignInNotices(t *testing.T) {
	t.Parallel()
	w := newOIDCWorld(t, nil)
	w.mode(t, account.SignupOpen)
	sess, _ := w.signedIn(t, w.providerSignIn(t, map[string]any{"amr": []string{trustMFA}, "preferred_username": "wes"}))
	user := sess.Account().ID
	if n := w.notices(t, user, "new-browser"); n != 0 {
		t.Errorf("the account's first sign-in raised %d new-browser notices, want none", n)
	}
	// A browser with no device cookie of the account, and no session.
	w.signedIn(t, w.providerSignIn(t, map[string]any{"amr": []string{trustMFA}}))
	if n := w.notices(t, user, "new-browser"); n != 1 {
		t.Errorf("a sign-in from a new browser raised %d new-browser notices, want 1", n)
	}
}

func FuzzCallbackParams(f *testing.F) {
	f.Add("", "", "", false)
	f.Add("state", "x", "", false)
	f.Add("code", "", "", true)
	f.Add("iss", "https://other.example", "error", true)
	f.Add("state", "", "code", false)
	f.Add("session_state", "x", "", true)
	// One world for every input, so that the fuzzer's workers each hold
	// one store and one provider, not one an input.
	w := newOIDCWorld(f, nil)
	w.mode(f, account.SignupOpen)
	w.fake.set(map[string]any{"preferred_username": "fuzz"})
	f.Fuzz(func(t *testing.T, key, value, drop string, add bool) {
		u, flow := w.start(t, app.ProviderRequest{Purpose: app.PurposeSignIn})
		valid := w.fake.follow(t, u.String())
		q := url.Values{}
		for k, v := range valid {
			q[k] = slices.Clone(v)
		}
		if drop != "" {
			q.Del(drop)
		}
		if key != "" {
			if add {
				q.Add(key, value)
			} else {
				q.Set(key, value)
			}
		}
		out, err := w.oidc.Callback(t.Context(), app.ProviderCallback{Flow: flow, Query: q, Agent: firefoxOnMac, NewAccount: admitEvery})
		if err != nil {
			t.Fatalf("Callback: %v", err)
		}
		// Other parameters, as some providers add, change nothing; the
		// state, the code and iss must be the answer's, each once, with no
		// error beside them.
		exact := !q.Has("error")
		for _, k := range []string{"state", "code", "iss"} {
			exact = exact && slices.Equal(q[k], valid[k])
		}
		switch out.Result.(type) {
		case *app.SignedIn:
			if !exact {
				t.Fatalf("a callback that is not the provider's answer signed in: %v, want %v", q, valid)
			}
		case *app.ProviderFailed:
			if exact {
				t.Fatalf("the provider's answer was refused: %v", q)
			}
		case *app.NeedSecondFactor, *app.NeedPasskey, *app.WrongCredentials, *app.WrongCode, *app.StartOver,
			*app.AlreadyDone, *app.Throttled, *app.Continue, *app.Waiting, *app.SignInNext, *app.GoToProvider,
			*app.ProviderUnreachable, *app.ProviderInUse, *app.ChooseUsername, *app.SignupRefused, *app.Linked,
			*app.SetUpInRecovery:
			t.Fatalf("the callback came to %T", out.Result)
		default:
			t.Fatalf("the callback came to %T, of no variant", out.Result)
		}
	})
}

func TestProviderAccountEnrolsItsOwnFactor(t *testing.T) {
	t.Parallel()
	w := newOIDCWorld(t, nil)
	w.mode(t, account.SignupOpen)
	_, in := w.signedIn(t, w.providerSignIn(t, map[string]any{"sub": "nia", "preferred_username": "nia"}))
	ew := &enrolWorld{signInWorld: w.signInWorld, drawn: &countingRand{}}
	var err error
	if ew.enrol, err = app.NewEnrolment(ew.enrolDeps(t, w.creds)); err != nil {
		t.Fatal(err)
	}
	value := in.Session.Value
	view, err := ew.enrol.View(ew.session(t, value))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(view.Offers, []app.EnrolChoice{app.ChoosePasskey, app.ChooseTOTP}) {
		t.Errorf("a provider account with no factor of Pisati's is offered %v, want a passkey or an app", view.Offers)
	}
	_, tok, key := ew.startTOTP(t, value, auth.Token{})
	ew.confirm(t, value, tok, key)
	// No password, so no recovery codes: a provider account that loses
	// its app goes to an admin's reset.
	if codes := ew.codes(t, value, tok); len(codes) != 0 {
		t.Errorf("a provider account's app came with %d recovery codes, want none", len(codes))
	}
	sess, _ := w.signedIn(t, ew.finish(t, value, tok, app.DeviceCookie{}))
	if sess.Method() != auth.MethodProviderTOTP || sess.Scope() != account.ScopeFull {
		t.Errorf("after the app's set-up: method %s, scope %d; want provider+totp, full", sess.Method(), sess.Scope())
	}

	t.Run("with a passkey and no app, the passkey", func(t *testing.T) {
		w := newOIDCWorld(t, nil)
		w.mode(t, account.SignupOpen)
		sess, _ := w.signedIn(t, w.providerSignIn(t, map[string]any{"sub": "ola", "preferred_username": "ola"}))
		w.passkey(t, sess.Account().ID)
		r := w.providerSignIn(t, map[string]any{"sub": "ola"})
		if _, need := r.(*app.NeedPasskey); !need {
			t.Errorf("a provider sign-in of an account with a passkey alone came to %T, want *NeedPasskey", r)
		}
	})
}

func TestProviderEdges(t *testing.T) {
	t.Parallel()
	w := newOIDCWorld(t, nil)
	a := w.account(t, "pia", account.RoleUser, account.StateActive)
	const piaPhrase = "a long enough password for pia"
	w.password(t, a.ID, piaPhrase)
	w.totp(t, a.ID)

	t.Run("a link of the account's own provider account changes nothing", func(t *testing.T) {
		w.linkTo(t, w.fresh(t, a), piaPhrase, map[string]any{"sub": "pia-at-provider"})
		r := w.linkTo(t, w.fresh(t, a), piaPhrase, map[string]any{"sub": "pia-at-provider"})
		if linked, ok := r.(*app.Linked); !ok || linked.Session.Name != "" {
			t.Errorf("a second link of the same provider account came to %T, want *Linked with no new cookie", r)
		}
	})

	t.Run("an unlink needs a step-up", func(t *testing.T) {
		stale := w.fresh(t, a)
		w.clock.set(w.now().Add(auth.StepUpWindow + time.Second))
		defer w.clock.set(time.Now())
		if _, err := w.oidc.Unlink(t.Context(), stale, &app.TypedCurrent{Value: piaPhrase}, app.DeviceCookie{}); !isStepUpRequired(err) {
			t.Errorf("an unlink by a stale session: %v, want *StepUpRequiredError", err)
		}
	})

	t.Run("no flow has no username to choose", func(t *testing.T) {
		if _, live, err := w.oidc.Choice(t.Context(), randomToken(t)); err != nil || live {
			t.Errorf("Choice of no flow = %t, %v; want none", live, err)
		}
		r, err := w.oidc.ChooseUsername(t.Context(), app.ProviderUsername{Flow: randomToken(t), Username: "x"})
		if _, over := r.(*app.StartOver); err != nil || !over {
			t.Errorf("ChooseUsername of no flow = %T, %v; want *StartOver", r, err)
		}
	})

	t.Run("a site with no provider", func(t *testing.T) {
		var none *app.OIDC
		if _, err := none.Callback(t.Context(), app.ProviderCallback{}); !isNotFound(err) {
			t.Errorf("Callback: %v, want *NotFoundError", err)
		}
		if _, err := none.Unlink(t.Context(), app.Session{}, &app.TypedCurrent{}, app.DeviceCookie{}); !isNotFound(err) {
			t.Errorf("Unlink: %v, want *NotFoundError", err)
		}
		if _, _, err := none.Choice(t.Context(), auth.Token{}); !isNotFound(err) {
			t.Errorf("Choice: %v, want *NotFoundError", err)
		}
		if _, err := none.ChooseUsername(t.Context(), app.ProviderUsername{}); !isNotFound(err) {
			t.Errorf("ChooseUsername: %v, want *NotFoundError", err)
		}
		if _, err := none.Linked(t.Context(), 1); !isNotFound(err) {
			t.Errorf("Linked: %v, want *NotFoundError", err)
		}
	})

	t.Run("a step-up of a session that is not full", func(t *testing.T) {
		enrolling := w.sessionOf(t, renewWith(t, w.sessions, a.ID, auth.MethodEnrolment, firefoxOnMac))
		_, err := w.oidc.Start(t.Context(), app.ProviderRequest{Purpose: app.PurposeStepUp, Session: enrolling, Agent: firefoxOnMac})
		if !isForbidden(err) {
			t.Errorf("a step-up of an enrolling session: %v, want *ForbiddenError", err)
		}
		if _, err := w.oidc.Start(t.Context(), app.ProviderRequest{Purpose: app.PurposeStepUp, Agent: firefoxOnMac}); err == nil {
			t.Error("a step-up of no session started")
		}
		if _, err := w.oidc.Start(t.Context(), app.ProviderRequest{Agent: firefoxOnMac}); err == nil {
			t.Error("a flow of no purpose started")
		}
	})
}

func TestProviderUnusable(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		document func(doc map[string]any)
		reason   string
	}{
		"another issuer": {
			document: func(doc map[string]any) { doc["issuer"] = "https://other.example" },
			reason:   "the provider's discovery document names another issuer than oidc.issuer (PISATI_OIDC_ISSUER) does",
		},
		"no token endpoint": {
			document: func(doc map[string]any) { delete(doc, "token_endpoint") },
			reason:   "the provider's discovery document cannot be used: it names no authorization, token or keys endpoint",
		},
		"an endpoint on plain http off this machine": {
			document: func(doc map[string]any) { doc["token_endpoint"] = "http://id.example/token" },
			reason:   "the provider's discovery document cannot be used: it names no authorization, token or keys endpoint",
		},
		"an endpoint on a private host": {
			document: func(doc map[string]any) { doc["token_endpoint"] = "https://10.0.0.1/token" },
			reason:   "",
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newOIDCWorld(t, nil)
			w.fake.with(func(p *fakeProvider) { p.document = tc.document })
			res, err := w.oidc.Start(t.Context(), app.ProviderRequest{Purpose: app.PurposeSignIn, Agent: firefoxOnMac})
			if name == "an endpoint on a private host" {
				// Discovery takes it; the exchange is refused, as no request
				// leaves for a private address.
				if err != nil {
					t.Fatal(err)
				}
				gone, ok := res.(*app.GoToProvider)
				if !ok {
					t.Fatalf("Start = %T, want *GoToProvider", res)
				}
				q := w.fake.follow(t, gone.URL)
				out := w.callback(t, token(t, gone.Flow.Value), q, app.Session{})
				if _, unreachable := out.Result.(*app.ProviderUnreachable); !unreachable {
					t.Errorf("an exchange at a private address came to %T, want *ProviderUnreachable", out.Result)
				}
				if !strings.Contains(w.oidcLogs.String(), "private or reserved address") {
					t.Errorf("the record does not say why: %s", w.oidcLogs)
				}
				return
			}
			if _, unreachable := res.(*app.ProviderUnreachable); err != nil || !unreachable {
				t.Fatalf("Start = %T, %v; want *ProviderUnreachable", res, err)
			}
			if !strings.Contains(w.oidcLogs.String(), tc.reason) {
				t.Errorf("the record does not say %q: %s", tc.reason, w.oidcLogs)
			}
		})
	}

	t.Run("a token endpoint gone", func(t *testing.T) {
		w := newOIDCWorld(t, nil)
		u, flow := w.start(t, app.ProviderRequest{Purpose: app.PurposeSignIn})
		q := w.fake.follow(t, u.String())
		w.fake.srv.Close()
		out := w.callback(t, flow, q, app.Session{})
		if _, unreachable := out.Result.(*app.ProviderUnreachable); !unreachable {
			t.Errorf("a callback while the provider is down came to %T, want *ProviderUnreachable", out.Result)
		}
	})
}

// TestProviderNewAccountIsAdmitted: in open mode, a first sign-in with the
// provider that makes an account at once asks the callback's admission
// first, as the sign-up form's new-account limit does: held back, it is
// *RateLimitedError, with the wait, and makes no account; admitted, it
// makes the account.
func TestProviderNewAccountIsAdmitted(t *testing.T) {
	t.Parallel()
	w := newOIDCWorld(t, nil)
	w.mode(t, account.SignupOpen)
	w.fake.set(map[string]any{"sub": "nia-at-provider", "preferred_username": "nia", "amr": []string{trustMFA}})
	u, flow := w.start(t, app.ProviderRequest{Purpose: app.PurposeSignIn})
	_, err := w.oidc.Callback(t.Context(), app.ProviderCallback{
		Flow: flow, Query: w.fake.follow(t, u.String()), Agent: firefoxOnMac,
		NewAccount: func() (time.Duration, bool) { return 7 * time.Second, false },
	})
	if limited, ok := errors.AsType[*app.RateLimitedError](err); !ok || limited.RetryAfter != 7*time.Second {
		t.Errorf("a new account held back: %v, want *RateLimitedError of 7 s", err)
	}
	if _, found, err := w.accounts.Find(t.Context(), username(t, "nia")); err != nil || found {
		t.Errorf("Find(nia) after the refusal = %t, %v; want no account", found, err)
	}
	sess, _ := w.signedIn(t, w.providerSignIn(t, map[string]any{
		"sub": "nia-at-provider", "preferred_username": "nia", "amr": []string{trustMFA},
	}))
	if sess.Account().Username.String() != "nia" {
		t.Errorf("the admitted sign-in signed in to %s, want the new account nia", sess.Account().Username)
	}
}
