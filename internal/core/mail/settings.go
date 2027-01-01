// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mail

import (
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/pisati-platform/pisati/internal/core/closed"
)

// Format is how a blog's newsletter is written. The zero Format is
// unspecified: String spells it "", and ParseFormat never returns it.
type Format uint8

// The formats.
const (
	// FormatHTML is simple HTML with a plain text copy.
	FormatHTML Format = iota + 1
	// FormatText is plain text alone.
	FormatText
)

// String returns f as the database spells it, as in html; "" for the
// zero Format and for any value that is not one of the constants.
func (f Format) String() string {
	switch f {
	case FormatHTML:
		return "html"
	case FormatText:
		return "text"
	}
	return ""
}

// ParseFormat returns the Format that String spells as s and true, or
// the zero Format and false for any other s, "" included.
func ParseFormat(s string) (Format, bool) {
	return closed.Parse(s, FormatHTML)
}

// Length is how much of a post a newsletter holds. The zero Length is
// unspecified: String spells it "", and ParseLength never returns it.
type Length uint8

// The lengths.
const (
	// LengthFull is the whole post.
	LengthFull Length = iota + 1
	// LengthExcerpt is the post's start, with a link to the rest.
	LengthExcerpt
)

// String returns l as the database spells it, as in excerpt; "" for the
// zero Length and for any value that is not one of the constants.
func (l Length) String() string {
	switch l {
	case LengthFull:
		return "full"
	case LengthExcerpt:
		return "excerpt"
	}
	return ""
}

// ParseLength returns the Length that String spells as s and true, or
// the zero Length and false for any other s, "" included.
func ParseLength(s string) (Length, bool) {
	return closed.Parse(s, LengthFull)
}

// The bounds of a blog's hold.
const (
	// MaxHoldMinutes is the longest hold, a day.
	MaxHoldMinutes = 1440
	// DefaultHoldMinutes is the hold of a blog whose owner set none.
	DefaultHoldMinutes = 10
)

// The bounds of a postal address.
const (
	// MaxPostalChars is the most characters a postal address holds.
	MaxPostalChars = 300
	// MaxPostalLines is the most lines a postal address holds.
	MaxPostalLines = 5
)

// The ways the settings' constructors refuse. Their messages never repeat
// the value given.
var (
	// ErrHold is a hold outside 0 to MaxHoldMinutes minutes.
	ErrHold = errors.New("mail: a hold is a whole number of minutes from 0 to 1440")
	// ErrPostal is a postal address over MaxPostalChars characters or
	// MaxPostalLines lines, holding a control character other than a line
	// feed or a format character other than the zero width non-joiner and
	// joiner, or not UTF-8.
	ErrPostal = errors.New("mail: a postal address is at most 300 characters on at most 5 lines, " +
		"with no control character but a line feed and no format character but the zero width non-joiner and joiner")
)

// Hold is how long a newsletter waits after its post first goes public,
// so that its writer can still fix a mistake. It is 0 to MaxHoldMinutes
// whole minutes; the zero Hold is no wait.
type Hold struct {
	minutes int
}

// ParseHoldMinutes returns the Hold of n minutes, or the zero Hold and
// ErrHold when n is below 0 or above MaxHoldMinutes.
func ParseHoldMinutes(n int) (Hold, error) {
	if n < 0 || n > MaxHoldMinutes {
		return Hold{}, ErrHold
	}
	return Hold{minutes: n}, nil
}

// DefaultHold returns the hold of a blog whose owner set none,
// DefaultHoldMinutes.
func DefaultHold() Hold {
	return Hold{minutes: DefaultHoldMinutes}
}

// Minutes returns the hold in minutes, as ParseHoldMinutes reads it back.
func (h Hold) Minutes() int {
	return h.minutes
}

// Duration returns the hold as a time.Duration.
func (h Hold) Duration() time.Duration {
	return time.Duration(h.minutes) * time.Minute
}

// Postal is the postal address a blog shows at the end of each
// newsletter: at most MaxPostalChars characters on at most MaxPostalLines
// lines, with no control character but a line feed, and no format
// character, such as a bidirectional override, that would make it read
// otherwise than it holds, but the zero width non-joiner and joiner, which
// Persian and Indic scripts need. The zero Postal is none.
type Postal struct {
	text string
}

// ParsePostal returns s as a Postal, "" giving the zero Postal, or the
// zero Postal and ErrPostal when s is not UTF-8, is over MaxPostalChars
// characters or MaxPostalLines lines, or holds a control character other
// than a line feed (a carriage return and a tab included) or a format
// character other than the zero width non-joiner and joiner.
func ParsePostal(s string) (Postal, error) {
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > MaxPostalChars ||
		strings.Count(s, "\n")+1 > MaxPostalLines {
		return Postal{}, ErrPostal
	}
	for _, r := range s {
		if r != '\n' && unicode.IsControl(r) || unicode.Is(unicode.Cf, r) && r != '\u200c' && r != '\u200d' {
			return Postal{}, ErrPostal
		}
	}
	return Postal{text: s}, nil
}

// String returns the postal address as given to ParsePostal, or "" for
// the zero Postal.
func (p Postal) String() string {
	return p.text
}

// IsZero reports whether p is the zero Postal: no postal address.
func (p Postal) IsZero() bool {
	return p.text == ""
}

// Settings are a blog's newsletter settings. The zero Settings are off,
// with an unspecified Format and Length: start from DefaultSettings.
type Settings struct {
	// On is the owner's switch for the blog's subscriptions.
	On bool
	// Format is how the newsletter is written.
	Format Format
	// Length is how much of each post it holds.
	Length Length
	// Hold is how long it waits after a post first goes public.
	Hold Hold
	// Postal is shown at the end of each newsletter when set.
	Postal Postal
}

// DefaultSettings returns a new blog's newsletter settings: off, in
// FormatHTML, LengthFull, with DefaultHold and no postal address.
func DefaultSettings() Settings {
	return Settings{On: false, Format: FormatHTML, Length: LengthFull, Hold: DefaultHold()}
}
