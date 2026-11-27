// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/divbast/pisati/internal/core/account"
)

// StepUpDeps is what NewStepUp builds StepUp from, each required: SignIn,
// whose throttle and checks of a password and a code a step-up goes
// through, as a sign-in's steps do.
type StepUpDeps struct {
	SignIn *SignIn
}

// StepUp is a fresh sign-in by a session that is signed in already: what
// a sensitive change asks for once the session's last sign-in that counts
// as one is auth.StepUpWindow old or older, as Session.Fresh says. Its
// methods are safe for concurrent use. The zero StepUp has no database:
// its methods return an error.
type StepUp struct {
	signIn *SignIn
}

// NewStepUp returns the StepUp d describes, or an error naming each of
// d's fields that is missing.
func NewStepUp(d StepUpDeps) (*StepUp, error) {
	if d.SignIn.Made() != nil {
		return nil, fmt.Errorf("app.NewStepUp was given no StepUpDeps.SignIn: a SignIn that NewSignIn made, %s", bug)
	}
	return &StepUp{signIn: d.SignIn}, nil
}

// Made returns nil for a StepUp that NewStepUp made, and an error for any
// other, the zero StepUp and a nil one among them, whose methods can do
// nothing: as a caller wiring it up checks.
func (u *StepUp) Made() error {
	if u == nil || u.signIn == nil {
		return errors.New("app.StepUp was used without app.NewStepUp, " + bug)
	}
	return nil
}

// Password steps s up with password, exactly as it was typed, and code,
// the authenticator app's code as it was typed, from the browser whose
// device cookie is device: the two factors that a password account's
// sign-in proves. A recovery code never steps up, whatever the account,
// and nor does a password alone. It returns:
//   - *Throttled, with the wait, when the failures before it hold it back,
//     as a sign-in's are judged: by the browser's own counter at the
//     account when device names a browser that has signed in to it, and
//     else by the name's;
//   - *WrongCredentials when the password or the code is not right, or
//     the code reads as no TOTP code: one answer for each, after one
//     failure counted on the counter that judged it;
//   - for both right, *SignedIn: s gets a new ID, in place, signed in
//     with a password and a code, stepped up now, so that Fresh holds for
//     auth.StepUpWindow; and the browser a new device cookie, as a
//     sign-in gives it.
//
// The password is checked outside any transaction, as a sign-in's is;
// one write transaction then holds the account to the hash it matched,
// judges the throttle again, checks the code, taking it when it is right,
// and records the outcome, with the new ID. It returns *Unauthenticated
// for the zero Session and for one that has ended meanwhile, and
// *Forbidden for a session that may not do what its account's role
// allows, as one that may only enrol, or only set up a new second factor
// after a recovery: those set up what they lack first, on the enrolment
// page.
func (u *StepUp) Password(ctx context.Context, s Session, password, code string, device DeviceCookie) (Result, error) {
	if err := u.Made(); err != nil {
		return nil, err
	}
	if _, ok := s.User(); !ok {
		return nil, &Unauthenticated{}
	}
	if scope := s.Scope(); scope != account.ScopeFull {
		return nil, &Forbidden{}
	}
	return u.signIn.stepUp(ctx, s, password, code, device)
}

// sensitive returns nil when s may make a sensitive change at now, as
// every change to how an account signs in asks first: s is a session of
// account.ScopeFull that stepped up less than auth.StepUpWindow before
// now, as Session.Fresh says. It returns *Unauthenticated for the zero
// Session, *Forbidden for a session of any other scope, which sets up
// what it lacks first, and *StepUpRequired for a full session that is not
// fresh.
func sensitive(s Session, now time.Time) error {
	if _, ok := s.User(); !ok {
		return &Unauthenticated{}
	}
	switch scope := s.Scope(); scope {
	case account.ScopeFull:
	case account.ScopeEnrol, account.ScopeRecover:
		return &Forbidden{}
	default:
		return fmt.Errorf("a session has the scope %d, which app does not know, %s", scope, bug)
	}
	if !s.Fresh(now) {
		return &StepUpRequired{}
	}
	return nil
}
