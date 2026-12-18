// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package apitoken

import (
	"errors"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxNameChars is the most characters a token's name holds.
const MaxNameChars = 60

// ErrName is a name that is not 1 to MaxNameChars characters of one line
// of text. It is returned as it is, so its message never holds the name.
var ErrName = errors.New("a token's name is 1 to " + strconv.Itoa(MaxNameChars) + " characters of one line of text")

// Name is what a token's writer calls it: 1 to MaxNameChars characters
// of UTF-8 text on one line, with no space at either end. It is shown on
// the token pages, in an email and in the security log. The zero Name is
// no name, which NewName never returns.
type Name struct {
	text string
}

// NewName returns s, trimmed of space at both ends, as a Name. It
// returns ErrName when what is left is empty, holds more than
// MaxNameChars characters or bytes that are not UTF-8, or holds a
// character that is not text: a line break, a tab or any other control
// character, a format character such as the marks that change the order
// text is shown in (the joiners that emoji and some scripts need
// excepted), a private-use character or an unassigned code point.
func NewName(s string) (Name, error) {
	s = strings.TrimSpace(s)
	if s == "" || !utf8.ValidString(s) || utf8.RuneCountInString(s) > MaxNameChars ||
		strings.ContainsFunc(s, func(r rune) bool { return !nameRune(r) }) {
		return Name{}, ErrName
	}
	return Name{text: s}, nil
}

// String returns the name; "" for the zero Name.
func (n Name) String() string {
	return n.text
}

// nameRune reports whether r is text a name may hold: a letter, mark,
// number, punctuation, symbol or space, or a zero-width joiner or
// non-joiner.
func nameRune(r rune) bool {
	return unicode.In(r, unicode.L, unicode.M, unicode.N, unicode.P, unicode.S, unicode.Zs) || r == '\u200c' || r == '\u200d'
}
