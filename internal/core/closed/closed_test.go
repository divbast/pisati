// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package closed_test

import (
	"testing"

	"github.com/pisati-platform/pisati/internal/core/closed"
)

// colour is a closed set of three, counted from red.
type colour uint8

const (
	red colour = iota + 1
	green
	blue
)

func (c colour) String() string {
	switch c {
	case red:
		return "red"
	case green:
		return "green"
	case blue:
		return "blue"
	}
	return ""
}

// TestParse: each constant's spelling reads back as it, counting from the
// first; anything else, the zero value's "" among them, is none.
func TestParse(t *testing.T) {
	for _, c := range []colour{red, green, blue} {
		if got, ok := closed.Parse(c.String(), red); !ok || got != c {
			t.Errorf("Parse(%q) = %v, %t; want %v", c.String(), got, ok, c)
		}
	}
	for _, s := range []string{"", "Red", "purple", "red "} {
		if got, ok := closed.Parse(s, red); ok || got != 0 {
			t.Errorf("Parse(%q) = %v, %t; want none", s, got, ok)
		}
	}
	if got, ok := closed.Parse("red", green); ok {
		t.Errorf("Parse(red) counting from green = %v, want none: red is before the first", got)
	}
}

// FuzzParse: what Parse reads back, String spells as it was given.
func FuzzParse(f *testing.F) {
	for _, s := range []string{"red", "green", "blue", ""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if got, ok := closed.Parse(s, red); ok && got.String() != s {
			t.Errorf("Parse(%q) = %v, which String spells %q", s, got, got.String())
		}
	})
}
