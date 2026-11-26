// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package account

import (
	"errors"
	"regexp"
	"unicode/utf8"
)

// The bounds of a username, in characters.
const (
	// MinUsernameChars is the fewest characters a username has.
	MinUsernameChars = 2
	// MaxUsernameChars is the most characters a username has.
	MaxUsernameChars = 30
)

// The ways ParseUsername refuses a username. Each is returned as it is,
// unwrapped, so its message is fixed and never holds the name.
var (
	// ErrUsernameLength is a name of fewer than MinUsernameChars or more
	// than MaxUsernameChars characters.
	ErrUsernameLength = errors.New("the username must have 2 to 30 characters")
	// ErrUsernameForm is a name that holds anything but the letters a to
	// z, digits and single hyphens, or that starts or ends with a hyphen.
	ErrUsernameForm = errors.New("the username may hold only the letters a to z, digits and single hyphens, " +
		"not at the start or end")
	// ErrUsernameReserved is a name that no account may have: a name the
	// site uses itself, or that a visitor could take for the site's own.
	ErrUsernameReserved = errors.New("the username is reserved: choose another")
)

// usernameForm is a username's form once it is in lower case: runs of the
// letters a to z and digits, joined by single hyphens.
var usernameForm = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// Username is an account's name: 2 to 30 of the letters a to z, digits
// and single hyphens, not at the start or end, and not a reserved name.
// It is held in lower case, so two Usernames name the same account
// exactly when they are ==. The zero Username is no username, which
// ParseUsername never returns.
type Username struct {
	name string
}

// ParseUsername returns s as a Username, with the ASCII letters A to Z
// made lower case and nothing else changed. Checked in this order, it
// returns ErrUsernameLength when s has fewer than MinUsernameChars or more
// than MaxUsernameChars characters, ErrUsernameForm when it holds
// anything but those letters, digits and single hyphens, or starts or
// ends with a hyphen, and ErrUsernameReserved when no account may have
// it. Letters outside ASCII are refused, even those that Unicode lowers
// to ASCII, such as the Kelvin sign, so that one name has one spelling.
func ParseUsername(s string) (Username, error) {
	// The length first, so that the form is matched against 30 characters
	// at most.
	if n := utf8.RuneCountInString(s); n < MinUsernameChars || n > MaxUsernameChars {
		return Username{}, ErrUsernameLength
	}
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	name := string(b)
	if !usernameForm.MatchString(name) {
		return Username{}, ErrUsernameForm
	}
	if isReserved(name) {
		return Username{}, ErrUsernameReserved
	}
	return Username{name: name}, nil
}

// String returns the name, in lower case; "" for the zero Username.
func (u Username) String() string {
	return u.name
}
