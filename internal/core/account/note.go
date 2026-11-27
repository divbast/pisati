// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package account

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxNoteChars is the most characters an application's note has.
const MaxNoteChars = 500

// The ways ParseNote refuses a note. Each is returned as it is, unwrapped,
// so its message is fixed and never holds the note.
var (
	// ErrNoteEmpty is a note with nothing in it but white space.
	ErrNoteEmpty = errors.New("the note is empty")
	// ErrNoteLong is a note of more than MaxNoteChars characters.
	ErrNoteLong = errors.New("the note has more than 500 characters")
	// ErrNoteForm is a note that is not UTF-8 text, or holds a control
	// character other than a tab or a line break.
	ErrNoteForm = errors.New("the note is not plain text: it holds a control character, or bytes that are not UTF-8")
)

// Note is what an applicant tells the site's admins of themselves, as
// they apply for an account while sign-up needs approval: 1 to
// MaxNoteChars characters of UTF-8 text, not all white space, with no
// control character but tabs and line breaks. The zero Note is no note,
// which ParseNote never returns.
type Note struct {
	text string
}

// ParseNote returns s as a Note, kept exactly as it is given: the caller
// trims it, as a form's field is trimmed. Checked in this order, it
// returns ErrNoteForm when s is not UTF-8, ErrNoteEmpty when it holds
// nothing but white space, ErrNoteLong when it has more than MaxNoteChars
// characters, and ErrNoteForm when it holds a control character other
// than a tab, a line feed or a carriage return, which a browser sends a
// form's line breaks as. A note is shown to the site's admins, in a
// terminal too, where a control character could change what the rest of
// the screen shows.
func ParseNote(s string) (Note, error) {
	if !utf8.ValidString(s) {
		return Note{}, ErrNoteForm
	}
	if strings.TrimSpace(s) == "" {
		return Note{}, ErrNoteEmpty
	}
	if utf8.RuneCountInString(s) > MaxNoteChars {
		return Note{}, ErrNoteLong
	}
	if strings.ContainsFunc(s, controlInNote) {
		return Note{}, ErrNoteForm
	}
	return Note{text: s}, nil
}

// controlInNote reports whether r is a control character that no note
// holds: any but a tab, a line feed and a carriage return.
func controlInNote(r rune) bool {
	return unicode.IsControl(r) && r != '\t' && r != '\n' && r != '\r'
}

// String returns the note as it was given; "" for the zero Note.
func (n Note) String() string {
	return n.text
}
