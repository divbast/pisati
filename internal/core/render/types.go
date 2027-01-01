// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package render holds the inputs that turn a post's Markdown into the
// HTML Pisati serves, shared by blogs and posts: the Trust a writer's
// role gives, a block's Font, a text's Dir and Lang, a blog's
// MathsSwitch, and the site's EmbedHosts. It reads no clock and does no
// I/O.
//
// Its closed sets are defined types whose zero value is the default,
// spelt by String as the database holds them and read back by a Parse
// function that returns false for anything else.
package render

import (
	"errors"
	"regexp"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/closed"
)

// Trust is which set of HTML a writer's posts may hold. The zero Trust
// is TrustSafe.
type Trust uint8

// The trust levels.
const (
	// TrustSafe is the safe set: what every writer may use.
	TrustSafe Trust = iota
	// TrustRich is the rich set, which adds inline styles and frames and
	// media from any https origin: for the owner, admins and trusted
	// writers.
	TrustRich
)

// String returns t as the database spells it, as in rich; "" for any
// value that is not one of the constants.
func (t Trust) String() string {
	switch t {
	case TrustSafe:
		return "safe"
	case TrustRich:
		return "rich"
	}
	return ""
}

// ParseTrust returns the Trust that String spells as s and true, or
// TrustSafe and false for any other s.
func ParseTrust(s string) (Trust, bool) {
	return closed.Parse(s, TrustSafe)
}

// TrustOf returns the Trust a writer of role r has: TrustRich for the
// owner, admins and trusted writers, and TrustSafe for users and for any
// value that is not one of account's roles.
func TrustOf(r account.Role) Trust {
	switch r {
	case account.RoleOwner, account.RoleAdmin, account.RoleTrusted:
		return TrustRich
	case account.RoleUser:
	}
	return TrustSafe
}

// Font is the typeface a block of text is set in. The zero Font is
// FontSerif.
type Font uint8

// The fonts.
const (
	// FontSerif is the default: a serif face.
	FontSerif Font = iota
	// FontSans is a sans-serif face.
	FontSans
	// FontMono is a monospaced face.
	FontMono
	// FontWrap is WriteFreely's wrap font, a monospaced face.
	FontWrap
	// FontCode shows the whole text as one plain, preformatted block,
	// uncoloured.
	FontCode
)

// String returns f as the database spells it, as in mono; "" for any
// value that is not one of the constants.
func (f Font) String() string {
	switch f {
	case FontSerif:
		return "serif"
	case FontSans:
		return "sans"
	case FontMono:
		return "mono"
	case FontWrap:
		return "wrap"
	case FontCode:
		return "code"
	}
	return ""
}

// ParseFont returns the Font that String spells as s and true, or
// FontSerif and false for any other s.
func ParseFont(s string) (Font, bool) {
	return closed.Parse(s, FontSerif)
}

// Dir is a text's direction. The zero Dir is DirAuto.
type Dir uint8

// The directions.
const (
	// DirAuto is the default: the browser finds the direction from the
	// text.
	DirAuto Dir = iota
	// DirLTR is left to right.
	DirLTR
	// DirRTL is right to left.
	DirRTL
)

// String returns d as the database and HTML's dir attribute spell it, as
// in rtl; "" for any value that is not one of the constants.
func (d Dir) String() string {
	switch d {
	case DirAuto:
		return "auto"
	case DirLTR:
		return "ltr"
	case DirRTL:
		return "rtl"
	}
	return ""
}

// ParseDir returns the Dir that String spells as s and true, or DirAuto
// and false for any other s.
func ParseDir(s string) (Dir, bool) {
	return closed.Parse(s, DirAuto)
}

// MathsSwitch is whether a blog's posts render maths. The zero
// MathsSwitch is MathsOff.
type MathsSwitch uint8

// The positions of the maths switch.
const (
	// MathsOff is the default: TeX is left as the text it is.
	MathsOff MathsSwitch = iota
	// MathsOn renders TeX as MathML.
	MathsOn
)

// String returns m as the database spells it, as in on; "" for any
// value that is not one of the constants.
func (m MathsSwitch) String() string {
	switch m {
	case MathsOff:
		return "off"
	case MathsOn:
		return "on"
	}
	return ""
}

// ParseMathsSwitch returns the MathsSwitch that String spells as s and
// true, or MathsOff and false for any other s.
func ParseMathsSwitch(s string) (MathsSwitch, bool) {
	return closed.Parse(s, MathsOff)
}

// MaxLangBytes is the longest language tag Pisati takes, in bytes: the
// length RFC 5646 section 4.4.1 asks every implementation to support.
const MaxLangBytes = 35

// ErrLangForm is a language tag ParseLang refuses. It is returned as it
// is, so its message is fixed and never holds the tag.
var ErrLangForm = errors.New("the language must be a language tag such as en or pt-BR")

// langForm is a language tag's form: a primary subtag of 2 or 3 letters
// and up to four more of 1 to 8 letters or digits, each after a hyphen.
var langForm = regexp.MustCompile(`^[A-Za-z]{2,3}(-[A-Za-z0-9]{1,8}){0,4}$`)

// defaultLang is the tag the zero Lang stands for.
const defaultLang = "en"

// Lang is the language a text is in, as HTML's lang attribute takes it.
// The zero Lang is en, the default, and is the one value for en, so two
// Langs name the same tag exactly when they are ==.
type Lang struct {
	// tag is the tag as ParseLang gave it, or "" for en.
	tag string
}

// ParseLang returns s as a Lang, with its primary subtag in lower case
// and nothing else changed, or ErrLangForm unless s is at most
// MaxLangBytes long and a primary subtag of 2 or 3 ASCII letters,
// followed by up to four subtags of 1 to 8 ASCII letters or digits, each
// after a hyphen.
func ParseLang(s string) (Lang, error) {
	if len(s) > MaxLangBytes || !langForm.MatchString(s) {
		return Lang{}, ErrLangForm
	}
	b := []byte(s)
	for i := 0; i < len(b) && b[i] != '-'; i++ {
		if 'A' <= b[i] && b[i] <= 'Z' {
			b[i] += 'a' - 'A'
		}
	}
	if tag := string(b); tag != defaultLang {
		return Lang{tag: tag}, nil
	}
	return Lang{}, nil
}

// DefaultLang returns en, the language a blog starts in: the zero Lang.
func DefaultLang() Lang {
	return Lang{}
}

// String returns the tag, as in pt-BR; en for the zero Lang.
func (l Lang) String() string {
	if l.tag == "" {
		return defaultLang
	}
	return l.tag
}
