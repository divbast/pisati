// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package blog_test

import (
	"errors"
	"strconv"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/blog"
)

func TestAccentHue(t *testing.T) {
	for _, c := range []struct {
		in   string
		want int
	}{
		{in: "0", want: 0},
		{in: "359", want: 359},
		{in: "250", want: 250},
		{in: "7", want: 7},
	} {
		got, err := blog.ParseAccentHue(c.in)
		if err != nil || got.Degrees() != c.want || got.String() != c.in {
			t.Errorf("ParseAccentHue(%q) = %d, %v; want %d", c.in, got.Degrees(), err, c.want)
		}
	}
	for _, in := range []string{"-1", "360", "2.5", "blue", "", " 5", "5 ", "+5", "007", "1e2", "99999999999999999999"} {
		got, err := blog.ParseAccentHue(in)
		if !errors.Is(err, blog.ErrAccentRange) || got != (blog.AccentHue{}) {
			t.Errorf("ParseAccentHue(%q) = %d, %v; want the zero hue and ErrAccentRange", in, got.Degrees(), err)
		}
	}
	if got := blog.DefaultAccentHue().Degrees(); got != 250 {
		t.Errorf("DefaultAccentHue() = %d, want 250", got)
	}
	var zero blog.AccentHue
	if zero.Degrees() != 250 || zero.String() != "250" || zero != blog.DefaultAccentHue() {
		t.Errorf("the zero AccentHue = %d (%q), want 250, the default", zero.Degrees(), zero.String())
	}
}

func TestLookZeroValue(t *testing.T) {
	var l blog.Look
	if l.Width != blog.WidthMedium || l.Scheme != blog.SchemeSystem {
		t.Errorf("the zero Look = %+v, want a medium width following the system", l)
	}
}

// FuzzParseAccentHue checks that a hue ParseAccentHue takes is a whole
// number from 0 to 359, spelt as it was given, that parses again to
// itself.
func FuzzParseAccentHue(f *testing.F) {
	for _, s := range []string{"0", "359", "360", "-1", "2.5", "007", "+5", "blue"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		h, err := blog.ParseAccentHue(s)
		if err != nil {
			if !errors.Is(err, blog.ErrAccentRange) || h != (blog.AccentHue{}) {
				t.Fatalf("ParseAccentHue(%q) = %d, %v; want the zero hue and ErrAccentRange", s, h.Degrees(), err)
			}
			return
		}
		if d := h.Degrees(); d < 0 || d > 359 || strconv.Itoa(d) != s || h.String() != s {
			t.Fatalf("ParseAccentHue(%q) = %d, which breaks a rule", s, d)
		}
		if again, err := blog.ParseAccentHue(h.String()); err != nil || again != h {
			t.Fatalf("ParseAccentHue(%q) = %d, %v; want it to parse to itself", h, again.Degrees(), err)
		}
	})
}
