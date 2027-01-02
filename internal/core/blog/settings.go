// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package blog

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/closed"
	"github.com/pisati-platform/pisati/internal/core/render"
)

// ID names a blog in the database. IDs are positive; the zero ID names no
// blog. Pages and URLs show a blog's PublicID instead.
type ID int64

// Blog is a blog: who owns it, its name, which never changes, and its
// settings.
type Blog struct {
	ID       ID
	PublicID account.PublicID
	Owner    auth.UserID
	Name     Name
	Settings Settings
}

// Settings are what a blog's writer sets. Lang, Dir and Maths are what
// the blog's new posts start with. A new blog's come from
// DefaultSettings.
type Settings struct {
	Title        Title
	Description  Description
	Visibility   Visibility
	Format       Format
	Lang         render.Lang
	Dir          render.Dir
	Zone         TimeZone
	Maths        render.MathsSwitch
	Signature    Signature
	Look         Look
	Verification Verification
	// Feed is what the blog's feeds hold of each post.
	Feed FeedContent
	// Gopher is whether the writer offers the blog over Gopher.
	Gopher GopherSwitch
}

// DefaultSettings returns the settings a blog named n starts with: its
// name as its title, visibility v, the default accent hue, UTC, maths
// off, Gopher on, and every other setting its zero value. A v that is not one of the
// constants, the zero Visibility among them, starts the blog unlisted, as
// the site's default does when none is set.
func DefaultSettings(n Name, v Visibility) Settings {
	return Settings{
		// A Name is 2 to 30 of the letters a to z, digits and hyphens, so
		// it is always a Title.
		Title:      Title{text: n.String()},
		Visibility: v.orUnlisted(),
		Look:       Look{Accent: DefaultAccentHue()},
	}
}

// FeedContent is what a blog's feeds hold of each post. The zero
// FeedContent is FeedFull; String spells each as the database holds it,
// and ParseFeedContent reads that spelling back.
type FeedContent uint8

// What a feed holds of a post.
const (
	// FeedFull is the default: each post whole.
	FeedFull FeedContent = iota
	// FeedExcerpt is each post up to its "Read more" mark, or whole when
	// it has none.
	FeedExcerpt
)

// String returns c as the database spells it, as in excerpt; "" for any
// value that is not one of the constants.
func (c FeedContent) String() string {
	switch c {
	case FeedFull:
		return "full"
	case FeedExcerpt:
		return "excerpt"
	}
	return ""
}

// ParseFeedContent returns the FeedContent that String spells as s and
// true, or the zero FeedContent and false for any other s, "" included.
func ParseFeedContent(s string) (FeedContent, bool) {
	return closed.Parse(s, FeedFull)
}

// GopherSwitch is whether a blog's writer offers it over Gopher. The zero
// GopherSwitch is GopherOn, as every blog starts; String spells each as
// the export writes it.
type GopherSwitch uint8

// The positions of the Gopher switch.
const (
	// GopherOn is the default: the read rule decides whether Gopher
	// serves the blog.
	GopherOn GopherSwitch = iota
	// GopherOff keeps the blog off Gopher, whoever may read it on the web.
	GopherOff
)

// String returns g as on or off; "" for any value that is not one of the
// constants.
func (g GopherSwitch) String() string {
	switch g {
	case GopherOn:
		return "on"
	case GopherOff:
		return "off"
	}
	return ""
}

// The bounds of a blog's texts, in characters.
const (
	// MinTitleChars is the fewest characters a title has, once trimmed.
	MinTitleChars = 1
	// MaxTitleChars is the most characters a title has, once trimmed.
	MaxTitleChars = 100
	// MaxDescriptionChars is the most characters a description has.
	MaxDescriptionChars = 300
	// MaxSignatureChars is the most characters a signature has.
	MaxSignatureChars = 2000
)

// The ways the text parsers refuse. Each is returned as it is, so its
// message is fixed and never holds the text.
var (
	// ErrTitleLength is a title of fewer than MinTitleChars or more than
	// MaxTitleChars characters, once trimmed.
	ErrTitleLength = errors.New("the title must have 1 to 100 characters")
	// ErrTitleForm is a title that holds a control character, a line or
	// paragraph separator or a bidi embedding, override or isolate, or is
	// not valid UTF-8.
	ErrTitleForm = errors.New("the title must be one line of plain text")
	// ErrDescriptionLength is a description of more than
	// MaxDescriptionChars characters.
	ErrDescriptionLength = errors.New("the description may have at most 300 characters")
	// ErrSignatureLength is a signature of more than MaxSignatureChars
	// characters.
	ErrSignatureLength = errors.New("the signature may have at most 2,000 characters")
)

// Title is a blog's title: one line of plain text of 1 to 100
// characters, with no space at either end. The zero Title is no title,
// which ParseTitle never returns.
type Title struct {
	text string
}

// ParseTitle returns s as a Title, with the white space at either end
// trimmed. Checked in this order, it returns ErrTitleLength when what is
// left has fewer than MinTitleChars or more than MaxTitleChars
// characters, and ErrTitleForm when it is not valid UTF-8 or holds a
// control character, a line or paragraph separator, or a bidi embedding,
// override or isolate. The other format characters, such as the
// zero-width non-joiner Persian is written with and the direction marks,
// are kept.
func ParseTitle(s string) (Title, error) {
	t := strings.TrimSpace(s)
	if n := utf8.RuneCountInString(t); n < MinTitleChars || n > MaxTitleChars {
		return Title{}, ErrTitleLength
	}
	if !utf8.ValidString(t) || strings.ContainsFunc(t, render.BreaksLine) {
		return Title{}, ErrTitleForm
	}
	return Title{text: t}, nil
}

// String returns the title; "" for the zero Title.
func (t Title) String() string {
	return t.text
}

// Description is a blog's short description: one line of inline
// Markdown of at most 300 characters, with no space at either end. The
// zero Description is none.
type Description struct {
	text string
}

// ParseDescription returns s as a Description. It reads every line
// break, and every other control character, line or paragraph separator
// and bidi embedding, override or isolate, as a space, a CR LF pair as
// one; replaces each byte that is not UTF-8 with U+FFFD; and trims the
// white space at either end. It returns ErrDescriptionLength when what
// is left has more than MaxDescriptionChars characters.
func ParseDescription(s string) (Description, error) {
	t := strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\r\n", "\n")
	t = strings.TrimSpace(strings.Map(func(r rune) rune {
		if render.BreaksLine(r) {
			return ' '
		}
		return r
	}, t))
	if utf8.RuneCountInString(t) > MaxDescriptionChars {
		return Description{}, ErrDescriptionLength
	}
	return Description{text: t}, nil
}

// String returns the description, as Markdown; "" for none.
func (d Description) String() string {
	return d.text
}

// Signature is the Markdown added under each of a blog's posts: at most
// 2,000 characters, with each line break a line feed. The zero Signature
// is none.
type Signature struct {
	text string
}

// ParseSignature returns s as a Signature. It reads each CR LF pair, and
// each carriage return alone, as one line feed, as a browser sends a
// form's line breaks as CR LF; replaces each byte that is not UTF-8 with
// U+FFFD; and reads each other control character but a tab as a space, as
// pages, feeds and emails hold the signature. It returns ErrSignatureLength when what is left has more
// than MaxSignatureChars characters.
func ParseSignature(s string) (Signature, error) {
	t := strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\r\n", "\n")
	t = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return ' '
		}
		return r
	}, strings.ReplaceAll(t, "\r", "\n"))
	if utf8.RuneCountInString(t) > MaxSignatureChars {
		return Signature{}, ErrSignatureLength
	}
	return Signature{text: t}, nil
}

// String returns the signature, as Markdown; "" for none.
func (s Signature) String() string {
	return s.text
}
