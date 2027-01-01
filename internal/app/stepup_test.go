// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
)

// manageWorld is a sign-in world with the enrolment, the step-up and the
// management of an account's sign-in methods that its sessions use.
type manageWorld struct {
	*signInWorld
	enrol  *app.Enrolment
	stepUp *app.StepUp
	manage *app.Manage
}

// newManageWorld returns a manage world on a new store, its clock a fake
// one at the time at, verifying with a cheapVerifier.
func newManageWorld(t *testing.T) *manageWorld {
	t.Helper()
	return newManageWorldWith(t, newCheapVerifier(t))
}

// newManageWorldWith returns a manage world verifying and hashing with
// inner.
func newManageWorldWith(t *testing.T, inner hasher) *manageWorld {
	t.Helper()
	return newManageWorldWays(t, inner, testWays(t))
}

// newManageWorldWays returns a manage world as newManageWorldWith does, of
// a site that lets an account sign in as ways says.
func newManageWorldWays(t *testing.T, inner hasher, ways app.SignInWays) *manageWorld {
	t.Helper()
	s, _ := newStore(t)
	c := newFakeClock(at)
	w := &manageWorld{signInWorld: newSignInWorldWays(t, s, c.now, inner, ways)}
	w.clock = c
	var err error
	if w.enrol, err = app.NewEnrolment(app.EnrolDeps{
		Store: s, Credentials: w.creds, Flows: w.flows, Sessions: w.sessions, Log: w.log, Throttle: w.throttle,
		SignIn: w.signIn, Hasher: w.verifier, Base: baseURL(t, httpsBase), Clock: w.now, Ways: w.ways,
	}); err != nil {
		t.Fatalf("NewEnrolment: %v", err)
	}
	if w.stepUp, err = app.NewStepUp(app.StepUpDeps{SignIn: w.signIn}); err != nil {
		t.Fatalf("NewStepUp: %v", err)
	}
	if w.manage, err = app.NewManage(w.manageDeps()); err != nil {
		t.Fatalf("NewManage: %v", err)
	}
	return w
}

// manageDeps returns what the world's Manage is made from.
func (w *manageWorld) manageDeps() app.ManageDeps {
	return app.ManageDeps{
		Store: w.s, Credentials: w.creds, Flows: w.flows, Sessions: w.sessions, Log: w.log, Throttle: w.throttle,
		SignIn: w.signIn, Hasher: w.verifier, Clock: w.now,
	}
}

// racingVerifier verifies and hashes with inner, and runs then once, just
// after a Verify, as another request's change would commit between a
// password's check and the transaction that relies on it.
type racingVerifier struct {
	inner hasher
	then  atomic.Pointer[func()]
}

func (v *racingVerifier) Verify(ctx context.Context, p auth.Password, h auth.Hash) (auth.Verdict, error) {
	verdict, err := v.inner.Verify(ctx, p, h)
	if f := v.then.Swap(nil); f != nil {
		(*f)()
	}
	return verdict, err
}

func (v *racingVerifier) Hash(ctx context.Context, p auth.Password) (auth.Hash, error) {
	return v.inner.Hash(ctx, p)
}

// signedIn returns the cookie value of a session of a, signed in from
// firefoxOnMac with a password and a code, stepped up now.
func (w *manageWorld) signedIn(t *testing.T, a account.Account) string {
	t.Helper()
	return renewWith(t, w.sessions, a.ID, auth.MethodPasswordTOTP, firefoxOnMac).Value
}

// failures returns how many failed sign-ins the name's counter holds.
func (w *manageWorld) failures(t *testing.T, name string) int {
	t.Helper()
	f, err := w.throttle.NameFailures(t.Context(), name)
	if err != nil {
		t.Fatalf("NameFailures: %v", err)
	}
	return f.Count
}

// stepUpWith steps up the session value with password and code, from no
// device cookie, failing the test on an error.
func (w *manageWorld) stepUpWith(t *testing.T, value, password, code string) app.Result {
	t.Helper()
	r, err := w.stepUp.Password(t.Context(), loaded(t, w.sessions, value, "the session stepping up"), password, code,
		app.DeviceCookie{})
	if err != nil {
		t.Fatalf("StepUp.Password: %v", err)
	}
	return r
}

// wantSteppedUp fails the test unless r is a *app.SignedIn of full scope,
// whose session cookie loads a session of user signed in with a password
// and a code, fresh now, and whose device cookie is one of user's, and
// returns it.
func (w *manageWorld) wantSteppedUp(t *testing.T, r app.Result, user auth.UserID) *app.SignedIn {
	t.Helper()
	in, ok := r.(*app.SignedIn)
	if !ok {
		t.Fatalf("the step-up is %T, want *app.SignedIn", r)
	}
	if in.Scope != account.ScopeFull || in.Session.Name != "__Host-sid" || in.Session.MaxAge <= 0 {
		t.Errorf("the step-up gave scope %d and the cookie %s for %d s; want full scope, __Host-sid and a Max-Age",
			in.Scope, in.Session.Name, in.Session.MaxAge)
	}
	w.wantDevice(t, in.Device, user)
	sess := loaded(t, w.sessions, in.Session.Value, "the stepped-up session")
	if got, _ := sess.User(); got != user || sess.Method() != auth.MethodPasswordTOTP || !sess.Fresh(w.now()) {
		t.Errorf("the stepped-up session is of %d, signed in with %s, fresh %t; want %d, password+totp, fresh", got,
			sess.Method(), sess.Fresh(w.now()), user)
	}
	return in
}

// TestStepUpPasswordTOTP: a session past its step-up window confirms it
// is its user with the account's password and its app's code: it gets a
// new ID, in place, signed in with both and stepped up now, so that it is
// fresh again for the window, and no fresher after; the code is taken,
// and the browser gets a new device cookie.
func TestStepUpPasswordTOTP(t *testing.T) {
	t.Parallel()
	w := newManageWorld(t)
	a, key, _ := w.alice(t)
	value := w.signedIn(t, a)
	w.clock.set(at.Add(auth.StepUpWindow))
	if loaded(t, w.sessions, value, "the stale session").Fresh(w.now()) {
		t.Fatal("a session signed in a step-up window ago is fresh")
	}
	code := codeAt(t, key, w.now()).Reveal()
	r := w.stepUpWith(t, value, alicePhrase, code)
	in := w.wantSteppedUp(t, r, a.ID)
	if in.Session.Value == value {
		t.Error("the step-up kept the session's ID")
	}
	wantNoSession(t, w.sessions, value, "the ID the session had before its step-up")
	now := loaded(t, w.sessions, in.Session.Value, "the stepped-up session")
	if !now.Fresh(w.now()) {
		t.Error("the stepped-up session is not fresh")
	}
	if now.PublicID() != loadedPublicID(t, w, in.Session.Value) {
		t.Error("the stepped-up session is another row")
	}
	if got := w.sessionsOf(t, a.ID); got != 1 {
		t.Errorf("%d sessions, want the one, in place", got)
	}
	w.clock.set(w.now().Add(auth.StepUpWindow))
	if loaded(t, w.sessions, in.Session.Value, "the stepped-up session, later").Fresh(w.now()) {
		t.Error("the stepped-up session is fresh a window after it")
	}
	// The code was taken: the same one steps up no session again.
	again := w.signedIn(t, a)
	w.clock.set(at.Add(auth.StepUpWindow))
	if r := w.stepUpWith(t, again, alicePhrase, code); !sameResult(r, &app.WrongCredentials{}) {
		t.Errorf("the code stepped up twice: %T", r)
	}
}

// loadedPublicID returns the public ID of the session value names.
func loadedPublicID(t *testing.T, w *manageWorld, value string) account.PublicID {
	t.Helper()
	return loaded(t, w.sessions, value, "the session").PublicID()
}

// TestStepUpRefusesRecoveryCode: a recovery code never stands in for the
// app's code at a step-up: the answer is a wrong one, a failure counted,
// the code kept for a sign-in, and the session stays stale.
func TestStepUpRefusesRecoveryCode(t *testing.T) {
	t.Parallel()
	w := newManageWorld(t)
	a, _, codes := w.alice(t)
	value := w.signedIn(t, a)
	w.clock.set(at.Add(auth.StepUpWindow))
	if r := w.stepUpWith(t, value, alicePhrase, codes[0].Reveal()); !sameResult(r, &app.WrongCredentials{}) {
		t.Fatalf("a recovery code at a step-up: %T, want *app.WrongCredentials", r)
	}
	if loaded(t, w.sessions, value, "the session").Fresh(w.now()) {
		t.Error("a recovery code stepped the session up")
	}
	if got := w.failures(t, "alice"); got != 1 {
		t.Errorf("%d failures counted, want 1", got)
	}
	if n := count(t, w.s, `SELECT count(*) FROM recovery_codes WHERE user_id = ?`, a.ID); n != auth.RecoveryCodesPerSet {
		t.Errorf("%d recovery codes left, want all %d", n, auth.RecoveryCodesPerSet)
	}
}

// TestStepUpWrongAnswersAlike: a wrong password, a right password with a
// wrong code, and a code of no form each get one answer, the answer to a
// wrong password, each after one failure counted; the password is
// checked once each time, and the app's code is never checked after a
// wrong password.
func TestStepUpWrongAnswersAlike(t *testing.T) {
	t.Parallel()
	w := newManageWorld(t)
	a, key, _ := w.alice(t)
	value := w.signedIn(t, a)
	w.clock.set(at.Add(auth.StepUpWindow))
	code := codeAt(t, key, w.now()).Reveal()
	other, err := w.creds.NewTOTPKey()
	if err != nil {
		t.Fatal(err)
	}
	wrong := codeAt(t, other, w.now()).Reveal()
	for i, tc := range []struct{ name, password, code string }{
		{"a wrong password, with the right code", alicePhrase + "!", code},
		{"the right password, with a wrong code", alicePhrase, wrong},
		{"the right password, with a code of no form", alicePhrase, "12345a"},
		{"a password of no form", "short", code},
	} {
		before := w.verifier.calls.Load()
		if r := w.stepUpWith(t, value, tc.password, tc.code); !sameResult(r, &app.WrongCredentials{}) {
			t.Errorf("%s: %T, want *app.WrongCredentials", tc.name, r)
		}
		if n := w.verifier.calls.Load() - before; n != 1 {
			t.Errorf("%s: %d passwords verified, want 1", tc.name, n)
		}
		if got := w.failures(t, "alice"); got != i+1 {
			t.Errorf("%s: %d failures, want %d", tc.name, got, i+1)
		}
	}
	// The right code, never taken by the wrong password, steps up still.
	w.wantSteppedUp(t, w.stepUpWith(t, value, alicePhrase, code), a.ID)
	if got := w.loggedOf(t, a.ID); len(got) != 0 {
		t.Errorf("the security log holds %v, want nothing of a step-up", got)
	}
}

// TestStepUpThrottled: a step-up is judged as a sign-in is: past the
// name's six free failures, the next is held back, the right password and
// code too, and its session stays stale; once the wait is over, the right
// ones step up.
func TestStepUpThrottled(t *testing.T) {
	t.Parallel()
	w := newManageWorld(t)
	a, key, _ := w.alice(t)
	value := w.signedIn(t, a)
	w.clock.set(at.Add(auth.StepUpWindow))
	for range 6 {
		if r := w.stepUpWith(t, value, alicePhrase+"!", ""); !sameResult(r, &app.WrongCredentials{}) {
			t.Fatalf("a wrong step-up: %T", r)
		}
	}
	before := w.verifier.calls.Load()
	r := w.stepUpWith(t, value, alicePhrase, codeAt(t, key, w.now()).Reveal())
	held, ok := r.(*app.Throttled)
	if !ok || held.RetryAfter != 2*time.Second {
		t.Fatalf("the seventh step-up: %T %v, want *app.Throttled for 2 s", r, r)
	}
	if n := w.verifier.calls.Load() - before; n != 0 {
		t.Errorf("a step-up held back verified %d passwords", n)
	}
	if loaded(t, w.sessions, value, "the session").Fresh(w.now()) {
		t.Error("a step-up held back stepped the session up")
	}
	w.clock.set(w.now().Add(2 * time.Second))
	w.wantSteppedUp(t, w.stepUpWith(t, value, alicePhrase, codeAt(t, key, w.now()).Reveal()), a.ID)
	logs := w.logs.String()
	if n := strings.Count(logs, `"msg":"sign-in held back, as too many tries failed before it, and told to wait",`+
		`"step":"step-up"`); n != 1 {
		t.Errorf("the step-up held back logged %d times as held back, want once:\n%s", n, logs)
	}
	if n := strings.Count(logs, `"step":"step-up"`); n != 7 {
		t.Errorf("%d step-up steps logged, want the 6 refused and the 1 held back:\n%s", n, logs)
	}
}

// TestStepUpNeedsFullSession: only a full session steps up: no session
// is *app.UnauthenticatedError, and one that may only enrol, or only set up a
// new second factor after a recovery, *app.ForbiddenError, checking nothing.
func TestStepUpNeedsFullSession(t *testing.T) {
	t.Parallel()
	w := newManageWorld(t)
	a, key, _ := w.alice(t)
	code := codeAt(t, key, w.now()).Reveal()
	if _, err := w.stepUp.Password(t.Context(), app.Session{}, alicePhrase, code, app.DeviceCookie{}); !isUnauthenticated(err) {
		t.Errorf("the zero Session: %v, want *app.UnauthenticatedError", err)
	}
	for _, m := range []auth.Method{auth.MethodPassword, auth.MethodPasswordRecovery, auth.MethodEnrolment} {
		sess := loaded(t, w.sessions, renewWith(t, w.sessions, a.ID, m, firefoxOnMac).Value, m.String())
		_, err := w.stepUp.Password(t.Context(), sess, alicePhrase, code, app.DeviceCookie{})
		wantForbidden(t, m.String(), err)
	}
	if n := w.verifier.calls.Load(); n != 0 {
		t.Errorf("%d passwords verified, want none", n)
	}
}

// isUnauthenticated reports whether err is an *app.UnauthenticatedError.
func isUnauthenticated(err error) bool {
	_, ok := errors.AsType[*app.UnauthenticatedError](err)
	return ok
}

// TestStepUpRefusesPasswordChangedMidway: a password that was right when
// it was checked, and was changed before the step-up's transaction, is
// answered as a wrong one, its failure counted, and steps up nothing; so
// is a sign-in's.
func TestStepUpRefusesPasswordChangedMidway(t *testing.T) {
	t.Parallel()
	racing := &racingVerifier{inner: newCheapVerifier(t)}
	w := newManageWorldWith(t, racing)
	a, key, _ := w.alice(t)
	value := w.signedIn(t, a)
	w.clock.set(at.Add(auth.StepUpWindow))
	change := func() {
		if err := w.creds.SetPasswordHash(t.Context(), a.ID, cheapHash(t, newPhrase)); err != nil {
			t.Errorf("SetPasswordHash: %v", err)
		}
	}
	racing.then.Store(&change)
	if r := w.stepUpWith(t, value, alicePhrase, codeAt(t, key, w.now()).Reveal()); !sameResult(r, &app.WrongCredentials{}) {
		t.Errorf("a step-up whose password changed midway: %T, want *app.WrongCredentials", r)
	}
	if loaded(t, w.sessions, value, "the session").Fresh(w.now()) {
		t.Error("a password changed midway stepped the session up")
	}
	if got := w.failures(t, "alice"); got != 1 {
		t.Errorf("%d failures, want 1", got)
	}

	// A sign-in alike: back to alicePhrase, changed again as it is checked.
	w.password(t, a.ID, alicePhrase)
	racing.then.Store(&change)
	if r := w.attempt(t, attemptOf("alice", alicePhrase, firefoxOnMac)); !sameResult(r, &app.WrongCredentials{}) {
		t.Errorf("a sign-in whose password changed midway: %T, want *app.WrongCredentials", r)
	}
	if got := w.failures(t, "alice"); got != 2 {
		t.Errorf("%d failures, want 2", got)
	}
	if r := w.attempt(t, attemptOf("alice", newPhrase, firefoxOnMac)); !isNeedSecondFactor(r) {
		t.Errorf("the new password: %T, want *app.NeedSecondFactor", r)
	}
}

// isNeedSecondFactor reports whether r is an *app.NeedSecondFactor.
func isNeedSecondFactor(r app.Result) bool {
	_, ok := r.(*app.NeedSecondFactor)
	return ok
}

func TestNewStepUpRefusesMissingDeps(t *testing.T) {
	t.Parallel()
	if _, err := app.NewStepUp(app.StepUpDeps{}); err == nil {
		t.Error("NewStepUp with no SignIn: no error")
	}
	var zero *app.StepUp
	if err := zero.Made(); err == nil {
		t.Error("a nil StepUp's Made: no error")
	}
	if _, err := zero.Password(t.Context(), app.Session{}, "", "", app.DeviceCookie{}); err == nil {
		t.Error("a nil StepUp's Password: no error")
	}
}
