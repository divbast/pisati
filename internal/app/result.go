// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"net/http"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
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

// WrongCredentials is a password step refused: one that is not right (an
// unknown or malformed username, an account with no password, a password
// of a form no password has, or the wrong one), and a right password of
// an account that has gone, or been reset, since it was checked, or, when
// the password is all the account asks for, of one whose application is
// waiting or that is turned off. Each is the same answer, after the same
// work, so the answer shows nothing of which it was. The second step
// answers those states as a wrong code, *WrongCode.
type WrongCredentials struct{}

// WrongCode is a code that is not right, at a second step that has Left
// tries left, Left above 0.
type WrongCode struct {
	Left int
}

// StartOver is a step whose flow has ended: it expired, the browser's
// next flow replaced it, or its tries ran out, as TriesRanOut says. The
// browser starts again from the sign-in's first step.
type StartOver struct {
	// triesRanOut is whether the step's last try was this one, a wrong
	// code.
	triesRanOut bool
}

// TriesRanOut reports whether the step ended with a wrong code, the last
// of its tries, which counts as a wrong one: false for a step that had
// ended before, which the code reached too late.
func (s *StartOver) TriesRanOut() bool {
	return s != nil && s.triesRanOut
}

// AlreadyDone is a step that another submit of the same flow has done
// already, as the second of a double submit finds it.
type AlreadyDone struct{}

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

// Waiting is an enrolment done by an applicant whose account waits for an
// admin to approve it: its session has ended, and Session is the cookie
// that expires it in the browser; Device is the browser's new device
// cookie, so that its next sign-in, once the account is approved, is
// judged as a browser that has signed in to it before. It answers the
// applicant's own application, never a sign-in, which answers a pending
// account as a wrong password.
type Waiting struct {
	Session, Device http.Cookie
}

// SignInNext is an enrolment done by a session that a one-time link
// started: the session has ended, as OWASP's Forgot Password cheat sheet
// asks that a link sign no one in, and the browser signs in next, as any
// other does. Session is the cookie that expires the session in the
// browser; Device is the browser's new device cookie, the zero cookie for
// a step that gives none.
type SignInNext struct {
	Session, Device http.Cookie
}

// GoToProvider is a flow with the OIDC provider begun: the browser goes
// to URL, the provider's authorize request, holding Flow, the new flow's
// cookie, which the provider's answer comes back with.
type GoToProvider struct {
	URL  string
	Flow http.Cookie
}

// ProviderUnreachable is a flow with the OIDC provider that could not
// reach it: its discovery document, or its token endpoint, did not
// answer as a provider does. The visitor tries again later.
type ProviderUnreachable struct{}

// ProviderFailed is a sign-in, a link or a step-up with the OIDC provider
// refused: the provider's answer failed a check, or proved an account
// that may not sign in. Each is the same answer, so it shows nothing of
// which it was.
type ProviderFailed struct{}

// ProviderInUse is a link of an account of the OIDC provider's that is
// linked to another account already.
type ProviderInUse struct{}

// ChooseUsername is a first sign-in with the OIDC provider that the
// provider proved, whose visitor chooses a username next, and, where the
// site's sign-up needs it, writes an application's note, at the step
// whose flow Flow is the cookie of. No account is made yet.
type ChooseUsername struct {
	Flow http.Cookie
}

// SignupRefused is a first sign-in with the OIDC provider while the
// site's sign-up is closed, with no invite: no account is made.
type SignupRefused struct{}

// SetUpInRecovery is a step-up given a factor that is right, but that a
// recovery set up less than RecoveredFactorWait before: it confirms who
// its user is only from CountsFrom, in UTC. The session is left as it
// was; a factor the account had before the recovery steps it up now.
type SetUpInRecovery struct {
	CountsFrom time.Time
}

// Linked is an account of the OIDC provider's linked to the session's
// account: Session is the session's new cookie, or the zero cookie when
// the provider's account was linked already, which changes nothing.
type Linked struct {
	Session http.Cookie
}

func (*SignedIn) result()            {}
func (*GoToProvider) result()        {}
func (*ProviderUnreachable) result() {}
func (*ProviderFailed) result()      {}
func (*ProviderInUse) result()       {}
func (*ChooseUsername) result()      {}
func (*SignupRefused) result()       {}
func (*Linked) result()              {}
func (*SetUpInRecovery) result()     {}
func (*NeedSecondFactor) result()    {}
func (*NeedPasskey) result()         {}
func (*WrongCredentials) result()    {}
func (*WrongCode) result()           {}
func (*StartOver) result()           {}
func (*AlreadyDone) result()         {}
func (*Throttled) result()           {}
func (*Continue) result()            {}
func (*Waiting) result()             {}
func (*SignInNext) result()          {}

// Each variant is a Result as a pointer, and only as one.
var (
	_ Result = (*SignedIn)(nil)
	_ Result = (*NeedSecondFactor)(nil)
	_ Result = (*NeedPasskey)(nil)
	_ Result = (*WrongCredentials)(nil)
	_ Result = (*WrongCode)(nil)
	_ Result = (*StartOver)(nil)
	_ Result = (*AlreadyDone)(nil)
	_ Result = (*Throttled)(nil)
	_ Result = (*Continue)(nil)
	_ Result = (*Waiting)(nil)
	_ Result = (*SignInNext)(nil)
	_ Result = (*GoToProvider)(nil)
	_ Result = (*ProviderUnreachable)(nil)
	_ Result = (*ProviderFailed)(nil)
	_ Result = (*ProviderInUse)(nil)
	_ Result = (*ChooseUsername)(nil)
	_ Result = (*SignupRefused)(nil)
	_ Result = (*Linked)(nil)
	_ Result = (*SetUpInRecovery)(nil)
)
