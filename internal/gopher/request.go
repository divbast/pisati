// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gopher

import (
	"errors"
	"strings"
	"unicode/utf8"
)

// ErrMalformed is a request line ParseRequest cannot read: one that is
// not UTF-8, holds a CR, LF or NUL inside it, has more fields than the
// standards allow, or a Gopher+ field it does not understand.
var ErrMalformed = errors.New("gopher: malformed request")

// ErrData is a Gopher+ request whose data flag says the client is
// sending data after it. No answer takes data, so the request is refused
// before any data is read.
var ErrData = errors.New("gopher: request sends data")

// Request is one request line, read.
type Request struct {
	// Selector names the item asked for. The empty selector is the
	// server's root.
	Selector string
	// Words are the search words sent to a search item, as typed, or
	// empty.
	Words string
	// Ask is what the client asks for. ParseRequest always sets it; the
	// zero Request's Ask is nil.
	Ask Ask
}

// Ask is what a request asks for: Plain, Fetch, ItemAttributes or
// AllAttributes.
//
//sumtype:decl
type Ask interface {
	ask()
}

// Plain is an RFC 1436 request, with no Gopher+ field: the item itself,
// in RFC 1436 framing.
type Plain struct{}

// Fetch is a Gopher+ "+" request: the item itself, in View and Lang, or
// in its default view when View is empty.
type Fetch struct {
	// View is a +VIEWS content type, such as "Text/plain", or empty.
	View string
	// Lang is a +VIEWS language, such as "En_AU", or empty.
	Lang string
}

// ItemAttributes is a Gopher+ "!" request: the item's attribute blocks.
type ItemAttributes struct {
	// Blocks are the blocks asked for by name, each with its leading
	// "+", such as "+ABSTRACT". None: every block.
	Blocks []string
}

// AllAttributes is a Gopher+ "$" request: the attribute blocks of every
// item in a menu.
type AllAttributes struct {
	// Blocks are the blocks asked for by name, as in ItemAttributes.
	Blocks []string
}

func (Plain) ask()          {}
func (Fetch) ask()          {}
func (ItemAttributes) ask() {}
func (AllAttributes) ask()  {}

// ParseRequest reads one request line. The line may end with CRLF or a
// bare LF, which is removed; any other CR, LF or NUL in it is refused.
//
// Its fields are separated by tabs. A last field that starts with "+",
// "!" or "$" is Gopher+, as the Gopher+ grammar has it; with three fields
// the middle one is the search words. With two fields, a second field
// the Gopher+ grammar refuses, such as "$100" or "!important", is the
// search words. A "+" field may be followed by a data flag: "0" is no
// data, and "1", data to follow, gives ErrData. A search item's request
// may carry both: words, a "+" field and its flag.
// Block names after "!" or "$" are written one after another, as Gopher+
// shows them, or separated by single spaces, as RFC 4266 shows them.
//
// A refused line gives ErrMalformed or ErrData and the zero Request.
func ParseRequest(line string) (Request, error) {
	line, ok := strings.CutSuffix(line, "\n")
	if ok {
		line = strings.TrimSuffix(line, "\r")
	}
	if !utf8.ValidString(line) || strings.ContainsAny(line, "\r\n\x00") {
		return Request{}, ErrMalformed
	}
	f := strings.Split(line, "\t")
	r := Request{Selector: f[0], Ask: Plain{}}
	var plus, flag string
	switch {
	case len(f) == 1:
		return r, nil
	case len(f) == 2:
		return twoFieldRequest(r, f[1]), nil
	case len(f) == 3 && isPlus(f[2]):
		r.Words, plus = f[1], f[2]
	case len(f) == 3 && strings.HasPrefix(f[1], "+"):
		plus, flag = f[1], f[2]
	case len(f) == 4 && strings.HasPrefix(f[2], "+"):
		r.Words, plus, flag = f[1], f[2], f[3]
	default:
		return Request{}, ErrMalformed
	}
	if err := checkDataFlag(flag); err != nil {
		return Request{}, err
	}
	ask, ok := parsePlus(plus)
	if !ok {
		return Request{}, ErrMalformed
	}
	r.Ask = ask
	return r, nil
}

// twoFieldRequest returns r with its second field, field: Gopher+ when
// the Gopher+ grammar accepts it, else the search words a plain client
// sent, such as "$100".
func twoFieldRequest(r Request, field string) Request {
	if isPlus(field) {
		if ask, ok := parsePlus(field); ok {
			r.Ask = ask
			return r
		}
	}
	r.Words = field
	return r
}

// checkDataFlag returns nil for no flag or "0", ErrData for "1", data to
// follow, and ErrMalformed for any other flag.
func checkDataFlag(flag string) error {
	switch flag {
	case "", "0":
		return nil
	case "1":
		return ErrData
	default:
		return ErrMalformed
	}
}

// isPlus reports whether a request's field is a Gopher+ field.
func isPlus(field string) bool {
	return field != "" && strings.ContainsRune("+!$", rune(field[0]))
}

// parsePlus reads a Gopher+ field, which isPlus accepted.
func parsePlus(field string) (Ask, bool) {
	rest := field[1:]
	switch field[0] {
	case '+':
		if rest == "" {
			return Fetch{}, true
		}
		view, lang, _ := strings.Cut(rest, " ")
		if view == "" || strings.Contains(lang, " ") {
			return nil, false
		}
		return Fetch{View: view, Lang: lang}, true
	case '!':
		blocks, ok := parseBlocks(rest)
		return ItemAttributes{Blocks: blocks}, ok
	default:
		blocks, ok := parseBlocks(rest)
		return AllAttributes{Blocks: blocks}, ok
	}
}

// parseBlocks reads the block names after "!" or "$": none, or names
// each starting with "+", run together or separated by single spaces.
func parseBlocks(s string) ([]string, bool) {
	if s == "" {
		return nil, true
	}
	var blocks []string
	for group := range strings.SplitSeq(s, " ") {
		names, ok := strings.CutPrefix(group, "+")
		if !ok {
			return nil, false
		}
		for name := range strings.SplitSeq(names, "+") {
			if name == "" {
				return nil, false
			}
			blocks = append(blocks, "+"+name)
		}
	}
	return blocks, true
}
