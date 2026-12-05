// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package site

import (
	"errors"

	"github.com/divbast/pisati/internal/core/account"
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
)

// Check returns what in s breaks the rules of mode m, or nil. In single
// mode it returns ErrSingleHasNoReader for the reader on and
// ErrSingleHasNoChorus for Chorus on, both joined when both are on. In
// any other mode it returns ErrChorusNeedsReader for Chorus on with the
// reader off. Members-only reading is allowed in every mode.
func (s Settings) Check(m Mode) error {
	if m == ModeSingle {
		var errs []error
		if s.Reader == On {
			errs = append(errs, ErrSingleHasNoReader)
		}
		if s.Chorus == On {
			errs = append(errs, ErrSingleHasNoChorus)
		}
		return errors.Join(errs...)
	}
	if s.Chorus == On && s.Reader != On {
		return ErrChorusNeedsReader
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
