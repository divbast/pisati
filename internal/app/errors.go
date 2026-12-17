// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package app holds Pisati's use cases: the shell that does the I/O the
// core's rules decide on. Sessions keeps who is signed in, in the
// database, behind a cookie; Hasher hashes and verifies passwords, one at
// a time. Accounts makes, reads and changes accounts; Settings keeps the
// site's settings; SecurityLog keeps each account's security log, and
// raises the notices its events call for. Credentials keeps passwords,
// TOTP keys and recovery codes, and Flows the state of a sign-in or a
// set-up between its steps. Throttle slows the guessing of passwords and
// codes, and keeps the browsers' device cookies. SignIn signs a browser in
// with a password and then a code, and Enrolment sets up how an account
// signs in, a password and an authenticator app with recovery codes;
// each says what a step comes to as a Result. SweepEvery runs their
// sweeps.
//
// Every use case returns an error as error. When the caller can act on
// it, it is, or wraps, an Error, which a transport finds with
// errors.AsType[app.Error] and maps once, with a switch over every
// variant. Any other error is the server's fault.
package app

import (
	"errors"
	"fmt"
	"time"
)

// Error is a failure the caller caused or can act on: NotFoundError,
// ForbiddenError, UnauthenticatedError, StepUpRequiredError,
// InvalidError, ConflictError or RateLimitedError. Each is a
// pointer type, so a value of the struct alone is no Error. Its message
// never holds a secret or personal data, and so may be logged.
//
//sumtype:decl
type Error interface {
	error
	appError()
}

// NotFoundError is a request for something that does not exist, or that the
// caller may not know exists.
type NotFoundError struct{}

// ForbiddenError is a request the caller is signed in for, but may not make.
type ForbiddenError struct{}

// UnauthenticatedError is a request that needs the caller to be signed in, when
// they are not.
type UnauthenticatedError struct{}

// StepUpRequiredError is a request that needs the caller to have signed in
// recently, as a change to how they sign in does, when their last sign-in
// is too long ago: they confirm it is them, and then try again.
type StepUpRequiredError struct{}

// InvalidError is an input that a rule refuses: Field names the input, and
// Reason the rule it breaks. Neither is built from the input, so neither
// repeats the value given, which may be a password. Line is the line of
// the input the rule found broken first, counted from 1, for an input of
// many lines, such as CSS; 0 for none.
type InvalidError struct {
	Field  Field
	Reason Reason
	Line   int
}

// Field names an input as the form or API that takes it names it, as in
// title or slug. Callers declare the names of their fields as constants of
// it, and never build one from what a request holds.
type Field string

// Reason is the rule an input breaks: one of the constants below, which a
// transport maps each to a message of its own. It is a number, so it can
// carry no text of the input's. The zero Reason is unspecified. The set
// starts with the rules every form needs, and grows with the rules later
// use cases bring.
type Reason uint8

const (
	// Required is an input that is missing or empty.
	Required Reason = iota + 1
	// TooShort is an input shorter than its field allows.
	TooShort
	// TooLong is an input longer than its field allows.
	TooLong
	// NotAllowed is an input of the right form that its field does not
	// accept, such as a name already reserved, or a password that holds
	// the user's name.
	NotAllowed
	// Malformed is an input not of the form its field takes, such as a
	// slug with a space in it, or a date that is no date.
	Malformed
	// Taken is a name that another account has, or had: a username in use,
	// or kept by a deleted account.
	Taken
	// Wrong is an input of the right form that is not the one wanted, such
	// as a code that is not the current one.
	Wrong
	// Expired is an input that was right, and has run out, such as a link
	// past its time.
	Expired
	// Mismatch is an input that must repeat another, and does not, such as
	// a username typed to confirm a deletion.
	Mismatch
)

// String says what the rule found, for logs, as what follows the input's
// name: "is missing", "is too short", "is too long", "is not allowed",
// "is written in a form that this input does not take", "is taken", "is
// wrong", "has expired" or "does not match", and "is refused, for no
// reason given" for the zero Reason or one outside the set.
func (r Reason) String() string {
	switch r {
	case Required:
		return "is missing"
	case TooShort:
		return "is too short"
	case TooLong:
		return "is too long"
	case NotAllowed:
		return "is not allowed"
	case Malformed:
		return "is written in a form that this input does not take"
	case Taken:
		return "is taken"
	case Wrong:
		return "is wrong"
	case Expired:
		return "has expired"
	case Mismatch:
		return "does not match"
	}
	return "is refused, for no reason given"
}

// ConflictError is a change that the current state refuses, such as a name
// already taken.
type ConflictError struct{}

// RateLimitedError is a request refused for coming too often. RetryAfter is how
// long the caller should wait before trying again, and RetryAfterSeconds
// gives it as a Retry-After header takes it.
type RateLimitedError struct {
	RetryAfter time.Duration
}

// RetryAfterSeconds returns RetryAfter in whole seconds, rounded up, so
// that a client that waits that long has waited long enough: 0 when
// RetryAfter is zero or negative, and for a nil RateLimitedError.
func (e *RateLimitedError) RetryAfterSeconds() int64 {
	if e == nil {
		return 0
	}
	return wholeSeconds(e.RetryAfter)
}

// wholeSeconds returns d in whole seconds, rounded up, so that a client
// that waits that long has waited long enough: 0 when d is zero or
// negative.
func wholeSeconds(d time.Duration) int64 {
	if d <= 0 {
		return 0
	}
	// Rounded up by the remainder, not by adding a second less a
	// nanosecond, which would overflow the longest Duration.
	seconds := int64(d / time.Second)
	if d%time.Second != 0 {
		seconds++
	}
	return seconds
}

func (*NotFoundError) Error() string  { return "the page or the item asked for does not exist" }
func (*ForbiddenError) Error() string { return "the signed-in user may not do this" }
func (*UnauthenticatedError) Error() string {
	return "this needs a user to be signed in, and none is"
}

func (*StepUpRequiredError) Error() string {
	return "this needs the signed-in user to confirm that it is them, as their last sign-in was too long ago"
}

func (*ConflictError) Error() string {
	return "the change does not agree with what is stored already: for example, it uses a name that is taken"
}

func (e *InvalidError) Error() string {
	if e == nil {
		return "an input is refused, for no reason given"
	}
	return "the input " + string(e.Field) + " " + e.Reason.String()
}

func (e *RateLimitedError) Error() string {
	if e == nil {
		return "the request came too often"
	}
	return fmt.Sprintf("the request came too often: try again after %s", e.RetryAfter)
}

// Each variant is an Error as a pointer, and only as one: the compiler
// holds every variant to that here, and refuses a value of one wherever
// an Error is wanted.
var (
	_ Error = (*NotFoundError)(nil)
	_ Error = (*ForbiddenError)(nil)
	_ Error = (*UnauthenticatedError)(nil)
	_ Error = (*StepUpRequiredError)(nil)
	_ Error = (*InvalidError)(nil)
	_ Error = (*ConflictError)(nil)
	_ Error = (*RateLimitedError)(nil)
)

func (*NotFoundError) appError()        {}
func (*ForbiddenError) appError()       {}
func (*UnauthenticatedError) appError() {}
func (*StepUpRequiredError) appError()  {}
func (*InvalidError) appError()         {}
func (*ConflictError) appError()        {}
func (*RateLimitedError) appError()     {}

// need is a field a constructor's Deps must hold: the field's name, what
// it must hold, and whether it is absent.
type need struct {
	field  string
	what   string
	absent bool
}

// missingDeps returns an error naming each of needs that is absent, as a
// bug in the caller of the constructor ctor, whose Deps type is deps; nil
// when none is.
func missingDeps(ctor, deps string, needs ...need) error {
	var errs []error
	for _, n := range needs {
		if n.absent {
			errs = append(errs, fmt.Errorf("%s was given no %s.%s: %s, %s", ctor, deps, n.field, n.what, bug))
		}
	}
	return errors.Join(errs...)
}
