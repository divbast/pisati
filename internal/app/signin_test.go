// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// alicePhrase is the password the sign-in tests' accounts have, unless
// they say otherwise.
const alicePhrase = "correct horse battery staple"

// cheapParams are the least argon2id params that ParseHash takes, which
// the sign-in tests hash their passwords with: Verify uses the params a
// hash was made with, so each check takes microseconds.
var cheapParams = auth.Params{Memory: 8, Time: 1, Threads: 1}

// chromeOnLinux is an agent other than firefoxOnMac and safariOnIOS.
var chromeOnLinux = auth.Agent{Browser: auth.BrowserChrome, System: auth.SystemLinux}

// hasher is what SignInDeps.Hasher takes, as the tests name it.
type hasher interface {
	Verify(ctx context.Context, p auth.Password, h auth.Hash) (auth.Verdict, error)
	Hash(ctx context.Context, p auth.Password) (auth.Hash, error)
}

// countingVerifier is the tests' hasher: it verifies and hashes with
// inner, and counts every call of each.
type countingVerifier struct {
	inner  hasher
	calls  atomic.Int64
	hashes atomic.Int64
}

func (v *countingVerifier) Verify(ctx context.Context, p auth.Password, h auth.Hash) (auth.Verdict, error) {
	v.calls.Add(1)
	return v.inner.Verify(ctx, p, h)
}

func (v *countingVerifier) Hash(ctx context.Context, p auth.Password) (auth.Hash, error) {
	v.hashes.Add(1)
	return v.inner.Hash(ctx, p)
}

// cheapVerifier checks and hashes passwords as the Hasher does, under
// testPepper, but with cheapParams: a hash with the params it was made
// with, and the zero Hash, which stands for no account, against a decoy.
// Its hashes are cheap for speed, which is no reason to hash them again,
// so a Match never asks for a rehash: the rehash's own tests use the real
// Hasher.
type cheapVerifier struct {
	pepper auth.Pepper
	decoy  auth.Hash
}

func newCheapVerifier(t testing.TB) cheapVerifier {
	t.Helper()
	return cheapVerifier{pepper: testPepper(t), decoy: cheapHash(t, "a decoy that no account has")}
}

func (v cheapVerifier) Verify(_ context.Context, p auth.Password, h auth.Hash) (auth.Verdict, error) {
	if h.String() == "" {
		auth.Verify(p, v.pepper, v.decoy)
		return auth.Mismatch{}, nil
	}
	if _, ok := auth.Verify(p, v.pepper, h).(auth.Match); ok {
		return auth.Match{}, nil
	}
	return auth.Mismatch{}, nil
}

func (v cheapVerifier) Hash(_ context.Context, p auth.Password) (auth.Hash, error) {
	return hashWithParams(p, v.pepper, cheapParams)
}

// hashWithParams returns p's hash under pepper, made with params.
func hashWithParams(p auth.Password, pepper auth.Pepper, params auth.Params) (auth.Hash, error) {
	var salt auth.Salt
	if _, err := rand.Read(salt[:]); err != nil {
		return auth.Hash{}, err
	}
	return auth.HashPassword(p, pepper, salt, params)
}

// cheapHash returns raw's hash under testPepper, made with cheapParams.
func cheapHash(t testing.TB, raw string) auth.Hash {
	t.Helper()
	p, err := auth.ParsePassword(raw)
	if err != nil {
		t.Fatalf("ParsePassword: %v", err)
	}
	h, err := hashWithParams(p, testPepper(t), cheapParams)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	return h
}

// signInWorld is a site's accounts and the sign-in they share, on one
// store, reading the time from now. clock is the fake clock now reads,
// when newSignInWorld made the world.
type signInWorld struct {
	s        *store.Store
	now      func() time.Time
	clock    *fakeClock
	sessions *app.Sessions
	log      *app.SecurityLog
	accounts *app.Accounts
	creds    *app.Credentials
	flows    *app.Flows
	keys     *crypto.Keyring
	throttle *app.Throttle
	verifier *countingVerifier
	logs     *logBuffer
	// sessionLogs holds what the sessions log, at info level and above.
	sessionLogs *logBuffer
	// accountLogs holds what the accounts log, at info level and above,
	// and chainLogs what the security log does, at warn.
	accountLogs, chainLogs *logBuffer
	// logKey is the key log is chained under.
	logKey auth.LogKey
	signIn *app.SignIn
	// ways is how the world's site lets an account sign in.
	ways app.SignInWays
	// mail is the world's outbox, with mail on: its security log and
	// flows queue through mail.queue the mail a notice sends, which only
	// an account given an address (mailWorld.address) gets.
	mail *mailWorld
}

// newSignInWorld returns a sign-in on a new store, its clock a fake one
// at the time at, verifying with a cheapVerifier.
func newSignInWorld(t *testing.T) *signInWorld {
	t.Helper()
	s, _ := newStore(t)
	c := newFakeClock(at)
	w := newSignInWorldOn(t, s, c.now, newCheapVerifier(t))
	w.clock = c
	return w
}

// newSignInWorldOn returns a sign-in on s, reading the time from now and
// verifying with inner, counted.
func newSignInWorldOn(t testing.TB, s *store.Store, now func() time.Time, inner hasher) *signInWorld {
	t.Helper()
	return newSignInWorldWays(t, s, now, inner, testWays(t))
}

// newSignInWorldWays returns a sign-in world as newSignInWorldOn does, of
// a site that lets an account sign in as ways says.
func newSignInWorldWays(t testing.TB, s *store.Store, now func() time.Time, inner hasher, ways app.SignInWays,
) *signInWorld {
	t.Helper()
	k, _ := newKeyring(t, s)
	w := &signInWorld{
		s: s, now: now, keys: k, verifier: &countingVerifier{inner: inner}, logs: &logBuffer{}, accountLogs: &logBuffer{},
		ways: ways,
	}
	w.sessions, w.sessionLogs = newSessionsLogging(t, s, now, httpsBase, slog.LevelInfo, ways)
	provider := config.OIDC{}
	if _, set := ways.Provider.Get(); set {
		provider = config.OIDC{Issuer: ways.Provider, Name: "Example ID"}
	}
	var err error
	w.logKey = newLogKey(t)
	w.mail = newMailWorld(t, s, k, now)
	w.log, w.chainLogs = newSecurityLogMail(t, s, w.logKey, now, w.mail.queue)
	if w.accounts, err = app.NewAccounts(app.AccountsDeps{
		Store: s, Sessions: w.sessions, Log: w.log, Clock: now, Rand: rand.Reader,
		Logger: slog.New(slog.NewJSONHandler(w.accountLogs, nil)), Provider: provider, Ways: ways, Jobs: &queuedJobs{},
		Core: newCore(t), Keyring: k, Base: baseURL(t, httpsBase),
	}); err != nil {
		t.Fatalf("NewAccounts: %v", err)
	}
	w.creds = newCredentials(t, s, k, now)
	w.flows = newFlowsLog(t, s, k, w.log, now, httpsBase)
	if w.throttle, err = app.NewThrottle(s, k, baseURL(t, httpsBase), now, rand.Reader, app.DefaultThrottleOptions()); err != nil {
		t.Fatalf("NewThrottle: %v", err)
	}
	if w.signIn, err = app.NewSignIn(w.deps()); err != nil {
		t.Fatalf("NewSignIn: %v", err)
	}
	return w
}

// deps returns what the world's sign-in is made from.
func (w *signInWorld) deps() app.SignInDeps {
	return app.SignInDeps{
		Store: w.s, Accounts: w.accounts, Credentials: w.creds, Flows: w.flows, Sessions: w.sessions, Log: w.log,
		Throttle: w.throttle, Hasher: w.verifier, Logger: slog.New(slog.NewJSONHandler(w.logs, nil)),
	}
}

// account makes the account name, with role r, in state st, as the
// operator does with the CLI, and marks it as set up, so that its
// security log raises notices.
func (w *signInWorld) account(t *testing.T, name string, r account.Role, st account.State) account.Account {
	t.Helper()
	a, err := w.accounts.Create(t.Context(), app.ActorOperatorCLI, app.NewAccount{
		Username: username(t, name), Role: r, State: st, Origin: app.OriginCLI,
	})
	if err != nil {
		t.Fatalf("Create(%s): %v", name, err)
	}
	exec(t, w.s, `UPDATE users SET enrolled_at = ? WHERE id = ?`, ms(w.now()), a.ID)
	return a
}

// password gives the account id the password raw, hashed with
// cheapParams.
func (w *signInWorld) password(t *testing.T, id auth.UserID, raw string) {
	t.Helper()
	if err := w.creds.SetPasswordHash(t.Context(), id, cheapHash(t, raw)); err != nil {
		t.Fatalf("SetPasswordHash: %v", err)
	}
}

// totp gives the account id a TOTP key, confirmed by the code of the step
// before now's, and returns it.
func (w *signInWorld) totp(t *testing.T, id auth.UserID) auth.TOTPKey {
	t.Helper()
	return activate(t, w.creds, id, auth.StepOf(w.now())-1)
}

// recoveryCodes gives the account id a set of recovery codes, and returns
// it.
func (w *signInWorld) recoveryCodes(t *testing.T, id auth.UserID) []auth.RecoveryCode {
	t.Helper()
	set := recoverySet(t, w.creds)
	if err := w.creds.ReplaceRecoveryCodes(t.Context(), id, set); err != nil {
		t.Fatalf("ReplaceRecoveryCodes: %v", err)
	}
	return set
}

// passkey gives the account id a passkey.
func (w *signInWorld) passkey(t *testing.T, id auth.UserID) {
	t.Helper()
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	public, err := account.NewPublicID([16]byte(b))
	if err != nil {
		t.Fatal(err)
	}
	// A credential as go-webauthn stores one, of no key: it signs nothing,
	// but the account holds it.
	cred, err := json.Marshal(map[string]any{"id": b})
	if err != nil {
		t.Fatal(err)
	}
	exec(t, w.s, `INSERT INTO passkeys (public_id, user_id, credential_id, credential, name, created_at)
		VALUES (?, ?, ?, ?, 'Passkey', ?)`, public.String(), id, b, cred, ms(w.now()))
}

// alice makes the active user alice, with alicePhrase, a TOTP key and a
// set of recovery codes, and returns her, the key and the codes.
func (w *signInWorld) alice(t *testing.T) (account.Account, auth.TOTPKey, []auth.RecoveryCode) {
	t.Helper()
	a := w.account(t, "alice", account.RoleUser, account.StateActive)
	w.password(t, a.ID, alicePhrase)
	return a, w.totp(t, a.ID), w.recoveryCodes(t, a.ID)
}

// attempt runs the password step for a, failing the test on an error.
func (w *signInWorld) attempt(t *testing.T, a app.PasswordAttempt) app.Result {
	t.Helper()
	r, err := w.signIn.Password(t.Context(), a)
	if err != nil {
		t.Fatalf("Password(%q): %v", a.Username, err)
	}
	if r == nil {
		t.Fatalf("Password(%q) = nil, nil", a.Username)
	}
	return r
}

// attemptOf returns the password step of name, typed, from agent, with
// no device or flow cookie.
func attemptOf(name, typed string, agent auth.Agent) app.PasswordAttempt {
	return app.PasswordAttempt{Username: name, Agent: agent, Password: typed}
}

// toSecondStep runs the password step of name with alicePhrase from
// firefoxOnMac, replacing the flow prev, and returns the second step's
// flow token, failing the test unless it asks for a code.
func (w *signInWorld) toSecondStep(t *testing.T, name string, prev auth.Token) auth.Token {
	t.Helper()
	a := attemptOf(name, alicePhrase, firefoxOnMac)
	a.Flow = prev
	r := w.attempt(t, a)
	need, ok := r.(*app.NeedSecondFactor)
	if !ok {
		t.Fatalf("Password(%s) = %T, want *app.NeedSecondFactor", name, r)
	}
	return token(t, need.Flow.Value)
}

// second runs the second step with code on the flow tok from agent, with
// no session and no device cookie, failing the test on an error.
func (w *signInWorld) second(t *testing.T, tok auth.Token, code app.SecondCode, agent auth.Agent) app.Result {
	t.Helper()
	return w.secondWith(t, app.CodeAttempt{Flow: tok, Code: code, Agent: agent})
}

// secondWith runs the second step c, failing the test on an error.
func (w *signInWorld) secondWith(t *testing.T, c app.CodeAttempt) app.Result {
	t.Helper()
	r, err := w.signIn.SecondFactor(t.Context(), c)
	if err != nil {
		t.Fatalf("SecondFactor: %v", err)
	}
	if r == nil {
		t.Fatal("SecondFactor = nil, nil")
	}
	return r
}

// totpCode is key's code at the world's now, as a second step takes it.
func (w *signInWorld) totpCode(t *testing.T, key auth.TOTPKey) app.SecondCode {
	t.Helper()
	return &app.TOTPCode{Code: codeAt(t, key, w.now())}
}

// wrongCode is a TOTP code of another key than any account's.
func (w *signInWorld) wrongCode(t *testing.T) app.SecondCode {
	t.Helper()
	other, err := w.creds.NewTOTPKey()
	if err != nil {
		t.Fatal(err)
	}
	return w.totpCode(t, other)
}

// wantSignedIn fails the test unless r is a *app.SignedIn of scope, whose
// session cookie loads a session of user signed in with m, and whose
// device cookie is one of user's, as wantDevice says, and returns it.
func (w *signInWorld) wantSignedIn(t *testing.T, r app.Result, user auth.UserID, m auth.Method, scope account.Scope) *app.SignedIn {
	t.Helper()
	in, ok := r.(*app.SignedIn)
	if !ok {
		t.Fatalf("the result is %T, want *app.SignedIn", r)
	}
	if in.Scope != scope {
		t.Errorf("Scope = %d, want %d", in.Scope, scope)
	}
	if in.Session.Name != "__Host-sid" || in.Session.MaxAge != oneDay {
		t.Errorf("the session cookie is %s with Max-Age %d, want __Host-sid with %d", in.Session.Name,
			in.Session.MaxAge, oneDay)
	}
	w.wantDevice(t, in.Device, user)
	sess, live, err := w.sessions.Load(t.Context(), token(t, in.Session.Value))
	if err != nil || !live {
		t.Fatalf("Load of the new session = %t, %v; want it live", live, err)
	}
	if got, _ := sess.User(); got != user || sess.Method() != m || sess.Scope() != scope {
		t.Errorf("the session is of user %d, signed in with %s, scope %d; want %d, %s, %d", got, sess.Method(),
			sess.Scope(), user, m, scope)
	}
	return in
}

// sessionsOf returns how many sessions the account user has.
func (w *signInWorld) sessionsOf(t *testing.T, user auth.UserID) int {
	t.Helper()
	return count(t, w.s, `SELECT count(*) FROM sessions WHERE user_id = ?`, user)
}

// logged is one event of a security log, as the database holds it.
type logged struct {
	kind, method, browser, system, actor string
}

// loggedOf returns the security log of user but its account-created
// event, oldest first.
func (w *signInWorld) loggedOf(t *testing.T, user auth.UserID) []logged {
	t.Helper()
	rows, err := w.s.DB().QueryContext(t.Context(), `
		SELECT kind, coalesce(method, ''), coalesce(agent_browser, ''), coalesce(agent_system, ''), actor
		FROM security_events WHERE user_id = ? AND kind <> 'account-created' ORDER BY id`, user)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			t.Error(err)
		}
	}()
	var out []logged
	for rows.Next() {
		var e logged
		if err := rows.Scan(&e.kind, &e.method, &e.browser, &e.system, &e.actor); err != nil {
			t.Fatal(err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// noticesOf returns the kinds of the notices of user, oldest first.
func (w *signInWorld) noticesOf(t *testing.T, user auth.UserID) []string {
	t.Helper()
	rows, err := w.s.DB().QueryContext(t.Context(), `SELECT kind FROM notices WHERE user_id = ? ORDER BY id`, user)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			t.Error(err)
		}
	}()
	var out []string
	for rows.Next() {
		var kind string
		if err := rows.Scan(&kind); err != nil {
			t.Fatal(err)
		}
		out = append(out, kind)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// flowOf loads the second step tok names, failing the test on an error
// or when there is none.
func (w *signInWorld) flowOf(t *testing.T, tok auth.Token) app.Flow {
	t.Helper()
	f, ok, err := w.flows.Load(t.Context(), tok, app.FlowSecondStep)
	if err != nil || !ok {
		t.Fatalf("Load of the second step = %t, %v; want the flow", ok, err)
	}
	return f
}

// TestPasswordStepSameAnswer: whatever is wrong at the password step, the
// answer is the same, *app.WrongCredentials, and each attempt verifies a
// password exactly once, against the decoy when no account's hash is
// there to check, so that the work done shows nothing either. Here the
// verifier is the real Hasher.
func TestPasswordStepSameAnswer(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	s, _ := newStore(t)
	h := newHasher(t, testPepper(t))
	w := newSignInWorldOn(t, s, newFakeClock(at).now, h)
	alice := w.account(t, "alice", account.RoleUser, account.StateActive)
	stored, err := h.Hash(t.Context(), password(t, alicePhrase))
	if err != nil {
		t.Fatal(err)
	}
	if err := w.creds.SetPasswordHash(t.Context(), alice.ID, stored); err != nil {
		t.Fatal(err)
	}
	pat := w.account(t, "pat", account.RoleUser, account.StateActive)
	w.passkey(t, pat.ID)
	exec(t, w.s, `INSERT INTO username_tombstones (username) VALUES ('gone')`)

	for _, tc := range []struct {
		name               string
		username, password string
	}{
		{"an unknown name", "zoe", alicePhrase},
		{"a tombstoned name", "gone", alicePhrase},
		{"a passkey-only account", "pat", alicePhrase},
		{"a password too short", "alice", "short"},
		{"a wrong password", "alice", alicePhrase + "r"},
		// What a form can send but no account can have.
		{"a name not of a username's form", "Bad_Name!", alicePhrase},
		{"a reserved name", "admin", alicePhrase},
		{"no name", "", alicePhrase},
		{"a password too long", "alice", strings.Repeat("a", auth.MaxPasswordBytes+1)},
		{"a password not UTF-8", "alice", alicePhrase + "\xff"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := w.verifier.calls.Load()
			r := w.attempt(t, attemptOf(tc.username, tc.password, firefoxOnMac))
			if _, ok := r.(*app.WrongCredentials); !ok {
				t.Errorf("Password = %T, want *app.WrongCredentials", r)
			}
			if n := w.verifier.calls.Load() - before; n != 1 {
				t.Errorf("Password verified %d times, want exactly once", n)
			}
		})
	}
	if n := countSessions(t, w.s); n != 0 {
		t.Errorf("%d sessions after the wrong attempts, want none", n)
	}
	if n := count(t, w.s, `SELECT count(*) FROM flows`); n != 0 {
		t.Errorf("%d flows after the wrong attempts, want none", n)
	}
	if got := w.loggedOf(t, alice.ID); len(got) != 0 {
		t.Errorf("alice's security log after the wrong attempts: %v, want nothing", got)
	}

	// The right password, verified once too, gets through: alice has no
	// second factor, so she gets a session that may only enrol one.
	before := w.verifier.calls.Load()
	r := w.attempt(t, attemptOf("alice", alicePhrase, firefoxOnMac))
	w.wantSignedIn(t, r, alice.ID, auth.MethodPassword, account.ScopeEnrol)
	if n := w.verifier.calls.Load() - before; n != 1 {
		t.Errorf("the right password was verified %d times, want once", n)
	}
}

// TestPasswordStepDamagedHash: a stored hash that this Pisati never
// writes is an error, never taken for an account with no password, and
// signs nothing in.
func TestPasswordStepDamagedHash(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	alice := w.account(t, "alice", account.RoleUser, account.StateActive)
	exec(t, w.s, `UPDATE users SET password_hash = '$argon2id$v=19$m=65536,t=3,p=4$not-a-salt$not-a-key' WHERE id = ?`,
		alice.ID)
	before := w.verifier.calls.Load()
	r, err := w.signIn.Password(t.Context(), attemptOf("alice", alicePhrase, auth.Agent{}))
	if err == nil || r != nil {
		t.Errorf("Password with a damaged hash = %#v, %v; want nil and an error", r, err)
	}
	if n := w.verifier.calls.Load() - before; n != 0 {
		t.Errorf("Password verified %d times against a damaged hash, want none", n)
	}
	if n := countSessions(t, w.s); n != 0 {
		t.Errorf("%d sessions, want none", n)
	}
}

// TestPasswordStepReadsEveryName: the password step reads the database
// for every name it is given, an account's or not, malformed or reserved
// or empty, in the one statement that reads an account's hash: with that
// statement made to fail, each attempt is an error, and none verifies.
// So no name is answered sooner than another for being no username.
func TestPasswordStepReadsEveryName(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	alice := w.account(t, "alice", account.RoleUser, account.StateActive)
	w.password(t, alice.ID, alicePhrase)
	exec(t, w.s, `ALTER TABLE users RENAME COLUMN password_hash TO password_hash_elsewhere`)
	for _, name := range []string{"alice", "zoe", "Bad_Name!", "admin", "", " x "} {
		before := w.verifier.calls.Load()
		if r, err := w.signIn.Password(t.Context(), attemptOf(name, alicePhrase, firefoxOnMac)); err == nil {
			t.Errorf("Password(%q) with the hash unreadable = %#v, nil; want an error", name, r)
		}
		if n := w.verifier.calls.Load() - before; n != 0 {
			t.Errorf("Password(%q) verified %d times before its read, want none", name, n)
		}
	}
}

// TestPasswordStepToSecondStep: the right password of an account with a
// TOTP key starts the second step, in a flow of its own, and signs no
// session in.
func TestPasswordStepToSecondStep(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	alice, _, _ := w.alice(t)
	r := w.attempt(t, attemptOf("alice", alicePhrase, firefoxOnMac))
	need, ok := r.(*app.NeedSecondFactor)
	if !ok {
		t.Fatalf("Password = %T, want *app.NeedSecondFactor", r)
	}
	c := need.Flow
	if c.Name != "__Host-flow" || c.MaxAge != int(app.SecondStepLifetime/time.Second) || !c.HttpOnly ||
		!c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" {
		t.Errorf("the flow cookie is %s, want __Host-flow, Max-Age 300, HttpOnly, Secure, SameSite=Lax, Path=/", c.String())
	}
	f := w.flowOf(t, token(t, c.Value))
	if user, ok := f.User(); !ok || user != alice.ID || f.Spent || f.Attempts != 0 {
		t.Errorf("the flow is of %d (%t), spent %t, %d attempts; want alice's, unspent, none", user, ok, f.Spent,
			f.Attempts)
	}
	if st, ok := f.State.(*app.SecondStepState); !ok || st.First != app.FirstPassword {
		t.Errorf("the flow's state is %#v, want a second step after a password", f.State)
	}
	if n := countSessions(t, w.s); n != 0 {
		t.Errorf("%d sessions after the password step, want none", n)
	}
	if got := w.loggedOf(t, alice.ID); len(got) != 0 {
		t.Errorf("alice's security log after the password step: %v, want nothing", got)
	}
}

// TestPasswordAloneNeverSignsIn: a password alone never signs a full
// session in, whatever the account's role. The right password of an
// account with neither a TOTP key nor a passkey signs in a session that
// may only enrol a second factor, which records the sign-in; an account
// with a passkey is asked for it, and gets no session.
func TestPasswordAloneNeverSignsIn(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	for _, role := range []account.Role{account.RoleUser, account.RoleTrusted, account.RoleAdmin, account.RoleOwner} {
		for _, passkey := range []bool{false, true} {
			name := role.String()
			if passkey {
				name += " with a passkey"
			}
			t.Run(name, func(t *testing.T) {
				w := newSignInWorld(t)
				a := w.account(t, "bob", role, account.StateActive)
				w.password(t, a.ID, alicePhrase)
				if passkey {
					w.passkey(t, a.ID)
				}
				r := w.attempt(t, attemptOf("bob", alicePhrase, safariOnIOS))
				if passkey {
					if _, ok := r.(*app.NeedPasskey); !ok {
						t.Errorf("Password = %T, want *app.NeedPasskey", r)
					}
					if n := countSessions(t, w.s); n != 0 {
						t.Errorf("%d sessions, want none", n)
					}
					if got := w.loggedOf(t, a.ID); len(got) != 0 {
						t.Errorf("the security log: %v, want nothing", got)
					}
					return
				}
				w.wantSignedIn(t, r, a.ID, auth.MethodPassword, account.ScopeEnrol)
				want := []logged{{"signed-in", "password", "safari", "ios", "account"}}
				if got := w.loggedOf(t, a.ID); !slices.Equal(got, want) {
					t.Errorf("the security log: %v, want %v", got, want)
				}
			})
		}
	}
}

// TestSecondStepTOTP: the right TOTP code signs the session in, with a
// password and a code, and records it with the browser it came from.
func TestSecondStepTOTP(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	alice, key, codes := w.alice(t)
	tok := w.toSecondStep(t, "alice", auth.Token{})
	r := w.second(t, tok, w.totpCode(t, key), chromeOnLinux)
	in := w.wantSignedIn(t, r, alice.ID, auth.MethodPasswordTOTP, account.ScopeFull)
	if row := mustRow(t, w.s, in.Session.Value, "the new session"); row.browser != "chrome" || row.system != "linux" {
		t.Errorf("the session signed in from %s on %s, want chrome on linux", row.browser, row.system)
	}
	want := []logged{{"signed-in", "password+totp", "chrome", "linux", "account"}}
	if got := w.loggedOf(t, alice.ID); !slices.Equal(got, want) {
		t.Errorf("the security log: %v, want %v", got, want)
	}
	if got := w.noticesOf(t, alice.ID); len(got) != 0 {
		t.Errorf("notices %v, want none", got)
	}
	if f := w.flowOf(t, tok); !f.Spent || f.Attempts != 0 {
		t.Errorf("the flow after the sign-in: spent %t, %d attempts; want spent, none", f.Spent, f.Attempts)
	}
	if n := left(t, w.creds, alice.ID); n != len(codes) {
		t.Errorf("%d recovery codes left, want all %d", n, len(codes))
	}
}

// TestSecondStepRecoveryCode: a recovery code in place of the TOTP code
// signs in a session that may only set up a new second factor; the code
// is spent, and the security log records its use, which raises the
// recovery notice.
func TestSecondStepRecoveryCode(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	alice, _, codes := w.alice(t)
	tok := w.toSecondStep(t, "alice", auth.Token{})
	r := w.second(t, tok, &app.RecoveryCode{Code: codes[3]}, firefoxOnMac)
	w.wantSignedIn(t, r, alice.ID, auth.MethodPasswordRecovery, account.ScopeRecover)
	if n := left(t, w.creds, alice.ID); n != len(codes)-1 {
		t.Errorf("%d recovery codes left, want one fewer than %d", n, len(codes))
	}
	want := []logged{
		{"recovery-code-used", "", "firefox", "macos", "account"},
		{"signed-in", "password+recovery", "firefox", "macos", "account"},
	}
	if got := w.loggedOf(t, alice.ID); !slices.Equal(got, want) {
		t.Errorf("the security log: %v, want %v", got, want)
	}
	if got := w.noticesOf(t, alice.ID); !slices.Equal(got, []string{"recovery"}) {
		t.Errorf("notices %v, want [recovery]", got)
	}

	// The code is spent: on a new second step it is a wrong code.
	tok = w.toSecondStep(t, "alice", tok)
	if r := w.second(t, tok, &app.RecoveryCode{Code: codes[3]}, firefoxOnMac); !sameResult(r, &app.WrongCode{Left: 4}) {
		t.Errorf("the spent code again = %#v, want *app.WrongCode{Left: 4}", r)
	}
}

// sameResult reports whether got is want's variant, with the same
// fields.
func sameResult(got, want app.Result) bool {
	switch w := want.(type) {
	case *app.WrongCode:
		g, ok := got.(*app.WrongCode)
		return ok && *g == *w
	case *app.Throttled:
		g, ok := got.(*app.Throttled)
		return ok && *g == *w
	case *app.NeedSecondFactor, *app.SignedIn, *app.Waiting, *app.SignInNext, *app.GoToProvider, *app.ChooseUsername,
		*app.Linked:
		// Each holds a cookie of its own, which no test can want.
		return false
	case *app.SetUpInRecovery:
		g, ok := got.(*app.SetUpInRecovery)
		return ok && g.CountsFrom.Equal(w.CountsFrom)
	case *app.ProviderUnreachable, *app.ProviderFailed, *app.ProviderInUse, *app.SignupRefused:
		// No sign-in's step these tests take gives one.
		return false
	case *app.NeedPasskey:
		_, ok := got.(*app.NeedPasskey)
		return ok
	case *app.WrongCredentials:
		_, ok := got.(*app.WrongCredentials)
		return ok
	case *app.StartOver:
		_, ok := got.(*app.StartOver)
		return ok
	case *app.AlreadyDone:
		_, ok := got.(*app.AlreadyDone)
		return ok
	case *app.Continue:
		_, ok := got.(*app.Continue)
		return ok
	}
	return false
}

// TestSecondStepWrongUpToLimit: each wrong code says how many tries are
// left, a wrong recovery code counting as a wrong TOTP code does; the
// fifth sends the browser back to its password, and the step then takes
// no code, the right one included.
func TestSecondStepWrongUpToLimit(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	alice, key, _ := w.alice(t)
	tok := w.toSecondStep(t, "alice", auth.Token{})
	wrongRecovery := &app.RecoveryCode{Code: recoverySet(t, w.creds)[0]}
	for i, wrong := range []app.SecondCode{w.wrongCode(t), wrongRecovery, w.wrongCode(t), w.wrongCode(t)} {
		want := &app.WrongCode{Left: app.SecondStepTries - 1 - i}
		if r := w.second(t, tok, wrong, firefoxOnMac); !sameResult(r, want) {
			t.Errorf("wrong code number %d = %#v, want %#v", i+1, r, want)
		}
	}
	if r := w.second(t, tok, w.wrongCode(t), firefoxOnMac); !sameResult(r, &app.StartOver{}) {
		t.Errorf("the fifth wrong code = %#v, want *app.StartOver", r)
	}
	if r := w.second(t, tok, w.totpCode(t, key), firefoxOnMac); !sameResult(r, &app.StartOver{}) {
		t.Errorf("the right code after the fifth wrong one = %#v, want *app.StartOver", r)
	}
	if f := w.flowOf(t, tok); !f.Spent || f.Attempts != app.SecondStepTries {
		t.Errorf("the flow: spent %t, %d attempts; want spent at %d", f.Spent, f.Attempts, app.SecondStepTries)
	}
	if n := w.sessionsOf(t, alice.ID); n != 0 {
		t.Errorf("%d sessions, want none", n)
	}
	if got := w.loggedOf(t, alice.ID); len(got) != 0 {
		t.Errorf("the security log: %v, want nothing", got)
	}
	// The code was never taken, so a new second step takes it.
	tok = w.toSecondStep(t, "alice", tok)
	w.wantSignedIn(t, w.second(t, tok, w.totpCode(t, key), firefoxOnMac), alice.ID, auth.MethodPasswordTOTP,
		account.ScopeFull)
}

// TestSecondStepExpires: the second step lives 5 minutes from the right
// password; past that, a code sends the browser back to its password.
func TestSecondStepExpires(t *testing.T) {
	t.Parallel()
	inBubble(t, func(t *testing.T, s *store.Store) {
		w := newSignInWorldOn(t, s, time.Now, newCheapVerifier(t))
		alice, key, _ := w.alice(t)
		tok := w.toSecondStep(t, "alice", auth.Token{})
		time.Sleep(app.SecondStepLifetime - time.Millisecond)
		if r := w.second(t, tok, w.wrongCode(t), firefoxOnMac); !sameResult(r, &app.WrongCode{Left: 4}) {
			t.Errorf("a millisecond before 5 minutes, a wrong code = %#v, want *app.WrongCode{Left: 4}", r)
		}
		time.Sleep(time.Millisecond)
		if r := w.second(t, tok, w.totpCode(t, key), firefoxOnMac); !sameResult(r, &app.StartOver{}) {
			t.Errorf("at 5 minutes, the right code = %#v, want *app.StartOver", r)
		}
		if n := w.sessionsOf(t, alice.ID); n != 0 {
			t.Errorf("%d sessions, want none", n)
		}
	})
}

// TestDoubleSubmitSecondStep: the same right code, sent twice at once on
// one flow, as a double click sends it, signs one session in; the other
// submit finds the step done, and counts no failure.
func TestDoubleSubmitSecondStep(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		code func(w *signInWorld, t *testing.T, key auth.TOTPKey, codes []auth.RecoveryCode) app.SecondCode
	}{
		{"a TOTP code", func(w *signInWorld, t *testing.T, key auth.TOTPKey, _ []auth.RecoveryCode) app.SecondCode {
			return w.totpCode(t, key)
		}},
		{"a recovery code", func(_ *signInWorld, _ *testing.T, _ auth.TOTPKey, codes []auth.RecoveryCode) app.SecondCode {
			return &app.RecoveryCode{Code: codes[0]}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newSignInWorld(t)
			alice, key, codes := w.alice(t)
			tok := w.toSecondStep(t, "alice", auth.Token{})
			code := tc.code(w, t, key, codes)
			var mu sync.Mutex
			var results []app.Result
			together(t, 2, func() {
				r, err := w.signIn.SecondFactor(t.Context(), app.CodeAttempt{Flow: tok, Code: code, Agent: firefoxOnMac})
				if err != nil {
					t.Errorf("SecondFactor: %v", err)
				}
				mu.Lock()
				defer mu.Unlock()
				results = append(results, r)
			})
			var signedIn, done int
			for _, r := range results {
				if _, ok := r.(*app.SignedIn); ok {
					signedIn++
				} else if sameResult(r, &app.AlreadyDone{}) {
					done++
				} else {
					t.Errorf("a submit = %#v, want *app.SignedIn or *app.AlreadyDone", r)
				}
			}
			if signedIn != 1 || done != 1 {
				t.Errorf("%d signed in and %d found the step done, want 1 and 1", signedIn, done)
			}
			// A third submit, after both, finds it done too.
			if r := w.second(t, tok, code, firefoxOnMac); !sameResult(r, &app.AlreadyDone{}) {
				t.Errorf("a third submit = %#v, want *app.AlreadyDone", r)
			}
			if f := w.flowOf(t, tok); !f.Spent || f.Attempts != 0 {
				t.Errorf("the flow: spent %t, %d attempts; want spent, no failure counted", f.Spent, f.Attempts)
			}
			if n := w.sessionsOf(t, alice.ID); n != 1 {
				t.Errorf("%d sessions, want one", n)
			}
			signIns := 0
			for _, e := range w.loggedOf(t, alice.ID) {
				if e.kind == "signed-in" {
					signIns++
				}
			}
			if signIns != 1 {
				t.Errorf("%d sign-ins recorded, want one", signIns)
			}
		})
	}
}

// TestStaleFlowStartsOver: a code posted on a second step that a newer
// one has replaced, as a second tab's password step does, sends that
// browser back to its password, counts no failure, and takes no code.
func TestStaleFlowStartsOver(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	alice, key, _ := w.alice(t)
	stale := w.toSecondStep(t, "alice", auth.Token{})
	fresh := w.toSecondStep(t, "alice", stale)
	if r := w.second(t, stale, w.totpCode(t, key), firefoxOnMac); !sameResult(r, &app.StartOver{}) {
		t.Errorf("the right code on the replaced step = %#v, want *app.StartOver", r)
	}
	if f := w.flowOf(t, fresh); f.Spent || f.Attempts != 0 {
		t.Errorf("the newer step: spent %t, %d attempts; want neither", f.Spent, f.Attempts)
	}
	if n := w.sessionsOf(t, alice.ID); n != 0 {
		t.Errorf("%d sessions, want none", n)
	}
	// The code was not taken: the newer step takes it.
	w.wantSignedIn(t, w.second(t, fresh, w.totpCode(t, key), firefoxOnMac), alice.ID, auth.MethodPasswordTOTP,
		account.ScopeFull)
	// No token, or one that names no flow, is no step to go on with.
	for name, tok := range map[string]auth.Token{"no token": {}, "a token of no flow": randomToken(t)} {
		if r := w.second(t, tok, w.totpCode(t, key), firefoxOnMac); !sameResult(r, &app.StartOver{}) {
			t.Errorf("%s = %#v, want *app.StartOver", name, r)
		}
	}
}

// TestPendingDisabledAfterAllFactors: an account waiting for its
// application, or turned off, gets exactly what a wrong password gets at
// the password, and at the second step exactly what a wrong code gets,
// its right codes included: the try counted on the step and a failure on
// its name, down to the answer that says to start again. No code of its
// is checked, so none is taken: its TOTP step and its recovery codes stay
// as they were, nothing is recorded, and its codes work once it is turned
// on again. Until then it gets no session.
func TestPendingDisabledAfterAllFactors(t *testing.T) {
	t.Parallel()
	for _, state := range []account.State{account.StatePending, account.StateDisabled} {
		t.Run(state.String(), func(t *testing.T) {
			w := newSignInWorld(t)
			a := w.account(t, "penny", account.RoleUser, state)
			w.password(t, a.ID, alicePhrase)
			key := w.totp(t, a.ID)
			codes := w.recoveryCodes(t, a.ID)
			_, lastBefore := totpRow(t, w.s, a.ID)
			// counted fails the test unless r is want, with one more failure
			// on the name than before, as a wrong password or code counts.
			counted := func(what string, r, want app.Result, name string, before int) {
				t.Helper()
				if !sameResult(r, want) {
					t.Errorf("%s = %#v, want %#v", what, r, want)
				}
				if n := w.failuresOf(t, name).Count; n != before+1 {
					t.Errorf("%s: the name holds %d failures, want %d: one more, as a wrong one counts", what, n, before+1)
				}
			}

			before := w.failuresOf(t, "penny").Count
			counted("a wrong password", w.attempt(t, attemptOf("penny", alicePhrase+"!", firefoxOnMac)),
				&app.WrongCredentials{}, "penny", before)

			// Every code is a wrong one, the right ones as a wrong one: each
			// counts down the step's tries, and the fifth starts again.
			tok := w.toSecondStep(t, "penny", auth.Token{})
			for i, code := range []app.SecondCode{
				w.totpCode(t, key), &app.RecoveryCode{Code: codes[0]}, w.wrongCode(t), w.totpCode(t, key),
				&app.RecoveryCode{Code: codes[1]},
			} {
				var want app.Result = &app.WrongCode{Left: app.SecondStepTries - 1 - i}
				if i == app.SecondStepTries-1 {
					want = &app.StartOver{}
				}
				before := w.failuresOf(t, "penny").Count
				counted(fmt.Sprintf("code %d, a %T", i+1, code), w.second(t, tok, code, safariOnIOS), want, "penny", before)
			}
			if f := w.flowOf(t, tok); f.Attempts != app.SecondStepTries {
				t.Errorf("the flow holds %d attempts, want %d, one a code", f.Attempts, app.SecondStepTries)
			}
			// Nothing of the codes was taken, and nothing was recorded but
			// the notice that a password came without its code, which an
			// active account's tries running out raise too.
			if _, last := totpRow(t, w.s, a.ID); last == nil || lastBefore == nil || *last != *lastBefore {
				t.Errorf("totp_last_step changed from %s to %s, want it as it was: no code was taken", stepIn(lastBefore),
					stepIn(last))
			}
			if n := left(t, w.creds, a.ID); n != len(codes) {
				t.Errorf("%d recovery codes left, want all %d: none was spent", n, len(codes))
			}
			if got := w.loggedOf(t, a.ID); len(got) != 0 {
				t.Errorf("the security log: %v, want nothing", got)
			}
			if got := w.noticesOf(t, a.ID); !slices.Equal(got, []string{"second-step-failed"}) {
				t.Errorf("notices %v, want [second-step-failed]", got)
			}
			if n := w.sessionsOf(t, a.ID); n != 0 {
				t.Errorf("%d sessions, want none", n)
			}

			// Turned on, the account signs in with those codes; first past
			// the wait its failures earned.
			exec(t, w.s, `UPDATE users SET state = 'active' WHERE id = ?`, a.ID)
			w.clock.set(w.now().Add(time.Minute))
			tok = w.toSecondStep(t, "penny", tok)
			w.wantSignedIn(t, w.second(t, tok, &app.RecoveryCode{Code: codes[0]}, safariOnIOS), a.ID,
				auth.MethodPasswordRecovery, account.ScopeRecover)
			tok = w.toSecondStep(t, "penny", tok)
			w.wantSignedIn(t, w.second(t, tok, w.totpCode(t, key), safariOnIOS), a.ID, auth.MethodPasswordTOTP,
				account.ScopeFull)

			// An account with no second factor gets the same as a wrong
			// password at the password.
			b := w.account(t, "pete", account.RoleUser, state)
			w.password(t, b.ID, alicePhrase)
			before = w.failuresOf(t, "pete").Count
			counted("a password alone", w.attempt(t, attemptOf("pete", alicePhrase, firefoxOnMac)), &app.WrongCredentials{},
				"pete", before)
			counted("a wrong password alone", w.attempt(t, attemptOf("pete", "not pete's own phrase", firefoxOnMac)),
				&app.WrongCredentials{}, "pete", before+1)
			if n := w.sessionsOf(t, b.ID); n != 0 {
				t.Errorf("%d sessions of pete, want none", n)
			}
			if got := w.loggedOf(t, b.ID); len(got) != 0 {
				t.Errorf("pete's security log: %v, want nothing", got)
			}
		})
	}
}

// stepIn returns the step that a totp_last_step column holds, or NULL.
func stepIn(last *int64) string {
	if last == nil {
		return "NULL"
	}
	return strconv.FormatInt(*last, 10)
}

// TestSignInEndsTheOldSession: a sign-in ends the session the request
// came with, whoever's it is, in the transaction that starts the new one:
// when that session cannot be ended, nothing of the sign-in is kept, and
// the code is not taken. With no session, nothing is ended.
func TestSignInEndsTheOldSession(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	alice, key, _ := w.alice(t)
	bob := w.account(t, "bob", account.RoleUser, account.StateActive)
	loadedOf := func(c http.Cookie) app.Session {
		t.Helper()
		sess, live, err := w.sessions.Load(t.Context(), token(t, c.Value))
		if err != nil || !live {
			t.Fatalf("Load = %t, %v; want the session", live, err)
		}
		return sess
	}

	// Bob's session, in the browser alice signs in from.
	old := loadedOf(renew(t, w.sessions, bob.ID))
	tok := w.toSecondStep(t, "alice", auth.Token{})
	w.wantSignedIn(t, w.secondWith(t, app.CodeAttempt{Flow: tok, Code: w.totpCode(t, key), Session: old}),
		alice.ID, auth.MethodPasswordTOTP, account.ScopeFull)
	if n := w.sessionsOf(t, bob.ID); n != 0 {
		t.Errorf("bob has %d sessions after alice signed in from his browser, want none", n)
	}

	// A password alone, which signs in to enrol a second factor, ends it
	// too.
	carol := w.account(t, "carol", account.RoleUser, account.StateActive)
	w.password(t, carol.ID, alicePhrase)
	old = loadedOf(renew(t, w.sessions, bob.ID))
	a := attemptOf("carol", alicePhrase, firefoxOnMac)
	a.Session = old
	w.wantSignedIn(t, w.attempt(t, a), carol.ID, auth.MethodPassword, account.ScopeEnrol)
	if n := w.sessionsOf(t, bob.ID); n != 0 {
		t.Errorf("bob has %d sessions after carol signed in from his browser, want none", n)
	}

	// No session: nothing else is ended.
	before := countSessions(t, w.s)
	w.wantSignedIn(t, w.attempt(t, attemptOf("carol", alicePhrase, firefoxOnMac)), carol.ID, auth.MethodPassword,
		account.ScopeEnrol)
	if n := countSessions(t, w.s); n != before+1 {
		t.Errorf("%d sessions after a sign-in with none, want one more than %d", n, before)
	}

	// A session the database refuses to end keeps the whole sign-in out.
	old = loadedOf(renew(t, w.sessions, bob.ID))
	exec(t, w.s, fmt.Sprintf(`CREATE TRIGGER keep_bob BEFORE DELETE ON sessions WHEN OLD.user_id = %d
		BEGIN SELECT RAISE(ABORT, 'bob keeps his session'); END`, bob.ID))
	tok = w.toSecondStep(t, "alice", auth.Token{})
	sessionsBefore, logBefore := w.sessionsOf(t, alice.ID), len(w.loggedOf(t, alice.ID))
	_, lastBefore := totpRow(t, w.s, alice.ID)
	// A right code: the next step's, once the clock is in it, as the code
	// of the step before it is taken.
	w.clock.set(w.now().Add(30 * time.Second))
	right := &app.TOTPCode{Code: codeAt(t, key, w.now())}
	if r, err := w.signIn.SecondFactor(t.Context(), app.CodeAttempt{Flow: tok, Code: right, Session: old}); err == nil {
		t.Fatalf("SecondFactor with a session the database cannot end = %#v, nil; want an error", r)
	}
	if n := w.sessionsOf(t, alice.ID); n != sessionsBefore {
		t.Errorf("alice has %d sessions after the failed sign-in, want %d", n, sessionsBefore)
	}
	if n := len(w.loggedOf(t, alice.ID)); n != logBefore {
		t.Errorf("alice's security log has %d events after the failed sign-in, want %d", n, logBefore)
	}
	if _, last := totpRow(t, w.s, alice.ID); last == nil || lastBefore == nil || *last != *lastBefore {
		t.Errorf("totp_last_step = %v after the failed sign-in, want it unchanged, %v", last, lastBefore)
	}
	if f := w.flowOf(t, tok); f.Spent || f.Attempts != 0 {
		t.Errorf("the flow after the failed sign-in: spent %t, %d attempts; want neither", f.Spent, f.Attempts)
	}
}

// TestSignInTrimsUsernameNotPassword: the username is read with the space
// around it dropped, in any case, as a person may type it; the password
// is taken exactly as it was typed.
func TestSignInTrimsUsernameNotPassword(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	alice := w.account(t, "alice", account.RoleUser, account.StateActive)
	const spaced = alicePhrase + " "
	w.password(t, alice.ID, spaced)
	for _, name := range []string{" Alice ", "\tALICE\n", "alice"} {
		r := w.attempt(t, attemptOf(name, spaced, firefoxOnMac))
		w.wantSignedIn(t, r, alice.ID, auth.MethodPassword, account.ScopeEnrol)
	}
	for name, a := range map[string]app.PasswordAttempt{
		"the password without its space":   attemptOf("alice", alicePhrase, firefoxOnMac),
		"the password with a space before": attemptOf("alice", " "+spaced, firefoxOnMac),
		"a space inside the name":          attemptOf("al ice", spaced, firefoxOnMac),
	} {
		if r := w.attempt(t, a); !sameResult(r, &app.WrongCredentials{}) {
			t.Errorf("%s = %#v, want *app.WrongCredentials", name, r)
		}
	}
}

// TestSecondStepAfterProvider: after the OIDC provider, the second step
// takes a TOTP code, which signs the session in with the provider and a
// code, and never a recovery code, which is counted as a wrong code and
// not spent.
func TestSecondStepAfterProvider(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	alice, key, codes := w.alice(t)
	start := func() auth.Token {
		c, err := w.flows.Start(t.Context(), auth.Token{}, app.FlowSecondStep, app.ForUser(alice.ID), firefoxOnMac,
			&app.SecondStepState{First: app.FirstProvider})
		if err != nil {
			t.Fatal(err)
		}
		return token(t, c.Value)
	}
	tok := start()
	if r := w.second(t, tok, &app.RecoveryCode{Code: codes[0]}, firefoxOnMac); !sameResult(r, &app.WrongCode{Left: 4}) {
		t.Errorf("a recovery code after the provider = %#v, want *app.WrongCode{Left: 4}", r)
	}
	if n := left(t, w.creds, alice.ID); n != len(codes) {
		t.Errorf("%d recovery codes left, want all %d", n, len(codes))
	}
	w.wantSignedIn(t, w.second(t, tok, w.totpCode(t, key), firefoxOnMac), alice.ID, auth.MethodProviderTOTP,
		account.ScopeFull)
}

// TestSecondFactorRefusesNoCode: a code of no variant is a bug, and an
// error, never a wrong code.
func TestSecondFactorRefusesNoCode(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	w.alice(t)
	tok := w.toSecondStep(t, "alice", auth.Token{})
	for name, code := range map[string]app.SecondCode{
		"no code":                nil,
		"a nil TOTP code":        (*app.TOTPCode)(nil),
		"a nil recovery code":    (*app.RecoveryCode)(nil),
		"the zero TOTP code":     &app.TOTPCode{},
		"the zero recovery code": &app.RecoveryCode{},
	} {
		r, err := w.signIn.SecondFactor(t.Context(), app.CodeAttempt{Flow: tok, Code: code, Agent: firefoxOnMac})
		if name == "the zero TOTP code" || name == "the zero recovery code" {
			// The zero code is no one's code: a wrong one.
			if err != nil || r == nil {
				t.Errorf("%s: SecondFactor = %#v, %v; want a wrong code", name, r, err)
			}
			continue
		}
		if err == nil || r != nil {
			t.Errorf("%s: SecondFactor = %#v, %v; want nil and an error", name, r, err)
		}
	}
	if f := w.flowOf(t, tok); f.Spent || f.Attempts != 2 {
		t.Errorf("the flow: spent %t, %d attempts; want unspent, the two zero codes counted", f.Spent, f.Attempts)
	}
}

// TestNewSignInRefuses: a sign-in without one of its use cases, or with
// one its constructor did not make, is refused, each such field named.
func TestNewSignInRefuses(t *testing.T) {
	t.Parallel()
	fields := []string{"Store", "Accounts", "Credentials", "Flows", "Sessions", "Log", "Throttle", "Hasher", "Logger"}
	if s, err := app.NewSignIn(app.SignInDeps{}); err == nil || s != nil {
		t.Errorf("NewSignIn(SignInDeps{}) = %v, %v; want nil and an error", s, err)
	} else {
		for _, f := range fields {
			if !strings.Contains(err.Error(), "SignInDeps."+f+":") {
				t.Errorf("the error %q does not name SignInDeps.%s", err, f)
			}
		}
	}
	w := newSignInWorld(t)
	for f, change := range map[string]func(*app.SignInDeps){
		"Store":       func(d *app.SignInDeps) { d.Store = &store.Store{} },
		"Accounts":    func(d *app.SignInDeps) { d.Accounts = &app.Accounts{} },
		"Credentials": func(d *app.SignInDeps) { d.Credentials = &app.Credentials{} },
		"Flows":       func(d *app.SignInDeps) { d.Flows = &app.Flows{} },
		"Sessions":    func(d *app.SignInDeps) { d.Sessions = &app.Sessions{} },
		"Log":         func(d *app.SignInDeps) { d.Log = &app.SecurityLog{} },
		"Throttle":    func(d *app.SignInDeps) { d.Throttle = &app.Throttle{} },
		"Hasher":      func(d *app.SignInDeps) { d.Hasher = nil },
		"Logger":      func(d *app.SignInDeps) { d.Logger = nil },
	} {
		d := w.deps()
		change(&d)
		s, err := app.NewSignIn(d)
		if err == nil || s != nil {
			t.Errorf("NewSignIn without its %s = %v, %v; want nil and an error", f, s, err)
			continue
		}
		for _, other := range fields {
			if named := strings.Contains(err.Error(), "SignInDeps."+other+":"); named != (other == f) {
				t.Errorf("without its %s: the error %q names SignInDeps.%s: %t", f, err, other, named)
			}
		}
	}
	var zero app.SignIn
	if _, err := zero.Password(t.Context(), app.PasswordAttempt{}); err == nil {
		t.Error("the zero SignIn's Password = nil error, want one")
	}
	if _, err := zero.SecondFactor(t.Context(), app.CodeAttempt{Code: &app.TOTPCode{}}); err == nil {
		t.Error("the zero SignIn's SecondFactor = nil error, want one")
	}
	if err := zero.Made(); err == nil {
		t.Error("the zero SignIn's Made = nil, want an error")
	}
}

// changingHasher hashes with inner, after it has run then, as a password
// changed while the sign-in that rehashes it hashes it again.
type changingHasher struct {
	hasher
	then func()
}

func (h changingHasher) Hash(ctx context.Context, p auth.Password) (auth.Hash, error) {
	h.then()
	return h.hasher.Hash(ctx, p)
}

// TestSignInRehashes: a right password whose hash was made with other
// params than today's is hashed again at the sign-in's first step, with
// today's, once the step has come to a session, a second step or a
// passkey to prove, and the new hash takes the old one's place: once, as
// the next sign-in has nothing to do. Here the hasher is the real Hasher,
// and the old hash is one made with cheapParams, under the same pepper.
func TestSignInRehashes(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	for _, tc := range []struct {
		name string
		set  func(w *signInWorld, id auth.UserID)
		want func(t *testing.T, r app.Result)
	}{
		{"a password alone", func(*signInWorld, auth.UserID) {}, func(t *testing.T, r app.Result) {
			if _, ok := r.(*app.SignedIn); !ok {
				t.Fatalf("Password = %T, want *app.SignedIn", r)
			}
		}},
		{"before a second step", func(w *signInWorld, id auth.UserID) { w.totp(t, id) }, func(t *testing.T, r app.Result) {
			if _, ok := r.(*app.NeedSecondFactor); !ok {
				t.Fatalf("Password = %T, want *app.NeedSecondFactor", r)
			}
		}},
		{"before a passkey", func(w *signInWorld, id auth.UserID) { w.passkey(t, id) }, func(t *testing.T, r app.Result) {
			if _, ok := r.(*app.NeedPasskey); !ok {
				t.Fatalf("Password = %T, want *app.NeedPasskey", r)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newStore(t)
			pepper := testPepper(t)
			h := newHasher(t, pepper)
			w := newSignInWorldOn(t, s, newFakeClock(at).now, h)
			alice := w.account(t, "alice", account.RoleUser, account.StateActive)
			p := password(t, alicePhrase)
			old, err := hashWithParams(p, pepper, cheapParams)
			if err != nil {
				t.Fatal(err)
			}
			if err := w.creds.SetPasswordHash(t.Context(), alice.ID, old); err != nil {
				t.Fatal(err)
			}
			tc.set(w, alice.ID)

			tc.want(t, w.attempt(t, attemptOf("alice", alicePhrase, firefoxOnMac)))
			rehashed := storedPassword(t, s, alice.ID)
			if rehashed == old.PHC() || !strings.HasPrefix(rehashed, "$argon2id$v=19$m=65536,t=3,p=4,pepper=1$") {
				t.Fatalf("after the sign-in, the stored hash is %s, want a new one with today's params",
					strings.SplitAfterN(rehashed, "$", 5)[3])
			}
			back, err := auth.ParseHash(rehashed)
			if err != nil {
				t.Fatalf("ParseHash(the new hash): %v", err)
			}
			if v, err := h.Verify(t.Context(), p, back); err != nil || v != (auth.Match{}) {
				t.Errorf("the new hash checks the password as %#v, %v; want a Match that needs nothing", v, err)
			}
			if n := w.verifier.hashes.Load(); n != 1 {
				t.Errorf("the sign-in hashed %d times, want once", n)
			}

			tc.want(t, w.attempt(t, attemptOf("alice", alicePhrase, firefoxOnMac)))
			if again := storedPassword(t, s, alice.ID); again != rehashed {
				t.Error("the next sign-in hashed the password again")
			}
			if n := w.verifier.hashes.Load(); n != 1 {
				t.Errorf("after the next sign-in, %d hashes, want the one", n)
			}
		})
	}
}

// TestSignInRehashesOnlyWhatItTakes: an attempt whose answer shows nothing
// of the password, a wrong password's, an account's that is not active,
// or a held-back one's, never hashes the password again, so that it costs
// what a wrong one does; and a rehash never replaces a password changed
// while it hashed.
func TestSignInRehashesOnlyWhatItTakes(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	s, _ := newStore(t)
	pepper := testPepper(t)
	var w *signInWorld
	var change func()
	w = newSignInWorldOn(t, s, newFakeClock(at).now, changingHasher{hasher: newHasher(t, pepper), then: func() {
		if change != nil {
			change()
		}
	}})
	p := password(t, alicePhrase)
	oldHash := func(t *testing.T, id auth.UserID) string {
		t.Helper()
		old, err := hashWithParams(p, pepper, cheapParams)
		if err != nil {
			t.Fatal(err)
		}
		if err := w.creds.SetPasswordHash(t.Context(), id, old); err != nil {
			t.Fatal(err)
		}
		return old.PHC()
	}
	wantUnchanged := func(t *testing.T, id auth.UserID, old, when string) {
		t.Helper()
		if storedPassword(t, s, id) != old {
			t.Errorf("%s: the stored hash changed", when)
		}
		if n := w.verifier.hashes.Load(); n != 0 {
			t.Errorf("%s: %d hashes, want none", when, n)
		}
	}

	alice := w.account(t, "alice", account.RoleUser, account.StateActive)
	old := oldHash(t, alice.ID)
	wantResult(t, "a wrong password", w.attempt(t, attemptOf("alice", alicePhrase+"!", firefoxOnMac)), &app.WrongCredentials{})
	wantUnchanged(t, alice.ID, old, "a wrong password")

	for _, st := range []account.State{account.StatePending, account.StateDisabled} {
		name := "pat-" + st.String()
		pat := w.account(t, name, account.RoleUser, st)
		old := oldHash(t, pat.ID)
		wantResult(t, name, w.attempt(t, attemptOf(name, alicePhrase, firefoxOnMac)), &app.WrongCredentials{})
		wantUnchanged(t, pat.ID, old, "the right password of a "+st.String()+" account")
	}

	held := w.account(t, "held", account.RoleUser, account.StateActive)
	old = oldHash(t, held.ID)
	w.setFailures(t, "held", 6)
	if r := w.attempt(t, attemptOf("held", alicePhrase, firefoxOnMac)); !isThrottled(r) {
		t.Fatalf("Password = %T, want *app.Throttled", r)
	}
	wantUnchanged(t, held.ID, old, "a held-back right password")

	// The password changes, as a reset sets a new one, while the sign-in
	// hashes the old one again: the new password stays.
	bob := w.account(t, "bob", account.RoleUser, account.StateActive)
	oldHash(t, bob.ID)
	changed := cheapHash(t, "a password set while bob signed in").PHC()
	change = func() { exec(t, s, `UPDATE users SET password_hash = ? WHERE id = ?`, changed, bob.ID) }
	if _, ok := w.attempt(t, attemptOf("bob", alicePhrase, firefoxOnMac)).(*app.SignedIn); !ok {
		t.Fatal("bob's right password did not sign in")
	}
	if got := storedPassword(t, s, bob.ID); got != changed {
		t.Errorf("the rehash replaced the password set meanwhile")
	}
}

// isThrottled reports whether r is *app.Throttled.
func isThrottled(r app.Result) bool {
	_, ok := r.(*app.Throttled)
	return ok
}

// TestSignInKeepsItsAnswerWhenTheRehashFails: a rehash that the database
// refuses to write changes nothing of the sign-in's answer, which is the
// session as ever. One warning is logged, naming the account by its
// public ID alone, and holding neither the password nor a hash; the old
// hash stays; and the next sign-in hashes the password again.
func TestSignInKeepsItsAnswerWhenTheRehashFails(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	s, _ := newStore(t)
	pepper := testPepper(t)
	w := newSignInWorldOn(t, s, newFakeClock(at).now, newHasher(t, pepper))
	alice := w.account(t, "alice", account.RoleUser, account.StateActive)
	p := password(t, alicePhrase)
	old, err := hashWithParams(p, pepper, cheapParams)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.creds.SetPasswordHash(t.Context(), alice.ID, old); err != nil {
		t.Fatal(err)
	}
	exec(t, s, `CREATE TRIGGER refuse_rehash BEFORE UPDATE OF password_hash ON users
		BEGIN SELECT RAISE(ABORT, 'the password hash is not to be replaced'); END`)

	r, err := w.signIn.Password(t.Context(), attemptOf("alice", alicePhrase, firefoxOnMac))
	if err != nil {
		t.Fatalf("Password with the rehash refused = %#v, %v; want the sign-in's answer and no error", r, err)
	}
	w.wantSignedIn(t, r, alice.ID, auth.MethodPassword, account.ScopeEnrol)
	if got := storedPassword(t, s, alice.ID); got != old.PHC() {
		t.Error("the stored hash changed, though its write was refused")
	}
	var records []map[string]any
	for line := range strings.Lines(w.logs.String()) {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("a log line that is not JSON: %q", line)
		}
		records = append(records, rec)
	}
	const said = "password not hashed again, so the account keeps its older hash until it next signs in"
	if len(records) != 1 || records[0]["level"] != "WARN" || records[0]["msg"] != said ||
		records[0]["account"] != alice.PublicID.String() {
		t.Errorf("logged %v; want one warning, %q, naming the account %s", records, said, alice.PublicID)
	}
	for _, secret := range []string{alicePhrase, old.PHC(), "$argon2id"} {
		if strings.Contains(w.logs.String(), secret) {
			t.Errorf("the log holds %q", secret)
		}
	}

	exec(t, s, `DROP TRIGGER refuse_rehash`)
	w.wantSignedIn(t, w.attempt(t, attemptOf("alice", alicePhrase, firefoxOnMac)), alice.ID, auth.MethodPassword,
		account.ScopeEnrol)
	if got := storedPassword(t, s, alice.ID); got == old.PHC() || !strings.HasPrefix(got, "$argon2id$v=19$m=65536,t=3,p=4,pepper=1$") {
		t.Error("the next sign-in did not hash the password again")
	}
	if n := strings.Count(w.logs.String(), "\n"); n != 1 {
		t.Errorf("%d log lines after the next sign-in, want the one warning", n)
	}
}
