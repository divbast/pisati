// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"crypto/rand"
	"encoding/base32"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/throttle"
)

// newPhrase is the password the enrolment tests set, unless they say
// otherwise.
const newPhrase = "a long and new passphrase"

// countingRand is crypto/rand, counting the bytes it gives.
type countingRand struct {
	n atomic.Int64
}

func (r *countingRand) Read(p []byte) (int, error) {
	n, err := rand.Read(p)
	r.n.Add(int64(n))
	return n, err
}

// enrolWorld is a sign-in world with the enrolment its sessions set up
// how they sign in with, whose credentials draw from drawn.
type enrolWorld struct {
	*signInWorld
	enrol *app.Enrolment
	drawn *countingRand
}

func newEnrolWorld(t *testing.T) *enrolWorld {
	t.Helper()
	w := &enrolWorld{signInWorld: newSignInWorld(t), drawn: &countingRand{}}
	creds, err := app.NewCredentials(w.s, w.keys, baseURL(t, httpsBase), w.now, w.drawn)
	if err != nil {
		t.Fatalf("NewCredentials: %v", err)
	}
	if w.enrol, err = app.NewEnrolment(w.enrolDeps(t, creds)); err != nil {
		t.Fatalf("NewEnrolment: %v", err)
	}
	return w
}

// enrolDeps returns what the world's enrolment is made from, with creds
// as its credentials.
func (w *enrolWorld) enrolDeps(t *testing.T, creds *app.Credentials) app.EnrolDeps {
	t.Helper()
	return app.EnrolDeps{
		Store: w.s, Credentials: creds, Flows: w.flows, Sessions: w.sessions, Log: w.log, Throttle: w.throttle,
		SignIn: w.signIn, Hasher: w.verifier, Base: baseURL(t, httpsBase), Clock: w.now, Ways: w.ways,
	}
}

// newcomer makes the account name in state st, as the operator does with
// the CLI, not yet set up, and returns it and the cookie value of a
// session that may only set it up, from firefoxOnMac.
func (w *enrolWorld) newcomer(t *testing.T, name string, st account.State) (account.Account, string) {
	t.Helper()
	a, err := w.accounts.Create(t.Context(), app.ActorOperatorCLI, app.NewAccount{
		Username: username(t, name), Role: account.RoleUser, State: st, Origin: app.OriginCLI,
	})
	if err != nil {
		t.Fatalf("Create(%s): %v", name, err)
	}
	return a, renewWith(t, w.sessions, a.ID, auth.MethodEnrolment, firefoxOnMac).Value
}

// session loads the session the cookie value names.
func (w *enrolWorld) session(t *testing.T, value string) app.Session {
	t.Helper()
	return loaded(t, w.sessions, value, "the enrolling session")
}

// setPassword sets newPhrase as the password of the session value's
// account, failing the test unless it is done.
func (w *enrolWorld) setPassword(t *testing.T, value string) {
	t.Helper()
	r, err := w.enrol.SetPassword(t.Context(), w.session(t, value), newPhrase, newPhrase)
	if err != nil {
		t.Fatalf("SetPassword: %v", err)
	}
	if _, ok := r.(*app.Continue); !ok {
		t.Fatalf("SetPassword = %T, want *app.Continue", r)
	}
}

// startTOTP starts the set-up of an authenticator app for the session
// value, in the browser whose flow cookie names prev, and returns the
// set-up, the flow's token and the key, failing the test on an error.
func (w *enrolWorld) startTOTP(t *testing.T, value string, prev auth.Token) (app.TOTPSetup, auth.Token, auth.TOTPKey) {
	t.Helper()
	setup, c, err := w.enrol.StartTOTP(t.Context(), w.session(t, value), prev)
	if err != nil {
		t.Fatalf("StartTOTP: %v", err)
	}
	tok := prev
	if c.Name != "" {
		tok = token(t, c.Value)
	}
	return setup, tok, keyOf(t, setup)
}

// keyOf returns the key a set-up shows as text.
func keyOf(t testing.TB, setup app.TOTPSetup) auth.TOTPKey {
	t.Helper()
	raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(setup.Key())
	if err != nil {
		t.Fatalf("the key shown is not unpadded base32: %v", err)
	}
	k, err := auth.ParseTOTPKey(raw)
	if err != nil {
		t.Fatalf("the key shown is no TOTP key: %v", err)
	}
	return k
}

// confirm confirms the set-up tok names with key's code now, failing the
// test on an error, giving newPhrase when the form asks for the current
// password.
func (w *enrolWorld) confirm(t *testing.T, value string, tok auth.Token, key auth.TOTPKey) {
	t.Helper()
	if err := w.confirmWith(t, value, tok, codeAt(t, key, w.now()), newPhrase); err != nil {
		t.Fatalf("ConfirmTOTP: %v", err)
	}
}

// confirmWith confirms the set-up tok names with code, and current as the
// current password, from no device cookie.
func (w *enrolWorld) confirmWith(t *testing.T, value string, tok auth.Token, code auth.Code, current string) error {
	t.Helper()
	return w.enrol.ConfirmTOTP(t.Context(), w.session(t, value), tok, code, current, app.DeviceCookie{})
}

// codes returns the recovery codes of the set-up tok names, failing the
// test on an error.
func (w *enrolWorld) codes(t *testing.T, value string, tok auth.Token) []auth.RecoveryCode {
	t.Helper()
	got, err := w.enrol.Codes(t.Context(), w.session(t, value), tok)
	if err != nil {
		t.Fatalf("Codes: %v", err)
	}
	return got
}

// finish finishes the set-up tok names, the codes saved, from the browser
// whose device cookie is device, failing the test on an error.
func (w *enrolWorld) finish(t *testing.T, value string, tok auth.Token, device app.DeviceCookie) app.Result {
	t.Helper()
	r, err := w.enrol.Finish(t.Context(), w.session(t, value), tok, app.CodesSavedTicked, device)
	if err != nil {
		t.Fatalf("Finish: %v", err)
	}
	return r
}

// eventsOf returns the security log of user but its account-created
// event, oldest first, each as its kind, then its factor or its method
// when it has one.
func (w *enrolWorld) eventsOf(t *testing.T, user auth.UserID) []string {
	t.Helper()
	rows, err := w.s.DB().QueryContext(t.Context(), `
		SELECT kind, coalesce(factor, method, '') FROM security_events
		WHERE user_id = ? AND kind <> 'account-created' ORDER BY id`, user)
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
		var kind, detail string
		if err := rows.Scan(&kind, &detail); err != nil {
			t.Fatal(err)
		}
		if detail != "" {
			kind += " " + detail
		}
		out = append(out, kind)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// wantEvents fails the test unless user's events are want, in order.
func (w *enrolWorld) wantEvents(t *testing.T, what string, user auth.UserID, want ...string) {
	t.Helper()
	if got := w.eventsOf(t, user); !slices.Equal(got, want) {
		t.Errorf("%s: events %q, want %q", what, got, want)
	}
}

// wantForbidden fails the test unless err is a *app.ForbiddenError.
func wantForbidden(t *testing.T, what string, err error) {
	t.Helper()
	if _, ok := errors.AsType[*app.ForbiddenError](err); !ok {
		t.Errorf("%s: %v, want *app.ForbiddenError", what, err)
	}
}

// totpOf returns the step last accepted and the drift the account user
// holds for its TOTP key, or false when it has none.
func (w *enrolWorld) totpOf(t *testing.T, user auth.UserID) (int64, int64, bool) {
	t.Helper()
	var sealed []byte
	var last, drift *int64
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT totp_secret, totp_last_step, totp_drift FROM users WHERE id = ?`,
		user).Scan(&sealed, &last, &drift); err != nil {
		t.Fatal(err)
	}
	if sealed == nil || last == nil || drift == nil {
		return 0, 0, false
	}
	return *last, *drift, true
}

// wantFinished fails the test unless r is a *app.SignedIn of scope, whose
// session cookie loads a session of user signed in with m, and whose
// device cookie is one of user's, and returns it and what that device
// cookie holds.
func (w *enrolWorld) wantFinished(t *testing.T, r app.Result, user auth.UserID, m auth.Method,
	scope account.Scope,
) (*app.SignedIn, app.DeviceCookie) {
	t.Helper()
	in, ok := r.(*app.SignedIn)
	if !ok {
		t.Fatalf("Finish = %T, want *app.SignedIn", r)
	}
	if in.Scope != scope || in.Session.Name != "__Host-sid" || in.Session.MaxAge <= 0 {
		t.Errorf("Finish signed in scope %d, with the session cookie %s for %d s; want scope %d, __Host-sid, and a "+
			"Max-Age", in.Scope, in.Session.Name, in.Session.MaxAge, scope)
	}
	device := w.wantDevice(t, in.Device, user)
	sess := w.session(t, in.Session.Value)
	if got, _ := sess.User(); got != user || sess.Method() != m || sess.Scope() != scope {
		t.Errorf("the session is of user %d, signed in with %s, scope %d; want %d, %s, %d", got, sess.Method(),
			sess.Scope(), user, m, scope)
	}
	return in, device
}

// enrolled reports whether the account user has set up how it signs in.
func (w *enrolWorld) enrolled(t *testing.T, user auth.UserID) bool {
	t.Helper()
	return count(t, w.s, `SELECT count(*) FROM users WHERE id = ? AND enrolled_at IS NOT NULL`, user) == 1
}

// TestEnrolmentPasswordAndTOTP: a new account sets a password, then an
// authenticator app, confirmed by its code, then saves its recovery
// codes: only then are the app and the codes active, the account set up,
// and the session one that proves both, given a new ID in place; its
// browser gets a device cookie, and the log tells of each factor and the
// codes, with no notice, as a first enrolment changes nothing.
func TestEnrolmentPasswordAndTOTP(t *testing.T) {
	t.Parallel()
	w := newEnrolWorld(t)
	alice, value := w.newcomer(t, "alice", account.StateActive)
	v, err := w.enrol.View(w.session(t, value))
	if err != nil || !slices.Equal(v.Offers, []app.EnrolChoice{app.ChoosePasskey, app.ChoosePasswordTOTP}) ||
		v.Missing != account.MissingFirstMethod || v.Scope != account.ScopeEnrol {
		t.Errorf("View = %+v, %v; want a passkey or a password and an app, for an account that has nothing", v, err)
	}
	w.setPassword(t, value)
	if r := w.attempt(t, attemptOf("alice", newPhrase, firefoxOnMac)); !sameScope(r, account.ScopeEnrol) {
		t.Errorf("a sign-in with the new password alone = %T, want a session that may only enrol", r)
	}

	setup, tok, key := w.startTOTP(t, value, auth.Token{})
	if len(setup.Key()) != 32 {
		t.Errorf("the key is shown as %d characters, want 32", len(setup.Key()))
	}
	if want := auth.OTPAuthURI(key, "blog.example", "alice"); setup.URI() != want {
		t.Errorf("URI = %q, want the otpauth URI of the key for alice at blog.example", setup.URI())
	}
	// The page shown again shows the same key.
	again, c, err := w.enrol.StartTOTP(t.Context(), w.session(t, value), tok)
	if err != nil || again.Key() != setup.Key() || c.Name != "" {
		t.Errorf("StartTOTP again = %t, %q, %v; want the same key, and no new cookie", again.Key() == setup.Key(),
			c.Name, err)
	}
	w.confirm(t, value, tok, key)
	codes := w.codes(t, value, tok)
	if len(codes) != auth.RecoveryCodesPerSet {
		t.Fatalf("%d codes, want %d", len(codes), auth.RecoveryCodesPerSet)
	}
	if _, _, ok := w.totpOf(t, alice.ID); ok {
		t.Error("the app is active before the codes are saved")
	}

	before := w.session(t, value)
	in, device := w.wantFinished(t, w.finish(t, value, tok, app.DeviceCookie{}), alice.ID, auth.MethodPasswordTOTP,
		account.ScopeFull)
	if after := w.session(t, in.Session.Value); after.PublicID() != before.PublicID() {
		t.Error("the session was replaced, not given a new ID in place")
	}
	wantNoSession(t, w.sessions, value, "the session's old ID")
	value = in.Session.Value
	if !w.session(t, value).Fresh(w.now()) {
		t.Error("the session that has just proved both factors has not stepped up")
	}
	last, drift, ok := w.totpOf(t, alice.ID)
	if !ok || last != int64(auth.StepOf(w.now())) || drift != 0 {
		t.Errorf("the app is active %t, its last step %d, drift %d; want it active, with the confirming code's step %d "+
			"and drift 0", ok, last, drift, auth.StepOf(w.now()))
	}
	if n := count(t, w.s, `SELECT count(*) FROM recovery_codes WHERE user_id = ?`, alice.ID); n != auth.RecoveryCodesPerSet {
		t.Errorf("%d recovery codes stored, want %d", n, auth.RecoveryCodesPerSet)
	}
	if !w.enrolled(t, alice.ID) {
		t.Error("the account is not marked as set up")
	}
	// The sign-in with the password alone, above, is in the log too.
	w.wantEvents(t, "the enrolment", alice.ID, "method-added password", "signed-in password", "method-added totp",
		"recovery-codes-made")
	if n := w.noticesOf(t, alice.ID); len(n) != 0 {
		t.Errorf("a first enrolment raised the notices %q, want none", n)
	}

	// Once saved, the codes are never shown again, and the finish sent
	// again is done already.
	if got, err := w.enrol.Codes(t.Context(), w.session(t, value), tok); !errors.Is(err, app.ErrFlowGone) {
		t.Errorf("Codes once saved = %d codes, %v; want app.ErrFlowGone", len(got), err)
	}
	if r, err := w.enrol.Finish(t.Context(), w.session(t, value), tok, app.CodesSavedTicked, device); err != nil ||
		!sameResult(r, &app.AlreadyDone{}) {
		t.Errorf("Finish again = %T, %v; want *app.AlreadyDone", r, err)
	}
	w.wantEvents(t, "the finish sent again", alice.ID, "method-added password", "signed-in password",
		"method-added totp", "recovery-codes-made")

	// The code that confirmed the app never signs in.
	need, ok := w.attempt(t, attemptOf("alice", newPhrase, firefoxOnMac)).(*app.NeedSecondFactor)
	if !ok {
		t.Fatal("the password no longer asks for a code")
	}
	if r := w.second(t, token(t, need.Flow.Value), &app.TOTPCode{Code: codeAt(t, key, w.now())}, firefoxOnMac); !sameResult(r,
		&app.WrongCode{Left: app.SecondStepTries - 1}) {
		t.Errorf("the confirming code at sign-in = %#v, want a wrong code", r)
	}
}

// sameScope reports whether r signs in a session of scope.
func sameScope(r app.Result, scope account.Scope) bool {
	in, ok := r.(*app.SignedIn)
	return ok && in.Scope == scope
}

// TestEnrolmentOffers: what the enrolment page offers follows what the
// account must still set up and what the session may do.
func TestEnrolmentOffers(t *testing.T) {
	t.Parallel()
	w := newEnrolWorld(t)
	for i, tt := range []struct {
		name  string
		m     auth.Method
		setUp func(t *testing.T, id auth.UserID)
		want  []app.EnrolChoice
	}{
		{name: "a new account", m: auth.MethodEnrolment, want: []app.EnrolChoice{app.ChoosePasskey, app.ChoosePasswordTOTP}},
		{
			name: "a password alone", m: auth.MethodPassword,
			setUp: func(t *testing.T, id auth.UserID) { w.password(t, id, alicePhrase) },
			want:  []app.EnrolChoice{app.ChoosePasskey, app.ChooseTOTP},
		},
		{
			name: "an app kept through a reset", m: auth.MethodEnrolment,
			setUp: func(t *testing.T, id auth.UserID) { w.totp(t, id) },
			want:  []app.EnrolChoice{app.ChoosePassword},
		},
		{
			name: "every factor, none proved", m: auth.MethodEnrolment,
			setUp: func(t *testing.T, id auth.UserID) { w.password(t, id, alicePhrase); w.totp(t, id) },
			want:  []app.EnrolChoice{app.ChooseProve},
		},
		{
			name: "a provider alone", m: auth.MethodProvider,
			setUp: func(t *testing.T, id auth.UserID) { w.provider(t, id) },
			want:  []app.EnrolChoice{app.ChoosePasskey, app.ChooseTOTP},
		},
		{
			name: "after a recovery", m: auth.MethodPasswordRecovery,
			setUp: func(t *testing.T, id auth.UserID) { w.password(t, id, alicePhrase); w.totp(t, id) },
			want:  []app.EnrolChoice{app.ChoosePasskey, app.ChooseTOTP},
		},
		{
			name: "a full session", m: auth.MethodPasswordTOTP,
			setUp: func(t *testing.T, id auth.UserID) { w.password(t, id, alicePhrase); w.totp(t, id) },
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a, _ := w.newcomer(t, "user"+strconv.Itoa(i), account.StateActive)
			if tt.setUp != nil {
				tt.setUp(t, a.ID)
			}
			sess := w.session(t, renewWith(t, w.sessions, a.ID, tt.m, firefoxOnMac).Value)
			v, err := w.enrol.View(sess)
			if err != nil {
				t.Fatalf("View: %v", err)
			}
			if !slices.Equal(v.Offers, tt.want) || v.Scope != sess.Scope() || v.Missing != sess.Account().Missing() {
				t.Errorf("View = %+v, want the offers %v, the session's scope and what the account misses", v, tt.want)
			}
		})
	}
}

// provider links the account id to an account at the OIDC provider.
func (w *enrolWorld) provider(t *testing.T, id auth.UserID) {
	t.Helper()
	exec(t, w.s, `INSERT INTO oidc_identities (user_id, issuer, subject, created_at) VALUES (?, ?, ?, ?)`, id,
		"https://id.example", "subject-"+strings.Repeat("x", int(id)), ms(w.now()))
}

// TestEnrolNeedsStepUpWhenFull: a full session sets up nothing unless it
// signed in within the step-up window, and even then sets no password,
// starts no set-up of its own and proves nothing: a full account changes
// a factor from its security page, which asks for its current one first.
func TestEnrolNeedsStepUpWhenFull(t *testing.T) {
	t.Parallel()
	w := newEnrolWorld(t)
	alice, key, _ := w.alice(t)
	value := renewWith(t, w.sessions, alice.ID, auth.MethodPasswordTOTP, firefoxOnMac).Value
	ctx := t.Context()
	// The steps' errors, each by the step's name: a list rather than a
	// map's literal, which the secret scanner reads as a password given a
	// value.
	steps := func(sess app.Session) map[string]error {
		_, viewErr := w.enrol.View(sess)
		_, setErr := w.enrol.SetPassword(ctx, sess, newPhrase, newPhrase)
		_, _, startErr := w.enrol.StartTOTP(ctx, sess, auth.Token{})
		confirmErr := w.enrol.ConfirmTOTP(ctx, sess, randomToken(t), codeAt(t, key, w.now()), alicePhrase, app.DeviceCookie{})
		_, codesErr := w.enrol.Codes(ctx, sess, randomToken(t))
		_, finishErr := w.enrol.Finish(ctx, sess, randomToken(t), app.CodesSavedTicked, app.DeviceCookie{})
		_, proveErr := w.enrol.ProveTOTP(ctx, sess, w.totpCode(t, key), app.DeviceCookie{}, auth.Token{})
		named := []struct {
			name string
			err  error
		}{
			{"View", viewErr},
			{"SetPassword", setErr},
			{"StartTOTP", startErr},
			{"ConfirmTOTP", confirmErr},
			{"Codes", codesErr},
			{"Finish", finishErr},
			{"ProveTOTP", proveErr},
		}
		errs := make(map[string]error, len(named))
		for _, n := range named {
			errs[n.name] = n.err
		}
		return errs
	}

	w.clock.set(at.Add(auth.StepUpWindow))
	for name, err := range steps(w.session(t, value)) {
		if _, ok := errors.AsType[*app.StepUpRequiredError](err); !ok {
			t.Errorf("%s of a full session signed in 10 minutes ago: %v, want *app.StepUpRequiredError", name, err)
		}
	}

	w.clock.set(at.Add(auth.StepUpWindow - time.Second))
	fresh := steps(w.session(t, value))
	for _, name := range []string{"SetPassword", "StartTOTP", "ProveTOTP"} {
		wantForbidden(t, name+" of a fresh full session", fresh[name])
	}
	if v, err := w.enrol.View(w.session(t, value)); err != nil || len(v.Offers) != 0 || v.Scope != account.ScopeFull {
		t.Errorf("View of a fresh full session = %+v, %v; want no offer", v, err)
	}
	for _, name := range []string{"ConfirmTOTP", "Codes", "Finish"} {
		if !errors.Is(fresh[name], app.ErrFlowGone) {
			t.Errorf("%s of a fresh full session with no set-up: %v, want app.ErrFlowGone", name, fresh[name])
		}
	}
	if got := w.eventsOf(t, alice.ID); len(got) != 0 {
		t.Errorf("the refused steps recorded %q", got)
	}
}

// TestRecoverCannotSetPassword: a session signed in with a recovery code
// sets up a new second factor and nothing else: never a password.
func TestRecoverCannotSetPassword(t *testing.T) {
	t.Parallel()
	w := newEnrolWorld(t)
	alice, _, _ := w.alice(t)
	sess := w.session(t, renewWith(t, w.sessions, alice.ID, auth.MethodPasswordRecovery, firefoxOnMac).Value)
	_, err := w.enrol.SetPassword(t.Context(), sess, newPhrase, newPhrase)
	wantForbidden(t, "SetPassword of a recovered session", err)
	v, err := w.enrol.View(sess)
	if err != nil || slices.Contains(v.Offers, app.ChoosePasswordTOTP) || slices.Contains(v.Offers, app.ChoosePassword) {
		t.Errorf("View of a recovered session = %+v, %v; want no password offered", v, err)
	}
	if _, err := w.signIn.Password(t.Context(), attemptOf("alice", newPhrase, firefoxOnMac)); err != nil {
		t.Fatal(err)
	}
	if got := w.eventsOf(t, alice.ID); slices.Contains(got, "method-added password") {
		t.Errorf("the recovered session set a password: %q", got)
	}
}

// TestEnrolmentSetPasswordRules: the new password is typed twice, and the
// two must be the same; then the password's own rules apply; a refused
// password stores nothing, and an account that has its password sets no
// other here.
func TestEnrolmentSetPasswordRules(t *testing.T) {
	t.Parallel()
	w := newEnrolWorld(t)
	alice, value := w.newcomer(t, "alice", account.StateActive)
	for _, tt := range []struct {
		name, raw, again string
		field            app.Field
		reason           app.Reason
	}{
		{name: "typed differently", raw: newPhrase, again: newPhrase + " ", field: app.FieldPasswordAgain, reason: app.Mismatch},
		{name: "the second left empty", raw: newPhrase, field: app.FieldPasswordAgain, reason: app.Mismatch},
		{name: "too short, twice", raw: "short", again: "short", field: app.FieldPassword, reason: app.TooShort},
		{name: "the username in it", raw: "alice-" + newPhrase, again: "alice-" + newPhrase, field: app.FieldPassword, reason: app.NotAllowed},
	} {
		_, err := w.enrol.SetPassword(t.Context(), w.session(t, value), tt.raw, tt.again)
		wantInvalid(t, err, tt.field, tt.reason)
	}
	if n := count(t, w.s, `SELECT count(*) FROM users WHERE id = ? AND password_hash IS NOT NULL`, alice.ID); n != 0 {
		t.Error("a refused password was stored")
	}
	w.setPassword(t, value)
	if r := w.attempt(t, attemptOf("alice", newPhrase, firefoxOnMac)); !sameScope(r, account.ScopeEnrol) {
		t.Errorf("the password set does not sign in: %T", r)
	}
	_, err := w.enrol.SetPassword(t.Context(), w.session(t, value), alicePhrase, alicePhrase)
	wantForbidden(t, "a second SetPassword", err)
	if r := w.attempt(t, attemptOf("alice", newPhrase, firefoxOnMac)); !sameScope(r, account.ScopeEnrol) {
		t.Errorf("a second SetPassword changed the password: %T", r)
	}
	if got := w.loggedOf(t, alice.ID); len(got) < 1 || got[0] != (logged{
		kind: "method-added", browser: "firefox", system: "macos", actor: "account",
	}) {
		t.Errorf("the log begins %+v, want the password added from the session's browser", got)
	}
}

// TestStartTOTPReusesTheFlow: the set-up page shown again shows the same
// key, until its flow is spent or has expired, or the browser has
// started another; a flow of another account is never shown.
func TestStartTOTPReusesTheFlow(t *testing.T) {
	t.Parallel()
	w := newEnrolWorld(t)
	_, value := w.newcomer(t, "alice", account.StateActive)
	w.setPassword(t, value)
	first, tok, _ := w.startTOTP(t, value, auth.Token{})

	w.clock.set(at.Add(app.TOTPSetupLifetime - time.Second))
	if again, _, _ := w.startTOTP(t, value, tok); again.Key() != first.Key() {
		t.Error("the set-up shown again before its flow expires shows another key")
	}
	w.clock.set(at.Add(app.TOTPSetupLifetime))
	later, newer, _ := w.startTOTP(t, value, tok)
	if later.Key() == first.Key() || newer.Digest() == tok.Digest() {
		t.Error("the set-up shown again once its flow expired shows the same key, or keeps its flow")
	}

	_, bobValue := w.newcomer(t, "bob", account.StateActive)
	w.setPassword(t, bobValue)
	if bobs, _, _ := w.startTOTP(t, bobValue, newer); bobs.Key() == later.Key() {
		t.Error("another account's set-up in the browser showed alice's key")
	}
}

// TestEnrolWrongCodeNotCounted: a wrong code confirming a new app is the
// user's to retype, and counts no failure anywhere: the code is checked
// against the key the page shows, which is no secret to its user.
func TestEnrolWrongCodeNotCounted(t *testing.T) {
	t.Parallel()
	w := newEnrolWorld(t)
	alice, value := w.newcomer(t, "alice", account.StateActive)
	w.setPassword(t, value)
	_, tok, key := w.startTOTP(t, value, auth.Token{})
	for range 20 {
		err := w.confirmWith(t, value, tok, codeAt(t, key, w.now().Add(time.Hour)), "")
		wantInvalid(t, err, app.FieldCode, app.Wrong)
	}
	if f, err := w.throttle.NameFailures(t.Context(), "alice"); err != nil || f.Count != 0 {
		t.Errorf("the name's counter holds %+v, %v; want no failure", f, err)
	}
	if f, ok, err := w.flows.Load(t.Context(), tok, app.FlowTOTPSetup); err != nil || !ok || f.Spent || f.Attempts != 0 {
		t.Errorf("the set-up's flow loads %t, spent %t, %d attempts, %v; want it as it was", ok, f.Spent, f.Attempts, err)
	}
	if _, err := w.enrol.Codes(t.Context(), w.session(t, value), tok); !errors.Is(err, app.ErrFlowGone) {
		t.Errorf("Codes before a right code: %v, want app.ErrFlowGone", err)
	}
	w.confirm(t, value, tok, key)
	if got := w.eventsOf(t, alice.ID); !slices.Equal(got, []string{"method-added password"}) {
		t.Errorf("the confirmed set-up recorded %q before its finish", got)
	}
}

// TestConfirmTOTPOnce: two confirmations of one set-up at once make one
// set of codes, which the codes page then shows.
func TestConfirmTOTPOnce(t *testing.T) {
	t.Parallel()
	w := newEnrolWorld(t)
	_, value := w.newcomer(t, "alice", account.StateActive)
	w.setPassword(t, value)
	_, tok, key := w.startTOTP(t, value, auth.Token{})
	sess, code := w.session(t, value), codeAt(t, key, w.now())
	drawn := w.drawn.n.Load()
	var failed atomic.Int64
	together(t, 2, func() {
		if err := w.enrol.ConfirmTOTP(t.Context(), sess, tok, code, "", app.DeviceCookie{}); err != nil {
			failed.Add(1)
			t.Errorf("ConfirmTOTP: %v", err)
		}
	})
	if got, want := w.drawn.n.Load()-drawn, int64(15*auth.RecoveryCodesPerSet); got != want {
		t.Errorf("the two confirmations drew %d random bytes, want %d: one set of codes", got, want)
	}
	first := w.codes(t, value, tok)
	if second := w.codes(t, value, tok); len(first) != auth.RecoveryCodesPerSet || first[0].Reveal() != second[0].Reveal() {
		t.Error("the codes page shows other codes each time")
	}
}

// TestRecoveryCodesStableUntilSaved: the codes stay the same however
// often they are shown, until the box is ticked; a finish without it
// keeps them, and activates nothing.
func TestRecoveryCodesStableUntilSaved(t *testing.T) {
	t.Parallel()
	w := newEnrolWorld(t)
	alice, value := w.newcomer(t, "alice", account.StateActive)
	w.setPassword(t, value)
	_, tok, key := w.startTOTP(t, value, auth.Token{})
	w.confirm(t, value, tok, key)
	shown := w.codes(t, value, tok)
	_, err := w.enrol.Finish(t.Context(), w.session(t, value), tok, app.CodesSavedNotTicked, app.DeviceCookie{})
	wantInvalid(t, err, app.FieldCodesSaved, app.Required)
	if _, _, ok := w.totpOf(t, alice.ID); ok || w.enrolled(t, alice.ID) {
		t.Error("a finish without the box ticked activated the app, or set the account up")
	}
	again := w.codes(t, value, tok)
	for i := range shown {
		if again[i].Reveal() != shown[i].Reveal() {
			t.Fatalf("code %d is another after a finish without the box ticked", i+1)
		}
	}
	w.wantFinished(t, w.finish(t, value, tok, app.DeviceCookie{}), alice.ID, auth.MethodPasswordTOTP, account.ScopeFull)
	// The codes shown are the ones that work.
	need, ok := w.attempt(t, attemptOf("alice", newPhrase, safariOnIOS)).(*app.NeedSecondFactor)
	if !ok {
		t.Fatal("the password asks for no code")
	}
	w.wantFinishedSecond(t, w.second(t, token(t, need.Flow.Value), &app.RecoveryCode{Code: shown[4]}, safariOnIOS),
		alice.ID)
}

// wantFinishedSecond fails the test unless r signs user in with a
// recovery code.
func (w *enrolWorld) wantFinishedSecond(t *testing.T, r app.Result, user auth.UserID) {
	t.Helper()
	w.wantSignedIn(t, r, user, auth.MethodPasswordRecovery, account.ScopeRecover)
}

// TestEnrolPendingEndsWaiting: an applicant whose account waits for an
// admin sets up how it signs in, and then its session ends: the answer
// says the application is waiting, and the browser keeps a device cookie
// for when the account is approved.
func TestEnrolPendingEndsWaiting(t *testing.T) {
	t.Parallel()
	w := newEnrolWorld(t)
	pat, value := w.newcomer(t, "pat", account.StatePending)
	w.setPassword(t, value)
	_, tok, key := w.startTOTP(t, value, auth.Token{})
	w.confirm(t, value, tok, key)
	r := w.finish(t, value, tok, app.DeviceCookie{})
	waiting, ok := r.(*app.Waiting)
	if !ok {
		t.Fatalf("Finish of a pending account = %T, want *app.Waiting", r)
	}
	if waiting.Session.Name != "__Host-sid" || waiting.Session.MaxAge >= 0 || waiting.Session.Value != "" {
		t.Errorf("Waiting's session cookie is %s=%q for %d s, want the cookie that expires it", waiting.Session.Name,
			waiting.Session.Value, waiting.Session.MaxAge)
	}
	w.wantDevice(t, waiting.Device, pat.ID)
	wantNoSession(t, w.sessions, value, "the applicant's session after its enrolment")
	if _, _, ok := w.totpOf(t, pat.ID); !ok || !w.enrolled(t, pat.ID) {
		t.Error("the applicant's app is not active, or its account not set up")
	}
	w.wantEvents(t, "the applicant's enrolment", pat.ID, "method-added password", "method-added totp",
		"recovery-codes-made")
}

// TestProveAfterReset: a reset that keeps the app clears the password;
// the session of its link sets a new one, then proves the app with its
// code, which signs it in with both; or with a recovery code, which signs
// it in recovered, telling every session of the account.
func TestProveAfterReset(t *testing.T) {
	t.Parallel()
	for _, recovery := range []bool{false, true} {
		w := newEnrolWorld(t)
		alice, key, codes := w.alice(t)
		exec(t, w.s, `UPDATE users SET password_hash = NULL WHERE id = ?`, alice.ID)
		value := renewWith(t, w.sessions, alice.ID, auth.MethodEnrolment, firefoxOnMac).Value
		if v, err := w.enrol.View(w.session(t, value)); err != nil || !slices.Equal(v.Offers, []app.EnrolChoice{app.ChoosePassword}) {
			t.Errorf("View after a reset = %+v, %v; want the password alone", v, err)
		}
		w.setPassword(t, value)
		if v, err := w.enrol.View(w.session(t, value)); err != nil || !slices.Equal(v.Offers, []app.EnrolChoice{app.ChooseProve}) ||
			v.Missing != account.MissingNothing {
			t.Errorf("View once the password is set = %+v, %v; want the proof", v, err)
		}
		_, err := w.enrol.ProveTOTP(t.Context(), w.session(t, value), w.wrongCode(t), app.DeviceCookie{}, auth.Token{})
		wantInvalid(t, err, app.FieldCode, app.Wrong)
		if f, err := w.throttle.NameFailures(t.Context(), "alice"); err != nil || f.Count != 1 {
			t.Errorf("a wrong proof counted %+v, %v; want one failure on the name", f, err)
		}
		if got := w.logs.String(); strings.Count(got, `"step":"prove"`) != 1 {
			t.Errorf("the operator's log after a wrong proof:\n%s\nwant one record of the proof refused", got)
		}
		wantNoName(t, w.logs.String(), "alice")

		code, m, scope := w.totpCode(t, key), auth.MethodPasswordTOTP, account.ScopeFull
		wantEvents := []string{"method-added password", "signed-in password+totp"}
		wantNotices := []string{"method-changed"}
		if recovery {
			code, m, scope = &app.RecoveryCode{Code: codes[0]}, auth.MethodPasswordRecovery, account.ScopeRecover
			wantEvents = []string{"method-added password", "recovery-code-used", "signed-in password+recovery"}
			wantNotices = []string{"method-changed", "recovery"}
		}
		r, err := w.enrol.ProveTOTP(t.Context(), w.session(t, value), code, app.DeviceCookie{}, auth.Token{})
		if err != nil {
			t.Fatalf("ProveTOTP: %v", err)
		}
		w.wantFinished(t, r, alice.ID, m, scope)
		w.wantEvents(t, "the proof", alice.ID, wantEvents...)
		if got := w.noticesOf(t, alice.ID); !slices.Equal(got, wantNotices) {
			t.Errorf("notices %q, want %q", got, wantNotices)
		}
		wantNoSession(t, w.sessions, value, "the session's old ID")
		if recovery {
			if n := count(t, w.s, `SELECT count(*) FROM recovery_codes WHERE user_id = ?`, alice.ID); n != len(codes)-1 {
				t.Errorf("%d codes left, want %d: the one used gone", n, len(codes)-1)
			}
		}
	}
}

// TestEnrolProviderAccount: an account that signs in with the OIDC
// provider alone sets up an app, and gets no recovery codes, which stand
// in for a password's second factor alone.
func TestEnrolProviderAccount(t *testing.T) {
	t.Parallel()
	w := newEnrolWorld(t)
	pia, _ := w.newcomer(t, "pia", account.StateActive)
	w.provider(t, pia.ID)
	value := renewWith(t, w.sessions, pia.ID, auth.MethodProvider, firefoxOnMac).Value
	_, tok, key := w.startTOTP(t, value, auth.Token{})
	drawn := w.drawn.n.Load()
	w.confirm(t, value, tok, key)
	if codes := w.codes(t, value, tok); len(codes) != 0 || w.drawn.n.Load() != drawn {
		t.Errorf("a provider account's set-up made %d codes", len(codes))
	}
	r, err := w.enrol.Finish(t.Context(), w.session(t, value), tok, app.CodesSavedNotTicked, app.DeviceCookie{})
	if err != nil {
		t.Fatalf("Finish: %v", err)
	}
	w.wantFinished(t, r, pia.ID, auth.MethodProviderTOTP, account.ScopeFull)
	w.wantEvents(t, "the provider account's enrolment", pia.ID, "method-added totp")
	if n := count(t, w.s, `SELECT count(*) FROM recovery_codes WHERE user_id = ?`, pia.ID); n != 0 {
		t.Errorf("%d recovery codes stored, want none", n)
	}
}

// TestEnrolLaterRaisesOneNotice: an account set up before that sets up an
// app now, as a password-only account must, confirms its current password
// on the app's form, and changes how it signs in: every session of it is
// told, once. A session that signed in with the password longer ago than
// the step-up window has not stepped up for the app it adds.
func TestEnrolLaterRaisesOneNotice(t *testing.T) {
	t.Parallel()
	w := newEnrolWorld(t)
	sam := w.account(t, "sam", account.RoleAdmin, account.StateActive)
	w.password(t, sam.ID, alicePhrase)
	value := renewWith(t, w.sessions, sam.ID, auth.MethodPassword, firefoxOnMac).Value
	w.clock.set(at.Add(auth.StepUpWindow + time.Minute))
	setup, tok, key := w.startTOTP(t, value, auth.Token{})
	if !setup.AsksPassword() {
		t.Error("the app's form of an account set up before asks for no current password")
	}
	if err := w.confirmWith(t, value, tok, codeAt(t, key, w.now()), alicePhrase); err != nil {
		t.Fatalf("ConfirmTOTP: %v", err)
	}
	in, _ := w.wantFinished(t, w.finish(t, value, tok, app.DeviceCookie{}), sam.ID, auth.MethodPasswordTOTP,
		account.ScopeFull)
	if w.session(t, in.Session.Value).Fresh(w.now()) {
		t.Error("a session that signed in 11 minutes ago stepped up by adding an app")
	}
	w.wantEvents(t, "the later enrolment", sam.ID, "method-added totp", "recovery-codes-made")
	if got := w.noticesOf(t, sam.ID); !slices.Equal(got, []string{"method-changed"}) {
		t.Errorf("notices %q, want one method-changed", got)
	}
}

// TestEnrolRecoveredSession: a session signed in with a recovery code
// sets up a new app, with new codes; it is then recovered, a full
// session that has not stepped up, and every session is told.
func TestEnrolRecoveredSession(t *testing.T) {
	t.Parallel()
	w := newEnrolWorld(t)
	alice, old, _ := w.alice(t)
	value := renewWith(t, w.sessions, alice.ID, auth.MethodPasswordRecovery, firefoxOnMac).Value
	_, tok, key := w.startTOTP(t, value, auth.Token{})
	if err := w.confirmWith(t, value, tok, codeAt(t, key, w.now()), alicePhrase); err != nil {
		t.Fatalf("ConfirmTOTP: %v", err)
	}
	codes := w.codes(t, value, tok)
	in, _ := w.wantFinished(t, w.finish(t, value, tok, app.DeviceCookie{}), alice.ID, auth.MethodRecovered,
		account.ScopeFull)
	if w.session(t, in.Session.Value).Fresh(w.now()) {
		t.Error("the recovered session may do what needs a step-up")
	}
	w.wantEvents(t, "the recovery", alice.ID, "method-added totp", "recovery-codes-made", "recovery-completed")
	if got := w.noticesOf(t, alice.ID); !slices.Equal(got, []string{"method-changed"}) {
		t.Errorf("notices %q, want one method-changed", got)
	}
	// The old app is gone, and the new codes are the account's.
	need, ok := w.attempt(t, attemptOf("alice", alicePhrase, safariOnIOS)).(*app.NeedSecondFactor)
	if !ok {
		t.Fatal("the password asks for no code")
	}
	if r := w.second(t, token(t, need.Flow.Value), w.totpCode(t, old), safariOnIOS); !sameResult(r,
		&app.WrongCode{Left: app.SecondStepTries - 1}) {
		t.Errorf("the old app's code = %#v, want a wrong code", r)
	}
	w.wantFinishedSecond(t, w.second(t, token(t, need.Flow.Value), &app.RecoveryCode{Code: codes[0]}, safariOnIOS),
		alice.ID)
}

// TestEnrolmentGivesTheBrowserADevice: the browser that set the account
// up is one it has signed in from, so that a sign-in from it later is no
// new browser to tell of, and the account's first sign-in, so that a
// later one from another browser is.
func TestEnrolmentGivesTheBrowserADevice(t *testing.T) {
	t.Parallel()
	for _, keep := range []bool{true, false} {
		w := newEnrolWorld(t)
		alice, value := w.newcomer(t, "alice", account.StateActive)
		w.setPassword(t, value)
		_, tok, key := w.startTOTP(t, value, auth.Token{})
		w.confirm(t, value, tok, key)
		_, device := w.wantFinished(t, w.finish(t, value, tok, app.DeviceCookie{}), alice.ID, auth.MethodPasswordTOTP,
			account.ScopeFull)
		if !keep {
			device = app.DeviceCookie{}
		}
		// A sign-in elsewhere, which is told of, then one from the browser
		// that enrolled, which is not, when it keeps its device cookie.
		w.clock.set(at.Add(time.Minute))
		w.signInFully(t, "alice", key, chromeOnLinux, app.DeviceCookie{})
		w.clock.set(at.Add(2 * time.Minute))
		w.signInFully(t, "alice", key, firefoxOnMac, device)
		want := []string{"new-browser"}
		if !keep {
			want = []string{"new-browser", "new-browser"}
		}
		if got := w.noticesOf(t, alice.ID); !slices.Equal(got, want) {
			t.Errorf("with the enrolling browser's device cookie kept %t: notices %q, want %q", keep, got, want)
		}
	}
}

// signInFully signs name in with newPhrase and key's code now, from agent
// with device, failing the test unless it signs in.
func (w *enrolWorld) signInFully(t *testing.T, name string, key auth.TOTPKey, agent auth.Agent, device app.DeviceCookie) {
	t.Helper()
	a := attemptOf(name, newPhrase, agent)
	a.Device = device
	need, ok := w.attempt(t, a).(*app.NeedSecondFactor)
	if !ok {
		t.Fatal("the password asks for no code")
	}
	r := w.secondWith(t, app.CodeAttempt{Flow: token(t, need.Flow.Value), Code: w.totpCode(t, key), Agent: agent, Device: device})
	if !sameScope(r, account.ScopeFull) {
		t.Fatalf("the sign-in = %T, want a full session", r)
	}
}

// TestNewEnrolmentRefusesMissingDeps: each dependency missing is named.
func TestNewEnrolmentRefusesMissingDeps(t *testing.T) {
	t.Parallel()
	w := newEnrolWorld(t)
	full := w.enrolDeps(t, w.creds)
	for field, unset := range map[string]func(*app.EnrolDeps){
		"Store":       func(d *app.EnrolDeps) { d.Store = nil },
		"Credentials": func(d *app.EnrolDeps) { d.Credentials = nil },
		"Flows":       func(d *app.EnrolDeps) { d.Flows = nil },
		"Sessions":    func(d *app.EnrolDeps) { d.Sessions = nil },
		"Log":         func(d *app.EnrolDeps) { d.Log = nil },
		"Throttle":    func(d *app.EnrolDeps) { d.Throttle = nil },
		"SignIn":      func(d *app.EnrolDeps) { d.SignIn = nil },
		"Hasher":      func(d *app.EnrolDeps) { d.Hasher = nil },
		"Base":        func(d *app.EnrolDeps) { d.Base = config.BaseURL{} },
		"Clock":       func(d *app.EnrolDeps) { d.Clock = nil },
	} {
		d := full
		unset(&d)
		if e, err := app.NewEnrolment(d); err == nil || e != nil || !strings.Contains(err.Error(), "EnrolDeps."+field) {
			t.Errorf("NewEnrolment without %s = %v, %v; want an error naming EnrolDeps.%s", field, e, err, field)
		}
	}
	var zero *app.Enrolment
	if _, err := zero.View(app.Session{}); err == nil {
		t.Error("a nil Enrolment's View: no error")
	}
}

// TestEnrolKeepsTheCodesDrift: a code of the step before confirms the app
// as one of now's does, and the key is made active with that code's step
// and its drift, so that the security page can tell of a slow clock.
func TestEnrolKeepsTheCodesDrift(t *testing.T) {
	t.Parallel()
	w := newEnrolWorld(t)
	alice, value := w.newcomer(t, "alice", account.StateActive)
	w.setPassword(t, value)
	_, tok, key := w.startTOTP(t, value, auth.Token{})
	if err := w.confirmWith(t, value, tok, codeAt(t, key, w.now().Add(-30*time.Second)), ""); err != nil {
		t.Fatalf("ConfirmTOTP with the step before's code: %v", err)
	}
	w.finish(t, value, tok, app.DeviceCookie{})
	if last, drift, ok := w.totpOf(t, alice.ID); !ok || last != int64(auth.StepOf(w.now())-1) || drift != -1 {
		t.Errorf("the app is active %t, its last step %d, drift %d; want the step before now's, %d, and -1", ok, last,
			drift, auth.StepOf(w.now())-1)
	}
}

// wantSetUpAlready fails the test unless err is the *app.ConflictError of a
// set-up whose account holds a second factor already.
func wantSetUpAlready(t *testing.T, what string, err error) {
	t.Helper()
	if _, ok := errors.AsType[*app.ConflictError](err); !ok {
		t.Errorf("%s: %v, want *app.ConflictError", what, err)
	}
}

// signedInWithPassword signs alice in with newPhrase alone, from agent,
// and returns the cookie value of the session it gives, which may only
// enrol.
func (w *enrolWorld) signedInWithPassword(t *testing.T, agent auth.Agent) string {
	t.Helper()
	in, ok := w.attempt(t, attemptOf("alice", newPhrase, agent)).(*app.SignedIn)
	if !ok || in.Scope != account.ScopeEnrol {
		t.Fatalf("the password alone does not sign in a session that may only enrol")
	}
	return in.Session.Value
}

// TestSecondSessionCannotReplaceTheApp: once one session of an account has
// set up its app, another that may only enrol, as a sign-in with the
// password alone gives, takes no step of a set-up of its own: it would
// replace the app and the codes without proving them. Its page offers to
// prove the app instead.
func TestSecondSessionCannotReplaceTheApp(t *testing.T) {
	t.Parallel()
	w := newEnrolWorld(t)
	alice, a := w.newcomer(t, "alice", account.StateActive)
	w.setPassword(t, a)
	b := w.signedInWithPassword(t, chromeOnLinux)
	_, bTok, bKey := w.startTOTP(t, b, auth.Token{})

	_, aTok, aKey := w.startTOTP(t, a, auth.Token{})
	w.confirm(t, a, aTok, aKey)
	codes := w.codes(t, a, aTok)
	w.finish(t, a, aTok, app.DeviceCookie{})

	if v, err := w.enrol.View(w.session(t, b)); err != nil || !slices.Equal(v.Offers, []app.EnrolChoice{app.ChooseProve}) {
		t.Errorf("View of the second session = %+v, %v; want the proof alone", v, err)
	}
	if _, _, err := w.enrol.StartTOTP(t.Context(), w.session(t, b), bTok); err == nil {
		t.Error("the second session resumed its set-up")
	} else {
		wantForbidden(t, "StartTOTP of the second session", err)
	}
	wantSetUpAlready(t, "ConfirmTOTP of the second session", w.confirmWith(t, b, bTok, codeAt(t, bKey, w.now()), ""))
	_, err := w.enrol.Codes(t.Context(), w.session(t, b), bTok)
	wantSetUpAlready(t, "Codes of the second session", err)
	_, err = w.enrol.Finish(t.Context(), w.session(t, b), bTok, app.CodesSavedTicked, app.DeviceCookie{})
	wantSetUpAlready(t, "Finish of the second session", err)

	// Alice's app and codes are the account's still; the second's key is
	// nothing.
	w.clock.set(at.Add(time.Minute))
	w.signInFully(t, "alice", aKey, firefoxOnMac, app.DeviceCookie{})
	need, ok := w.attempt(t, attemptOf("alice", newPhrase, safariOnIOS)).(*app.NeedSecondFactor)
	if !ok {
		t.Fatal("the password asks for no code")
	}
	if r := w.second(t, token(t, need.Flow.Value), w.totpCode(t, bKey), safariOnIOS); !sameResult(r,
		&app.WrongCode{Left: app.SecondStepTries - 1}) {
		t.Errorf("the second session's key = %#v, want a wrong code", r)
	}
	w.wantFinishedSecond(t, w.second(t, token(t, need.Flow.Value), &app.RecoveryCode{Code: codes[0]}, safariOnIOS),
		alice.ID)
}

// TestSecondSessionStaleCheckedInTheTransaction: a second session's step
// that began, its account read, before the first finished, is refused in
// its own transaction, which reads the account again: its confirmation,
// and its finish of a set-up it had confirmed.
func TestSecondSessionStaleCheckedInTheTransaction(t *testing.T) {
	t.Parallel()
	w := newEnrolWorld(t)
	_, a := w.newcomer(t, "alice", account.StateActive)
	w.setPassword(t, a)
	b := w.signedInWithPassword(t, chromeOnLinux)
	c := w.signedInWithPassword(t, safariOnIOS)
	_, bTok, bKey := w.startTOTP(t, b, auth.Token{})
	w.confirm(t, b, bTok, bKey)
	_, cTok, cKey := w.startTOTP(t, c, auth.Token{})
	// Each loaded before the first session finishes.
	staleB, staleC := w.session(t, b), w.session(t, c)

	_, aTok, aKey := w.startTOTP(t, a, auth.Token{})
	w.confirm(t, a, aTok, aKey)
	w.finish(t, a, aTok, app.DeviceCookie{})
	last, _, _ := w.totpOf(t, staleB.Account().ID)

	// The account is set up now, so the form asks for its password, which
	// is right: the transaction's own read refuses the step.
	err := w.enrol.ConfirmTOTP(t.Context(), staleC, cTok, codeAt(t, cKey, w.now()), newPhrase, app.DeviceCookie{})
	wantSetUpAlready(t, "the stale confirmation", err)
	_, err = w.enrol.Finish(t.Context(), staleB, bTok, app.CodesSavedTicked, app.DeviceCookie{})
	wantSetUpAlready(t, "the stale finish", err)
	if now, _, _ := w.totpOf(t, staleB.Account().ID); now != last {
		t.Error("a stale step changed the account's app")
	}
	if f, ok, err := w.flows.Load(t.Context(), bTok, app.FlowTOTPSetup); err != nil || !ok || f.Spent {
		t.Errorf("the refused finish spent its flow: %t, %t, %v", ok, f.Spent, err)
	}
}

// TestEnrolStepUpOnlyWhenFresh: a session that proves its second factor
// steps up only when its first is fresh too: the session set the
// password itself, or signed in within the step-up window.
func TestEnrolStepUpOnlyWhenFresh(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name      string
		enrolling bool
		after     time.Duration
		fresh     bool
	}{
		{name: "the session that set the password, after the window", enrolling: true, after: auth.StepUpWindow + time.Minute, fresh: true},
		{name: "a password's session within the window", after: auth.StepUpWindow - time.Minute, fresh: true},
		{name: "a password's session after the window", after: auth.StepUpWindow + time.Minute},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newEnrolWorld(t)
			alice, value := w.newcomer(t, "alice", account.StateActive)
			w.setPassword(t, value)
			if !tt.enrolling {
				value = w.signedInWithPassword(t, firefoxOnMac)
			}
			w.clock.set(at.Add(tt.after))
			_, tok, key := w.startTOTP(t, value, auth.Token{})
			w.confirm(t, value, tok, key)
			in, _ := w.wantFinished(t, w.finish(t, value, tok, app.DeviceCookie{}), alice.ID, auth.MethodPasswordTOTP,
				account.ScopeFull)
			if fresh := w.session(t, in.Session.Value).Fresh(w.now()); fresh != tt.fresh {
				t.Errorf("Fresh = %t, want %t", fresh, tt.fresh)
			}
		})
	}
}

// TestProveStepsUpOnlyWhenFresh: a proof of the app steps up only when the
// session's password is fresh too, as for an enrolment.
func TestProveStepsUpOnlyWhenFresh(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		after time.Duration
		fresh bool
	}{
		{after: auth.StepUpWindow - time.Minute, fresh: true},
		{after: auth.StepUpWindow + time.Minute},
	} {
		w := newEnrolWorld(t)
		alice, key, _ := w.alice(t)
		value := renewWith(t, w.sessions, alice.ID, auth.MethodPassword, firefoxOnMac).Value
		w.clock.set(at.Add(tt.after))
		r, err := w.enrol.ProveTOTP(t.Context(), w.session(t, value), w.totpCode(t, key), app.DeviceCookie{}, auth.Token{})
		if err != nil {
			t.Fatalf("ProveTOTP: %v", err)
		}
		in, _ := w.wantFinished(t, r, alice.ID, auth.MethodPasswordTOTP, account.ScopeFull)
		if fresh := w.session(t, in.Session.Value).Fresh(w.now()); fresh != tt.fresh {
			t.Errorf("%s after the sign-in: Fresh = %t, want %t", tt.after, fresh, tt.fresh)
		}
	}
}

// TestEnrolAsksCurrentPassword: the app's form asks an account set up
// before for its current password, which goes through the throttle as a
// sign-in's does: a wrong one changes nothing and counts a failure, and
// once the failures hold the name back, the form is held back too. A
// first enrolment has nothing to confirm, and its form asks for none.
func TestEnrolAsksCurrentPassword(t *testing.T) {
	t.Parallel()
	w := newEnrolWorld(t)
	_, nina := w.newcomer(t, "nina", account.StateActive)
	w.setPassword(t, nina)
	if setup, _, _ := w.startTOTP(t, nina, auth.Token{}); setup.AsksPassword() {
		t.Error("a first enrolment's app form asks for the current password")
	}

	sam := w.account(t, "sam", account.RoleUser, account.StateActive)
	w.password(t, sam.ID, alicePhrase)
	value := renewWith(t, w.sessions, sam.ID, auth.MethodPassword, firefoxOnMac).Value
	setup, tok, key := w.startTOTP(t, value, auth.Token{})
	if !setup.AsksPassword() {
		t.Fatal("the app's form of an account set up before asks for no current password")
	}
	for _, typed := range []string{"", newPhrase} {
		wantInvalid(t, w.confirmWith(t, value, tok, codeAt(t, key, w.now()), typed), app.FieldCurrentPassword, app.Wrong)
	}
	if f, err := w.throttle.NameFailures(t.Context(), "sam"); err != nil || f.Count != 2 {
		t.Errorf("the name's counter holds %+v, %v; want the 2 wrong passwords", f, err)
	}
	if _, err := w.enrol.Codes(t.Context(), w.session(t, value), tok); !errors.Is(err, app.ErrFlowGone) {
		t.Errorf("a wrong current password confirmed the set-up: Codes = %v", err)
	}
	if err := w.confirmWith(t, value, tok, codeAt(t, key, w.now()), alicePhrase); err != nil {
		t.Fatalf("ConfirmTOTP with the current password: %v", err)
	}

	// Held back once the name's failures pass the free ones.
	held := w.account(t, "held", account.RoleUser, account.StateActive)
	w.password(t, held.ID, alicePhrase)
	if err := w.throttle.SetNameFailures(t.Context(), "held", throttle.Failures{Count: 6, Last: w.now()}); err != nil {
		t.Fatal(err)
	}
	heldValue := renewWith(t, w.sessions, held.ID, auth.MethodPassword, firefoxOnMac).Value
	_, heldTok, heldKey := w.startTOTP(t, heldValue, auth.Token{})
	err := w.confirmWith(t, heldValue, heldTok, codeAt(t, heldKey, w.now()), alicePhrase)
	if limited, ok := errors.AsType[*app.RateLimitedError](err); !ok || limited.RetryAfter <= 0 {
		t.Errorf("a held-back current password: %v, want *app.RateLimitedError with a wait", err)
	}

	// The operator's log tells of each, as of a sign-in's step: the two
	// wrong, then the one held back before its password was checked, and
	// never the password.
	got := w.logs.String()
	if n := strings.Count(got, `"step":"current-password"`); n != 3 || strings.Contains(got, alicePhrase) {
		t.Errorf("the log tells of %d current passwords, want 3, and never the password:\n%s", n, got)
	}
	if n := strings.Count(got, `"msg":"sign-in held back, as too many tries failed before it, and told to wait","step":"current-password"`); n != 1 {
		t.Errorf("the log tells of %d held-back current passwords, want 1:\n%s", n, got)
	}
}

// TestEnrolAsksPasswordUnlessSetHere: an account set up before, every
// method of which was reset, whose session sets a new password, adds its
// app without typing that password again: it has just proved it. An
// account set up before whose session signed in with its password, a
// fresh sign-in included, confirms it to add an app.
func TestEnrolAsksPasswordUnlessSetHere(t *testing.T) {
	t.Parallel()
	w := newEnrolWorld(t)
	rae := w.account(t, "rae", account.RoleUser, account.StateActive)
	value := renewWith(t, w.sessions, rae.ID, auth.MethodEnrolment, firefoxOnMac).Value
	w.setPassword(t, value)
	setup, tok, key := w.startTOTP(t, value, auth.Token{})
	if setup.AsksPassword() {
		t.Error("the form asks the session that set the password for it again")
	}
	if err := w.confirmWith(t, value, tok, codeAt(t, key, w.now()), ""); err != nil {
		t.Fatalf("ConfirmTOTP with no current password: %v", err)
	}

	sam := w.account(t, "sam", account.RoleUser, account.StateActive)
	w.password(t, sam.ID, alicePhrase)
	fresh := renewWith(t, w.sessions, sam.ID, auth.MethodPassword, firefoxOnMac).Value
	setup, tok, key = w.startTOTP(t, fresh, auth.Token{})
	if !setup.AsksPassword() {
		t.Fatal("the form asks a password's session for no current password")
	}
	wantInvalid(t, w.confirmWith(t, fresh, tok, codeAt(t, key, w.now()), ""), app.FieldCurrentPassword, app.Wrong)
}

// TestResetReenrolmentRaisesOneNotice: an account set up before, every
// method of which was reset, sets a password and then an app: one change,
// told of once, by the app's finish.
func TestResetReenrolmentRaisesOneNotice(t *testing.T) {
	t.Parallel()
	w := newEnrolWorld(t)
	rae := w.account(t, "rae", account.RoleUser, account.StateActive)
	value := renewWith(t, w.sessions, rae.ID, auth.MethodEnrolment, firefoxOnMac).Value
	w.setPassword(t, value)
	if got := w.noticesOf(t, rae.ID); len(got) != 0 {
		t.Errorf("the password, which the app follows, raised %q", got)
	}
	_, tok, key := w.startTOTP(t, value, auth.Token{})
	w.confirm(t, value, tok, key)
	w.finish(t, value, tok, app.DeviceCookie{})
	if got := w.noticesOf(t, rae.ID); !slices.Equal(got, []string{"method-changed"}) {
		t.Errorf("the re-enrolment raised %q, want one method-changed", got)
	}
}

// TestOffersRefusesWhatItDoesNotKnow: a scope that is none of account's is
// a bug, and an error, not a page with nothing on it.
func TestOffersRefusesWhatItDoesNotKnow(t *testing.T) {
	t.Parallel()
	if o, err := app.OffersFor(0, account.Account{}); err == nil || o != nil {
		t.Errorf("offers of the zero scope = %v, %v; want an error", o, err)
	}
	if o, err := app.OffersFor(account.ScopeRecover+1, account.Account{}); err == nil || o != nil {
		t.Errorf("offers of an unknown scope = %v, %v; want an error", o, err)
	}
}

// TestStartTOTPLeavesAPasskeyCeremony: showing the app's set-up page,
// which a plain link reaches, never ends a passkey's ceremony the browser
// has under way for the account: it is refused, so that the page sends
// the browser back to the enrolment page, and the ceremony's flow is
// left as it was; once the ceremony has ended, the set-up starts.
func TestStartTOTPLeavesAPasskeyCeremony(t *testing.T) {
	t.Parallel()
	w := newPasskeyWorld(t)
	alice := w.account(t, "alice", account.RoleUser, account.StateActive)
	w.password(t, alice.ID, alicePhrase)
	value := w.enrolling(t, alice)
	_, c, err := w.passkeys.AddOptions(t.Context(), loaded(t, w.sessions, value, "enrolling"), auth.Token{})
	if err != nil {
		t.Fatalf("AddOptions: %v", err)
	}
	ceremony := token(t, c.Value)
	s := loaded(t, w.sessions, value, "enrolling")
	if _, _, err := w.enrol.StartTOTP(t.Context(), s, ceremony); !isForbidden(err) {
		t.Fatalf("StartTOTP during a passkey's ceremony: %v, want *app.ForbiddenError", err)
	}
	if f, live, err := w.flows.Load(t.Context(), ceremony, app.FlowPasskey); err != nil || !live || f.Spent {
		t.Errorf("the ceremony's flow loads %t, spent %t, %v; want it live, as it was", live, f.Spent, err)
	}
	w.clock.set(at.Add(app.PasskeyLifetime))
	if _, c, err := w.enrol.StartTOTP(t.Context(), s, ceremony); err != nil || c.Value == "" {
		t.Errorf("StartTOTP once the ceremony expired: a new flow %t, %v; want one", c.Value != "", err)
	}
}
