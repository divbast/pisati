// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/passkeytest"
)

// passkeyWorld is a manage world with the passkeys its sessions use, and
// an authenticator in the browser that runs their ceremonies, on a page
// of https://blog.example.
type passkeyWorld struct {
	*manageWorld
	passkeys *app.Passkeys
	authn    *passkeytest.Authenticator
}

// newPasskeyWorld returns a passkey world on a new store, its clock a
// fake one at the time at.
func newPasskeyWorld(t *testing.T) *passkeyWorld {
	t.Helper()
	return newPasskeyWorldWays(t, testWays(t))
}

// newPasskeyWorldWays returns a passkey world as newPasskeyWorld does, of
// a site that lets an account sign in as ways says.
func newPasskeyWorldWays(t *testing.T, ways app.SignInWays) *passkeyWorld {
	t.Helper()
	w := &passkeyWorld{
		manageWorld: newManageWorldWays(t, newCheapVerifier(t), ways), authn: passkeytest.New(httpsBase, rand.Reader),
	}
	var err error
	if w.passkeys, err = app.NewPasskeys(w.passkeyDeps(t, httpsBase)); err != nil {
		t.Fatalf("NewPasskeys: %v", err)
	}
	return w
}

// passkeyDeps returns what the world's Passkeys are made from, for a site
// at base.
func (w *passkeyWorld) passkeyDeps(t *testing.T, base string) app.PasskeyDeps {
	t.Helper()
	return app.PasskeyDeps{
		Store: w.s, Credentials: w.creds, Flows: w.flows, Sessions: w.sessions, Log: w.log, Throttle: w.throttle,
		SignIn: w.signIn, Base: baseURL(t, base), Clock: w.now, Rand: rand.Reader, Ways: w.ways,
	}
}

// give gives the account user a passkey, made by the world's
// authenticator, and returns its public ID.
func (w *passkeyWorld) give(t *testing.T, user auth.UserID) account.PublicID {
	t.Helper()
	id, err := w.passkeys.GivePasskey(t.Context(), user, w.authn, "Laptop")
	if err != nil {
		t.Fatalf("GivePasskey: %v", err)
	}
	return id
}

// passkeyOnly makes the active user name, whose one way to sign in is a
// passkey, set up, and returns it.
func (w *passkeyWorld) passkeyOnly(t *testing.T, name string) account.Account {
	t.Helper()
	a := w.account(t, name, account.RoleUser, account.StateActive)
	w.give(t, a.ID)
	return a
}

// options fails the test on err and returns opts.
func options(t *testing.T, opts json.RawMessage, err error) []byte {
	t.Helper()
	if err != nil {
		t.Fatalf("the ceremony's options: %v", err)
	}
	return opts
}

// get signs an assertion for opts with the authenticator's newest passkey
// that they allow, as ans says.
func (w *passkeyWorld) get(t *testing.T, opts []byte, ans passkeytest.Answer) []byte {
	t.Helper()
	resp, err := w.authn.Get(opts, nil, ans)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	return resp
}

// signInOptions begins a passkey sign-in from firefoxOnMac, replacing the
// flow prev, and returns its options and its flow's token.
func (w *passkeyWorld) signInOptions(t *testing.T, prev auth.Token) ([]byte, auth.Token) {
	t.Helper()
	opts, c, err := w.passkeys.SignInOptions(t.Context(), prev, firefoxOnMac)
	return options(t, opts, err), token(t, c.Value)
}

// signInWith ends the sign-in tok names with resp, from no device cookie
// and no session, failing the test on an error.
func (w *passkeyWorld) signInWith(t *testing.T, tok auth.Token, resp []byte) app.Result {
	t.Helper()
	r, err := w.passkeys.SignInFinish(t.Context(), app.PasskeyAttempt{
		Flow: tok, Response: bytes.NewReader(resp), Agent: firefoxOnMac,
	})
	if err != nil {
		t.Fatalf("SignInFinish: %v", err)
	}
	return r
}

// signInByPasskey signs in with the authenticator's newest passkey, start
// to end, and returns what that comes to.
func (w *passkeyWorld) signInByPasskey(t *testing.T, ans passkeytest.Answer) app.Result {
	t.Helper()
	opts, tok := w.signInOptions(t, auth.Token{})
	return w.signInWith(t, tok, w.get(t, opts, ans))
}

// passkeysOf returns how many passkeys the account user holds.
func (w *passkeyWorld) passkeysOf(t *testing.T, user auth.UserID) int {
	t.Helper()
	return count(t, w.s, `SELECT count(*) FROM passkeys WHERE user_id = ?`, user)
}

// creationOf parses opts, a ceremony's creation options.
func creationOf(t *testing.T, opts []byte) map[string]any {
	t.Helper()
	var o map[string]any
	if err := json.Unmarshal(opts, &o); err != nil {
		t.Fatalf("the options are not JSON: %v", err)
	}
	return o
}

// enrolling returns the cookie value of a session of a that may only
// enrol, as a new account's is.
func (w *passkeyWorld) enrolling(t *testing.T, a account.Account) string {
	t.Helper()
	return renewWith(t, w.sessions, a.ID, auth.MethodEnrolment, firefoxOnMac).Value
}

// add runs the ceremony that makes a passkey for the session value, start
// to end, with no device cookie, and returns what it comes to.
func (w *passkeyWorld) add(t *testing.T, value string, prev auth.Token, name string, ans passkeytest.Answer) (app.Result,
	error,
) {
	t.Helper()
	return w.addWith(t, value, prev, name, "", ans)
}

// addWith is add, the form giving current as the account's current
// password.
func (w *passkeyWorld) addWith(t *testing.T, value string, prev auth.Token, name, current string, ans passkeytest.Answer) (
	app.Result, error,
) {
	t.Helper()
	s := loaded(t, w.sessions, value, "the session adding a passkey")
	opts, c, err := w.passkeys.AddOptions(t.Context(), s, prev)
	if err != nil {
		return nil, err
	}
	flow := prev
	if c.Value != "" {
		flow = token(t, c.Value)
	}
	resp, err := w.authn.Create(opts, ans)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return w.passkeys.AddFinish(t.Context(), s, app.NewPasskey{
		Flow: flow, Response: bytes.NewReader(resp), Name: name, Current: current,
	})
}

// TestWebAuthnConfig: the ceremonies' options name the base URL's host as
// the relying party, ask for a discoverable credential with the user
// verified and no attestation, offer EdDSA, ES256 and RS256, and wait 5
// minutes; a sign-in lists no credential, as the passkey names its
// account; a response from a page of another origin proves nothing; and a
// site at an IP address offers no passkeys.
func TestWebAuthnConfig(t *testing.T) {
	t.Parallel()
	w := newPasskeyWorld(t)
	if !w.passkeys.Offered() {
		t.Fatal("a site at blog.example offers no passkeys")
	}
	a := w.account(t, "nora", account.RoleUser, account.StateActive)
	exec(t, w.s, `UPDATE users SET enrolled_at = NULL WHERE id = ?`, a.ID)
	s := loaded(t, w.sessions, w.enrolling(t, a), "the enrolling session")
	opts, _, err := w.passkeys.AddOptions(t.Context(), s, auth.Token{})
	o := creationOf(t, options(t, opts, err))
	rp := member[map[string]any](t, o, "rp")
	if rp["id"] != "blog.example" || rp["name"] != "blog.example" {
		t.Errorf("rp = %v, want blog.example as its ID and name", rp)
	}
	sel := member[map[string]any](t, o, "authenticatorSelection")
	if sel["residentKey"] != "required" || sel["requireResidentKey"] != true || sel["userVerification"] != "required" {
		t.Errorf("authenticatorSelection = %v, want a resident key required and the user verified", sel)
	}
	if o["attestation"] != "none" {
		t.Errorf("attestation = %v, want none", o["attestation"])
	}
	if o["timeout"] != float64(5*time.Minute/time.Millisecond) {
		t.Errorf("timeout = %v, want 300000", o["timeout"])
	}
	var algs []float64
	for _, p := range member[[]any](t, o, "pubKeyCredParams") {
		if m, ok := p.(map[string]any); ok && m["type"] == "public-key" {
			algs = append(algs, member[float64](t, m, "alg"))
		}
	}
	if !slices.Equal(algs, []float64{-8, -7, -257}) {
		t.Errorf("the algorithms are %v, want EdDSA, ES256 and RS256: -8, -7, -257", algs)
	}

	in, _ := w.signInOptions(t, auth.Token{})
	var req map[string]any
	if err := json.Unmarshal(in, &req); err != nil {
		t.Fatal(err)
	}
	if req["rpId"] != "blog.example" || req["userVerification"] != "required" || req["allowCredentials"] != nil ||
		req["timeout"] != float64(300000) {
		t.Errorf("the sign-in's options are %v; want blog.example, the user verified, no credential listed, 300000", req)
	}

	w.passkeyOnly(t, "otto")
	if r := w.signInByPasskey(t, passkeytest.Answer{Origin: "https://elsewhere.example"}); !isWrongCredentials(r) {
		t.Errorf("a passkey given on another origin's page: %T, want *app.WrongCredentials", r)
	}

	at, err := app.NewPasskeys(w.passkeyDeps(t, "http://127.0.0.1:8080"))
	if err != nil {
		t.Fatalf("NewPasskeys at an IP address: %v", err)
	}
	if at.Offered() {
		t.Error("a site at an IP address offers passkeys")
	}
	if _, _, err := at.SignInOptions(t.Context(), auth.Token{}, firefoxOnMac); !isNotFound(err) ||
		!errors.Is(err, app.ErrPasskeysNeedDomain) {
		t.Errorf("SignInOptions at an IP address: %v, want *app.NotFoundError wrapping ErrPasskeysNeedDomain", err)
	}
}

// member returns the member key of o, a JSON object, as a T, failing the
// test when it is none.
func member[T any](t *testing.T, o map[string]any, key string) T {
	t.Helper()
	v, ok := o[key].(T)
	if !ok {
		t.Fatalf("the options' %s is %#v, not of its type", key, o[key])
	}
	return v
}

func isWrongCredentials(r app.Result) bool {
	_, ok := r.(*app.WrongCredentials)
	return ok
}

// TestNewPasskeysRefusesMissingDeps: each dependency NewPasskeys needs is
// named when it is missing.
func TestNewPasskeysRefusesMissingDeps(t *testing.T) {
	t.Parallel()
	_, err := app.NewPasskeys(app.PasskeyDeps{})
	for _, field := range []string{
		"Store", "Credentials", "Flows", "Sessions", "Log", "Throttle", "SignIn", "Base", "Clock",
		"Rand",
	} {
		if err == nil || !strings.Contains(err.Error(), "PasskeyDeps."+field+":") {
			t.Errorf("NewPasskeys with nothing: %v, want it to name %s", err, field)
		}
	}
	if (&app.Passkeys{}).Made() == nil || (*app.Passkeys)(nil).Made() == nil || (&app.Passkeys{}).Offered() {
		t.Error("Passkeys that NewPasskeys did not make are made, or offer passkeys")
	}
}

// TestPasskeyUserHandle: the user handle a new passkey's ceremony names
// the account by is the account's random handle, 32 bytes, never its
// username or its public ID.
func TestPasskeyUserHandle(t *testing.T) {
	t.Parallel()
	w := newPasskeyWorld(t)
	a := w.account(t, "nora", account.RoleUser, account.StateActive)
	s := loaded(t, w.sessions, w.enrolling(t, a), "the enrolling session")
	opts, _, err := w.passkeys.AddOptions(t.Context(), s, auth.Token{})
	o := creationOf(t, options(t, opts, err))
	user := member[map[string]any](t, o, "user")
	id := member[string](t, user, "id")
	handle, err := base64.RawURLEncoding.DecodeString(id)
	if err != nil {
		t.Fatalf("the user's ID %q is not base64url: %v", id, err)
	}
	var stored []byte
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT webauthn_handle FROM users WHERE id = ?`, a.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(handle, stored) || len(handle) != 32 {
		t.Errorf("the user's ID is %d bytes, %x; want the account's handle, 32 bytes", len(handle), handle)
	}
	for _, named := range []string{a.Username.String(), a.PublicID.String()} {
		if bytes.Contains(handle, []byte(named)) || id == named {
			t.Errorf("the user's ID holds %q", named)
		}
	}
	if user["name"] != "nora" || user["displayName"] != "nora" {
		t.Errorf("the user is named %v, %v; want nora", user["name"], user["displayName"])
	}
}

// TestPasskeySignIn: a passkey alone signs its account in, with a full
// session of the passkey's method, stepped up; the browser gets a device
// cookie; the log records the sign-in, and the passkey's last use; and a
// browser new to the account is told of, but at the account's first
// sign-in.
func TestPasskeySignIn(t *testing.T) {
	t.Parallel()
	w := newPasskeyWorld(t)
	a := w.passkeyOnly(t, "otto")
	in := w.wantSignedIn(t, w.signInByPasskey(t, passkeytest.Answer{}), a.ID, auth.MethodPasskey, account.ScopeFull)
	sess := loaded(t, w.sessions, in.Session.Value, "the passkey's session")
	if !sess.Fresh(w.now()) {
		t.Error("a passkey's sign-in is not a step-up")
	}
	if got := w.eventsOf(t, a.ID); !slices.Equal(got, []string{"signed-in"}) {
		t.Errorf("the log holds %q, want one signed-in", got)
	}
	if got := w.loggedOf(t, a.ID)[0].method; got != "passkey" {
		t.Errorf("the sign-in is recorded with %q, want passkey", got)
	}
	used := count(t, w.s, `SELECT count(*) FROM passkeys WHERE user_id = ? AND last_used_at = ?`, a.ID, ms(w.now()))
	if used != 1 {
		t.Errorf("%d passkeys record their use now, want 1", used)
	}
	if got := w.noticesOf(t, a.ID); len(got) != 0 {
		t.Errorf("the first sign-in raised %q, want none", got)
	}
	w.clock.set(w.now().Add(time.Minute))
	w.signInByPasskey(t, passkeytest.Answer{})
	if got := w.noticesOf(t, a.ID); !slices.Equal(got, []string{"new-browser"}) {
		t.Errorf("a second sign-in from a browser with no device cookie raised %q, want one new-browser", got)
	}
}

// TestPasskeyFinishRefuses: a response that is not one is malformed, and
// spends nothing; a response with no ceremony starts over; a challenge is
// used once, so a response sent again signs no one in; and a passkey no
// account holds proves nothing, logged as a refused passkey that names no
// account.
func TestPasskeyFinishRefuses(t *testing.T) {
	t.Parallel()
	w := newPasskeyWorld(t)
	w.passkeyOnly(t, "otto")
	opts, tok := w.signInOptions(t, auth.Token{})
	resp := w.get(t, opts, passkeytest.Answer{})
	for _, bad := range []string{"", "{", `{"id":"x"}`, "[]", `null`} {
		_, err := w.passkeys.SignInFinish(t.Context(), app.PasskeyAttempt{Flow: tok, Response: strings.NewReader(bad)})
		if inv, ok := errors.AsType[*app.InvalidError](err); !ok || inv.Field != app.FieldPasskey || inv.Reason != app.Malformed {
			t.Errorf("SignInFinish of %q: %v, want *app.InvalidError of credential, Malformed", bad, err)
		}
	}
	if r := w.signInWith(t, auth.Token{}, resp); !isStartOver(r) {
		t.Errorf("a response with no ceremony: %T, want *app.StartOver", r)
	}
	if r := w.signInWith(t, randomToken(t), resp); !isStartOver(r) {
		t.Errorf("a response with a ceremony that is none: %T, want *app.StartOver", r)
	}
	if _, ok := w.signInWith(t, tok, resp).(*app.SignedIn); !ok {
		t.Fatal("the response after the malformed ones signs no one in")
	}
	if r := w.signInWith(t, tok, resp); isSignedIn(r) {
		t.Errorf("the same response sent again: %T, want no sign-in", r)
	} else if _, done := r.(*app.AlreadyDone); !done {
		t.Errorf("the same response sent again: %T, want *app.AlreadyDone", r)
	}

	stranger := passkeytest.New(httpsBase, rand.Reader)
	if _, err := stranger.Create(creationFor(t), passkeytest.Answer{}); err != nil {
		t.Fatal(err)
	}
	*w.logs = logBuffer{}
	opts, tok = w.signInOptions(t, auth.Token{})
	unknown, err := stranger.Get(opts, nil, passkeytest.Answer{})
	if err != nil {
		t.Fatal(err)
	}
	if r := w.signInWith(t, tok, unknown); !isWrongCredentials(r) {
		t.Errorf("a passkey no account holds: %T, want *app.WrongCredentials", r)
	}
	wantLogged(t, w.logs, "passkey refused, and counted nowhere, as a passkey cannot be guessed", "WARN", 1, "")
	if got := w.logs.String(); !strings.Contains(got, `"step":"passkey"`) || !strings.Contains(got, `"account":"unknown name"`) {
		t.Errorf("the refusal is logged as %s, want the step and unknown name", got)
	}
	if r := w.signInWith(t, tok, unknown); !isStartOver(r) {
		t.Errorf("a refused response sent again: %T, want *app.StartOver", r)
	}
}

// creationFor returns creation options of a ceremony nobody will finish,
// for an authenticator that makes a passkey of its own, as a stranger's.
func creationFor(t *testing.T) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"challenge": base64URL([]byte("a challenge of no ceremony's")), "rp": map[string]any{"id": "blog.example"},
		"user": map[string]any{"id": base64URL([]byte("stranger"))},
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestPasskeyRefusesUnverified: an assertion whose authenticator did not
// verify its user is refused, at a sign-in, a step-up, and a second
// step, and a passkey made without it is never stored.
func TestPasskeyRefusesUnverified(t *testing.T) {
	t.Parallel()
	w := newPasskeyWorld(t)
	a := w.passkeyOnly(t, "otto")
	if r := w.signInByPasskey(t, passkeytest.Answer{Unverified: true}); !isWrongCredentials(r) {
		t.Errorf("a sign-in without the user verified: %T, want *app.WrongCredentials", r)
	}
	value := renewWith(t, w.sessions, a.ID, auth.MethodPasskey, firefoxOnMac).Value
	if r := w.stepUpByPasskey(t, value, passkeytest.Answer{Unverified: true}); !isWrongCredentials(r) {
		t.Errorf("a step-up without the user verified: %T, want *app.WrongCredentials", r)
	}
	alice, _, _ := w.alice(t)
	w.give(t, alice.ID)
	step := w.toSecondStep(t, "alice", auth.Token{})
	if r := w.secondByPasskey(t, step, passkeytest.Answer{Unverified: true}); !isWrongCode(r) {
		t.Errorf("a second step without the user verified: %T, want *app.WrongCode", r)
	}
	nora := w.account(t, "nora", account.RoleUser, account.StateActive)
	_, err := w.add(t, w.enrolling(t, nora), auth.Token{}, "", passkeytest.Answer{Unverified: true})
	if inv, ok := errors.AsType[*app.InvalidError](err); !ok || inv.Field != app.FieldPasskey || inv.Reason != app.Wrong {
		t.Errorf("a passkey made without the user verified: %v, want *app.InvalidError of credential, Wrong", err)
	}
	if n := w.passkeysOf(t, nora.ID); n != 0 {
		t.Errorf("a passkey made without the user verified is stored: %d", n)
	}
}

// TestPasskeyNotActiveAnswersAsRefused: the right passkey of an account
// whose application waits, or that is turned off, is answered exactly as
// a passkey that proves nothing, and logged with the same record.
func TestPasskeyNotActiveAnswersAsRefused(t *testing.T) {
	t.Parallel()
	w := newPasskeyWorld(t)
	for _, st := range []account.State{account.StatePending, account.StateDisabled} {
		a := w.passkeyOnly(t, "u-"+st.String())
		exec(t, w.s, `UPDATE users SET state = ? WHERE id = ?`, st.String(), a.ID)
		*w.logs = logBuffer{}
		r := w.signInByPasskey(t, passkeytest.Answer{})
		if !isWrongCredentials(r) {
			t.Errorf("the right passkey of a %s account: %T, want *app.WrongCredentials", st, r)
		}
		right := w.logs.String()
		*w.logs = logBuffer{}
		w.signInByPasskey(t, passkeytest.Answer{Unverified: true})
		wrong := w.logs.String()
		if right == "" || !strings.Contains(right, a.PublicID.String()) || stripTimes(right) != stripTimes(wrong) {
			t.Errorf("a %s account's right passkey logged\n%s\nand a refused one\n%s\nwant the same record", st, right,
				wrong)
		}
		if n := w.sessionsOf(t, a.ID); n != 0 {
			t.Errorf("a %s account has %d sessions, want none", st, n)
		}
	}
}

// stripTimes returns a JSON log with each record's time removed.
func stripTimes(log string) string {
	var out []string
	for line := range strings.SplitSeq(strings.TrimSpace(log), "\n") {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			return log
		}
		delete(rec, "time")
		b, err := json.Marshal(rec)
		if err != nil {
			return log
		}
		out = append(out, string(b))
	}
	return strings.Join(out, "\n")
}

// TestPasskeyNotThrottled: a passkey sign-in is never held back by the
// failures of its account's name, and counts nothing there.
func TestPasskeyNotThrottled(t *testing.T) {
	t.Parallel()
	w := newPasskeyWorld(t)
	alice, _, _ := w.alice(t)
	w.give(t, alice.ID)
	w.setFailures(t, "alice", 50)
	if r := w.attempt(t, attemptOf("alice", alicePhrase, firefoxOnMac)); !isThrottled(r) {
		t.Fatalf("alice's password at 50 failures: %T, want it held back", r)
	}
	w.wantSignedIn(t, w.signInByPasskey(t, passkeytest.Answer{}), alice.ID, auth.MethodPasskey, account.ScopeFull)
	if f := w.failuresOf(t, "alice"); f.Count != 50 {
		t.Errorf("alice's name holds %d failures after the passkey, want 50", f.Count)
	}
	w.signInByPasskey(t, passkeytest.Answer{Unverified: true})
	if f := w.failuresOf(t, "alice"); f.Count != 50 {
		t.Errorf("a refused passkey counted on alice's name: %d failures, want 50", f.Count)
	}
}

// TestPasskeyEnrolment: a new account's first passkey ends its
// enrolment: the session gets a new ID, signed in with the passkey, the
// account is set up with no notice, and the browser gets a device
// cookie; an applicant's ends its session, waiting; and a session a
// one-time link started ends, so that the browser signs in next.
func TestPasskeyEnrolment(t *testing.T) {
	t.Parallel()
	w := newPasskeyWorld(t)
	nora := w.account(t, "nora", account.RoleUser, account.StateActive)
	exec(t, w.s, `UPDATE users SET enrolled_at = NULL WHERE id = ?`, nora.ID)
	r, err := w.add(t, w.enrolling(t, nora), auth.Token{}, "", passkeytest.Answer{})
	if err != nil {
		t.Fatalf("the first passkey: %v", err)
	}
	w.wantSignedIn(t, r, nora.ID, auth.MethodPasskey, account.ScopeFull)
	if got := w.eventsOf(t, nora.ID); !slices.Equal(got, []string{"method-added"}) {
		t.Errorf("the log holds %q, want one method-added", got)
	}
	if got := w.noticesOf(t, nora.ID); len(got) != 0 {
		t.Errorf("a first enrolment raised %q, want none", got)
	}
	if n := count(t, w.s, `SELECT count(*) FROM users WHERE id = ? AND enrolled_at IS NOT NULL`, nora.ID); n != 1 {
		t.Error("the account is not set up")
	}
	if n := count(t, w.s, `SELECT count(*) FROM passkeys WHERE user_id = ? AND name = 'Passkey'`, nora.ID); n != 1 {
		t.Errorf("%d passkeys named Passkey, want the one made with no name", n)
	}

	pia := w.account(t, "pia", account.RoleUser, account.StatePending)
	exec(t, w.s, `UPDATE users SET enrolled_at = NULL WHERE id = ?`, pia.ID)
	value := w.enrolling(t, pia)
	r, err = w.add(t, value, auth.Token{}, "", passkeytest.Answer{})
	if err != nil {
		t.Fatalf("an applicant's passkey: %v", err)
	}
	if waiting, ok := r.(*app.Waiting); !ok || waiting.Session.MaxAge >= 0 {
		t.Errorf("an applicant's passkey: %T, want *app.Waiting expiring the session", r)
	}
	wantNoSession(t, w.sessions, value, "after an applicant's passkey")

	lia := w.account(t, "lia", account.RoleUser, account.StateActive)
	link := w.linkSession(t, lia)
	r, err = w.add(t, link, auth.Token{}, "", passkeytest.Answer{})
	if err != nil {
		t.Fatalf("a link's session's passkey: %v", err)
	}
	if next, ok := r.(*app.SignInNext); !ok || next.Device.Name == "" {
		t.Errorf("a link's session's passkey: %T, want *app.SignInNext with a device cookie", r)
	}
	wantNoSession(t, w.sessions, link, "after a link's session's passkey")
}

// linkSession returns the cookie value of the session a one-time link of
// a starts.
func (w *passkeyWorld) linkSession(t *testing.T, a account.Account) string {
	t.Helper()
	value := renewWith(t, w.sessions, a.ID, auth.MethodEnrolment, firefoxOnMac).Value
	exec(t, w.s, `UPDATE sessions SET from_link = 1 WHERE id_hash = ?`, hashOf(t, value))
	return value
}

// TestPasskeyBesidePassword: a session that signed in with a password
// alone makes its account's second factor a passkey, which signs it in
// with the passkey; but once another session has set up a second factor,
// its add is refused, before the ceremony and inside it.
func TestPasskeyBesidePassword(t *testing.T) {
	t.Parallel()
	w := newPasskeyWorld(t)
	pia := w.passwordAlone(t, "pia")
	value := renewWith(t, w.sessions, pia.ID, auth.MethodPassword, firefoxOnMac).Value
	r, err := w.addWith(t, value, auth.Token{}, "Phone", alicePhrase, passkeytest.Answer{})
	if err != nil {
		t.Fatalf("a passkey beside a password: %v", err)
	}
	w.wantSignedIn(t, r, pia.ID, auth.MethodPasskey, account.ScopeFull)
	if n := count(t, w.s, `SELECT count(*) FROM passkeys WHERE user_id = ? AND name = 'Phone'`, pia.ID); n != 1 {
		t.Error("the passkey is not named Phone")
	}

	pete := w.passwordAlone(t, "pete")
	first := renewWith(t, w.sessions, pete.ID, auth.MethodPassword, firefoxOnMac).Value
	second := renewWith(t, w.sessions, pete.ID, auth.MethodPassword, firefoxOnMac).Value
	s := loaded(t, w.sessions, first, "the first session")
	opts, c, err := w.passkeys.AddOptions(t.Context(), s, auth.Token{})
	options(t, opts, err)
	if _, err := w.addWith(t, second, auth.Token{}, "", alicePhrase, passkeytest.Answer{}); err != nil {
		t.Fatalf("the second session's passkey: %v", err)
	}
	resp, err := w.authn.Create(opts, passkeytest.Answer{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = w.passkeys.AddFinish(t.Context(), s, app.NewPasskey{
		Flow: token(t, c.Value), Response: bytes.NewReader(resp), Current: alicePhrase,
	})
	wantSetUpAlready(t, "the first session's add after the second's", err)
	if n := w.passkeysOf(t, pete.ID); n != 1 {
		t.Errorf("pete holds %d passkeys, want the second session's alone", n)
	}
}

// TestPasskeyAddFromSecurityPage: a full session adds a passkey once it
// has given its current credential: the add is begun after it, and only
// such an add is taken up; the session keeps its method and step-up, and
// the change raises one notice. An account with neither a password nor
// an app gives one of its passkeys.
func TestPasskeyAddFromSecurityPage(t *testing.T) {
	t.Parallel()
	w := newPasskeyWorld(t)
	alice, _, _ := w.alice(t)
	value := w.signedIn(t, alice)
	s := loaded(t, w.sessions, value, "alice's session")
	if _, _, err := w.passkeys.AddOptions(t.Context(), s, auth.Token{}); !isForbidden(err) {
		t.Errorf("an add the security page did not begin: %v, want *app.ForbiddenError", err)
	}
	// An add begun before the session proved more, as while it could only
	// enrol, is none a full session takes up.
	early, err := w.flows.Start(t.Context(), auth.Token{}, app.FlowPasskey, app.ForUser(alice.ID), firefoxOnMac,
		&app.PasskeyState{Purpose: app.PasskeyAdd, Data: ceremonyData(t)})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := w.passkeys.AddOptions(t.Context(), s, token(t, early.Value)); !isForbidden(err) {
		t.Errorf("an add an enrolling session began, taken up when full: %v, want *app.ForbiddenError", err)
	}
	if adding, err := w.passkeys.Adding(t.Context(), s, token(t, early.Value)); err != nil || adding {
		t.Errorf("Adding of an add an enrolling session began = %t, %v; want none", adding, err)
	}
	if _, err := w.passkeys.AddFinish(t.Context(), s, app.NewPasskey{
		Flow:     token(t, early.Value),
		Response: strings.NewReader(string(mustCreate(t, w))),
	}); !errors.Is(err, app.ErrFlowGone) {
		t.Errorf("the finish of an add an enrolling session began, when full: %v, want ErrFlowGone", err)
	}
	_, err = w.passkeys.BeginAdd(t.Context(), s, &app.TypedCurrent{Value: "not alice's password"}, auth.Token{},
		app.DeviceCookie{})
	wantRefusedAs(t, "a wrong current password", err, app.FieldCurrentPassword, app.Wrong)
	c, err := w.passkeys.BeginAdd(t.Context(), s, &app.TypedCurrent{Value: alicePhrase}, auth.Token{}, app.DeviceCookie{})
	if err != nil {
		t.Fatalf("BeginAdd: %v", err)
	}
	flow := token(t, c.Value)
	if adding, err := w.passkeys.Adding(t.Context(), s, flow); err != nil || !adding {
		t.Errorf("Adding = %t, %v; want the add begun", adding, err)
	}
	r, err := w.add(t, value, flow, "Laptop", passkeytest.Answer{})
	if err != nil {
		t.Fatalf("the add: %v", err)
	}
	in := w.wantSignedIn(t, r, alice.ID, auth.MethodPasswordTOTP, account.ScopeFull)
	if got := w.noticesOf(t, alice.ID); !slices.Equal(got, []string{"method-changed"}) {
		t.Errorf("the add raised %q, want one method-changed", got)
	}
	if !loaded(t, w.sessions, in.Session.Value, "after the add").Fresh(w.now()) {
		t.Error("the add lost the session's step-up")
	}

	w.clock.set(w.now().Add(auth.StepUpWindow))
	stale := loaded(t, w.sessions, in.Session.Value, "the stale session")
	if _, err := w.passkeys.BeginAdd(t.Context(), stale, &app.TypedCurrent{Value: alicePhrase}, auth.Token{},
		app.DeviceCookie{}); !isStepUpRequired(err) {
		t.Errorf("BeginAdd by a stale session: %v, want *app.StepUpRequiredError", err)
	}

	otto := w.passkeyOnly(t, "otto")
	ottos := renewWith(t, w.sessions, otto.ID, auth.MethodPasskey, firefoxOnMac).Value
	os := loaded(t, w.sessions, ottos, "otto's session")
	if _, err := w.passkeys.BeginAdd(t.Context(), os, &app.TypedCurrent{Value: "anything"}, auth.Token{},
		app.DeviceCookie{}); !isForbidden(err) {
		t.Errorf("a typed credential for a passkey-only account: %v, want *app.ForbiddenError", err)
	}
	opts, sc, err := w.passkeys.StepUpOptions(t.Context(), os, auth.Token{})
	step := token(t, sc.Value)
	unverified := w.get(t, options(t, opts, err), passkeytest.Answer{Unverified: true})
	_, err = w.passkeys.BeginAdd(t.Context(), os, &app.PasskeyCurrent{Flow: step, Response: string(unverified)},
		auth.Token{}, app.DeviceCookie{})
	wantRefusedAs(t, "a refused current passkey", err, app.FieldPasskey, app.Wrong)
	opts, sc, err = w.passkeys.StepUpOptions(t.Context(), os, auth.Token{})
	step = token(t, sc.Value)
	right := w.get(t, options(t, opts, err), passkeytest.Answer{})
	c, err = w.passkeys.BeginAdd(t.Context(), os, &app.PasskeyCurrent{Flow: step, Response: string(right)}, step,
		app.DeviceCookie{})
	if err != nil {
		t.Fatalf("BeginAdd with the current passkey: %v", err)
	}
	if _, err := w.add(t, ottos, token(t, c.Value), "", passkeytest.Answer{}); err != nil {
		t.Fatalf("otto's second passkey: %v", err)
	}
	if n := w.passkeysOf(t, otto.ID); n != 2 {
		t.Errorf("otto holds %d passkeys, want 2", n)
	}
}

// mustCreate returns a passkey made by the world's authenticator for a
// ceremony nobody began.
func mustCreate(t *testing.T, w *passkeyWorld) []byte {
	t.Helper()
	resp, err := w.authn.Create(creationFor(t), passkeytest.Answer{})
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func isForbidden(err error) bool {
	_, ok := errors.AsType[*app.ForbiddenError](err)
	return ok
}

func isStepUpRequired(err error) bool {
	_, ok := errors.AsType[*app.StepUpRequiredError](err)
	return ok
}

// TestPasskeyCaps: an account holds 20 passkeys at most, and a passkey's
// name is 1 to 64 characters, Passkey when none is given.
func TestPasskeyCaps(t *testing.T) {
	t.Parallel()
	w := newPasskeyWorld(t)
	otto := w.passkeyOnly(t, "otto")
	for range account.PasskeysPerAccount - 1 {
		w.give(t, otto.ID)
	}
	value := renewWith(t, w.sessions, otto.ID, auth.MethodPasskey, firefoxOnMac).Value
	s := loaded(t, w.sessions, value, "otto's session")
	if _, err := w.passkeys.BeginAdd(t.Context(), s, &app.PasskeyCurrent{Flow: randomToken(t), Response: "{}"},
		auth.Token{}, app.DeviceCookie{}); !isConflict(err) {
		t.Errorf("a 21st passkey: %v, want *app.ConflictError", err)
	}
	nora := w.account(t, "nora", account.RoleUser, account.StateActive)
	_, err := w.add(t, w.enrolling(t, nora), auth.Token{}, strings.Repeat("n", 65), passkeytest.Answer{})
	wantRefusedAs(t, "a name of 65 characters", err, app.FieldPasskeyName, app.TooLong)
	if _, err := w.add(t, w.enrolling(t, nora), auth.Token{}, " "+strings.Repeat("é", 64)+" ", passkeytest.Answer{}); err != nil {
		t.Fatalf("a name of 64 characters: %v", err)
	}
	infos, err := w.passkeys.List(t.Context(), nora.ID)
	if err != nil || len(infos) != 1 || infos[0].Name.String() != strings.Repeat("é", 64) {
		t.Fatalf("List = %+v, %v; want the passkey named as given, trimmed", infos, err)
	}
	fresh := renewWith(t, w.sessions, nora.ID, auth.MethodPasskey, firefoxOnMac).Value
	ns := loaded(t, w.sessions, fresh, "nora's session")
	wantRefusedAs(t, "a rename to nothing", w.passkeys.Rename(t.Context(), ns, infos[0].ID, "  "), app.FieldPasskeyName,
		app.Required)
	wantRefusedAs(t, "a rename to two lines", w.passkeys.Rename(t.Context(), ns, infos[0].ID, "a\nb"), app.FieldPasskeyName,
		app.Malformed)
}

func isConflict(err error) bool {
	_, ok := errors.AsType[*app.ConflictError](err)
	return ok
}

// TestPasskeyRecovered: a session that signed in with a recovery code
// adds a passkey, which, for an account with a password and an app,
// waits on a new set of recovery codes: the same set until it is saved,
// and nothing stored until then; saved, the passkey and the codes are the
// account's, the recovery is recorded with one notice, and the session is
// recovered, with no step-up.
func TestPasskeyRecovered(t *testing.T) {
	t.Parallel()
	w := newPasskeyWorld(t)
	alice, _, old := w.alice(t)
	value := renewWith(t, w.sessions, alice.ID, auth.MethodPasswordRecovery, firefoxOnMac).Value
	s := loaded(t, w.sessions, value, "the recovered session")
	opts, c, err := w.passkeys.AddOptions(t.Context(), s, auth.Token{})
	resp, err2 := w.authn.Create(options(t, opts, err), passkeytest.Answer{})
	if err2 != nil {
		t.Fatal(err2)
	}
	flow := token(t, c.Value)
	r, err := w.passkeys.AddFinish(t.Context(), s, app.NewPasskey{
		Flow: flow, Response: bytes.NewReader(resp), Current: alicePhrase,
	})
	if _, ok := r.(*app.Continue); err != nil || !ok {
		t.Fatalf("the recovered session's passkey: %T, %v; want *app.Continue, as its codes come next", r, err)
	}
	if n := w.passkeysOf(t, alice.ID); n != 0 {
		t.Errorf("the passkey is stored before its codes are saved: %d", n)
	}
	codes, err := w.passkeys.Codes(t.Context(), s, flow)
	again, err2 := w.passkeys.Codes(t.Context(), s, flow)
	if err != nil || err2 != nil || len(codes) != auth.RecoveryCodesPerSet || !sameCodes(codes, again) {
		t.Fatalf("Codes = %d codes, %v, then %v; want the same whole set twice", len(codes), err, err2)
	}
	if _, err := w.passkeys.FinishCodes(t.Context(), s, flow, app.CodesSavedNotTicked, app.DeviceCookie{}); err == nil {
		t.Error("FinishCodes with the box unticked: no error")
	}
	r, err = w.passkeys.FinishCodes(t.Context(), s, flow, app.CodesSavedTicked, app.DeviceCookie{})
	if err != nil {
		t.Fatalf("FinishCodes: %v", err)
	}
	in := w.wantSignedIn(t, r, alice.ID, auth.MethodRecovered, account.ScopeFull)
	if loaded(t, w.sessions, in.Session.Value, "the recovered session").Fresh(w.now()) {
		t.Error("the recovered session is fresh, as only a step-up with the new factor makes it")
	}
	if n := w.passkeysOf(t, alice.ID); n != 1 {
		t.Errorf("alice holds %d passkeys, want 1", n)
	}
	want := []string{"method-added", "recovery-codes-made", "recovery-completed"}
	if got := w.eventsOf(t, alice.ID); !slices.Equal(got, want) {
		t.Errorf("the log holds %q, want %q", got, want)
	}
	if got := w.noticesOf(t, alice.ID); len(got) != 1 {
		t.Errorf("the recovery raised %q, want one notice", got)
	}
	tok := w.toSecondStep(t, "alice", auth.Token{})
	if r := w.second(t, tok, &app.RecoveryCode{Code: old[0]}, firefoxOnMac); isSignedIn(r) {
		t.Error("an old recovery code still signs in")
	}
	if r := w.second(t, w.toSecondStep(t, "alice", tok), &app.RecoveryCode{Code: codes[0]}, firefoxOnMac); !isSignedIn(r) {
		t.Errorf("a new recovery code: %T, want a sign-in", r)
	}
	if r, err := w.passkeys.FinishCodes(t.Context(), s, flow, app.CodesSavedTicked, app.DeviceCookie{}); err == nil {
		if _, done := r.(*app.AlreadyDone); !done {
			t.Errorf("FinishCodes sent again: %T, want *app.AlreadyDone", r)
		}
	}
}

// stepUpByPasskey steps the session value up with the authenticator's
// passkey, start to end, and returns what that comes to.
func (w *passkeyWorld) stepUpByPasskey(t *testing.T, value string, ans passkeytest.Answer) app.Result {
	t.Helper()
	s := loaded(t, w.sessions, value, "the session stepping up")
	opts, c, err := w.passkeys.StepUpOptions(t.Context(), s, auth.Token{})
	resp := w.get(t, options(t, opts, err), ans)
	r, err := w.passkeys.StepUpFinish(t.Context(), s, app.PasskeyAttempt{
		Flow: token(t, c.Value), Response: bytes.NewReader(resp), Agent: firefoxOnMac,
	})
	if err != nil {
		t.Fatalf("StepUpFinish: %v", err)
	}
	return r
}

// TestPasskeyStepUp: a full session past its step-up window confirms it
// is its user with one of its account's passkeys: it gets a new ID,
// signed in with the passkey and fresh, with a device cookie; another
// account's passkey proves nothing. An account with a password and a
// passkey and no app steps up so too. A session that may only enrol,
// whose account holds every factor it needs, proves its passkey so.
func TestPasskeyStepUp(t *testing.T) {
	t.Parallel()
	w := newPasskeyWorld(t)
	pia := w.passwordAlone(t, "pia")
	w.give(t, pia.ID)
	value := renewWith(t, w.sessions, pia.ID, auth.MethodPasskey, firefoxOnMac).Value
	w.clock.set(w.now().Add(auth.StepUpWindow))
	r := w.stepUpByPasskey(t, value, passkeytest.Answer{})
	in := w.wantPasskeyStepUp(t, r, pia.ID, value)
	if got := w.eventsOf(t, pia.ID); len(got) != 0 {
		t.Errorf("a step-up recorded %q, want nothing", got)
	}

	other := passkeytest.New(httpsBase, rand.Reader)
	otto := w.account(t, "otto", account.RoleUser, account.StateActive)
	if _, err := w.passkeys.GivePasskey(t.Context(), otto.ID, other, "Laptop"); err != nil {
		t.Fatal(err)
	}
	s := loaded(t, w.sessions, in.Session.Value, "pia's session")
	opts, c, err := w.passkeys.StepUpOptions(t.Context(), s, auth.Token{})
	options(t, opts, err)
	foreign, err := other.Get(opts, other.Passkeys()[0].ID, passkeytest.Answer{})
	if err != nil {
		t.Fatal(err)
	}
	r, err = w.passkeys.StepUpFinish(t.Context(), s, app.PasskeyAttempt{Flow: token(t, c.Value), Response: bytes.NewReader(foreign)})
	if err != nil || !isWrongCredentials(r) {
		t.Errorf("another account's passkey: %T, %v; want *app.WrongCredentials", r, err)
	}

	alice, _, _ := w.alice(t)
	w.give(t, alice.ID)
	proving := renewWith(t, w.sessions, alice.ID, auth.MethodPassword, firefoxOnMac).Value
	r = w.stepUpByPasskey(t, proving, passkeytest.Answer{})
	w.wantPasskeyStepUp(t, r, alice.ID, proving)
	if got := w.eventsOf(t, alice.ID); !slices.Equal(got, []string{"signed-in"}) {
		t.Errorf("an enrolling session's proof recorded %q, want one signed-in", got)
	}
	recovered := loaded(t, w.sessions, renewWith(t, w.sessions, alice.ID, auth.MethodPasswordRecovery, firefoxOnMac).Value,
		"the recovered session")
	if _, _, err := w.passkeys.StepUpOptions(t.Context(), recovered, auth.Token{}); !isForbidden(err) {
		t.Errorf("a step-up by a recovered session: %v, want *app.ForbiddenError", err)
	}
}

// wantPasskeyStepUp fails the test unless r is a *app.SignedIn of full
// scope that gave the session value a new ID, in place: the session keeps
// its public ID, signed in with the passkey now and fresh, and the
// browser has a device cookie of user's. It returns r.
func (w *passkeyWorld) wantPasskeyStepUp(t *testing.T, r app.Result, user auth.UserID, value string) *app.SignedIn {
	t.Helper()
	in, ok := r.(*app.SignedIn)
	if !ok {
		t.Fatalf("the step-up is %T, want *app.SignedIn", r)
	}
	if in.Scope != account.ScopeFull || in.Session.Name != "__Host-sid" || in.Session.Value == value {
		t.Errorf("the step-up gave scope %d and the cookie %s; want full scope and a new __Host-sid", in.Scope,
			in.Session.Name)
	}
	w.wantDevice(t, in.Device, user)
	wantNoSession(t, w.sessions, value, "the ID before the step-up")
	sess := loaded(t, w.sessions, in.Session.Value, "the stepped-up session")
	if got, _ := sess.User(); got != user || sess.Method() != auth.MethodPasskey || !sess.Fresh(w.now()) {
		t.Errorf("the stepped-up session is of %d, signed in with %s, fresh %t; want %d, passkey, fresh", got,
			sess.Method(), sess.Fresh(w.now()), user)
	}
	return in
}

// TestPasskeySpendsSetUp: a passkey ceremony replaces the browser's
// set-up of an app on the server, as every sign-in and proof ends it.
func TestPasskeySpendsSetUp(t *testing.T) {
	t.Parallel()
	w := newPasskeyWorld(t)
	w.alice(t)
	otto := w.passkeyOnly(t, "otto")
	setUp, err := w.flows.Start(t.Context(), auth.Token{}, app.FlowTOTPSetup, app.ForUser(otto.ID), firefoxOnMac,
		totpSetup(t))
	if err != nil {
		t.Fatal(err)
	}
	prev := token(t, setUp.Value)
	opts, tok := w.signInOptions(t, prev)
	w.wantSignedIn(t, w.signInWith(t, tok, w.get(t, opts, passkeytest.Answer{})), otto.ID, auth.MethodPasskey,
		account.ScopeFull)
	if _, live, err := w.flows.Load(t.Context(), prev, app.FlowTOTPSetup); err != nil || live {
		t.Errorf("the browser's set-up after a passkey sign-in: live %t, %v; want it gone", live, err)
	}
	if autofill, err := w.passkeys.Autofill(t.Context(), tok); err != nil || !autofill {
		t.Errorf("Autofill after a passkey sign-in = %t, %v; want it", autofill, err)
	}
	if autofill, err := w.passkeys.Autofill(t.Context(), w.toSecondStep(t, "alice", auth.Token{})); err == nil && autofill {
		t.Error("Autofill beside a live second step")
	}
}

// TestLastPasskeyStays: an account's only way to sign in, its one
// passkey, cannot be removed, nor one that is all that stands beside a
// password; and a passkey another account holds is none to remove.
func TestLastPasskeyStays(t *testing.T) {
	t.Parallel()
	w := newPasskeyWorld(t)
	otto := w.passkeyOnly(t, "otto")
	value := renewWith(t, w.sessions, otto.ID, auth.MethodPasskey, firefoxOnMac).Value
	infos, err := w.passkeys.List(t.Context(), otto.ID)
	if err != nil || len(infos) != 1 {
		t.Fatalf("List = %v, %v", infos, err)
	}
	s := loaded(t, w.sessions, value, "otto's session")
	_, err = w.passkeys.Remove(t.Context(), s, infos[0].ID, &app.PasskeyCurrent{}, app.DeviceCookie{})
	wantRefused(t, "the last passkey", err, account.ErrLastMethod)
	pia := w.passwordAlone(t, "pia")
	id := w.give(t, pia.ID)
	ps := loaded(t, w.sessions, renewWith(t, w.sessions, pia.ID, auth.MethodPasskey, firefoxOnMac).Value, "pia's session")
	_, err = w.passkeys.Remove(t.Context(), ps, id, &app.TypedCurrent{Value: alicePhrase}, app.DeviceCookie{})
	wantRefused(t, "the passkey beside a password alone", err, account.ErrBelowRule)
	if n := w.passkeysOf(t, otto.ID) + w.passkeysOf(t, pia.ID); n != 2 {
		t.Errorf("%d passkeys left, want both", n)
	}

	alice, _, _ := w.alice(t)
	first, second := w.give(t, alice.ID), w.give(t, alice.ID)
	av := w.signedIn(t, alice)
	as := loaded(t, w.sessions, av, "alice's session")
	if _, err := w.passkeys.Remove(t.Context(), as, infos[0].ID, &app.TypedCurrent{Value: alicePhrase},
		app.DeviceCookie{}); !isNotFound(err) {
		t.Errorf("another account's passkey: %v, want *app.NotFoundError", err)
	}
	c, err := w.passkeys.Remove(t.Context(), as, first, &app.TypedCurrent{Value: alicePhrase}, app.DeviceCookie{})
	if err != nil {
		t.Fatalf("Remove of one of alice's two passkeys: %v", err)
	}
	w.wantRotated(t, c, as, av)
	infos, err = w.passkeys.List(t.Context(), alice.ID)
	if err != nil || len(infos) != 1 || infos[0].ID != second {
		t.Errorf("alice's passkeys after the removal: %v, %v; want the second alone", infos, err)
	}
	if got := w.eventsOf(t, alice.ID); !slices.Equal(got, []string{"method-removed"}) {
		t.Errorf("the log holds %q, want one method-removed", got)
	}
}

// TestConcurrentPasskeyRemovals: two removals at once of the two passkeys
// of an account that has nothing else, each with its own current passkey,
// never both go: the second, judged again inside its transaction, finds
// the last way to sign in.
func TestConcurrentPasskeyRemovals(t *testing.T) {
	t.Parallel()
	w := newPasskeyWorld(t)
	otto := w.account(t, "otto", account.RoleUser, account.StateActive)
	keys := []account.PublicID{w.give(t, otto.ID), w.give(t, otto.ID)}
	held := w.authn.Passkeys()
	type removal struct {
		s    app.Session
		flow auth.Token
		resp string
	}
	var removals []removal
	for i := range keys {
		s := loaded(t, w.sessions, renewWith(t, w.sessions, otto.ID, auth.MethodPasskey, firefoxOnMac).Value, "otto's session")
		opts, c, err := w.passkeys.StepUpOptions(t.Context(), s, auth.Token{})
		resp, err2 := w.authn.Get(options(t, opts, err), held[i].ID, passkeytest.Answer{})
		if err2 != nil {
			t.Fatal(err2)
		}
		removals = append(removals, removal{s: s, flow: token(t, c.Value), resp: string(resp)})
	}
	errs := make([]error, len(keys))
	var wg sync.WaitGroup
	for i := range keys {
		wg.Go(func() {
			_, errs[i] = w.passkeys.Remove(t.Context(), removals[i].s, keys[i],
				&app.PasskeyCurrent{Flow: removals[i].flow, Response: removals[i].resp}, app.DeviceCookie{})
		})
	}
	wg.Wait()
	gone := 0
	for _, err := range errs {
		switch {
		case err == nil:
			gone++
		case errors.Is(err, account.ErrLastMethod), errors.Is(err, account.ErrBelowRule):
		default:
			t.Errorf("a removal: %v, want none or a refusal of the last passkey", err)
		}
	}
	if gone != 1 || w.passkeysOf(t, otto.ID) != 1 {
		t.Errorf("%d removals went, and %d passkeys are left; want one of each", gone, w.passkeysOf(t, otto.ID))
	}
}

// TestRenamePasskey: a fresh session renames its account's passkey;
// another account's is none it renames; and a stale one is asked to step
// up first.
func TestRenamePasskey(t *testing.T) {
	t.Parallel()
	w := newPasskeyWorld(t)
	otto := w.passkeyOnly(t, "otto")
	infos, err := w.passkeys.List(t.Context(), otto.ID)
	if err != nil {
		t.Fatal(err)
	}
	s := loaded(t, w.sessions, renewWith(t, w.sessions, otto.ID, auth.MethodPasskey, firefoxOnMac).Value, "otto's session")
	if err := w.passkeys.Rename(t.Context(), s, infos[0].ID, "  Work phone "); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	if infos, err = w.passkeys.List(t.Context(), otto.ID); err != nil || infos[0].Name.String() != "Work phone" {
		t.Errorf("after the rename, %v, %v; want Work phone", infos, err)
	}
	if _, used := infos[0].LastUsed(); used {
		t.Error("a passkey never used has a last use")
	}
	alice, _, _ := w.alice(t)
	as := loaded(t, w.sessions, w.signedIn(t, alice), "alice's session")
	if err := w.passkeys.Rename(t.Context(), as, infos[0].ID, "Mine"); !isNotFound(err) {
		t.Errorf("a rename of another account's passkey: %v, want *app.NotFoundError", err)
	}
	w.clock.set(w.now().Add(auth.StepUpWindow))
	if err := w.passkeys.Rename(t.Context(), s, infos[0].ID, "Later"); !isStepUpRequired(err) {
		t.Errorf("a rename by a stale session: %v, want *app.StepUpRequiredError", err)
	}
}

// secondByPasskey gives the authenticator's passkey at the second step
// tok names, start to end, and returns what that comes to.
func (w *passkeyWorld) secondByPasskey(t *testing.T, tok auth.Token, ans passkeytest.Answer) app.Result {
	t.Helper()
	opts, err := w.passkeys.SecondStepOptions(t.Context(), tok)
	resp := w.get(t, options(t, opts, err), ans)
	r, err := w.passkeys.SecondStepFinish(t.Context(), app.PasskeyAttempt{
		Flow: tok, Response: bytes.NewReader(resp), Agent: firefoxOnMac,
	})
	if err != nil {
		t.Fatalf("SecondStepFinish: %v", err)
	}
	return r
}

// TestSecondStepPasskey: at the second step a password began, the
// account's passkey stands in for its code: it signs in with the
// passkey, and a passkey that proves nothing for that account, as
// another account's, is answered exactly as a wrong code, counted on the
// step, but not on the name, as no guess makes a passkey's signature; the
// step's ceremony is used once.
func TestSecondStepPasskey(t *testing.T) {
	t.Parallel()
	w := newPasskeyWorld(t)
	alice, _, _ := w.alice(t)
	w.give(t, alice.ID)
	tok := w.toSecondStep(t, "alice", auth.Token{})
	w.wantSignedIn(t, w.secondByPasskey(t, tok, passkeytest.Answer{}), alice.ID, auth.MethodPasskey, account.ScopeFull)

	other := passkeytest.New(httpsBase, rand.Reader)
	bob := w.account(t, "bob", account.RoleUser, account.StateActive)
	if _, err := w.passkeys.GivePasskey(t.Context(), bob.ID, other, "Laptop"); err != nil {
		t.Fatal(err)
	}
	tok = w.toSecondStep(t, "alice", auth.Token{})
	before := w.failuresOf(t, "alice").Count
	opts, err := w.passkeys.SecondStepOptions(t.Context(), tok)
	options(t, opts, err)
	foreign, err := other.Get(opts, other.Passkeys()[0].ID, passkeytest.Answer{})
	if err != nil {
		t.Fatal(err)
	}
	r, err := w.passkeys.SecondStepFinish(t.Context(), app.PasskeyAttempt{Flow: tok, Response: bytes.NewReader(foreign)})
	if wrong, ok := r.(*app.WrongCode); err != nil || !ok || wrong.Left != app.SecondStepTries-1 {
		t.Errorf("another account's passkey at alice's second step: %#v, %v; want *app.WrongCode with 4 left", r, err)
	}
	if got := w.failuresOf(t, "alice").Count; got != before {
		t.Errorf("alice's name holds %d failures, want %d, as before the passkey", got, before)
	}
	// The ceremony was used: the right passkey, answering the same
	// options, is refused as a wrong code too.
	mine := w.get(t, opts, passkeytest.Answer{})
	r, err = w.passkeys.SecondStepFinish(t.Context(), app.PasskeyAttempt{Flow: tok, Response: bytes.NewReader(mine)})
	if err != nil || !isWrongCode(r) {
		t.Errorf("a passkey for a ceremony used already: %T, %v; want *app.WrongCode", r, err)
	}
	w.wantSignedIn(t, w.secondByPasskey(t, tok, passkeytest.Answer{}), alice.ID, auth.MethodPasskey, account.ScopeFull)

	nopasskey := w.toSecondStep(t, "alice", auth.Token{})
	exec(t, w.s, `DELETE FROM passkeys WHERE user_id = ?`, alice.ID)
	if _, err := w.passkeys.SecondStepOptions(t.Context(), nopasskey); !isNotFound(err) {
		t.Errorf("the options at the second step of an account with no passkey: %v, want *app.NotFoundError", err)
	}
	if _, err := w.passkeys.SecondStepOptions(t.Context(), randomToken(t)); !errors.Is(err, app.ErrFlowGone) {
		t.Errorf("the options with no second step: %v, want ErrFlowGone", err)
	}
}

// TestSecondStepPasskeyNotActive: at the second step of an account that
// is not active, its right passkey is answered as a wrong code, and
// nothing is signed in.
func TestSecondStepPasskeyNotActive(t *testing.T) {
	t.Parallel()
	w := newPasskeyWorld(t)
	alice, _, _ := w.alice(t)
	w.give(t, alice.ID)
	tok := w.toSecondStep(t, "alice", auth.Token{})
	exec(t, w.s, `UPDATE users SET state = 'disabled' WHERE id = ?`, alice.ID)
	if r := w.secondByPasskey(t, tok, passkeytest.Answer{}); !isWrongCode(r) {
		t.Errorf("the right passkey of an account turned off: %T, want *app.WrongCode", r)
	}
	if n := w.sessionsOf(t, alice.ID); n != 0 {
		t.Errorf("alice has %d sessions, want none", n)
	}
}

// foreignSecond gives the passkey other made first, which proves nothing
// for the account, at the second step tok names, and returns what that
// comes to.
func (w *passkeyWorld) foreignSecond(t *testing.T, tok auth.Token, other *passkeytest.Authenticator) app.Result {
	t.Helper()
	opts, err := w.passkeys.SecondStepOptions(t.Context(), tok)
	resp, err := other.Get(options(t, opts, err), other.Passkeys()[0].ID, passkeytest.Answer{})
	if err != nil {
		t.Fatal(err)
	}
	r, err := w.passkeys.SecondStepFinish(t.Context(), app.PasskeyAttempt{
		Flow: tok, Response: bytes.NewReader(resp), Agent: firefoxOnMac,
	})
	if err != nil {
		t.Fatalf("SecondStepFinish: %v", err)
	}
	return r
}

// TestSecondStepPasskeyTries: passkeys that prove nothing run a second
// step's tries out as wrong codes do: the fifth sends the browser back to
// its password, with a notice of the step that failed, and the step then
// takes no passkey. None counts on the name, and a new step's right
// passkey signs in at once.
func TestSecondStepPasskeyTries(t *testing.T) {
	t.Parallel()
	w := newPasskeyWorld(t)
	alice, _, _ := w.alice(t)
	w.give(t, alice.ID)
	other := passkeytest.New(httpsBase, rand.Reader)
	bob := w.account(t, "bob", account.RoleUser, account.StateActive)
	if _, err := w.passkeys.GivePasskey(t.Context(), bob.ID, other, "Laptop"); err != nil {
		t.Fatal(err)
	}
	tok := w.toSecondStep(t, "alice", auth.Token{})
	for i := range app.SecondStepTries - 1 {
		wantResult(t, "a passkey that proves nothing", w.foreignSecond(t, tok, other),
			&app.WrongCode{Left: app.SecondStepTries - 1 - i})
	}
	wantResult(t, "the fifth passkey that proves nothing", w.foreignSecond(t, tok, other), &app.StartOver{})
	if got := w.noticesOf(t, alice.ID); !slices.Equal(got, []string{"second-step-failed"}) {
		t.Errorf("alice's notices: %q, want the second step that failed", got)
	}
	if _, err := w.passkeys.SecondStepOptions(t.Context(), tok); !errors.Is(err, app.ErrFlowGone) {
		t.Errorf("the options of a step whose tries ran out: %v, want ErrFlowGone", err)
	}
	if n := w.failuresOf(t, "alice").Count; n != 0 {
		t.Errorf("alice's name holds %d failures, want none", n)
	}

	tok = w.toSecondStep(t, "alice", tok)
	wantResult(t, "the sixth passkey that proves nothing", w.foreignSecond(t, tok, other),
		&app.WrongCode{Left: app.SecondStepTries - 1})
	opts, err := w.passkeys.SecondStepOptions(t.Context(), tok)
	mine := w.get(t, options(t, opts, err), passkeytest.Answer{})
	finish := func() app.Result {
		t.Helper()
		r, err := w.passkeys.SecondStepFinish(t.Context(), app.PasskeyAttempt{
			Flow: tok, Response: bytes.NewReader(mine), Agent: firefoxOnMac,
		})
		if err != nil {
			t.Fatalf("SecondStepFinish: %v", err)
		}
		return r
	}
	w.wantSignedIn(t, finish(), alice.ID, auth.MethodPasskey, account.ScopeFull)
}

// TestPasskeyGates: a ceremony that makes a passkey, or proves one for a
// session, is refused to a session that may not ask for it: no session
// at all; a full session that has not stepped up, for an add; a session
// that may only enrol, of an account that lacks nothing a passkey gives,
// for an add; and one a link started, for a proof.
func TestPasskeyGates(t *testing.T) {
	t.Parallel()
	w := newPasskeyWorld(t)
	alice, _, _ := w.alice(t)
	w.give(t, alice.ID)
	if _, _, err := w.passkeys.AddOptions(t.Context(), app.Session{}, auth.Token{}); !isUnauthenticated(err) {
		t.Errorf("an add with no session: %v, want *app.UnauthenticatedError", err)
	}
	if _, _, err := w.passkeys.StepUpOptions(t.Context(), app.Session{}, auth.Token{}); !isUnauthenticated(err) {
		t.Errorf("a proof with no session: %v, want *app.UnauthenticatedError", err)
	}
	full := loaded(t, w.sessions, w.signedIn(t, alice), "alice's session")
	w.clock.set(w.now().Add(auth.StepUpWindow))
	if _, _, err := w.passkeys.AddOptions(t.Context(), full, auth.Token{}); !isStepUpRequired(err) {
		t.Errorf("an add by a session that has not stepped up: %v, want *app.StepUpRequiredError", err)
	}
	enrolling := loaded(t, w.sessions, w.enrolling(t, alice), "alice's enrolling session")
	if _, _, err := w.passkeys.AddOptions(t.Context(), enrolling, auth.Token{}); !isForbidden(err) {
		t.Errorf("an add by an enrolling session of an account that lacks nothing: %v, want *app.ForbiddenError", err)
	}
	linked := loaded(t, w.sessions, w.linkSession(t, alice), "alice's link session")
	if _, _, err := w.passkeys.StepUpOptions(t.Context(), linked, auth.Token{}); !isForbidden(err) {
		t.Errorf("a proof by a session a link started: %v, want *app.ForbiddenError", err)
	}
}

// TestSetUpTOTPWithPasskey: an account with neither a password nor an app
// sets up an app from its security page once one of its passkeys, asked
// for by the step-up ceremony, proves it is its user: the enrolment's
// steps take the set-up up, and its finish gives the account the app. A
// passkey that proves nothing, a response that is none, or a typed
// credential, begins nothing.
func TestSetUpTOTPWithPasskey(t *testing.T) {
	t.Parallel()
	w := newPasskeyWorld(t)
	otto := w.passkeyOnly(t, "otto")
	value := renewWith(t, w.sessions, otto.ID, auth.MethodPasskey, firefoxOnMac).Value
	s := loaded(t, w.sessions, value, "otto's session")
	if _, err := w.passkeys.SetUpTOTP(t.Context(), s, &app.TypedCurrent{Value: "anything"}, auth.Token{},
		app.DeviceCookie{}); !isForbidden(err) {
		t.Errorf("a typed credential for a passkey-only account: %v, want *app.ForbiddenError", err)
	}
	alice, _, _ := w.alice(t)
	as := loaded(t, w.sessions, w.signedIn(t, alice), "alice's session")
	if _, err := w.passkeys.SetUpTOTP(t.Context(), as, &app.TypedCurrent{Value: alicePhrase}, auth.Token{},
		app.DeviceCookie{}); !isForbidden(err) {
		t.Errorf("a typed password, which Manage.SetUpTOTP takes: %v, want *app.ForbiddenError", err)
	}
	_, err := w.passkeys.SetUpTOTP(t.Context(), s, &app.PasskeyCurrent{Flow: randomToken(t), Response: ""},
		auth.Token{}, app.DeviceCookie{})
	wantRefusedAs(t, "no passkey", err, app.FieldPasskey, app.Malformed)
	opts, sc, err := w.passkeys.StepUpOptions(t.Context(), s, auth.Token{})
	step := token(t, sc.Value)
	unverified := w.get(t, options(t, opts, err), passkeytest.Answer{Unverified: true})
	_, err = w.passkeys.SetUpTOTP(t.Context(), s, &app.PasskeyCurrent{Flow: step, Response: string(unverified)},
		auth.Token{}, app.DeviceCookie{})
	wantRefusedAs(t, "a passkey that proves nothing", err, app.FieldPasskey, app.Wrong)
	var begun int
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT count(*) FROM flows WHERE kind = 'totp-setup'`).
		Scan(&begun); err != nil || begun != 0 {
		t.Errorf("%d set-ups begun, %v; want none", begun, err)
	}

	opts, sc, err = w.passkeys.StepUpOptions(t.Context(), s, auth.Token{})
	step = token(t, sc.Value)
	right := w.get(t, options(t, opts, err), passkeytest.Answer{})
	c, err := w.passkeys.SetUpTOTP(t.Context(), s, &app.PasskeyCurrent{Flow: step, Response: string(right)}, step,
		app.DeviceCookie{})
	if err != nil {
		t.Fatalf("SetUpTOTP with the current passkey: %v", err)
	}
	flow := token(t, c.Value)
	setup, kept, err := w.enrol.StartTOTP(t.Context(), s, flow)
	if err != nil || kept.Name != "" {
		t.Fatalf("StartTOTP of the set-up = %v, a cookie %q; want it taken up", err, kept.Name)
	}
	if setup.AsksPassword() {
		t.Error("the set-up asks for a password, which otto has none of")
	}
	key := keyOf(t, setup)
	if err := w.enrol.ConfirmTOTP(t.Context(), s, flow, codeAt(t, key, w.now()), "", app.DeviceCookie{}); err != nil {
		t.Fatalf("ConfirmTOTP: %v", err)
	}
	if _, err := w.enrol.Finish(t.Context(), s, flow, app.CodesSavedTicked, app.DeviceCookie{}); err != nil {
		t.Fatalf("Finish: %v", err)
	}
	var secret []byte
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT totp_secret FROM users WHERE id = ?`, otto.ID).
		Scan(&secret); err != nil || len(secret) == 0 {
		t.Errorf("otto's app after the set-up: %d bytes, %v; want one", len(secret), err)
	}
}

// TestCodePagePasskeyNotHeldByName: at a second step, the account's
// passkey is judged by the step's tries alone, as a passkey's sign-in is:
// a name whose counter holds a code back holds no passkey back, and a
// passkey that proves nothing counts on the step, not on the name.
func TestCodePagePasskeyNotHeldByName(t *testing.T) {
	t.Parallel()
	w := newPasskeyWorld(t)
	alice, _, _ := w.alice(t)
	w.give(t, alice.ID)
	tok := w.toSecondStep(t, "alice", auth.Token{})
	for range 10 {
		w.attempt(t, attemptOf("alice", "not alice's password", chromeOnLinux))
	}
	before := w.failures(t, "alice")
	if r := w.secondByPasskey(t, tok, passkeytest.Answer{}); !isSignedIn(r) {
		t.Errorf("the passkey at the code step, with the name held back, came to %T, want *SignedIn", r)
	}
	if after := w.failures(t, "alice"); after != before {
		t.Errorf("the name's counter moved from %d to %d at the passkey's step, want no change", before, after)
	}
}
