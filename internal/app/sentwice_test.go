// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/auth"
)

// TestStepUpSentTwice: a step-up's form sent twice, both submits of the
// session as it was loaded, steps it up once: the second is told it is
// done, and the code the first took counts no failure.
func TestStepUpSentTwice(t *testing.T) {
	t.Parallel()
	w := newManageWorld(t)
	alice, key, _ := w.alice(t)
	value := w.signedIn(t, alice)
	w.clock.set(at.Add(auth.StepUpWindow))
	s := loaded(t, w.sessions, value, "the session stepping up")
	code := codeAt(t, key, w.now()).Reveal()
	first, err := w.stepUp.Password(t.Context(), s, alicePhrase, code, app.DeviceCookie{})
	if err != nil {
		t.Fatal(err)
	}
	w.wantSteppedUp(t, first, alice.ID)
	again, err := w.stepUp.Password(t.Context(), s, alicePhrase, code, app.DeviceCookie{})
	if _, done := again.(*app.AlreadyDone); err != nil || !done {
		t.Errorf("the step-up sent again: %T, %v; want *app.AlreadyDone", again, err)
	}
	if n := w.failures(t, "alice"); n != 0 {
		t.Errorf("the name's counter holds %d failures, want none", n)
	}
}

// TestChangePasswordSentTwice: the form that changes the password, sent
// twice, changes it once: the second submit, whose current password the
// first has replaced, changes nothing and counts no failure, and is
// told its session ID names no session now.
func TestChangePasswordSentTwice(t *testing.T) {
	t.Parallel()
	w := newManageWorld(t)
	alice, _, _ := w.alice(t)
	s := loaded(t, w.sessions, w.signedIn(t, alice), "the session changing its password")
	if _, err := w.manage.ChangePassword(t.Context(), s, alicePhrase, newPhrase, newPhrase, app.DeviceCookie{}); err != nil {
		t.Fatalf("ChangePassword: %v", err)
	}
	_, err := w.manage.ChangePassword(t.Context(), s, alicePhrase, newPhrase, newPhrase, app.DeviceCookie{})
	if !isUnauthenticated(err) {
		t.Errorf("ChangePassword sent again: %v, want *app.UnauthenticatedError", err)
	}
	if n := w.failures(t, "alice"); n != 0 {
		t.Errorf("the name's counter holds %d failures, want none", n)
	}
	if n := count(t, w.s, `SELECT count(*) FROM security_events WHERE user_id = ? AND kind = 'password-changed'`,
		alice.ID); n != 1 {
		t.Errorf("%d password changes recorded, want 1", n)
	}
}

// TestChangePasswordSentTwiceAtOnce: of two submits of the form that
// changes the password, both checked against the password before either
// commits, the one that commits second changes nothing and counts no
// failure: its session ID names no session once the first has committed.
func TestChangePasswordSentTwiceAtOnce(t *testing.T) {
	t.Parallel()
	racing := &racingVerifier{inner: newCheapVerifier(t)}
	w := newManageWorldWith(t, racing)
	alice, _, _ := w.alice(t)
	s := loaded(t, w.sessions, w.signedIn(t, alice), "the session changing its password")
	first := func() {
		if _, err := w.manage.ChangePassword(t.Context(), s, alicePhrase, newPhrase, newPhrase,
			app.DeviceCookie{}); err != nil {
			t.Errorf("the first ChangePassword: %v", err)
		}
	}
	racing.then.Store(&first)
	_, err := w.manage.ChangePassword(t.Context(), s, alicePhrase, newPhrase, newPhrase, app.DeviceCookie{})
	if !isUnauthenticated(err) {
		t.Errorf("the second ChangePassword: %v, want *app.UnauthenticatedError", err)
	}
	if n := w.failures(t, "alice"); n != 0 {
		t.Errorf("the name's counter holds %d failures, want none", n)
	}
}

// TestProveSentTwice: the form that proves the app's code to finish an
// enrolment, sent twice, proves it once: the second is told it is done,
// and the code the first took counts no failure.
func TestProveSentTwice(t *testing.T) {
	t.Parallel()
	w := newEnrolWorld(t)
	alice, key, _ := w.alice(t)
	exec(t, w.s, `UPDATE users SET password_hash = NULL WHERE id = ?`, alice.ID)
	value := renewWith(t, w.sessions, alice.ID, auth.MethodEnrolment, firefoxOnMac).Value
	w.setPassword(t, value)
	s := w.session(t, value)
	code := w.totpCode(t, key)
	first, err := w.enrol.ProveTOTP(t.Context(), s, code, app.DeviceCookie{}, auth.Token{})
	if err != nil {
		t.Fatalf("ProveTOTP: %v", err)
	}
	if _, in := first.(*app.SignedIn); !in {
		t.Fatalf("ProveTOTP = %T, want *app.SignedIn", first)
	}
	again, err := w.enrol.ProveTOTP(t.Context(), s, code, app.DeviceCookie{}, auth.Token{})
	if _, done := again.(*app.AlreadyDone); err != nil || !done {
		t.Errorf("ProveTOTP sent again: %T, %v; want *app.AlreadyDone", again, err)
	}
	if f, err := w.throttle.NameFailures(t.Context(), "alice"); err != nil || f.Count != 0 {
		t.Errorf("the name's counter holds %+v, %v; want no failure", f, err)
	}
}
