// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
)

// totpStep is how long a TOTP code's step lasts: the clock moved by it
// gives each app its next code.
const totpStep = 30 * time.Second

// aliceTyped is alicePhrase as a form gives it as the current password.
const aliceTyped = alicePhrase

// wantRotated fails the test unless c is a new session cookie, of the
// session value named before, in place: value no longer names a session,
// and c names the same session, signed in as it was, its step-up kept at
// at, when the tests' sessions sign in.
func (w *manageWorld) wantRotated(t *testing.T, c http.Cookie, before app.Session, value string) {
	t.Helper()
	if c.Name != "__Host-sid" || c.Value == "" || c.Value == value {
		t.Fatalf("the change gave the cookie %s %q, want a new __Host-sid", c.Name, c.Value)
	}
	wantNoSession(t, w.sessions, value, "the ID the session had before the change")
	if n := count(t, w.s, `SELECT count(*) FROM sessions WHERE id_hash = ? AND step_up_at = ?`, hashOf(t, c.Value),
		ms(at)); n != 1 {
		t.Error("after the change the session's step-up is not the one it had")
	}
	after := loaded(t, w.sessions, c.Value, "the session after the change")
	if after.PublicID() != before.PublicID() || after.Method() != before.Method() ||
		after.Fresh(w.now()) != before.Fresh(w.now()) {
		t.Errorf("after the change the session is %s, %s, fresh %t; want %s, %s, fresh %t", after.PublicID(),
			after.Method(), after.Fresh(w.now()), before.PublicID(), before.Method(), before.Fresh(w.now()))
	}
}

// wantInvalid fails the test unless err is an *app.InvalidError of f with r.
func wantRefusedAs(t *testing.T, what string, err error, f app.Field, r app.Reason) {
	t.Helper()
	if inv, ok := errors.AsType[*app.InvalidError](err); !ok || inv.Field != f || inv.Reason != r {
		t.Errorf("%s: %v, want *app.InvalidError of %s that %s", what, err, f, r)
	}
}

// wantRefused fails the test unless err is an *app.ConflictError that wraps
// cause.
func wantRefused(t *testing.T, what string, err error, cause error) {
	t.Helper()
	if _, ok := errors.AsType[*app.ConflictError](err); !ok || !errors.Is(err, cause) {
		t.Errorf("%s: %v, want an *app.ConflictError that wraps %v", what, err, cause)
	}
}

// signsIn reports whether alice signs in with typed: whether her
// password step asks for her code.
func (w *manageWorld) signsIn(t *testing.T, typed string) bool {
	t.Helper()
	return isNeedSecondFactor(w.attempt(t, attemptOf("alice", typed, chromeOnLinux)))
}

// TestChangePassword: a fresh session changes its account's password, the
// new one typed twice and the current one confirmed on the form: the old
// password no longer signs in and the new one does, the log tells of it
// once, with one notice, and the session gets a new ID, in place, its
// step-up kept. Each refusal changes nothing: the second typing that
// differs, a password the rules refuse, the site's context words among
// them, and a wrong current password, which is counted.
func TestChangePassword(t *testing.T) {
	t.Parallel()
	w := newManageWorld(t)
	a, _, _ := w.alice(t)
	value := w.signedIn(t, a)
	sess := loaded(t, w.sessions, value, "alice's session")
	change := func(current, raw, again string) (http.Cookie, error) {
		t.Helper()
		return w.manage.ChangePassword(t.Context(), loaded(t, w.sessions, value, "alice's session"), current, raw, again,
			app.DeviceCookie{})
	}
	_, err := change(aliceTyped, newPhrase, newPhrase+" ")
	wantRefusedAs(t, "the second typing differs", err, app.FieldPasswordAgain, app.Mismatch)
	_, err = change(aliceTyped, "a long passphrase for alice", "a long passphrase for alice")
	wantRefusedAs(t, "the username in it", err, app.FieldPassword, app.NotAllowed)
	_, err = change(aliceTyped, "a long blog.example.org passphrase", "a long blog.example.org passphrase")
	wantRefusedAs(t, "the site's host in it", err, app.FieldPassword, app.NotAllowed)
	_, err = change(aliceTyped, "too short", "too short")
	wantRefusedAs(t, "too short", err, app.FieldPassword, app.TooShort)
	if got := w.failures(t, "alice"); got != 0 {
		t.Errorf("%d failures after the new password's refusals, want none: the current one was never checked", got)
	}
	_, err = change(alicePhrase+"!", newPhrase, newPhrase)
	wantRefusedAs(t, "a wrong current password", err, app.FieldCurrentPassword, app.Wrong)
	if got := w.failures(t, "alice"); got != 1 {
		t.Errorf("%d failures after a wrong current password, want 1", got)
	}
	if got := w.loggedOf(t, a.ID); len(got) != 0 {
		t.Fatalf("a refused change logged %v", got)
	}

	// Later, still within the step-up's window, which the change keeps.
	w.clock.set(at.Add(auth.StepUpWindow / 2))
	hashes := w.verifier.hashes.Load()
	c, err := change(aliceTyped, newPhrase, newPhrase)
	if err != nil {
		t.Fatalf("ChangePassword: %v", err)
	}
	if n := w.verifier.hashes.Load() - hashes; n != 1 {
		t.Errorf("%d passwords hashed, want the new one", n)
	}
	w.wantRotated(t, c, sess, value)
	if w.signsIn(t, alicePhrase) {
		t.Error("the old password still signs in")
	}
	if !w.signsIn(t, newPhrase) {
		t.Error("the new password does not sign in")
	}
	if got := w.loggedOf(t, a.ID); len(got) < 1 || got[0].kind != "password-changed" || got[0].browser != "firefox" {
		t.Errorf("the log holds %v, want password-changed first, from the session's browser", got)
	}
	if got := w.noticesOf(t, a.ID); !slices.Equal(got, []string{"method-changed"}) {
		t.Errorf("notices %q, want one method-changed", got)
	}
}

// TestStaleSessionNeedsStepUp: at exactly a step-up window after its
// sign-in, a session can change nothing: each change is
// *app.StepUpRequiredError, checks no credential and changes nothing.
func TestStaleSessionNeedsStepUp(t *testing.T) {
	t.Parallel()
	w := newManageWorld(t)
	a, _, _ := w.alice(t)
	w.passkey(t, a.ID)
	other := w.signedIn(t, a)
	value := w.signedIn(t, a)
	w.clock.set(at.Add(auth.StepUpWindow))
	sess := loaded(t, w.sessions, value, "the stale session")
	otherID := loaded(t, w.sessions, other, "the other session").PublicID()
	ctx, d := t.Context(), app.DeviceCookie{}
	for name, err := range map[string]error{
		"ChangePassword": func() error {
			_, err := w.manage.ChangePassword(ctx, sess, aliceTyped, newPhrase, newPhrase, d)
			return err
		}(),
		"RemovePassword": func() error { _, err := w.manage.RemovePassword(ctx, sess, aliceTyped, d); return err }(),
		"RemoveTOTP":     func() error { _, err := w.manage.RemoveTOTP(ctx, sess, aliceTyped, d); return err }(),
		"SetUpTOTP": func() error {
			_, err := w.manage.SetUpTOTP(ctx, sess, aliceTyped, auth.Token{}, d)
			return err
		}(),
		"NewRecoveryCodes": func() error {
			_, err := w.manage.NewRecoveryCodes(ctx, sess, aliceTyped, auth.Token{}, d)
			return err
		}(),
		"RecoveryCodes":     func() error { _, err := w.manage.RecoveryCodes(ctx, sess, auth.Token{}); return err }(),
		"SaveRecoveryCodes": w.manage.SaveRecoveryCodes(ctx, sess, auth.Token{}, app.CodesSavedTicked),
		"RevokeSession":     w.manage.RevokeSession(ctx, sess, otherID),
		"RevokeOthers":      func() error { _, err := w.manage.RevokeOthers(ctx, sess, d); return err }(),
	} {
		if _, ok := errors.AsType[*app.StepUpRequiredError](err); !ok {
			t.Errorf("%s of a stale session: %v, want *app.StepUpRequiredError", name, err)
		}
	}
	if n := w.verifier.calls.Load(); n != 0 {
		t.Errorf("%d passwords checked, want none", n)
	}
	if w.sessionsOf(t, a.ID) != 2 || !w.signsIn(t, alicePhrase) {
		t.Error("a stale session changed something")
	}
	if got := w.loggedOf(t, a.ID); len(got) != 0 {
		t.Errorf("a stale session logged %v", got)
	}
}

// TestManageNeedsFullSession: no session is *app.UnauthenticatedError, and a
// session that may only enrol, or only set up a new second factor after
// a recovery, *app.ForbiddenError: each sets up what it lacks first.
func TestManageNeedsFullSession(t *testing.T) {
	t.Parallel()
	w := newManageWorld(t)
	a, _, _ := w.alice(t)
	if _, err := w.manage.RevokeOthers(t.Context(), app.Session{}, app.DeviceCookie{}); !isUnauthenticated(err) {
		t.Errorf("the zero Session: %v, want *app.UnauthenticatedError", err)
	}
	for _, m := range []auth.Method{auth.MethodPassword, auth.MethodPasswordRecovery, auth.MethodEnrolment} {
		sess := loaded(t, w.sessions, renewWith(t, w.sessions, a.ID, m, firefoxOnMac).Value, m.String())
		_, err := w.manage.RevokeOthers(t.Context(), sess, app.DeviceCookie{})
		wantForbidden(t, m.String()+" signing others out", err)
		_, err = w.manage.ChangePassword(t.Context(), sess, aliceTyped, newPhrase, newPhrase, app.DeviceCookie{})
		wantForbidden(t, m.String()+" changing the password", err)
	}
	if w.sessionsOf(t, a.ID) != 3 {
		t.Error("a session that may not do so signed the others out")
	}
}

// TestRemovePasswordNeedsPasskey: a password with an app beside it, and
// nothing else, is the account's only way to sign in: its removal is
// refused, as the last method, before the current password is checked.
// With a passkey beside them, it goes, and its recovery codes with it:
// the log tells of it once, with one notice, and the session gets a new
// ID.
func TestRemovePasswordNeedsPasskey(t *testing.T) {
	t.Parallel()
	w := newManageWorld(t)
	a, _, _ := w.alice(t)
	value := w.signedIn(t, a)
	_, err := w.manage.RemovePassword(t.Context(), loaded(t, w.sessions, value, "alice"), aliceTyped, app.DeviceCookie{})
	wantRefused(t, "the only way to sign in", err, account.ErrLastMethod)
	if n := w.verifier.calls.Load(); n != 0 {
		t.Errorf("a refused removal checked %d passwords, want none", n)
	}
	w.passkey(t, a.ID)
	sess := loaded(t, w.sessions, value, "alice with a passkey")
	_, err = w.manage.RemovePassword(t.Context(), sess, newPhrase, app.DeviceCookie{})
	wantRefusedAs(t, "a wrong current password", err, app.FieldCurrentPassword, app.Wrong)
	c, err := w.manage.RemovePassword(t.Context(), sess, aliceTyped, app.DeviceCookie{})
	if err != nil {
		t.Fatalf("RemovePassword beside a passkey: %v", err)
	}
	w.wantRotated(t, c, sess, value)
	if w.signsIn(t, alicePhrase) {
		t.Error("the password still signs in")
	}
	if n := count(t, w.s, `SELECT count(*) FROM recovery_codes WHERE user_id = ?`, a.ID); n != 0 {
		t.Errorf("%d recovery codes left without the password, want none", n)
	}
	if !holdsTOTP(t, w, a.ID) {
		t.Error("the app went with the password")
	}
	if got := w.loggedOf(t, a.ID); len(got) != 1 || got[0].kind != "method-removed" {
		t.Errorf("the log holds %v, want one method-removed", got)
	}
	if n := count(t, w.s, `SELECT count(*) FROM security_events WHERE user_id = ? AND factor = 'password'`, a.ID); n != 1 {
		t.Errorf("%d events name the password, want the one", n)
	}
	if got := w.noticesOf(t, a.ID); !slices.Equal(got, []string{"method-changed"}) {
		t.Errorf("notices %q, want one method-changed", got)
	}
}

// holdsTOTP reports whether the account user holds a TOTP key, with the
// step last accepted and the drift it keeps beside one.
func holdsTOTP(t *testing.T, w *manageWorld, user auth.UserID) bool {
	t.Helper()
	var sealed []byte
	var last, drift *int64
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT totp_secret, totp_last_step, totp_drift FROM users WHERE id = ?`,
		user).Scan(&sealed, &last, &drift); err != nil {
		t.Fatal(err)
	}
	if sealed == nil || last == nil || drift == nil {
		return false
	}
	return true
}

// TestRemoveTOTPRefusedBesidePassword: every account needs a second
// factor, so a password's app is never removed, as the rules refuse.
// An account with no password, a passkey and an app, removes the app,
// confirming it with the app's own code: a wrong one changes nothing and
// is counted; the right one removes it, and the codes with it.
func TestRemoveTOTPRefusedBesidePassword(t *testing.T) {
	t.Parallel()
	w := newManageWorld(t)
	a, key, _ := w.alice(t)
	w.passkey(t, a.ID)
	value := w.signedIn(t, a)
	_, err := w.manage.RemoveTOTP(t.Context(), loaded(t, w.sessions, value, "alice"), aliceTyped, app.DeviceCookie{})
	wantRefused(t, "a password's app", err, account.ErrBelowRule)
	if !holdsTOTP(t, w, a.ID) {
		t.Fatal("a refused removal removed the app")
	}

	bob := w.account(t, "bob", account.RoleUser, account.StateActive)
	w.passkey(t, bob.ID)
	bobKey := w.totp(t, bob.ID)
	bobValue := renewWith(t, w.sessions, bob.ID, auth.MethodPasskey, firefoxOnMac).Value
	sess := loaded(t, w.sessions, bobValue, "bob")
	if got := app.Asks(sess.Account()); got != app.AskCode {
		t.Fatalf("Asks of an account with no password = %d, want AskCode", got)
	}
	_, err = w.manage.RemoveTOTP(t.Context(), sess, codeAt(t, key, w.now()).Reveal(), app.DeviceCookie{})
	wantRefusedAs(t, "another app's code", err, app.FieldCurrentCode, app.Wrong)
	_, err = w.manage.RemoveTOTP(t.Context(), sess, "12 34", app.DeviceCookie{})
	wantRefusedAs(t, "a code of no form", err, app.FieldCurrentCode, app.Wrong)
	if got := w.failures(t, "bob"); got != 2 {
		t.Errorf("%d failures, want 2", got)
	}
	if !holdsTOTP(t, w, bob.ID) {
		t.Fatal("a wrong code removed the app")
	}
	c, err := w.manage.RemoveTOTP(t.Context(), sess, codeAt(t, bobKey, w.now()).Reveal(),
		app.DeviceCookie{})
	if err != nil {
		t.Fatalf("RemoveTOTP with the app's code: %v", err)
	}
	w.wantRotated(t, c, sess, bobValue)
	if holdsTOTP(t, w, bob.ID) {
		t.Error("the app is still there")
	}
	if got := w.loggedOf(t, bob.ID); len(got) != 1 || got[0].kind != "method-removed" {
		t.Errorf("bob's log holds %v, want one method-removed", got)
	}
}

// TestConcurrentRemovalsKeepTheRule: a removal is judged again inside its
// transaction, as the account is then: the password of an account with a
// passkey beside its app may go, but once the passkey's removal commits
// while the password's current credential is being checked, the
// password's removal finds it the last way to sign in, and is refused;
// the account keeps its password.
func TestConcurrentRemovalsKeepTheRule(t *testing.T) {
	t.Parallel()
	racing := &racingVerifier{inner: newCheapVerifier(t)}
	w := newManageWorldWith(t, racing)
	a, _, _ := w.alice(t)
	w.passkey(t, a.ID)
	sess := loaded(t, w.sessions, w.signedIn(t, a), "alice, with a passkey")
	removePasskey := func() { exec(t, w.s, `DELETE FROM passkeys WHERE user_id = ?`, a.ID) }
	racing.then.Store(&removePasskey)
	_, err := w.manage.RemovePassword(t.Context(), sess, aliceTyped, app.DeviceCookie{})
	wantRefused(t, "the password, once the passkey went meanwhile", err, account.ErrLastMethod)
	if !w.signsIn(t, alicePhrase) {
		t.Error("the account lost its password")
	}
	if got := w.loggedOf(t, a.ID); len(got) > 0 && got[0].kind == "method-removed" {
		t.Errorf("the log holds %v", got)
	}
}

// TestChangedPasswordCountsAFailure: a current password that was right
// when it was checked, and was changed before the change it guards, is
// answered as a wrong one, its failure counted, and changes nothing.
func TestChangedPasswordCountsAFailure(t *testing.T) {
	t.Parallel()
	racing := &racingVerifier{inner: newCheapVerifier(t)}
	w := newManageWorldWith(t, racing)
	a, _, _ := w.alice(t)
	sess := loaded(t, w.sessions, w.signedIn(t, a), "alice")
	other := "another long passphrase"
	change := func() {
		if err := w.creds.SetPasswordHash(t.Context(), a.ID, cheapHash(t, other)); err != nil {
			t.Errorf("SetPasswordHash: %v", err)
		}
	}
	racing.then.Store(&change)
	_, err := w.manage.ChangePassword(t.Context(), sess, aliceTyped, newPhrase, newPhrase, app.DeviceCookie{})
	wantRefusedAs(t, "a current password changed meanwhile", err, app.FieldCurrentPassword, app.Wrong)
	if got := w.failures(t, "alice"); got != 1 {
		t.Errorf("%d failures, want 1", got)
	}
	if w.signsIn(t, newPhrase) || !w.signsIn(t, other) {
		t.Error("the change went through")
	}
}

// TestNewCodesStableUntilSaved: a new set of recovery codes, made once
// the current password is confirmed, shows the same until it is saved,
// and the old set works until then; a save left unticked changes
// nothing; once saved, only the new set works, the log tells of it once,
// with one notice, and a save sent again changes nothing more.
func TestNewCodesStableUntilSaved(t *testing.T) {
	t.Parallel()
	w := newManageWorld(t)
	a, _, old := w.alice(t)
	value := w.signedIn(t, a)
	sess := loaded(t, w.sessions, value, "alice")
	_, err := w.manage.NewRecoveryCodes(t.Context(), sess, newPhrase, auth.Token{},
		app.DeviceCookie{})
	wantRefusedAs(t, "a wrong current password", err, app.FieldCurrentPassword, app.Wrong)
	c, err := w.manage.NewRecoveryCodes(t.Context(), sess, aliceTyped, auth.Token{}, app.DeviceCookie{})
	if err != nil {
		t.Fatalf("NewRecoveryCodes: %v", err)
	}
	flow := token(t, c.Value)
	first, err := w.manage.RecoveryCodes(t.Context(), sess, flow)
	if err != nil || len(first) != auth.RecoveryCodesPerSet {
		t.Fatalf("RecoveryCodes = %d codes, %v; want a set", len(first), err)
	}
	again, err := w.manage.RecoveryCodes(t.Context(), sess, flow)
	if err != nil || !sameCodes(first, again) {
		t.Errorf("the codes shown again differ, or %v", err)
	}
	wantUsable := func(what string, codes []auth.RecoveryCode, want bool) {
		t.Helper()
		for _, c := range codes {
			d := c.Digest()
			if got := count(t, w.s, `SELECT count(*) FROM recovery_codes WHERE user_id = ? AND code_hash = ?`, a.ID,
				d[:]) == 1; got != want {
				t.Errorf("%s: a code is usable %t, want %t", what, got, want)
				return
			}
		}
	}
	wantUsable("before the save, the old set", old, true)
	wantUsable("before the save, the new set", first, false)
	// An old code signs in while the new set waits.
	tok := w.toSecondStep(t, "alice", auth.Token{})
	if r := w.second(t, tok, &app.RecoveryCode{Code: old[0]}, firefoxOnMac); !isSignedIn(r) {
		t.Fatalf("an old code before the save: %T, want *app.SignedIn", r)
	}
	err = w.manage.SaveRecoveryCodes(t.Context(), sess, flow, app.CodesSavedNotTicked)
	wantRefusedAs(t, "the box left unticked", err, app.FieldCodesSaved, app.Required)
	if shown, err := w.manage.RecoveryCodes(t.Context(), sess, flow); err != nil || !sameCodes(shown, first) {
		t.Errorf("after an unticked save the codes shown differ, or %v", err)
	}
	if err := w.manage.SaveRecoveryCodes(t.Context(), sess, flow, app.CodesSavedTicked); err != nil {
		t.Fatalf("SaveRecoveryCodes: %v", err)
	}
	wantUsable("after the save, the old set", old[1:], false)
	wantUsable("after the save, the new set", first, true)
	if err := w.manage.SaveRecoveryCodes(t.Context(), sess, flow, app.CodesSavedTicked); err != nil {
		t.Errorf("a save sent again: %v, want nil", err)
	}
	if _, err := w.manage.RecoveryCodes(t.Context(), sess, flow); !errors.Is(err, app.ErrFlowGone) {
		t.Errorf("the codes of a saved set: %v, want ErrFlowGone", err)
	}
	if n := count(t, w.s, `SELECT count(*) FROM security_events WHERE user_id = ? AND kind = 'recovery-codes-made'`,
		a.ID); n != 1 {
		t.Errorf("%d recovery-codes-made events, want 1", n)
	}
	if n := count(t, w.s, `SELECT count(*) FROM notices WHERE user_id = ? AND kind = 'method-changed'`, a.ID); n != 1 {
		t.Errorf("%d method-changed notices, want 1", n)
	}
}

// isSignedIn reports whether r is an *app.SignedIn.
func isSignedIn(r app.Result) bool {
	_, ok := r.(*app.SignedIn)
	return ok
}

// TestNewCodesSavedOnce: of two saves of one new set at once, one makes
// it active and the other finds it done: the set is stored once, and the
// log tells of it once.
func TestNewCodesSavedOnce(t *testing.T) {
	t.Parallel()
	w := newManageWorld(t)
	a, _, _ := w.alice(t)
	sess := loaded(t, w.sessions, w.signedIn(t, a), "alice")
	c, err := w.manage.NewRecoveryCodes(t.Context(), sess, aliceTyped, auth.Token{}, app.DeviceCookie{})
	if err != nil {
		t.Fatalf("NewRecoveryCodes: %v", err)
	}
	flow := token(t, c.Value)
	errs := make(chan error, 2)
	together(t, 2, func() {
		errs <- w.manage.SaveRecoveryCodes(t.Context(), sess, flow, app.CodesSavedTicked)
	})
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("a save at once: %v", err)
		}
	}
	if n := count(t, w.s, `SELECT count(*) FROM security_events WHERE user_id = ? AND kind = 'recovery-codes-made'`,
		a.ID); n != 1 {
		t.Errorf("%d recovery-codes-made events, want 1", n)
	}
	if n := count(t, w.s, `SELECT count(*) FROM recovery_codes WHERE user_id = ?`, a.ID); n != auth.RecoveryCodesPerSet {
		t.Errorf("%d codes stored, want one set", n)
	}
}

// TestNewCodesNeedPasswordAndApp: an account with no password, or no app,
// has no recovery codes to make anew.
func TestNewCodesNeedPasswordAndApp(t *testing.T) {
	t.Parallel()
	w := newManageWorld(t)
	bob := w.account(t, "bob", account.RoleUser, account.StateActive)
	w.passkey(t, bob.ID)
	key := w.totp(t, bob.ID)
	sess := loaded(t, w.sessions, renewWith(t, w.sessions, bob.ID, auth.MethodPasskey, firefoxOnMac).Value, "bob")
	_, err := w.manage.NewRecoveryCodes(t.Context(), sess, codeAt(t, key, w.now()).Reveal(),
		auth.Token{}, app.DeviceCookie{})
	wantForbidden(t, "an account with no password", err)
}

// TestSetUpTOTPFromSecurityPage: a fresh full session begins a new app's
// set-up once it confirms its current password; the enrolment's steps
// then take the set-up up, asking for no password again, and its finish
// replaces the app and the codes: the old app's codes no longer sign in
// and the new one's do; the log tells of the app and the codes, with one
// notice; and the session keeps its method and its step-up. A set-up the
// security page did not begin is none a full session takes up.
func TestSetUpTOTPFromSecurityPage(t *testing.T) {
	t.Parallel()
	w := newManageWorld(t)
	a, oldKey, _ := w.alice(t)
	value := w.signedIn(t, a)
	sess := loaded(t, w.sessions, value, "alice")
	_, err := w.manage.SetUpTOTP(t.Context(), sess, newPhrase, auth.Token{}, app.DeviceCookie{})
	wantRefusedAs(t, "a wrong current password", err, app.FieldCurrentPassword, app.Wrong)
	c, err := w.manage.SetUpTOTP(t.Context(), sess, aliceTyped, auth.Token{}, app.DeviceCookie{})
	if err != nil {
		t.Fatalf("SetUpTOTP: %v", err)
	}
	flow := token(t, c.Value)
	setup, kept, err := w.enrol.StartTOTP(t.Context(), sess, flow)
	if err != nil || kept.Name != "" {
		t.Fatalf("StartTOTP of the security page's set-up = %v, a cookie %q; want it taken up", err, kept.Name)
	}
	if setup.AsksPassword() {
		t.Error("the set-up asks for the password again")
	}
	key := keyOf(t, setup)
	if err := w.enrol.ConfirmTOTP(t.Context(), sess, flow, codeAt(t, key, w.now()), "", app.DeviceCookie{}); err != nil {
		t.Fatalf("ConfirmTOTP: %v", err)
	}
	codes, err := w.enrol.Codes(t.Context(), sess, flow)
	if err != nil || len(codes) != auth.RecoveryCodesPerSet {
		t.Fatalf("Codes = %d, %v; want a set", len(codes), err)
	}
	r, err := w.enrol.Finish(t.Context(), sess, flow, app.CodesSavedTicked, app.DeviceCookie{})
	if err != nil {
		t.Fatalf("Finish: %v", err)
	}
	in, ok := r.(*app.SignedIn)
	if !ok {
		t.Fatalf("Finish = %T, want *app.SignedIn", r)
	}
	w.wantRotated(t, in.Session, sess, value)
	if got := w.noticesOf(t, a.ID); !slices.Equal(got, []string{"method-changed"}) {
		t.Errorf("notices %q, want one method-changed", got)
	}
	if got := w.eventsOf(t, a.ID); !slices.Equal(got, []string{"method-added", "recovery-codes-made"}) {
		t.Errorf("events %q, want method-added and recovery-codes-made", got)
	}
	w.clock.set(w.now().Add(totpStep))
	tok := w.toSecondStep(t, "alice", auth.Token{})
	if r := w.second(t, tok, w.totpCode(t, oldKey), firefoxOnMac); isSignedIn(r) {
		t.Error("the old app's code still signs in")
	}
	if r := w.second(t, tok, w.totpCode(t, key), firefoxOnMac); !isSignedIn(r) {
		t.Errorf("the new app's code: %T, want *app.SignedIn", r)
	}

	// A set-up a session began while it could only enrol is none a full
	// one takes up.
	other := w.signedIn(t, a)
	plain, err := w.flows.Start(t.Context(), auth.Token{}, app.FlowTOTPSetup, app.ForUser(a.ID), firefoxOnMac,
		&app.TOTPSetupState{Key: key})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = w.enrol.StartTOTP(t.Context(), loaded(t, w.sessions, other, "another session"), token(t, plain.Value))
	wantForbidden(t, "a full session taking up a set-up the security page did not begin", err)
}

// TestFullSessionResumesOnlyItsOwnSetUp: a session that began an app's
// set-up while it could only enrol, then proved the app its account's
// owner set up meanwhile, coming out full and fresh, cannot take its old
// set-up up again: the proof ended it, and, were its flow still there, a
// full session takes up only a set-up the security page began.
func TestFullSessionResumesOnlyItsOwnSetUp(t *testing.T) {
	t.Parallel()
	w := newManageWorld(t)
	a := w.account(t, "alice", account.RoleUser, account.StateActive)
	w.password(t, a.ID, alicePhrase)
	// The second session, signed in with the password alone, begins a
	// set-up.
	second := w.attempt(t, attemptOf("alice", alicePhrase, chromeOnLinux))
	in, ok := second.(*app.SignedIn)
	if !ok {
		t.Fatalf("the password alone = %T, want *app.SignedIn", second)
	}
	theirs := in.Session.Value
	_, startedCookie, err := w.enrol.StartTOTP(t.Context(), loaded(t, w.sessions, theirs, "theirs"), auth.Token{})
	if err != nil {
		t.Fatalf("their StartTOTP: %v", err)
	}
	started := token(t, startedCookie.Value)
	// The owner sets up the app, with no flow of theirs: its own browser.
	key := w.totp(t, a.ID)
	// They prove the owner's app twice over: once in a browser that keeps
	// no flow cookie, and once in the browser that began the set-up.
	w.clock.set(w.now().Add(totpStep))
	r, err := w.enrol.ProveTOTP(t.Context(), loaded(t, w.sessions, theirs, "theirs"), w.totpCode(t, key),
		app.DeviceCookie{}, auth.Token{})
	if err != nil {
		t.Fatalf("ProveTOTP: %v", err)
	}
	proved, ok := r.(*app.SignedIn)
	if !ok || proved.Scope != account.ScopeFull {
		t.Fatalf("ProveTOTP = %T, want a full *app.SignedIn", r)
	}
	full := loaded(t, w.sessions, proved.Session.Value, "theirs, full")
	if !full.Fresh(w.now()) {
		t.Fatal("the proof left the session stale")
	}
	_, _, err = w.enrol.StartTOTP(t.Context(), full, started)
	wantForbidden(t, "the full session taking up its old set-up", err)
	err = w.enrol.ConfirmTOTP(t.Context(), full, started, codeAt(t, key, w.now()), "", app.DeviceCookie{})
	if !errors.Is(err, app.ErrFlowGone) {
		t.Errorf("the full session confirming its old set-up: %v, want ErrFlowGone", err)
	}

	// In the browser that began it, the proof ends the set-up itself.
	enrolOnly := renewWith(t, w.sessions, a.ID, auth.MethodPassword, chromeOnLinux).Value
	if _, _, err := w.flows.Load(t.Context(), started, app.FlowTOTPSetup); err != nil {
		t.Fatal(err)
	}
	w.clock.set(w.now().Add(totpStep))
	if _, err := w.enrol.ProveTOTP(t.Context(), loaded(t, w.sessions, enrolOnly, "another"), w.totpCode(t, key),
		app.DeviceCookie{}, started); err != nil {
		t.Fatalf("ProveTOTP in the browser that began the set-up: %v", err)
	}
	if _, live, err := w.flows.Load(t.Context(), started, app.FlowTOTPSetup); err != nil || live {
		t.Errorf("after the proof the old set-up loads %t, %v; want none", live, err)
	}
	if got := w.eventsOf(t, a.ID); slices.Contains(got, "method-added totp") {
		t.Errorf("the old set-up added an app: %q", got)
	}
}

// eventsOf returns the security log of user but its account-created
// event, oldest first, each as its kind, then its factor or its method
// when it has one.
func (w *manageWorld) eventsOf(t *testing.T, user auth.UserID) []string {
	t.Helper()
	var out []string
	for _, e := range w.loggedOf(t, user) {
		out = append(out, e.kind)
	}
	return out
}

// TestRevokeSession: a fresh session signs out another of its account's,
// which ends, and the log tells of it; its own, another account's and an
// unknown one are none it signs out.
func TestRevokeSession(t *testing.T) {
	t.Parallel()
	w := newManageWorld(t)
	a, _, _ := w.alice(t)
	bob := w.account(t, "bob", account.RoleUser, account.StateActive)
	value := w.signedIn(t, a)
	other := w.signedIn(t, a)
	third := w.signedIn(t, a)
	bobs := renewWith(t, w.sessions, bob.ID, auth.MethodPasskey, firefoxOnMac).Value
	sess := loaded(t, w.sessions, value, "alice")
	for name, id := range map[string]account.PublicID{
		"its own":           sess.PublicID(),
		"another account's": loaded(t, w.sessions, bobs, "bob").PublicID(),
		"none":              loaded(t, w.sessions, bobs, "bob").Account().PublicID,
	} {
		if err := w.manage.RevokeSession(t.Context(), sess, id); !isNotFound(err) {
			t.Errorf("revoking %s: %v, want *app.NotFoundError", name, err)
		}
	}
	if err := w.manage.RevokeSession(t.Context(), sess, loaded(t, w.sessions, other, "other").PublicID()); err != nil {
		t.Fatalf("RevokeSession: %v", err)
	}
	wantNoSession(t, w.sessions, other, "the session signed out")
	wantUser(t, w.sessions, value, a.ID, "the session that signed it out")
	wantUser(t, w.sessions, third, a.ID, "the third session")
	wantUser(t, w.sessions, bobs, bob.ID, "bob's session")
	if got := w.eventsOf(t, a.ID); !slices.Equal(got, []string{"session-revoked"}) {
		t.Errorf("events %q, want session-revoked", got)
	}
	if got := w.noticesOf(t, a.ID); len(got) != 0 {
		t.Errorf("notices %q, want none", got)
	}
}

// TestRevokeOthers: a fresh session signs out every other live session of
// its account, and the other browsers' device rows go with them, but this
// browser's; a session that has expired already is left to the sweep, and
// not counted; the log tells of it once, with no notice; another account
// is untouched.
func TestRevokeOthers(t *testing.T) {
	t.Parallel()
	w := newManageWorld(t)
	a, _, _ := w.alice(t)
	bob := w.account(t, "bob", account.RoleUser, account.StateActive)
	value, other, expired := w.signedIn(t, a), w.signedIn(t, a), w.signedIn(t, a)
	// Expired an hour ago, unused since: the sweep's to delete. A new
	// session prunes such ones, so it is aged once the others are made.
	old := ms(at.Add(-2 * auth.IdleLimit))
	exec(t, w.s, `UPDATE sessions SET created_at = ?, last_seen_at = ?, expires_at = ? WHERE id_hash = ?`, old, old,
		old+auth.IdleLimit.Milliseconds(), hashOf(t, expired))
	bobs := renewWith(t, w.sessions, bob.ID, auth.MethodPasskey, firefoxOnMac).Value
	device := func() app.DeviceCookie {
		t.Helper()
		c, err := w.throttle.Succeed(t.Context(), a.ID, app.DeviceCookie{})
		if err != nil {
			t.Fatalf("Succeed: %v", err)
		}
		return w.wantDevice(t, c, a.ID)
	}
	here, there := device(), device()
	devices := func() int {
		t.Helper()
		return count(t, w.s, `SELECT count(*) FROM device_cookies WHERE user_id = ?`, a.ID)
	}
	if devices() != 2 {
		t.Fatalf("%d device rows, want 2", devices())
	}
	n, err := w.manage.RevokeOthers(t.Context(), loaded(t, w.sessions, value, "alice"), here)
	if err != nil || n != 1 {
		t.Fatalf("RevokeOthers = %d, %v; want 1, the live other session alone", n, err)
	}
	wantNoSession(t, w.sessions, other, "the other session")
	wantNoSession(t, w.sessions, expired, "the expired session")
	wantUser(t, w.sessions, value, a.ID, "this session")
	wantUser(t, w.sessions, bobs, bob.ID, "bob's session")
	if devices() != 1 {
		t.Errorf("%d device rows, want this browser's alone", devices())
	}
	for _, d := range there.Digests() {
		if n := count(t, w.s, `SELECT count(*) FROM device_cookies WHERE token_hash = ?`, d[:]); n != 0 {
			t.Error("the other browser's device row is kept")
		}
	}
	for _, d := range here.Digests() {
		if n := count(t, w.s, `SELECT count(*) FROM device_cookies WHERE token_hash = ? AND user_id = ?`, d[:], a.ID); n != 1 {
			t.Error("this browser's device row went")
		}
	}
	if got := w.eventsOf(t, a.ID); !slices.Equal(got, []string{"other-sessions-revoked"}) {
		t.Errorf("events %q, want other-sessions-revoked alone", got)
	}
	if got := w.noticesOf(t, a.ID); len(got) != 0 {
		t.Errorf("notices %q, want none", got)
	}
}

// TestChangesEndPendingSecondSteps: a sign-in whose password passed
// before a change of the password, its removal, or "sign out everywhere
// else", never finishes after it: its second step starts over, and,
// unfinished after a right password, tells the account so, as its
// sweep would have. A password's change and removal end only the second
// steps after a password; signing out everywhere else ends every one.
func TestChangesEndPendingSecondSteps(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		// change makes the change for the session sess.
		change func(w *manageWorld, sess app.Session) error
		// providerEnded is whether the change ends a second step after
		// the provider too.
		providerEnded bool
	}{
		{"a change of the password", func(w *manageWorld, sess app.Session) error {
			_, err := w.manage.ChangePassword(t.Context(), sess, aliceTyped, newPhrase, newPhrase, app.DeviceCookie{})
			return err
		}, false},
		{"the password's removal", func(w *manageWorld, sess app.Session) error {
			_, err := w.manage.RemovePassword(t.Context(), sess, aliceTyped, app.DeviceCookie{})
			return err
		}, false},
		{"signing out everywhere else", func(w *manageWorld, sess app.Session) error {
			_, err := w.manage.RevokeOthers(t.Context(), sess, app.DeviceCookie{})
			return err
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newManageWorld(t)
			a, key, _ := w.alice(t)
			w.passkey(t, a.ID)
			sess := loaded(t, w.sessions, w.signedIn(t, a), "alice")
			pending := w.toSecondStep(t, "alice", auth.Token{})
			provider, err := w.flows.Start(t.Context(), auth.Token{}, app.FlowSecondStep, app.ForUser(a.ID), chromeOnLinux,
				&app.SecondStepState{First: app.FirstProvider})
			if err != nil {
				t.Fatal(err)
			}
			if err := tc.change(w, sess); err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			if r := w.second(t, pending, w.totpCode(t, key), firefoxOnMac); !sameResult(r, &app.StartOver{}) {
				t.Errorf("the second step after %s: %T, want *app.StartOver", tc.name, r)
			}
			if _, live, err := w.flows.Load(t.Context(), token(t, provider.Value), app.FlowSecondStep); err != nil ||
				live == tc.providerEnded {
				t.Errorf("after %s the provider's second step loads %t, %v; want it ended %t", tc.name, live, err,
					tc.providerEnded)
			}
			if got := w.noticesOf(t, a.ID); !slices.Contains(got, "second-step-failed") {
				t.Errorf("notices %q, want second-step-failed among them", got)
			}
		})
	}
}

// TestCurrentCodeRefusalLoggedOnceCommitted: a wrong current code is told
// to the operator's log once its failure has committed, not before: a
// request whose context ends as that line is written still counts the
// failure.
func TestCurrentCodeRefusalLoggedOnceCommitted(t *testing.T) {
	t.Parallel()
	w := newManageWorld(t)
	bob := w.account(t, "bob", account.RoleUser, account.StateActive)
	w.passkey(t, bob.ID)
	w.totp(t, bob.ID)
	sess := loaded(t, w.sessions, renewWith(t, w.sessions, bob.ID, auth.MethodPasskey, firefoxOnMac).Value, "bob")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ends := func(record string) {
		if strings.Contains(record, `"step":"current-code"`) {
			cancel()
		}
	}
	w.logs.onWrite.Store(&ends)
	_, err := w.manage.RemoveTOTP(ctx, sess, "000000", app.DeviceCookie{})
	wantRefusedAs(t, "a wrong current code", err, app.FieldCurrentCode, app.Wrong)
	if got := w.failures(t, "bob"); got != 1 {
		t.Errorf("%d failures, want the wrong code's, committed before its log line", got)
	}
	if n := strings.Count(w.logs.String(), `"step":"current-code"`); n != 1 {
		t.Errorf("the wrong code logged %d times, want once", n)
	}
}

func TestNewManageRefusesMissingDeps(t *testing.T) {
	t.Parallel()
	w := newManageWorld(t)
	full := w.manageDeps()
	for name, d := range map[string]app.ManageDeps{
		"no deps":    {},
		"no store":   func() app.ManageDeps { d := full; d.Store = nil; return d }(),
		"no signIn":  func() app.ManageDeps { d := full; d.SignIn = nil; return d }(),
		"no hasher":  func() app.ManageDeps { d := full; d.Hasher = nil; return d }(),
		"no clock":   func() app.ManageDeps { d := full; d.Clock = nil; return d }(),
		"no flows":   func() app.ManageDeps { d := full; d.Flows = nil; return d }(),
		"no session": func() app.ManageDeps { d := full; d.Sessions = nil; return d }(),
	} {
		if _, err := app.NewManage(d); err == nil {
			t.Errorf("NewManage with %s: no error", name)
		}
	}
	var zero *app.Manage
	if err := zero.Made(); err == nil {
		t.Error("a nil Manage's Made: no error")
	}
	if _, err := zero.RevokeOthers(t.Context(), app.Session{}, app.DeviceCookie{}); err == nil {
		t.Error("a nil Manage's RevokeOthers: no error")
	}
}

// TestAsks: a form asks for the password of an account that has one; the
// app's code of one with an app and no password; and a passkey of one
// with neither.
func TestAsks(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		m    account.Methods
		want app.Ask
	}{
		{account.Methods{Password: true, TOTP: true}, app.AskPassword},
		{account.Methods{Password: true, Passkeys: 1}, app.AskPassword},
		{account.Methods{TOTP: true, Passkeys: 1}, app.AskCode},
		{account.Methods{Passkeys: 2}, app.AskPasskey},
		{account.Methods{Providers: 1, TOTP: true}, app.AskCode},
	} {
		if got := app.Asks(account.Account{Methods: tc.m}); got != tc.want {
			t.Errorf("Asks(%+v) = %d, want %d", tc.m, got, tc.want)
		}
	}
}

// TestSignInEndsTheBrowsersSetUp: a sign-in that ends with a session ends
// the set-up its browser's flow cookie names, on the server: the session
// it replaces began it, and the new one never takes it up.
func TestSignInEndsTheBrowsersSetUp(t *testing.T) {
	t.Parallel()
	w := newManageWorld(t)
	a := w.account(t, "alice", account.RoleUser, account.StateActive)
	w.password(t, a.ID, alicePhrase)
	first := w.attempt(t, attemptOf("alice", alicePhrase, chromeOnLinux))
	in, ok := first.(*app.SignedIn)
	if !ok {
		t.Fatalf("the password alone = %T, want *app.SignedIn", first)
	}
	_, c, err := w.enrol.StartTOTP(t.Context(), loaded(t, w.sessions, in.Session.Value, "the first"), auth.Token{})
	if err != nil {
		t.Fatalf("StartTOTP: %v", err)
	}
	started := token(t, c.Value)
	again := attemptOf("alice", alicePhrase, chromeOnLinux)
	again.Flow = started
	if r := w.attempt(t, again); !isSignedIn(r) {
		t.Fatalf("the sign-in again = %T, want *app.SignedIn", r)
	}
	if _, live, err := w.flows.Load(t.Context(), started, app.FlowTOTPSetup); err != nil || live {
		t.Errorf("after the sign-in the browser's set-up loads %t, %v; want none", live, err)
	}
	// A refused sign-in leaves the browser's flow as it was.
	_, c, err = w.enrol.StartTOTP(t.Context(), loaded(t, w.sessions, in.Session.Value, "the first"), auth.Token{})
	if err != nil {
		t.Fatalf("StartTOTP: %v", err)
	}
	kept := token(t, c.Value)
	wrong := attemptOf("alice", alicePhrase+"!", chromeOnLinux)
	wrong.Flow = kept
	w.attempt(t, wrong)
	if _, live, err := w.flows.Load(t.Context(), kept, app.FlowTOTPSetup); err != nil || !live {
		t.Errorf("after a wrong password the browser's set-up loads %t, %v; want it kept", live, err)
	}
}

// TestChangePasswordWhilePasswordsAreOff: no password is changed while
// password sign-in is off, whoever calls.
func TestChangePasswordWhilePasswordsAreOff(t *testing.T) {
	t.Parallel()
	ways := testWays(t)
	ways.Passwords = config.PasswordSignInOff
	w := newManageWorldWays(t, newCheapVerifier(t), ways)
	alice, _, _ := w.alice(t)
	sess := loaded(t, w.sessions, w.signedIn(t, alice), "alice's session")
	_, err := w.manage.ChangePassword(t.Context(), sess, aliceTyped, newPhrase, newPhrase, app.DeviceCookie{})
	if _, ok := errors.AsType[*app.NotFoundError](err); !ok {
		t.Errorf("ChangePassword = %v, want *app.NotFoundError", err)
	}
}
