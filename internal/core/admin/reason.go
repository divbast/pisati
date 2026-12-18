// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package admin

import (
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The ways NewReason refuses a reason. Each is returned as it is,
// unwrapped, so its message is fixed and never holds the reason.
var (
	// ErrReasonLong is a reason of more than MaxReason characters.
	ErrReasonLong = errors.New("the reason has more than " + strconv.Itoa(MaxReason) + " characters")
	// ErrReasonForm is a reason that is not one paragraph of plain text:
	// it holds a character TextRune refuses, or bytes that are not UTF-8.
	ErrReasonForm = errors.New("the reason is not one paragraph of plain text")
)

// Reason is what an admin tells a writer of why they acted on the
// writer's blog: at most MaxReason characters of UTF-8 text on one line,
// each one TextRune allows. The zero Reason is no reason, which a writer is told
// as only that an admin of the site acted.
type Reason struct {
	text string
}

// NewReason returns s as a Reason, kept exactly as it is given: the
// caller trims it, as a form's field is trimmed. "" is the zero Reason.
// It returns ErrReasonForm when s is not UTF-8, ErrReasonLong when it has
// more than MaxReason characters, and ErrReasonForm when it holds a
// character TextRune refuses: a line break, a tab or any other control
// character, a format character such as the marks that change the order
// text is shown in, a private-use character or an unassigned code point.
// A reason is shown on the
// writer's page and in an email, and kept in the panel's history, which
// the command line shows in a terminal.
func NewReason(s string) (Reason, error) {
	if !utf8.ValidString(s) {
		return Reason{}, ErrReasonForm
	}
	if utf8.RuneCountInString(s) > MaxReason {
		return Reason{}, ErrReasonLong
	}
	if strings.ContainsFunc(s, func(r rune) bool { return !TextRune(r) }) {
		return Reason{}, ErrReasonForm
	}
	return Reason{text: s}, nil
}

// String returns the reason as it was given; "" for the zero Reason.
func (r Reason) String() string {
	return r.text
}
