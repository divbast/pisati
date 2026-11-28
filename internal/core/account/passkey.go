// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package account

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The passkeys' numbers.
const (
	// PasskeysPerAccount is the most passkeys an account holds: 20, which
	// bounds its sign-in and security page and the list of credentials a
	// browser is sent.
	PasskeysPerAccount = 20
	// MaxPasskeyNameChars is the most characters a passkey's name has.
	MaxPasskeyNameChars = 64
)

// defaultPasskeyName is the name a passkey is given when its user gives
// none.
const defaultPasskeyName = "Passkey"

// The ways ParsePasskeyName refuses a name. Each is returned as it is,
// unwrapped, so its message is fixed and never holds the name.
var (
	// ErrPasskeyNameEmpty is a name with nothing in it but white space.
	ErrPasskeyNameEmpty = errors.New("the passkey's name is empty")
	// ErrPasskeyNameLong is a name of more than MaxPasskeyNameChars
	// characters.
	ErrPasskeyNameLong = errors.New("the passkey's name has more than 64 characters")
	// ErrPasskeyNameForm is a name that is not UTF-8 text, or holds a
	// control character.
	ErrPasskeyNameForm = errors.New("the passkey's name is not plain text: it holds a control character, or bytes " +
		"that are not UTF-8")
)

// PasskeyName is what a passkey is called on its account's sign-in and
// security page: 1 to MaxPasskeyNameChars characters of UTF-8 text on one
// line, not all white space, with no control character. The zero
// PasskeyName is no name, which ParsePasskeyName never returns, and
// DefaultPasskeyName names a passkey its user gave no name.
type PasskeyName struct {
	text string
}

// DefaultPasskeyName returns the name of a passkey whose user gave it
// none: Passkey.
func DefaultPasskeyName() PasskeyName {
	return PasskeyName{text: defaultPasskeyName}
}

// ParsePasskeyName returns s as a PasskeyName, kept exactly as it is
// given: the caller trims it, as a form's field is trimmed. Checked in
// this order, it returns ErrPasskeyNameForm when s is not UTF-8,
// ErrPasskeyNameEmpty when it holds nothing but white space,
// ErrPasskeyNameLong when it has more than MaxPasskeyNameChars
// characters, and ErrPasskeyNameForm when it holds a control character,
// a tab or a line break among them: a name is one line on a page, and in
// the export.
func ParsePasskeyName(s string) (PasskeyName, error) {
	if !utf8.ValidString(s) {
		return PasskeyName{}, ErrPasskeyNameForm
	}
	if strings.TrimSpace(s) == "" {
		return PasskeyName{}, ErrPasskeyNameEmpty
	}
	if utf8.RuneCountInString(s) > MaxPasskeyNameChars {
		return PasskeyName{}, ErrPasskeyNameLong
	}
	if strings.ContainsFunc(s, unicode.IsControl) {
		return PasskeyName{}, ErrPasskeyNameForm
	}
	return PasskeyName{text: s}, nil
}

// String returns the name as it was given; "" for the zero PasskeyName.
func (n PasskeyName) String() string {
	return n.text
}
