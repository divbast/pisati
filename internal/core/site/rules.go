// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package site

import (
	"errors"

	"github.com/pisati-platform/pisati/internal/core/account"
)

// The rules a Mode puts on the site. Each is returned as it is, so its
// message is fixed. The CLI says them to the operator in its own words.
var (
	// ErrChorusNeedsReader is Chorus on with the reader off.
	ErrChorusNeedsReader = errors.New("chorus needs the reader")
	// ErrSingleHasNoReader is the reader on in single mode.
	ErrSingleHasNoReader = errors.New("the reader stays off in single mode")
	// ErrSingleHasNoChorus is Chorus on in single mode.
	ErrSingleHasNoChorus = errors.New("chorus stays off in single mode")
	// ErrSingleHoldsMany is more than one account or more than one blog in
	// single mode.
	ErrSingleHoldsMany = errors.New("single mode serves one account's one blog")
	// ErrMembersOnlyFederates is members-only reading on while federation
	// is on: a sign-in to read cannot go with answering other servers.
	ErrMembersOnlyFederates = errors.New("members-only reading stays off while federation is on")
)

// Check returns what in s breaks the rules of mode m, or nil, with
// federation off: it is CheckWith(m, Off). In single mode it returns
// ErrSingleHasNoReader for the reader on and ErrSingleHasNoChorus for
// Chorus on, both joined when both are on. In any other mode it returns
// ErrChorusNeedsReader for Chorus on with the reader off. Members-only
// reading is allowed in every mode.
func (s Settings) Check(m Mode) error {
	return s.CheckWith(m, Off)
}

// CheckWith returns what in s breaks the rules of mode m, or nil, given
// whether the site federates. It returns what Check does, and
// ErrMembersOnlyFederates first when members-only reading and federating
// are both on, joined with the rest.
func (s Settings) CheckWith(m Mode, federating Switch) error {
	var errs []error
	if s.MembersOnly == On && federating == On {
		errs = append(errs, ErrMembersOnlyFederates)
	}
	return errors.Join(append(errs, s.modeErrors(m)...)...)
}

// modeErrors returns the rules of mode m that s breaks.
func (s Settings) modeErrors(m Mode) []error {
	if m == ModeSingle {
		var errs []error
		if s.Reader == On {
			errs = append(errs, ErrSingleHasNoReader)
		}
		if s.Chorus == On {
			errs = append(errs, ErrSingleHasNoChorus)
		}
		return errs
	}
	if s.Chorus == On && s.Reader != On {
		return []error{ErrChorusNeedsReader}
	}
	return nil
}

// StartCheck returns ErrSingleHoldsMany when m is single and the database
// holds more than one of accounts or of blogs, else nil.
func StartCheck(m Mode, accounts, blogs int) error {
	if m == ModeSingle && (accounts > 1 || blogs > 1) {
		return ErrSingleHoldsMany
	}
	return nil
}

// SignUpOpen returns the sign-up mode the site works by: account.SignupClosed
// in single mode, where the site has one account, else mode.
func SignUpOpen(m Mode, mode account.SignupMode) account.SignupMode {
	if m == ModeSingle {
		return account.SignupClosed
	}
	return mode
}
