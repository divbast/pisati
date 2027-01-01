// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mail_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/core/mail"
)

// TestParseHoldAndPostal: a hold of 0 to 1,440 minutes is kept and any
// other is refused; a postal address of up to 300 characters on up to 5
// lines, with no control character but a line feed, is kept, and any
// other is refused.
func TestParseHoldAndPostal(t *testing.T) {
	for _, n := range []int{0, 1, 10, mail.MaxHoldMinutes} {
		h, err := mail.ParseHoldMinutes(n)
		if err != nil {
			t.Errorf("ParseHoldMinutes(%d) = %v, want kept", n, err)
			continue
		}
		if h.Minutes() != n || h.Duration() != time.Duration(n)*time.Minute {
			t.Errorf("ParseHoldMinutes(%d) = %d minutes, %v; want %d, %v", n, h.Minutes(), h.Duration(), n,
				time.Duration(n)*time.Minute)
		}
	}
	for _, n := range []int{-1, mail.MaxHoldMinutes + 1, -1 << 40} {
		if h, err := mail.ParseHoldMinutes(n); !errors.Is(err, mail.ErrHold) || h != (mail.Hold{}) {
			t.Errorf("ParseHoldMinutes(%d) = %v, %v; want the zero Hold and ErrHold", n, h, err)
		}
	}
	if got := mail.DefaultHold().Minutes(); got != 10 {
		t.Errorf("DefaultHold() = %d minutes, want 10", got)
	}

	kept := []string{
		"",
		"1 Main Street\nSpringfield",
		strings.Repeat("a", 300),
		strings.Repeat("é", 300), // characters, not bytes
		"1\n2\n3\n4\n5",
		"Ünter den Linden 1\n10117 Berlin\nGermany",
		"خیابان می\u200cگذرد ۱\nتهران", // the zero width non-joiner Persian needs
	}
	for _, s := range kept {
		p, err := mail.ParsePostal(s)
		if err != nil {
			t.Errorf("ParsePostal(%q) = %v, want kept", s, err)
			continue
		}
		if p.String() != s || p.IsZero() != (s == "") {
			t.Errorf("ParsePostal(%q) = %q (zero %t), want it kept as given", s, p.String(), p.IsZero())
		}
	}
	refused := []string{
		strings.Repeat("a", 301),
		strings.Repeat("é", 301),
		"1\n2\n3\n4\n5\n6",
		"1\n2\n3\n4\n5\n",
		"a\tb",
		"a\r\nb",
		"a\x00b",
		"a\x7fb",
		"a\u0085b",
		"a\u202eb", // a right-to-left override
		"a\u2066b", // a left-to-right isolate
		"a\u200bb", // a zero width space
		"\xff",
	}
	for _, s := range refused {
		if p, err := mail.ParsePostal(s); !errors.Is(err, mail.ErrPostal) || !p.IsZero() {
			t.Errorf("ParsePostal(%q) = %q, %v; want the zero Postal and ErrPostal", s, p.String(), err)
		}
	}
}

// TestSettingsDefaultsAndNames: the defaults are the newsletter's
// proposed ones, and each format and length reads back from its name.
func TestSettingsDefaultsAndNames(t *testing.T) {
	want := mail.Settings{
		On:     false,
		Format: mail.FormatHTML,
		Length: mail.LengthFull,
		Hold:   mail.DefaultHold(),
		Postal: mail.Postal{},
	}
	if got := mail.DefaultSettings(); got != want {
		t.Errorf("DefaultSettings() = %+v, want %+v", got, want)
	}
	formats := map[mail.Format]string{mail.FormatHTML: "html", mail.FormatText: "text"}
	for f, name := range formats {
		if f.String() != name {
			t.Errorf("%d.String() = %q, want %q", f, f.String(), name)
		}
		if got, ok := mail.ParseFormat(name); !ok || got != f {
			t.Errorf("ParseFormat(%q) = %v, %t; want %v", name, got, ok, f)
		}
	}
	lengths := map[mail.Length]string{mail.LengthFull: "full", mail.LengthExcerpt: "excerpt"}
	for l, name := range lengths {
		if l.String() != name {
			t.Errorf("%d.String() = %q, want %q", l, l.String(), name)
		}
		if got, ok := mail.ParseLength(name); !ok || got != l {
			t.Errorf("ParseLength(%q) = %v, %t; want %v", name, got, ok, l)
		}
	}
	for _, s := range []string{"", "HTML", "markdown", "full "} {
		if _, ok := mail.ParseFormat(s); ok {
			t.Errorf("ParseFormat(%q) kept, want refused", s)
		}
		if _, ok := mail.ParseLength(s); ok {
			t.Errorf("ParseLength(%q) kept, want refused", s)
		}
	}
	if mail.Format(0).String() != "" || mail.Length(0).String() != "" {
		t.Error("the zero Format and Length spell something, want \"\"")
	}
}
