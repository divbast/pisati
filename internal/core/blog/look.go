// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package blog

import (
	"errors"
	"strconv"

	"github.com/pisati-platform/pisati/internal/core/closed"
)

// Look is how a blog's pages look, built on Pisati's tokens. A reader's
// own theme choice still wins over its Scheme. The zero Look has the hue
// 0, a medium width and the system's scheme; a new blog's comes from
// DefaultSettings.
type Look struct {
	Accent AccentHue
	Width  Width
	Scheme Scheme
}

// Width is how wide a blog's text runs. The zero Width is WidthMedium.
type Width uint8

// The widths.
const (
	// WidthMedium is the default.
	WidthMedium Width = iota
	// WidthNarrow is narrower than the default.
	WidthNarrow
	// WidthWide is wider than the default.
	WidthWide
)

// String returns w as the database spells it, as in wide; "" for any
// value that is not one of the constants.
func (w Width) String() string {
	switch w {
	case WidthMedium:
		return "medium"
	case WidthNarrow:
		return "narrow"
	case WidthWide:
		return "wide"
	}
	return ""
}

// ParseWidth returns the Width that String spells as s and true, or
// WidthMedium and false for any other s.
func ParseWidth(s string) (Width, bool) {
	return closed.Parse(s, WidthMedium)
}

// Scheme is the colour scheme a blog's pages start in. The zero Scheme
// is SchemeSystem.
type Scheme uint8

// The schemes.
const (
	// SchemeSystem is the default: the reader's system's scheme.
	SchemeSystem Scheme = iota
	// SchemeLight is the light scheme.
	SchemeLight
	// SchemeDark is the dark scheme.
	SchemeDark
)

// String returns s as the database spells it, as in dark; "" for any
// value that is not one of the constants.
func (s Scheme) String() string {
	switch s {
	case SchemeSystem:
		return "system"
	case SchemeLight:
		return "light"
	case SchemeDark:
		return "dark"
	}
	return ""
}

// ParseScheme returns the Scheme that String spells as s and true, or
// SchemeSystem and false for any other s.
func ParseScheme(s string) (Scheme, bool) {
	return closed.Parse(s, SchemeSystem)
}

// The bounds of an accent hue, in degrees.
const (
	maxAccentDegrees     = 359
	defaultAccentDegrees = 250
)

// ErrAccentRange is a hue ParseAccentHue refuses. It is returned as it
// is, so its message is fixed and never holds the value.
var ErrAccentRange = errors.New("the accent hue must be a whole number from 0 to 359")

// AccentHue is the hue of a blog's accent colour, a whole number of
// degrees from 0 to 359, which Pisati's tokens turn into colours that
// keep their contrast in both schemes. The zero AccentHue is 250,
// Pisati's own accent, which a new blog starts with: it holds the hue as
// an offset from 250, so that a Look whose hue was never set is the
// designed default, not red.
type AccentHue struct {
	// offset is the hue minus 250, modulo 360.
	offset int
}

// fullTurn is the degrees of a full turn of hue.
const fullTurn = maxAccentDegrees + 1

// hueOf returns the AccentHue of d degrees, from 0 to 359.
func hueOf(d int) AccentHue {
	return AccentHue{offset: (d - defaultAccentDegrees + fullTurn) % fullTurn}
}

// ParseAccentHue returns the hue that s spells, or ErrAccentRange unless
// s is a whole number from 0 to 359 written as String writes it: decimal
// digits alone, with no sign, no leading zero and no space.
func ParseAccentHue(s string) (AccentHue, error) {
	d, err := strconv.Atoi(s)
	if err != nil || d < 0 || d > maxAccentDegrees || strconv.Itoa(d) != s {
		return AccentHue{}, ErrAccentRange
	}
	return hueOf(d), nil
}

// DefaultAccentHue returns 250, the hue a new blog starts with: Pisati's
// own accent.
func DefaultAccentHue() AccentHue {
	return AccentHue{}
}

// Degrees returns the hue, from 0 to 359.
func (h AccentHue) Degrees() int {
	return (h.offset + defaultAccentDegrees) % fullTurn
}

// String returns the hue in decimal, as ParseAccentHue reads it.
func (h AccentHue) String() string {
	return strconv.Itoa(h.Degrees())
}
