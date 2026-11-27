// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"net/http"
	"time"

	"github.com/divbast/pisati/internal/core/account"
)

// Result is what a step of a sign-in or of an enrolment comes to, when it
// comes to no error: one of the variants below, which a transport answers
// each in its own way, with a switch over every one. Each is a pointer
// type, so a value of the struct alone is no Result. None holds what the
// visitor typed.
//
//sumtype:decl
type Result interface {
	result()
}

// SignedIn is a sign-in done. Session is the new session's cookie, which
// the browser sets in place of the one it had; Device is the device
// cookie the browser sets or renews, which is the zero cookie when the
// sign-in sets none; Scope is what the session may do.
type SignedIn struct {
	Session, Device http.Cookie
	Scope           account.Scope
}

// NeedSecondFactor is a password that was right, of an account that has
// a TOTP key: the sign-in asks for a code next, at its second step, whose
// flow Flow is the cookie of. No session is signed in.
type NeedSecondFactor struct {
	Flow http.Cookie
}

// NeedPasskey is a password that was right, of an account that holds a
// passkey and no TOTP key: a password alone never reaches such an
// account, so the sign-in asks for one of its passkeys next, which then
// signs in on its own. No session is signed in.
type NeedPasskey struct{}

// WrongCredentials is a password step that is not right: an unknown or
// malformed username, an account with no password, a password of a form
// no password has, or the wrong one. Each is the same answer, after the
// same work, so the answer shows nothing of which it was.
type WrongCredentials struct{}

// WrongCode is a code that is not right, at a second step that has Left
// tries left, Left above 0.
type WrongCode struct {
	Left int
}

// StartOver is a step whose flow has ended: it expired, the browser's
// next flow replaced it, or its tries ran out. The browser starts again
// from the sign-in's first step.
type StartOver struct{}

// AlreadyDone is a step that another submit of the same flow has done
// already, as the second of a double submit finds it.
type AlreadyDone struct{}

// Waiting is a sign-in whose every factor was right, of an account whose
// application is waiting to be approved. No session is signed in.
type Waiting struct{}

// Disabled is a sign-in whose every factor was right, of an account that
// is turned off. No session is signed in.
type Disabled struct{}

// Throttled is a sign-in refused because the attempts before it failed:
// the browser tries again once RetryAfter has passed.
type Throttled struct {
	RetryAfter time.Duration
}

// RetryAfterSeconds returns RetryAfter in whole seconds, rounded up, as a
// Retry-After header takes it and a page says it: 0 when RetryAfter is
// zero or negative, and for a nil Throttled.
func (t *Throttled) RetryAfterSeconds() int64 {
	if t == nil {
		return 0
	}
	return wholeSeconds(t.RetryAfter)
}

// Continue is a step of an enrolment done, which the browser goes on
// from.
type Continue struct{}

func (*SignedIn) result()         {}
func (*NeedSecondFactor) result() {}
func (*NeedPasskey) result()      {}
func (*WrongCredentials) result() {}
func (*WrongCode) result()        {}
func (*StartOver) result()        {}
func (*AlreadyDone) result()      {}
func (*Waiting) result()          {}
func (*Disabled) result()         {}
func (*Throttled) result()        {}
func (*Continue) result()         {}

// Each variant is a Result as a pointer, and only as one.
var (
	_ Result = (*SignedIn)(nil)
	_ Result = (*NeedSecondFactor)(nil)
	_ Result = (*NeedPasskey)(nil)
	_ Result = (*WrongCredentials)(nil)
	_ Result = (*WrongCode)(nil)
	_ Result = (*StartOver)(nil)
	_ Result = (*AlreadyDone)(nil)
	_ Result = (*Waiting)(nil)
	_ Result = (*Disabled)(nil)
	_ Result = (*Throttled)(nil)
	_ Result = (*Continue)(nil)
)
