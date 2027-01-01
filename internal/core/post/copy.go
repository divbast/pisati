// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package post

import (
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/pisati-platform/pisati/internal/core/render"
)

// The ways the copy's parsers refuse. Each is returned as it is, so its
// message is fixed and never holds the text.
var (
	// ErrTitleLength is a title of more than MaxTitleChars characters,
	// once trimmed.
	ErrTitleLength = errors.New("the title can be at most 200 characters")
	// ErrTitleForm is a title that holds a control character, a line or
	// paragraph separator or a bidi embedding, override or isolate, or is
	// not valid UTF-8.
	ErrTitleForm = errors.New("the title must be one line of plain text")
	// ErrTextLength is a text of more than MaxTextBytes bytes, once its
	// line breaks are line feeds.
	ErrTextLength = errors.New("the text can be at most 256 KiB")
	// ErrTextForm is a text that is not valid UTF-8.
	ErrTextForm = errors.New("the text must be UTF-8")
	// ErrMenuPlaceRange is a menu place that is not a whole number from
	// MinMenuPlace to MaxMenuPlace.
	ErrMenuPlaceRange = errors.New("the place in the menu must be a whole number from 1 to 50")
)

// Title is a post's own title: one line of plain text of at most 200
// characters, with no space at either end. The zero Title is none, which
// a post may have.
type Title struct {
	text string
}

// ParseTitle returns s as a Title, with the white space at either end
// trimmed; none when nothing is left. Checked in this order, it returns
// ErrTitleLength when what is left has more than MaxTitleChars
// characters, and ErrTitleForm when it is not valid UTF-8 or holds a
// character render.BreaksLine names. The zero-width joiner and
// non-joiner and the direction marks are kept.
func ParseTitle(s string) (Title, error) {
	t := strings.TrimSpace(s)
	if utf8.RuneCountInString(t) > MaxTitleChars {
		return Title{}, ErrTitleLength
	}
	if !utf8.ValidString(t) || strings.ContainsFunc(t, render.BreaksLine) {
		return Title{}, ErrTitleForm
	}
	return Title{text: t}, nil
}

// String returns the title; "" for none.
func (t Title) String() string {
	return t.text
}

// Text is a post's Markdown: valid UTF-8 of at most MaxTextBytes bytes,
// each line break a line feed. The zero Text is empty.
type Text struct {
	text string
}

// ParseText returns s as a Text, with each CR LF pair, and each carriage
// return alone, read as one line feed, as a browser sends a form's line
// breaks as CR LF. It returns ErrTextForm when s is not valid UTF-8, and
// ErrTextLength when what is left has more than MaxTextBytes bytes.
func ParseText(s string) (Text, error) {
	// A text of more than twice the bound is over it whatever its line
	// breaks are, so it is refused before it is copied.
	if len(s) > 2*MaxTextBytes {
		return Text{}, ErrTextLength
	}
	if !utf8.ValidString(s) {
		return Text{}, ErrTextForm
	}
	t := LineFeeds(s)
	if len(t) > MaxTextBytes {
		return Text{}, ErrTextLength
	}
	return Text{text: t}, nil
}

// LineFeeds returns s with each line break a line feed, as a Text has them:
// each CR LF pair, and each carriage return alone, read as one.
func LineFeeds(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}

// String returns the text, as Markdown.
func (t Text) String() string {
	return t.text
}

// Copy is what a writer writes in a post, and what each revision keeps:
// its title, its text, the font it is set in, and its language and
// direction.
type Copy struct {
	Title Title
	Text  Text
	Font  render.Font
	Lang  render.Lang
	Dir   render.Dir
}

// Same reports whether c and o are the same copy, field by field, as a
// save that changes nothing keeps no new revision.
func (c Copy) Same(o Copy) bool {
	return c == o
}

// MenuPlace is where a page stands in its blog's menu, from MinMenuPlace
// to MaxMenuPlace. The zero MenuPlace is none: a post's.
type MenuPlace struct {
	// n is the place, or 0 for none.
	n uint8
}

// NewMenuPlace returns the place n, or ErrMenuPlaceRange unless n is
// from MinMenuPlace to MaxMenuPlace.
func NewMenuPlace(n int) (MenuPlace, error) {
	if n < MinMenuPlace || n > MaxMenuPlace {
		return MenuPlace{}, ErrMenuPlaceRange
	}
	return MenuPlace{n: uint8(n)}, nil
}

// ParseMenuPlace returns the place written in decimal as s, or
// ErrMenuPlaceRange unless s is a whole number from MinMenuPlace to
// MaxMenuPlace.
func ParseMenuPlace(s string) (MenuPlace, error) {
	n, err := strconv.Atoi(s)
	if err != nil {
		return MenuPlace{}, ErrMenuPlaceRange
	}
	return NewMenuPlace(n)
}

// Number returns the place and true, or 0 and false for none.
func (p MenuPlace) Number() (int, bool) {
	return int(p.n), p.n != 0
}

// String returns the place in decimal, as in 7; "" for none.
func (p MenuPlace) String() string {
	if p.n == 0 {
		return ""
	}
	return strconv.Itoa(int(p.n))
}
