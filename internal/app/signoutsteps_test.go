// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
)

// TestOperatorEndsPendingSecondSteps: the operator's sign-out of an
// account, and its turning one off, end the account's second steps in
// progress too, as a sign-out everywhere else does: a code given after
// them starts over, and signs no one in.
func TestOperatorEndsPendingSecondSteps(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		what string
		end  func(*signInWorld, *testing.T, account.Account) error
	}{
		{"signed out", func(w *signInWorld, t *testing.T, a account.Account) error {
			_, err := w.accounts.SignOutUser(t.Context(), app.ByOperator{}, a.Username)
			return err
		}},
		{"turned off", func(w *signInWorld, t *testing.T, a account.Account) error {
			return w.accounts.Disable(t.Context(), app.ByOperator{}, a.Username)
		}},
	} {
		t.Run(tc.what, func(t *testing.T) {
			w := newSignInWorld(t)
			alice, key, _ := w.alice(t)
			tok := w.toSecondStep(t, "alice", auth.Token{})
			if err := tc.end(w, t, alice); err != nil {
				t.Fatal(err)
			}
			if r := w.second(t, tok, w.totpCode(t, key), firefoxOnMac); !isStartOver(r) {
				t.Errorf("the code after the account was %s came to %T, want *StartOver", tc.what, r)
			}
		})
	}
}
