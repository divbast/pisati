// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/crypto"
	"github.com/divbast/pisati/internal/store"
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

// verify is what SignInDeps.Verifier takes, as the tests name it.
type verify interface {
	Verify(ctx context.Context, p auth.Password, h auth.Hash) (auth.Verdict, error)
}

// countingVerifier is the tests' verifier: it verifies with inner, and
// counts every call.
type countingVerifier struct {
	inner verify
	calls atomic.Int64
}

func (v *countingVerifier) Verify(ctx context.Context, p auth.Password, h auth.Hash) (auth.Verdict, error) {
	v.calls.Add(1)
	return v.inner.Verify(ctx, p, h)
}

// cheapVerifier verifies as the Hasher does: a hash with the params it was
// made with, and the zero Hash, which stands for no account, against a
// decoy, here one made with cheapParams.
type cheapVerifier struct {
	decoy auth.Hash
}

func newCheapVerifier(t testing.TB) cheapVerifier {
	t.Helper()
	return cheapVerifier{decoy: cheapHash(t, "a decoy that no account has")}
}

func (v cheapVerifier) Verify(_ context.Context, p auth.Password, h auth.Hash) (auth.Verdict, error) {
	if h.String() == "" {
		auth.Verify(p, v.decoy)
		return auth.Mismatch{}, nil
	}
	return auth.Verify(p, h), nil
}

// cheapHash returns raw's hash, made with cheapParams.
func cheapHash(t testing.TB, raw string) auth.Hash {
	t.Helper()
	p, err := auth.ParsePassword(raw)
	if err != nil {
		t.Fatalf("ParsePassword: %v", err)
	}
	var salt auth.Salt
	if _, err := rand.Read(salt[:]); err != nil {
		t.Fatal(err)
	}
	h, err := auth.HashPassword(p, salt, cheapParams)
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
	settings *app.Settings
	creds    *app.Credentials
	flows    *app.Flows
	keys     *crypto.Keyring
	throttle *app.Throttle
	verifier *countingVerifier
	signIn   *app.SignIn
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
func newSignInWorldOn(t *testing.T, s *store.Store, now func() time.Time, inner verify) *signInWorld {
	t.Helper()
	k, _ := newKeyring(t, s)
	w := &signInWorld{s: s, now: now, keys: k, verifier: &countingVerifier{inner: inner}}
	w.sessions = newSessions(t, s, now, httpsBase)
	var err error
	if w.log, err = app.NewSecurityLog(s, now, rand.Reader); err != nil {
		t.Fatalf("NewSecurityLog: %v", err)
	}
	if w.accounts, err = app.NewAccounts(app.AccountsDeps{
		Store: s, Sessions: w.sessions, Log: w.log, Clock: now, Rand: rand.Reader,
	}); err != nil {
		t.Fatalf("NewAccounts: %v", err)
	}
	if w.settings, err = app.NewSettings(s); err != nil {
		t.Fatalf("NewSettings: %v", err)
	}
	w.creds = newCredentials(t, s, k, now)
	w.flows = newFlows(t, s, k, now, httpsBase)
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
		Settings: w.settings, Throttle: w.throttle, Verifier: w.verifier,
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
	exec(t, w.s, `INSERT INTO passkeys (public_id, user_id, credential_id, credential, name, created_at)
		VALUES (?, ?, ?, x'00', 'Passkey', ?)`, public.String(), id, b, ms(w.now()))
}

// rule sets the site's MFA rule.
func (w *signInWorld) rule(t *testing.T, rule account.MFARule) {
	t.Helper()
	if _, err := w.settings.Change(t.Context(), func(s *account.Settings) error {
		s.MFA = rule
		return nil
	}); err != nil {
		t.Fatalf("set the MFA rule to %s: %v", rule, err)
	}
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
	if in.Session.Name != "__Host-pisati" || in.Session.MaxAge != thirtyDays {
		t.Errorf("the session cookie is %s with Max-Age %d, want __Host-pisati with %d", in.Session.Name,
			in.Session.MaxAge, thirtyDays)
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
	s, _ := newStore(t)
	h := newHasher(t)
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
	// second factor, so the required rule gives her a session that may
	// only enrol one.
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
	w := newSignInWorld(t)
	alice, _, _ := w.alice(t)
	r := w.attempt(t, attemptOf("alice", alicePhrase, firefoxOnMac))
	need, ok := r.(*app.NeedSecondFactor)
	if !ok {
		t.Fatalf("Password = %T, want *app.NeedSecondFactor", r)
	}
	c := need.Flow
	if c.Name != "__Host-pisati-flow" || c.MaxAge != int(app.SecondStepLifetime/time.Second) || !c.HttpOnly ||
		!c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" {
		t.Errorf("the flow cookie is %s, want __Host-pisati-flow, Max-Age 300, HttpOnly, Secure, SameSite=Lax, Path=/", c.String())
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

// TestPasswordAlone: the right password signs a session in at once when
// the account has no TOTP key and the rule lets it, or asks for no
// passkey: with the scope that account.Scope gives a password alone,
// which honours PasswordAlone. An account with a passkey, whose rule does
// not let a password alone through, is asked for its passkey, and gets
// no session.
func TestPasswordAlone(t *testing.T) {
	for _, tc := range []struct {
		name    string
		role    account.Role
		rule    account.MFARule
		passkey bool
		// scope is the session's, or none when a passkey is asked for.
		scope account.Scope
	}{
		{"a user, relaxed", account.RoleUser, account.MFARelaxed, false, account.ScopeFull},
		{"a trusted user, relaxed", account.RoleTrusted, account.MFARelaxed, false, account.ScopeFull},
		{"a user, required", account.RoleUser, account.MFARequired, false, account.ScopeEnrol},
		{"an admin, relaxed", account.RoleAdmin, account.MFARelaxed, false, account.ScopeEnrol},
		{"a user with a passkey, relaxed", account.RoleUser, account.MFARelaxed, true, account.ScopeFull},
		{"a user with a passkey, required", account.RoleUser, account.MFARequired, true, 0},
		{"an admin with a passkey, relaxed", account.RoleAdmin, account.MFARelaxed, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newSignInWorld(t)
			w.rule(t, tc.rule)
			a := w.account(t, "bob", tc.role, account.StateActive)
			w.password(t, a.ID, alicePhrase)
			if tc.passkey {
				w.passkey(t, a.ID)
			}
			r := w.attempt(t, attemptOf("bob", alicePhrase, safariOnIOS))
			if tc.scope == 0 {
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
			w.wantSignedIn(t, r, a.ID, auth.MethodPassword, tc.scope)
			want := []logged{{"signed-in", "password", "safari", "ios", "account"}}
			if got := w.loggedOf(t, a.ID); !slices.Equal(got, want) {
				t.Errorf("the security log: %v, want %v", got, want)
			}
		})
	}
}

// TestSecondStepTOTP: the right TOTP code signs the session in, with a
// password and a code, and records it with the browser it came from.
func TestSecondStepTOTP(t *testing.T) {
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
	case *app.NeedSecondFactor, *app.SignedIn:
		// Each holds a cookie of its own, which no test can want.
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
	case *app.Waiting:
		_, ok := got.(*app.Waiting)
		return ok
	case *app.Disabled:
		_, ok := got.(*app.Disabled)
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
// application, or turned off, is told so only once every factor its rule
// asks for is right, and gets no session. The right code it gives is
// taken all the same, so that no one who watched it typed can replay it:
// a TOTP code's step is recorded, a recovery code is spent, with its event
// and its notice, and the step is done. No sign-in is recorded, as none
// happened.
func TestPendingDisabledAfterAllFactors(t *testing.T) {
	for _, tc := range []struct {
		state account.State
		want  app.Result
	}{
		{account.StatePending, &app.Waiting{}},
		{account.StateDisabled, &app.Disabled{}},
	} {
		t.Run(tc.state.String(), func(t *testing.T) {
			w := newSignInWorld(t)
			a := w.account(t, "penny", account.RoleUser, tc.state)
			w.password(t, a.ID, alicePhrase)
			key := w.totp(t, a.ID)
			codes := w.recoveryCodes(t, a.ID)

			r := w.attempt(t, attemptOf("penny", alicePhrase+"!", firefoxOnMac))
			if !sameResult(r, &app.WrongCredentials{}) {
				t.Errorf("a wrong password = %#v, want *app.WrongCredentials", r)
			}

			// The right TOTP code: the account's state, and the code taken.
			tok := w.toSecondStep(t, "penny", auth.Token{})
			if r := w.second(t, tok, w.wrongCode(t), firefoxOnMac); !sameResult(r, &app.WrongCode{Left: 4}) {
				t.Errorf("a wrong code = %#v, want *app.WrongCode{Left: 4}", r)
			}
			totp := w.totpCode(t, key)
			if r := w.second(t, tok, totp, firefoxOnMac); !sameResult(r, tc.want) {
				t.Errorf("the right TOTP code = %#v, want %#v", r, tc.want)
			}
			if _, last := totpRow(t, w.s, a.ID); last == nil || *last != int64(auth.StepOf(w.now())) {
				t.Errorf("totp_last_step = %v, want the code's step, %d", last, auth.StepOf(w.now()))
			}
			if f := w.flowOf(t, tok); !f.Spent || f.Attempts != 1 {
				t.Errorf("the flow: spent %t, %d attempts; want spent, the one wrong code counted", f.Spent, f.Attempts)
			}
			// Replayed on a new second step, the code is a wrong one.
			tok = w.toSecondStep(t, "penny", tok)
			if r := w.second(t, tok, totp, firefoxOnMac); !sameResult(r, &app.WrongCode{Left: 4}) {
				t.Errorf("the TOTP code replayed = %#v, want *app.WrongCode{Left: 4}", r)
			}

			// A recovery code: the account's state, and the code spent.
			tok = w.toSecondStep(t, "penny", tok)
			recovery := &app.RecoveryCode{Code: codes[0]}
			if r := w.second(t, tok, recovery, safariOnIOS); !sameResult(r, tc.want) {
				t.Errorf("a recovery code = %#v, want %#v", r, tc.want)
			}
			if n := left(t, w.creds, a.ID); n != len(codes)-1 {
				t.Errorf("%d recovery codes left, want one fewer than %d", n, len(codes))
			}
			tok = w.toSecondStep(t, "penny", tok)
			if r := w.second(t, tok, recovery, safariOnIOS); !sameResult(r, &app.WrongCode{Left: 4}) {
				t.Errorf("the recovery code replayed = %#v, want *app.WrongCode{Left: 4}", r)
			}
			want := []logged{{"recovery-code-used", "", "safari", "ios", "account"}}
			if got := w.loggedOf(t, a.ID); !slices.Equal(got, want) {
				t.Errorf("the security log: %v, want %v, and no sign-in", got, want)
			}
			if got := w.noticesOf(t, a.ID); !slices.Equal(got, []string{"recovery"}) {
				t.Errorf("notices %v, want [recovery]", got)
			}
			if n := w.sessionsOf(t, a.ID); n != 0 {
				t.Errorf("%d sessions, want none", n)
			}

			// An account a password alone signs in is told at the password.
			w.rule(t, account.MFARelaxed)
			b := w.account(t, "pete", account.RoleUser, tc.state)
			w.password(t, b.ID, alicePhrase)
			if r := w.attempt(t, attemptOf("pete", alicePhrase, firefoxOnMac)); !sameResult(r, tc.want) {
				t.Errorf("a password alone = %#v, want %#v", r, tc.want)
			}
			if r := w.attempt(t, attemptOf("pete", "not pete's own phrase", firefoxOnMac)); !sameResult(r, &app.WrongCredentials{}) {
				t.Errorf("a wrong password alone = %#v, want *app.WrongCredentials", r)
			}
			if n := w.sessionsOf(t, b.ID); n != 0 {
				t.Errorf("%d sessions of pete, want none", n)
			}
			if got := w.loggedOf(t, b.ID); len(got) != 0 {
				t.Errorf("pete's security log: %v, want nothing", got)
			}
		})
	}
}

// TestSignInEndsTheOldSession: a sign-in ends the session the request
// came with, whoever's it is, in the transaction that starts the new one:
// when that session cannot be ended, nothing of the sign-in is kept, and
// the code is not taken. With no session, nothing is ended.
func TestSignInEndsTheOldSession(t *testing.T) {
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

	// A password alone ends it too.
	w.rule(t, account.MFARelaxed)
	carol := w.account(t, "carol", account.RoleUser, account.StateActive)
	w.password(t, carol.ID, alicePhrase)
	old = loadedOf(renew(t, w.sessions, bob.ID))
	a := attemptOf("carol", alicePhrase, firefoxOnMac)
	a.Session = old
	w.wantSignedIn(t, w.attempt(t, a), carol.ID, auth.MethodPassword, account.ScopeFull)
	if n := w.sessionsOf(t, bob.ID); n != 0 {
		t.Errorf("bob has %d sessions after carol signed in from his browser, want none", n)
	}

	// No session: nothing else is ended.
	before := countSessions(t, w.s)
	w.wantSignedIn(t, w.attempt(t, attemptOf("carol", alicePhrase, firefoxOnMac)), carol.ID, auth.MethodPassword,
		account.ScopeFull)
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
	// The next step's code, as the code of now's is taken: a right one.
	right := &app.TOTPCode{Code: codeAt(t, key, w.now().Add(30*time.Second))}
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
	w := newSignInWorld(t)
	w.rule(t, account.MFARelaxed)
	alice := w.account(t, "alice", account.RoleUser, account.StateActive)
	const spaced = alicePhrase + " "
	w.password(t, alice.ID, spaced)
	for _, name := range []string{" Alice ", "\tALICE\n", "alice"} {
		r := w.attempt(t, attemptOf(name, spaced, firefoxOnMac))
		w.wantSignedIn(t, r, alice.ID, auth.MethodPassword, account.ScopeFull)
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
	w := newSignInWorld(t)
	alice, key, codes := w.alice(t)
	start := func() auth.Token {
		c, err := w.flows.Start(t.Context(), auth.Token{}, app.FlowSecondStep, app.ForUser(alice.ID),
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
	fields := []string{"Store", "Accounts", "Credentials", "Flows", "Sessions", "Log", "Settings", "Throttle", "Verifier"}
	if s, err := app.NewSignIn(app.SignInDeps{}); err == nil || s != nil {
		t.Errorf("NewSignIn(SignInDeps{}) = %v, %v; want nil and an error", s, err)
	} else {
		for _, f := range fields {
			if !strings.Contains(err.Error(), "SignInDeps."+f) {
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
		"Settings":    func(d *app.SignInDeps) { d.Settings = &app.Settings{} },
		"Throttle":    func(d *app.SignInDeps) { d.Throttle = &app.Throttle{} },
		"Verifier":    func(d *app.SignInDeps) { d.Verifier = nil },
	} {
		d := w.deps()
		change(&d)
		s, err := app.NewSignIn(d)
		if err == nil || s != nil {
			t.Errorf("NewSignIn without its %s = %v, %v; want nil and an error", f, s, err)
			continue
		}
		for _, other := range fields {
			if named := strings.Contains(err.Error(), "SignInDeps."+other); named != (other == f) {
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
