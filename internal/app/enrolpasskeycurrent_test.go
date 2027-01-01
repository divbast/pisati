// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"bytes"
	"crypto/rand"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/passkeytest"
)

// TestEnrolPasskeyAsksThePassword: a session after a recovery, or one
// that may only enrol, of an account set up before with a password, gives
// the same current credential for a passkey as for an app: its password.
// None, or a wrong one, adds nothing and counts a failure, and leaves the
// ceremony to the right one; a full session, and one that set its
// password itself, are asked for none.
func TestEnrolPasskeyAsksThePassword(t *testing.T) {
	t.Parallel()
	w := newPasskeyWorld(t)
	alice, _, _ := w.alice(t)
	recovered := renewWith(t, w.sessions, alice.ID, auth.MethodPasswordRecovery, firefoxOnMac).Value
	s := loaded(t, w.sessions, recovered, "recovered")
	if asks, err := w.enrol.AsksPassword(t.Context(), s); err != nil || !asks {
		t.Fatalf("AsksPassword of a recovered session = %t, %v; want it asked", asks, err)
	}
	opts, c, err := w.passkeys.AddOptions(t.Context(), s, auth.Token{})
	if err != nil {
		t.Fatalf("AddOptions: %v", err)
	}
	flow := token(t, c.Value)
	resp, err := w.authn.Create(opts, passkeytest.Answer{})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	for i, typed := range []string{"", "not alice's password"} {
		_, err := w.passkeys.AddFinish(t.Context(), s, app.NewPasskey{
			Flow: flow, Response: bytes.NewReader(resp), Current: typed,
		})
		wantRefusedAs(t, "the add with the password "+typed, err, app.FieldCurrentPassword, app.Wrong)
		if n := w.failures(t, "alice"); n != i+1 {
			t.Errorf("%d failures after %d wrong passwords, want %d", n, i+1, i+1)
		}
	}
	if n := w.passkeysOf(t, alice.ID); n != 0 {
		t.Fatalf("a wrong password added %d passkeys", n)
	}
	r, err := w.passkeys.AddFinish(t.Context(), s, app.NewPasskey{
		Flow: flow, Response: bytes.NewReader(resp), Current: alicePhrase,
	})
	if _, ok := r.(*app.Continue); err != nil || !ok {
		t.Fatalf("the add with alice's password = %T, %v; want *app.Continue, as its codes come next", r, err)
	}

	full := loaded(t, w.sessions, renewWith(t, w.sessions, alice.ID, auth.MethodPasswordTOTP, firefoxOnMac).Value, "full")
	if asks, err := w.enrol.AsksPassword(t.Context(), full); err == nil && asks {
		t.Error("AsksPassword of a full session asks")
	}
	nora := w.account(t, "nora", account.RoleUser, account.StateActive)
	if asks, err := w.enrol.AsksPassword(t.Context(), loaded(t, w.sessions, w.enrolling(t, nora), "nora's")); err != nil ||
		asks {
		t.Errorf("AsksPassword of an account with no password = %t, %v; want none asked", asks, err)
	}
}

// TestEnrolPasskeyPasswordChangedMeanwhile: a password that was right
// when it was checked, and was changed before the add's transaction, is
// answered as a wrong one, its failure counted, and adds nothing.
func TestEnrolPasskeyPasswordChangedMeanwhile(t *testing.T) {
	t.Parallel()
	racing := &racingVerifier{inner: newCheapVerifier(t)}
	w := &passkeyWorld{
		manageWorld: newManageWorldWays(t, racing, testWays(t)), authn: passkeytest.New(httpsBase, rand.Reader),
	}
	var err error
	if w.passkeys, err = app.NewPasskeys(w.passkeyDeps(t, httpsBase)); err != nil {
		t.Fatalf("NewPasskeys: %v", err)
	}
	alice, _, _ := w.alice(t)
	s := loaded(t, w.sessions, renewWith(t, w.sessions, alice.ID, auth.MethodPasswordRecovery, firefoxOnMac).Value,
		"recovered")
	opts, c, err := w.passkeys.AddOptions(t.Context(), s, auth.Token{})
	if err != nil {
		t.Fatalf("AddOptions: %v", err)
	}
	resp, err := w.authn.Create(opts, passkeytest.Answer{})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	change := func() {
		if err := w.creds.SetPasswordHash(t.Context(), alice.ID, cheapHash(t, "another long passphrase")); err != nil {
			t.Errorf("SetPasswordHash: %v", err)
		}
	}
	racing.then.Store(&change)
	_, err = w.passkeys.AddFinish(t.Context(), s, app.NewPasskey{
		Flow: token(t, c.Value), Response: bytes.NewReader(resp), Current: alicePhrase,
	})
	wantRefusedAs(t, "a password changed meanwhile", err, app.FieldCurrentPassword, app.Wrong)
	if n := w.failures(t, "alice"); n != 1 {
		t.Errorf("%d failures, want 1", n)
	}
	if n := w.passkeysOf(t, alice.ID); n != 0 {
		t.Errorf("a password changed meanwhile added %d passkeys", n)
	}
}
