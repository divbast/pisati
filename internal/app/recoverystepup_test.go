// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"bytes"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/passkeytest"
)

// wantNotYet fails the test unless r is a *app.SetUpInRecovery that
// counts from from, and the session value has neither a new ID nor a
// step-up.
func (w *passkeyWorld) wantNotYet(t *testing.T, what string, r app.Result, value string, from time.Time) {
	t.Helper()
	got, ok := r.(*app.SetUpInRecovery)
	if !ok {
		t.Fatalf("%s: %T, want *app.SetUpInRecovery", what, r)
	}
	if !got.CountsFrom.Equal(from) {
		t.Errorf("%s: counts from %v, want %v", what, got.CountsFrom, from)
	}
	if loaded(t, w.sessions, value, "the session refused").Fresh(w.now()) {
		t.Errorf("%s: the session may do what needs a step-up", what)
	}
}

// TestRecoveredAppWaitsADay: an app set up after a recovery confirms it
// is the account's user, as a step-up or a sign-in that counts as one,
// only once RecoveredFactorWait has passed: until then a step-up with it
// is refused, saying from when it counts, and a sign-in with it is no
// step-up, while a passkey the account had before steps up at once.
func TestRecoveredAppWaitsADay(t *testing.T) {
	t.Parallel()
	w := newPasskeyWorld(t)
	alice, _, _ := w.alice(t)
	w.give(t, alice.ID)
	recovered := renewWith(t, w.sessions, alice.ID, auth.MethodPasswordRecovery, firefoxOnMac).Value
	setup, c, err := w.enrol.StartTOTP(t.Context(), loaded(t, w.sessions, recovered, "recovered"), auth.Token{})
	if err != nil {
		t.Fatalf("StartTOTP: %v", err)
	}
	tok, key := token(t, c.Value), keyOf(t, setup)
	if err := w.enrol.ConfirmTOTP(t.Context(), loaded(t, w.sessions, recovered, "recovered"), tok, codeAt(t, key, w.now()),
		alicePhrase, app.DeviceCookie{}); err != nil {
		t.Fatalf("ConfirmTOTP: %v", err)
	}
	if _, err := w.enrol.Codes(t.Context(), loaded(t, w.sessions, recovered, "recovered"), tok); err != nil {
		t.Fatalf("Codes: %v", err)
	}
	r, err := w.enrol.Finish(t.Context(), loaded(t, w.sessions, recovered, "recovered"), tok, app.CodesSavedTicked,
		app.DeviceCookie{})
	if err != nil {
		t.Fatalf("Finish: %v", err)
	}
	full := w.wantSignedIn(t, r, alice.ID, auth.MethodRecovered, account.ScopeFull).Session.Value
	from := at.Add(app.RecoveredFactorWait)

	// Each session in turn, as a session lives an hour idle and a day.
	w.clock.set(at.Add(30 * time.Minute))
	w.wantNotYet(t, "the new app half an hour on", w.stepUpWith(t, full, alicePhrase,
		codeAt(t, key, w.now()).Reveal()), full, from)
	signIn := func() string {
		t.Helper()
		need, ok := w.attempt(t, attemptOf("alice", alicePhrase, firefoxOnMac)).(*app.NeedSecondFactor)
		if !ok {
			t.Fatal("the password asks for no code")
		}
		in := w.wantSignedIn(t, w.second(t, token(t, need.Flow.Value), w.totpCode(t, key), firefoxOnMac), alice.ID,
			auth.MethodPasswordTOTP, account.ScopeFull)
		return in.Session.Value
	}
	w.clock.set(at.Add(31 * time.Minute))
	early := signIn()
	if loaded(t, w.sessions, early, "signed in with the new app").Fresh(w.now()) {
		t.Error("a sign-in with the new app half an hour on counts as a step-up")
	}
	w.wantPasskeyStepUp(t, w.stepUpByPasskey(t, early, passkeytest.Answer{}), alice.ID, early)

	w.clock.set(from.Add(-2 * time.Minute))
	late := signIn()
	if loaded(t, w.sessions, late, "signed in with the new app").Fresh(w.now()) {
		t.Error("a sign-in with the new app two minutes before the day counts as a step-up")
	}
	w.clock.set(from.Add(-time.Minute))
	w.wantNotYet(t, "the new app a minute before the day", w.stepUpWith(t, late, alicePhrase,
		codeAt(t, key, w.now()).Reveal()), late, from)
	w.clock.set(from)
	w.wantSteppedUp(t, w.stepUpWith(t, late, alicePhrase, codeAt(t, key, w.now()).Reveal()), alice.ID)
}

// TestRecoveredPasskeyWaitsADay: a passkey added after a recovery steps
// up only once RecoveredFactorWait has passed, and its sign-in counts as
// a step-up only then, while the app the account had before steps up at
// once.
func TestRecoveredPasskeyWaitsADay(t *testing.T) {
	t.Parallel()
	w := newPasskeyWorld(t)
	alice, old, _ := w.alice(t)
	recovered := renewWith(t, w.sessions, alice.ID, auth.MethodPasswordRecovery, firefoxOnMac).Value
	s := loaded(t, w.sessions, recovered, "recovered")
	opts, c, err := w.passkeys.AddOptions(t.Context(), s, auth.Token{})
	if err != nil {
		t.Fatalf("AddOptions: %v", err)
	}
	flow := token(t, c.Value)
	resp, err := w.authn.Create(opts, passkeytest.Answer{})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if r, err := w.passkeys.AddFinish(t.Context(), s, app.NewPasskey{
		Flow: flow, Response: bytes.NewReader(resp), Current: alicePhrase,
	}); err != nil {
		t.Fatalf("AddFinish: %v", err)
	} else if _, ok := r.(*app.Continue); !ok {
		t.Fatalf("AddFinish = %T, want *app.Continue", r)
	}
	r, err := w.passkeys.FinishCodes(t.Context(), s, flow, app.CodesSavedTicked, app.DeviceCookie{})
	if err != nil {
		t.Fatalf("FinishCodes: %v", err)
	}
	full := w.wantSignedIn(t, r, alice.ID, auth.MethodRecovered, account.ScopeFull).Session.Value
	from := at.Add(app.RecoveredFactorWait)

	w.clock.set(at.Add(30 * time.Minute))
	w.wantNotYet(t, "the new passkey half an hour on", w.stepUpByPasskey(t, full, passkeytest.Answer{}), full, from)
	signIn := func(string) string {
		t.Helper()
		in := w.wantSignedIn(t, w.signInByPasskey(t, passkeytest.Answer{}), alice.ID, auth.MethodPasskey,
			account.ScopeFull)
		return in.Session.Value
	}
	early := signIn("half an hour on")
	if loaded(t, w.sessions, early, "signed in with the new passkey").Fresh(w.now()) {
		t.Error("a sign-in with the new passkey half an hour on counts as a step-up")
	}
	w.wantSteppedUp(t, w.stepUpWith(t, early, alicePhrase, codeAt(t, old, w.now()).Reveal()), alice.ID)

	w.clock.set(from.Add(-time.Minute))
	late := signIn("a minute before the day")
	if loaded(t, w.sessions, late, "signed in with the new passkey").Fresh(w.now()) {
		t.Error("a sign-in with the new passkey a minute before the day counts as a step-up")
	}
	w.clock.set(from)
	w.wantPasskeyStepUp(t, w.stepUpByPasskey(t, late, passkeytest.Answer{}), alice.ID, late)
	if !loaded(t, w.sessions, signIn("a day on"), "signed in a day on").Fresh(w.now()) {
		t.Error("a sign-in with the passkey a day on does not count as a step-up")
	}
}
