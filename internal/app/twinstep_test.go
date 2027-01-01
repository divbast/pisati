// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"sync"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/passkeytest"
)

// secondStepNotices counts the account user's notices that someone gave
// its password but not the code.
func (w *signInWorld) secondStepNotices(t *testing.T, user auth.UserID) int {
	t.Helper()
	return count(t, w.s, `SELECT count(*) FROM notices WHERE user_id = ? AND kind = 'second-step-failed'`, user)
}

// TestTwinFirstStepLeavesOneStep: a password step sent twice at once
// from one browser, as a form sent twice is, leaves the browser one
// second step, not two. Once it signs in with its code, the sweep finds
// no step left unfinished, and the account is told nothing.
func TestTwinFirstStepLeavesOneStep(t *testing.T) {
	t.Parallel()
	w := newPasskeyWorld(t)
	alice, key, _ := w.alice(t)
	// The sign-in page's autofill gave the browser its flow.
	_, prev := w.signInOptions(t, auth.Token{})
	var mu sync.Mutex
	var steps []auth.Token
	together(t, 2, func() {
		a := attemptOf("alice", alicePhrase, firefoxOnMac)
		a.Flow = prev
		r, err := w.signIn.Password(t.Context(), a)
		need, ok := r.(*app.NeedSecondFactor)
		if err != nil || !ok {
			t.Errorf("Password = %T, %v; want *NeedSecondFactor", r, err)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		steps = append(steps, token(t, need.Flow.Value))
	})
	if len(steps) != 2 {
		t.Fatalf("%d second steps began, want 2", len(steps))
	}
	signedIn := 0
	for _, tok := range steps {
		if isSignedIn(w.second(t, tok, w.totpCode(t, key), firefoxOnMac)) {
			signedIn++
		}
	}
	if signedIn != 1 {
		t.Fatalf("the code signed in through %d of the two steps, want 1", signedIn)
	}
	w.clock.set(at.Add(app.SecondStepLifetime + time.Minute))
	if _, err := w.flows.Sweep(t.Context()); err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	if n := w.secondStepNotices(t, alice.ID); n != 0 {
		t.Errorf("%d notices that the password was given but not the code, want none", n)
	}
}

// TestSignInAnotherWayWithdrawsTheNotice: a person who leaves the code
// step and signs in with a passkey in the same browser, even after the
// sign-in page's autofill has replaced its flow, is not told that
// someone gave the password but not the code. A sign-in there to another
// account withdraws nothing.
func TestSignInAnotherWayWithdrawsTheNotice(t *testing.T) {
	t.Parallel()
	w := newPasskeyWorld(t)
	alice, _, _ := w.alice(t)
	w.give(t, alice.ID)
	step := w.toSecondStep(t, "alice", auth.Token{})
	// The sign-in page's autofill, then the passkey button.
	_, autofill := w.signInOptions(t, step)
	opts, tok := w.signInOptions(t, autofill)
	w.wantSignedIn(t, w.signInWith(t, tok, w.get(t, opts, passkeytest.Answer{})), alice.ID, auth.MethodPasskey,
		account.ScopeFull)
	if n := w.secondStepNotices(t, alice.ID); n != 0 {
		t.Errorf("alice signed in with a passkey in the browser she left the code step in: %d notices, want none", n)
	}

	// bob leaves his code step, and the browser signs in to otto.
	bob := w.account(t, "bob", account.RoleUser, account.StateActive)
	w.password(t, bob.ID, alicePhrase)
	w.totp(t, bob.ID)
	otto := w.passkeyOnly(t, "otto")
	step = w.toSecondStep(t, "bob", auth.Token{})
	opts, tok = w.signInOptions(t, step)
	w.wantSignedIn(t, w.signInWith(t, tok, w.get(t, opts, passkeytest.Answer{})), otto.ID, auth.MethodPasskey,
		account.ScopeFull)
	if n := w.secondStepNotices(t, bob.ID); n != 1 {
		t.Errorf("bob left his code step and the browser signed in to otto: %d notices, want 1", n)
	}
}
