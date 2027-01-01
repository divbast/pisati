// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gophersite

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/pisati-platform/pisati/internal/core/plaintext"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/gopher"
)

// The parts of a menu line.
const (
	// dateLayout writes an entry's date before its text.
	dateLayout = "2006-01-02"
	// dateGap separates the date from the text.
	dateGap = "  "
	// defaultPort is the port a gopher:// address leaves out (RFC 4266).
	defaultPort = 70
)

// ErrMenu is a menu Build cannot build: one of its lines is refused, and
// the error says which and why. Every error Build returns wraps it.
var ErrMenu = errors.New("gophersite: menu cannot be built")

// Origin is where the server's items are fetched from, and who answers
// for them: the public host and port, and the contact address that every
// item's +ADMIN block names.
type Origin struct {
	Host    string
	Port    int
	Contact string
}

// Entry is one line of a menu.
type Entry struct {
	// Type is the line's item type.
	Type gopher.Type
	// Text is what the line shows. Tabs, line breaks and control and
	// direction characters are left out of it, and it is cut to fit with
	// the date. A line that leads somewhere and shows nothing a reader
	// can see (only whitespace, marks, format or other default-ignorable
	// characters such as the Hangul fillers, or the blank Braille
	// pattern) shows the menu's Untitled instead; an info line may be
	// blank.
	Text string
	// Date, when it is not zero, is shown before the text as a day in its
	// own time zone, which the caller sets to the blog's.
	Date time.Time
	// To is where the line leads. An info line leads nowhere, and is
	// given the menu's own selector, so its attributes are the menu's.
	To Place
	// Changed is when the item last changed, for +ADMIN. Zero: the
	// menu's Changed. An info line always has the menu's.
	Changed time.Time
	// Lang is a text item's language, as a BCP 47 tag such as "en-AU",
	// which its +VIEWS line names as LangCode writes it. Empty: none.
	Lang string
	// Abstract is the item's +ABSTRACT, one or more lines, with control
	// and direction characters left out. Empty: none.
	Abstract string
	// Size is a text item's size in bytes. 0 or less: not stated.
	Size int
}

// Menu is a menu: where it is, when it last changed, and its lines.
type Menu struct {
	// At is the menu's own place.
	At Place
	// Changed is when anything in the menu last changed.
	Changed time.Time
	// Entries are its lines.
	Entries []Entry
	// Untitled is shown by a line that leads somewhere and has no visible
	// text.
	Untitled string
}

// URL returns the gopher:// address of the item of type t fetched with
// selector from o's host and port, as RFC 4266 writes it: the selector
// percent-encoded once, and the port left out when it is 70.
func (o Origin) URL(t gopher.Type, selector string) string {
	host := o.Host
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if o.Port != defaultPort {
		host += ":" + strconv.Itoa(o.Port)
	}
	return "gopher://" + host + "/" + string(rune(t)) + escapeSelector(selector)
}

// escapeSelector percent-encodes every byte of s but those a URI's path
// may hold as they are (RFC 3986 pchar and "/"), "%" among the encoded.
func escapeSelector(s string) string {
	const hexDigits = "0123456789ABCDEF"
	var b strings.Builder
	for i := range len(s) {
		c := s[i]
		if pathByte(c) {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hexDigits[c>>4])
		b.WriteByte(hexDigits[c&0xF])
	}
	return b.String()
}

// pathByte reports whether c stands as it is in a URI's path: unreserved,
// a sub-delimiter, ":", "@" or "/".
func pathByte(c byte) bool {
	switch {
	case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9':
		return true
	}
	return strings.IndexByte("-._~!$&'()*+,;=:@/", c) >= 0
}

// Build returns the attributes of each of menu's lines, in order, in mode
// m. The item of each is the line as a menu shows it, so a menu's plain
// form is the Item of each result, and the two forms cannot differ.
//
// Every item names o's host and port. Its +ADMIN block names o.Contact,
// with no name, as Gopher+ allows, since the server knows the contact's
// address alone, and the date the entry or menu last changed. Text items
// have one +VIEWS line, Text/plain in the item's language, with its
// size when it is known; other items have none, as Gopher+ allows when
// an item's only view is its type's default. An entry's Abstract becomes
// its +ABSTRACT, without control or direction characters, tabs as
// spaces.
//
// Build returns an error wrapping ErrMenu when a line cannot be written:
// no place for the menu or a line that leads somewhere, no date it last
// changed, no visible text and no Untitled, or a host or port NewItem
// refuses.
func (o Origin) Build(m site.Mode, menu Menu) ([]gopher.Attributes, error) {
	if menu.At == nil {
		return nil, fmt.Errorf("%w: the menu has no place", ErrMenu)
	}
	here := Selector(m, menu.At)
	out := make([]gopher.Attributes, 0, len(menu.Entries))
	for i, e := range menu.Entries {
		at, err := o.line(m, menu, here, e)
		if err != nil {
			return nil, fmt.Errorf("%w: line %d: %w", ErrMenu, i+1, err)
		}
		out = append(out, at)
	}
	return out, nil
}

// line returns the attributes of e, a line of menu, whose own selector
// is here.
func (o Origin) line(m site.Mode, menu Menu, here string, e Entry) (gopher.Attributes, error) {
	info := e.Type == gopher.TypeInfo
	text := oneLine(e.Text)
	if !info && !visible(text) {
		text = oneLine(menu.Untitled)
		if !visible(text) {
			return gopher.Attributes{}, errors.New("no visible text and no Untitled")
		}
	}
	selector, changed := here, menu.Changed
	if !info {
		if e.To == nil {
			return gopher.Attributes{}, errors.New("no place it leads to")
		}
		selector = Selector(m, e.To)
		if !e.Changed.IsZero() {
			changed = e.Changed
		}
	}
	if changed.IsZero() {
		return gopher.Attributes{}, errors.New("no date it last changed")
	}
	it, err := gopher.NewItem(e.Type, display(e.Date, text), selector, o.Host, o.Port)
	if err != nil {
		return gopher.Attributes{}, err
	}
	at := gopher.Attributes{
		Item:  it,
		Admin: gopher.Admin{Email: o.Contact, Modified: changed},
	}
	if info {
		return at, nil
	}
	if e.Type == gopher.TypeText {
		at.Views = []gopher.View{{Type: "Text/plain", Lang: LangCode(e.Lang), Size: max(e.Size, 0)}}
	}
	at.Abstract = abstract(e.Abstract)
	return at, nil
}

// display returns a line's display string: the date, when there is one,
// and text, cut to fit within gopher.MaxDisplay characters and columns.
// The line is measured whole, for a text may begin with a character that
// joins the one before it, as variation selector 16 widens the gap's last
// space: the date's width and the text's are then less than the line's.
func display(date time.Time, text string) string {
	head := ""
	if !date.IsZero() {
		head = date.Format(dateLayout) + dateGap
	}
	if text == "" {
		return strings.TrimRight(head, " ")
	}
	return plaintext.Clip(head+text, gopher.MaxDisplay)
}

// oneLine returns s as one line of plain text: text that is not UTF-8
// replaced with U+FFFD, direction characters and every control character
// but whitespace left out, and each run of whitespace one space, with
// none at either end.
func oneLine(s string) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case unicode.IsControl(r) || isDirection(r):
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// brailleBlank is the Braille pattern with no dots, which draws as a
// blank though Unicode counts it as a symbol.
const brailleBlank = '\u2800'

// visible reports whether s shows something a reader can see: a
// character that is not whitespace, a control, a format or other
// default-ignorable character such as the Hangul fillers, a mark with
// nothing to mark, or the blank Braille pattern.
func visible(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool {
		return r != brailleBlank && !unicode.IsControl(r) &&
			!unicode.In(r, unicode.White_Space, unicode.Other_Default_Ignorable_Code_Point,
				unicode.Variation_Selector, unicode.Cf, unicode.Mn, unicode.Me, unicode.Mc)
	})
}

// isDirection reports whether r is a directional formatting character,
// which could reorder the line that shows it: the marks, embeddings,
// overrides and isolates.
func isDirection(r rune) bool {
	switch {
	case r == '\u061C', r == '\u200E', r == '\u200F':
		return true
	case r >= '\u202A' && r <= '\u202E':
		return true
	case r >= '\u2066' && r <= '\u2069':
		return true
	}
	return false
}
