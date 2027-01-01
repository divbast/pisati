// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"errors"
	"sync/atomic"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// submitWorld is a second step of account 1, which has a TOTP key and a
// set of recovery codes: what a submit of a code works on.
type submitWorld struct {
	*flowWorld
	creds *app.Credentials
	key   auth.TOTPKey
	codes []auth.RecoveryCode
	tok   auth.Token
}

func newSubmitWorld(t *testing.T) *submitWorld {
	t.Helper()
	w := &submitWorld{flowWorld: newFlowWorld(t)}
	w.creds = newCredentials(t, w.s, w.k, w.clock.now)
	w.key = activate(t, w.creds, 1, auth.StepOf(at)-1)
	w.codes = recoverySet(t, w.creds)
	if err := w.creds.ReplaceRecoveryCodes(t.Context(), 1, w.codes); err != nil {
		t.Fatal(err)
	}
	w.tok = w.start(t, auth.Token{}, app.FlowSecondStep, &app.SecondStepState{First: app.FirstPassword})
	return w
}

// submitLimit is how many wrong codes a second step takes here.
const submitLimit = 5

// outcome is what a submit came to.
type outcome uint8

const (
	lostClaim outcome = iota + 1
	passed
	failed
)

// submit runs one submit of a code as a sign-in does, in one write
// transaction: it claims the flow, checks the code with check through the
// transaction's Queries, and then spends the flow, or gives it back with
// Fail. It returns what the submit came to, and the transaction's error.
func (w *submitWorld) submit(t *testing.T, check func(*storedb.Queries) (bool, error)) (outcome, error) {
	var got outcome
	err := w.s.InTx(t.Context(), func(q *storedb.Queries) error {
		c, won, err := w.flows.Claim(t.Context(), q, w.tok, app.FlowSecondStep)
		if err != nil {
			return err
		}
		if !won {
			got = lostClaim
			return nil
		}
		ok, err := check(q)
		if err != nil {
			return err
		}
		if ok {
			got = passed
			return w.flows.Spend(t.Context(), q, c)
		}
		got = failed
		_, err = w.flows.Fail(t.Context(), q, c, submitLimit)
		return err
	})
	return got, err
}

// TestSubmitsOfOneCode: submits of one code at once, each in the one
// transaction that claims the flow, checks the code and holds the
// outcome, take the code once; every other submit waits for the lock,
// then finds the flow spent, and counts no failure. Wrong codes each
// count, until the limit, and the submits after it find the flow spent.
func TestSubmitsOfOneCode(t *testing.T) {
	t.Parallel()
	const submits = 8
	for _, tc := range []struct {
		name                  string
		check                 func(w *submitWorld, t *testing.T) func(*storedb.Queries) (bool, error)
		passes, fails, losses int64
	}{
		{"the right TOTP code", func(w *submitWorld, t *testing.T) func(*storedb.Queries) (bool, error) {
			code := codeAt(t, w.key, at)
			return func(q *storedb.Queries) (bool, error) { return w.creds.CheckTOTP(t.Context(), q, 1, code) }
		}, 1, 0, submits - 1},
		{"the right recovery code", func(w *submitWorld, t *testing.T) func(*storedb.Queries) (bool, error) {
			return func(q *storedb.Queries) (bool, error) {
				return w.creds.UseRecoveryCode(t.Context(), q, 1, w.codes[0])
			}
		}, 1, 0, submits - 1},
		{"a wrong code", func(w *submitWorld, t *testing.T) func(*storedb.Queries) (bool, error) {
			other, err := w.creds.NewTOTPKey()
			if err != nil {
				t.Fatal(err)
			}
			code := codeAt(t, other, at)
			return func(q *storedb.Queries) (bool, error) { return w.creds.CheckTOTP(t.Context(), q, 1, code) }
		}, 0, submitLimit, submits - submitLimit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newSubmitWorld(t)
			check := tc.check(w, t)
			var counts [failed + 1]atomic.Int64
			together(t, submits, func() {
				got, err := w.submit(t, check)
				if err != nil {
					t.Errorf("a submit's transaction: %v", err)
				}
				counts[got].Add(1)
			})
			if p, f, l := counts[passed].Load(), counts[failed].Load(), counts[lostClaim].Load(); p != tc.passes ||
				f != tc.fails || l != tc.losses {
				t.Errorf("%d passed, %d failed, %d lost the claim; want %d, %d, %d", p, f, l, tc.passes, tc.fails,
					tc.losses)
			}
			f, ok := w.load(t, w.tok, app.FlowSecondStep)
			if !ok || !f.Spent || int64(f.Attempts) != tc.fails {
				t.Errorf("the flow after the submits: %+v, %t; want it spent, with %d attempts", f, ok, tc.fails)
			}
			if n := left(t, w.creds, 1); tc.name == "the right recovery code" && n != len(w.codes)-1 {
				t.Errorf("%d recovery codes left, want one fewer than %d", n, len(w.codes))
			}
			if _, last := totpRow(t, w.s, 1); tc.name == "the right TOTP code" && (last == nil || *last != int64(auth.StepOf(at))) {
				t.Errorf("totp_last_step = %v, want the code's step, %d", last, auth.StepOf(at))
			}
		})
	}
}

// TestCodeTakenOnlyWithItsOutcome: a code checked in a transaction that
// then fails, as when the session cannot be saved, is not taken: the
// transaction gives back the code, its step and the claim together.
func TestCodeTakenOnlyWithItsOutcome(t *testing.T) {
	t.Parallel()
	w := newSubmitWorld(t)
	code := codeAt(t, w.key, at)
	errOutcome := errors.New("the session cannot be saved")
	err := w.s.InTx(t.Context(), func(q *storedb.Queries) error {
		if _, won, err := w.flows.Claim(t.Context(), q, w.tok, app.FlowSecondStep); err != nil || !won {
			return errors.Join(err, errors.New("the claim was lost"))
		}
		if ok, err := w.creds.UseRecoveryCode(t.Context(), q, 1, w.codes[0]); err != nil || !ok {
			return errors.Join(err, errors.New("the recovery code was not taken"))
		}
		if ok, err := w.creds.CheckTOTP(t.Context(), q, 1, code); err != nil || !ok {
			return errors.Join(err, errors.New("the TOTP code was not taken"))
		}
		return errOutcome
	})
	if !errors.Is(err, errOutcome) {
		t.Fatalf("the transaction = %v, want it to fail with the outcome's error", err)
	}
	if n := left(t, w.creds, 1); n != len(w.codes) {
		t.Errorf("%d recovery codes left after the failed transaction, want all %d", n, len(w.codes))
	}
	if _, last := totpRow(t, w.s, 1); last == nil || *last != int64(auth.StepOf(at)-1) {
		t.Errorf("totp_last_step = %v after the failed transaction, want the step before it, %d", last, auth.StepOf(at)-1)
	}
	if f, _ := w.load(t, w.tok, app.FlowSecondStep); f.Spent || f.Attempts != 0 {
		t.Errorf("the flow after the failed transaction: spent %t, %d attempts; want neither", f.Spent, f.Attempts)
	}
	// The next submit of the same code passes.
	if got, err := w.submit(t, func(q *storedb.Queries) (bool, error) {
		return w.creds.UseRecoveryCode(t.Context(), q, 1, w.codes[0])
	}); err != nil || got != passed {
		t.Errorf("the next submit of the code = %d, %v; want it to pass", got, err)
	}
}
