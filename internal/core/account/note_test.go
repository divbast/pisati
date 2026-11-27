// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package account_test

import (
	"errors"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/divbast/pisati/internal/core/account"
)

func TestParseNote(t *testing.T) {
	for _, c := range []struct {
		name, in string
		err      error
	}{
		{name: "one character", in: "a"},
		{name: "a sentence", in: "I write about birds, mostly."},
		{name: "500 letters", in: strings.Repeat("a", 500)},
		{name: "500 characters of two bytes each", in: strings.Repeat("é", 500)},
		{name: "500 characters of four bytes each", in: strings.Repeat("\U0001F426", 500)},
		{name: "line breaks and tabs", in: "First line.\r\nSecond line.\n\tIndented."},
		{name: "space around it", in: "  kept as it is  "},
		{name: "a line separator", in: "one two"},
		{name: "nothing", in: "", err: account.ErrNoteEmpty},
		{name: "white space alone", in: " \t\r\n 　", err: account.ErrNoteEmpty},
		{name: "501 letters", in: strings.Repeat("a", 501), err: account.ErrNoteLong},
		{name: "501 characters of two bytes each", in: strings.Repeat("é", 501), err: account.ErrNoteLong},
		{name: "not UTF-8", in: "caf\xe9", err: account.ErrNoteForm},
		{name: "a NUL", in: "a\x00b", err: account.ErrNoteForm},
		{name: "an escape", in: "a\x1b[31mred", err: account.ErrNoteForm},
		{name: "a delete", in: "a\x7fb", err: account.ErrNoteForm},
		{name: "a C1 control", in: "a\u0085b", err: account.ErrNoteForm},
		{name: "a lone control", in: "\x07", err: account.ErrNoteForm},
	} {
		got, err := account.ParseNote(c.in)
		if c.err != nil {
			if !errors.Is(err, c.err) || got != (account.Note{}) {
				t.Errorf("%s: ParseNote = %q, %v; want no note and %v", c.name, got, err, c.err)
			}
			continue
		}
		if err != nil || got.String() != c.in {
			t.Errorf("%s: ParseNote = %q, %v; want the note as given", c.name, got, err)
		}
	}
	if (account.Note{}).String() != "" {
		t.Error("the zero Note is not empty")
	}
}

// FuzzParseNote: a note taken is valid UTF-8, of 1 to 500 characters, not
// all white space, with no control character but tabs and line breaks,
// and kept as it was given, so that it parses to itself; a note refused
// is refused for a reason it has, with one of the three errors.
func FuzzParseNote(f *testing.F) {
	for _, s := range []string{"a", "", " ", "caf\xe9", "a\x00", "a\r\nb", strings.Repeat("a", 501), strings.Repeat("é", 500)} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		n, err := account.ParseNote(s)
		chars := utf8.RuneCountInString(s)
		blank := strings.TrimSpace(s) == ""
		control := strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) && !strings.ContainsRune("\t\n\r", r) })
		switch {
		case err == nil:
			if !utf8.ValidString(s) || chars < 1 || chars > account.MaxNoteChars || blank || control {
				t.Fatalf("ParseNote(%q) took a note that breaks a rule", s)
			}
			if n.String() != s {
				t.Fatalf("ParseNote(%q) = %q; want the note as given", s, n)
			}
			if again, err := account.ParseNote(n.String()); err != nil || again != n {
				t.Fatalf("ParseNote(%q) = %q, %v; want it to parse to itself", n, again, err)
			}
		case n != (account.Note{}):
			t.Fatalf("ParseNote(%q) = %q, %v; want no note with the error", s, n, err)
		case errors.Is(err, account.ErrNoteForm):
			if utf8.ValidString(s) && !control {
				t.Fatalf("ParseNote(%q): ErrNoteForm, but it is UTF-8 with no control character", s)
			}
		case errors.Is(err, account.ErrNoteEmpty):
			if !blank {
				t.Fatalf("ParseNote(%q): ErrNoteEmpty, but it holds more than white space", s)
			}
		case errors.Is(err, account.ErrNoteLong):
			if chars <= account.MaxNoteChars {
				t.Fatalf("ParseNote(%q), of %d characters: ErrNoteLong", s, chars)
			}
		default:
			t.Fatalf("ParseNote(%q) = %v, which is none of its errors", s, err)
		}
	})
}
