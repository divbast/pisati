// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gopher

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ErrField is an item field NewItem refuses: one that is not UTF-8, or
// holds a TAB, CR, LF, NUL or any other control character.
var ErrField = errors.New("gopher: item field holds a control character or is not UTF-8")

// ErrItem is an item NewItem refuses for a reason other than its fields'
// characters: an unknown type, a display of 70 characters or more, no
// host, or a port outside 1 to 65535.
var ErrItem = errors.New("gopher: invalid item")

// MaxDisplay is the most characters an item's display string may hold.
// RFC 1436 and Gopher+ both ask for fewer than 70.
const MaxDisplay = 69

// Type is an item's type, the first character of its menu line. The zero
// Type is no type, which NewItem refuses.
type Type byte

// The item types this package writes.
const (
	// TypeText is a text file (RFC 1436).
	TypeText Type = '0'
	// TypeMenu is a menu, which RFC 1436 calls a directory.
	TypeMenu Type = '1'
	// TypeError is an error (RFC 1436).
	TypeError Type = '3'
	// TypeSearch is a search item, an index-search server in RFC 1436.
	TypeSearch Type = '7'
	// TypeHTML is an HTML file, by convention: no standard defines it.
	TypeHTML Type = 'h'
	// TypeInfo is a line of text in a menu that leads nowhere, by
	// convention: no standard defines it.
	TypeInfo Type = 'i'
)

// Item is one item, as a menu line describes it. Only NewItem makes a
// valid Item; Encode refuses the zero Item.
type Item struct {
	typ      Type
	display  string
	selector string
	host     string
	port     int
}

// NewItem returns the item of type t, shown as display, fetched with
// selector from host and port. It refuses an unknown type, a display of
// more than MaxDisplay characters, an empty host or a port outside 1 to
// 65535 with ErrItem, and a field that is not UTF-8 or holds a control
// character, a TAB, CR, LF or NUL among them, with ErrField.
func NewItem(t Type, display, selector, host string, port int) (Item, error) {
	switch t {
	case TypeText, TypeMenu, TypeError, TypeSearch, TypeHTML, TypeInfo:
	default:
		return Item{}, fmt.Errorf("%w: unknown type %q", ErrItem, byte(t))
	}
	for _, f := range [...]string{display, selector, host} {
		if !cleanLine(f) {
			return Item{}, fmt.Errorf("%w: %q", ErrField, f)
		}
	}
	switch {
	case utf8.RuneCountInString(display) > MaxDisplay:
		return Item{}, fmt.Errorf("%w: display of more than %d characters", ErrItem, MaxDisplay)
	case host == "":
		return Item{}, fmt.Errorf("%w: no host", ErrItem)
	case port < 1 || port > 65535:
		return Item{}, fmt.Errorf("%w: port %d", ErrItem, port)
	}
	return Item{typ: t, display: display, selector: selector, host: host, port: port}, nil
}

// valid reports whether NewItem made it, rather than it being the zero
// Item.
func (it Item) valid() bool {
	return it.typ != 0
}

// line is the item's Gopher+ descriptor: its menu line marked as a
// Gopher+ item, without the CRLF that ends it.
func (it Item) line() string {
	return string(rune(it.typ)) + it.display + "\t" + it.selector + "\t" + it.host + "\t" +
		strconv.Itoa(it.port) + "\t+"
}

// cleanLine reports whether s is UTF-8 and holds no control character:
// no C0 control, TAB included, no DEL and no C1 control.
func cleanLine(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsFunc(s, isControl)
}

// cleanText reports whether s is UTF-8 and holds no control character
// but TAB, which stands in text such as code.
func cleanText(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool {
		return r != '\t' && isControl(r)
	})
}

// isControl reports whether r is a C0 control, DEL or a C1 control.
func isControl(r rune) bool {
	return r < 0x20 || (r >= 0x7f && r <= 0x9f)
}
