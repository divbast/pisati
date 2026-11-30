// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package blog

import (
	"errors"
	"strconv"
)

// MaxPerAccount is the most blogs the site may let one account have.
// There is no "unlimited".
const MaxPerAccount = 10

// ErrPerAccountRange is a number ParsePerAccount refuses. It is returned
// as it is, so its message is fixed and never holds the value.
var ErrPerAccountRange = errors.New("blogs per account must be a whole number from 1 to 10")

// PerAccount is how many blogs the site lets one account have, from 1 to
// MaxPerAccount. The zero PerAccount is 1, the default.
type PerAccount struct {
	// beyondOne is the count less one, so that the zero value counts 1.
	beyondOne uint8
}

// ParsePerAccount returns the count s spells, or ErrPerAccountRange
// unless s is a whole number from 1 to MaxPerAccount written as String
// writes it: decimal digits alone, with no sign, no leading zero and no
// space.
func ParsePerAccount(s string) (PerAccount, error) {
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > MaxPerAccount || strconv.Itoa(n) != s {
		return PerAccount{}, ErrPerAccountRange
	}
	return PerAccount{beyondOne: uint8(n - 1)}, nil
}

// Count returns how many blogs one account may have, from 1 to
// MaxPerAccount.
func (p PerAccount) Count() int {
	return int(p.beyondOne) + 1
}

// String returns the count in decimal, as ParsePerAccount reads it.
func (p PerAccount) String() string {
	return strconv.Itoa(p.Count())
}

// SiteSettings are the site's settings for blogs, which an admin changes
// with the CLI. The zero SiteSettings are the defaults: one blog an
// account, and new blogs unlisted.
type SiteSettings struct {
	PerAccount PerAccount
	// DefaultVisibility is the visibility new blogs start with, as
	// StartVisibility reads it.
	DefaultVisibility Visibility
}

// StartVisibility returns the visibility a new blog starts with:
// DefaultVisibility, or VisibilityUnlisted when it is not one of the
// constants, as when it is unspecified.
func (s SiteSettings) StartVisibility() Visibility {
	return s.DefaultVisibility.orUnlisted()
}
