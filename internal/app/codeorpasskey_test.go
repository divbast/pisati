// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/passkeytest"
)

func TestTakesPasskey(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		m    account.Methods
		want bool
	}{
		{account.Methods{Password: true, TOTP: true, Passkeys: 1}, false},
		{account.Methods{Password: true, Passkeys: 1}, false},
		{account.Methods{TOTP: true, Passkeys: 1}, true},
		{account.Methods{TOTP: true, Providers: 1}, false},
		{account.Methods{Passkeys: 2}, true},
	} {
		if got := app.TakesPasskey(account.Account{Methods: tc.m}); got != tc.want {
			t.Errorf("TakesPasskey(%+v) = %t, want %t", tc.m, got, tc.want)
		}
	}
}

// TestCodeOrPasskeyConfirms: an account with an app and a passkey, and no
// password, confirms a change with either: its app's code, as before, or
// one of its passkeys, asked for by the step-up ceremony, which begins a
// passkey's add and removes the app. A passkey that proves nothing, or a
// typed credential where the passkey goes, changes nothing; and an
// account with a password gives its password, never a passkey.
func TestCodeOrPasskeyConfirms(t *testing.T) {
	t.Parallel()
	w := newPasskeyWorld(t)
	cora := w.passkeyOnly(t, "cora")
	w.totp(t, cora.ID)
	s := loaded(t, w.sessions, renewWith(t, w.sessions, cora.ID, auth.MethodPasskey, firefoxOnMac).Value, "cora's session")
	if got := app.Asks(s.Account()); got != app.AskCode {
		t.Fatalf("cora's forms ask for %d, want the code", got)
	}
	// current returns cora's passkey, as the step-up ceremony asks for it,
	// answered as ans says.
	current := func(ans passkeytest.Answer) *app.PasskeyCurrent {
		t.Helper()
		opts, sc, err := w.passkeys.StepUpOptions(t.Context(), s, auth.Token{})
		step := token(t, sc.Value)
		return &app.PasskeyCurrent{Flow: step, Response: string(w.get(t, options(t, opts, err), ans))}
	}
	c, err := w.passkeys.BeginAdd(t.Context(), s, current(passkeytest.Answer{}), auth.Token{}, app.DeviceCookie{})
	if err != nil {
		t.Fatalf("BeginAdd with the passkey in place of the code: %v", err)
	}
	if adding, err := w.passkeys.Adding(t.Context(), s, token(t, c.Value)); err != nil || !adding {
		t.Errorf("Adding = %t, %v; want the add begun", adding, err)
	}

	_, err = w.passkeys.RemoveTOTP(t.Context(), s, current(passkeytest.Answer{Unverified: true}), app.DeviceCookie{})
	wantRefusedAs(t, "a passkey that proves nothing", err, app.FieldPasskey, app.Wrong)
	if _, err := w.passkeys.RemoveTOTP(t.Context(), s, &app.TypedCurrent{Value: "123456"}, app.DeviceCookie{}); !isForbidden(err) {
		t.Errorf("a typed code to Passkeys.RemoveTOTP: %v, want *app.ForbiddenError", err)
	}
	if !w.hasTOTP(t, cora.ID) {
		t.Fatal("a refused removal removed the app")
	}
	if _, err := w.passkeys.RemoveTOTP(t.Context(), s, current(passkeytest.Answer{}), app.DeviceCookie{}); err != nil {
		t.Fatalf("RemoveTOTP with the passkey in place of the code: %v", err)
	}
	if w.hasTOTP(t, cora.ID) {
		t.Error("the app is still there after its removal")
	}

	alice, _, _ := w.alice(t)
	w.give(t, alice.ID)
	as := loaded(t, w.sessions, w.signedIn(t, alice), "alice's session")
	if _, err := w.passkeys.BeginAdd(t.Context(), as, &app.PasskeyCurrent{Flow: randomToken(t), Response: "{}"},
		auth.Token{}, app.DeviceCookie{}); !isForbidden(err) {
		t.Errorf("a passkey from an account with a password: %v, want *app.ForbiddenError", err)
	}
	if _, err := w.passkeys.RemoveTOTP(t.Context(), as, &app.PasskeyCurrent{Flow: randomToken(t), Response: "{}"},
		app.DeviceCookie{}); !isForbidden(err) {
		t.Errorf("Passkeys.RemoveTOTP of an account with a password: %v, want *app.ForbiddenError", err)
	}
}

// hasTOTP reports whether the account user has an app.
func (w *passkeyWorld) hasTOTP(t *testing.T, user auth.UserID) bool {
	t.Helper()
	return count(t, w.s, `SELECT count(*) FROM users WHERE id = ? AND totp_secret IS NOT NULL`, user) == 1
}
