// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gopher

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// ErrAnswer is an answer Encode cannot write: one that does not fit the
// request, such as attributes to a plain request; a value its rules
// refuse, such as text holding a control character; or a nil answer or
// ask. Every error Encode returns wraps it and says which.
var ErrAnswer = errors.New("gopher: answer cannot be written")

// The item a plain error's line names: no item at all, written as the
// usual servers write it, since RFC 1436 gives an error line no host.
const (
	errorHost = "error.host"
	errorPort = 1
)

// Answer is what a server sends back: Text, Menu, Document,
// AttributeList or Failure.
//
//sumtype:decl
type Answer interface {
	answer()
}

// Text is a text file. Its lines end with LF or CRLF; Encode ends each
// with CRLF. It may hold tabs, but no other control character.
type Text struct {
	Body string
}

// Menu is a menu, which RFC 1436 calls a directory: one line for each
// item, each marked as a Gopher+ item.
type Menu struct {
	Items []Item
}

// Document is a file sent as it is, with nothing changed and nothing
// added but a Gopher+ answer's header.
type Document struct {
	Body []byte
}

// AttributeList is the attribute blocks of one item, the answer to
// ItemAttributes, or of every item in a menu, the answer to AllAttributes.
type AttributeList struct {
	// Of holds the items' attributes, one for ItemAttributes. Encode
	// writes the blocks the request named: "+INFO" always, first, and
	// the others in the Gopher+ grammar's order, a name no block has
	// being ignored, as Gopher+ says. A request that names none gets
	// every block.
	Of []Attributes
}

// Failure is an error answer.
type Failure struct {
	// Code is the Gopher+ error code.
	Code Code
	// Contact is the server's contact address, written in angle brackets
	// on the first line of a Gopher+ error, or on the second for
	// CodeMoved. Empty: none is written.
	Contact string
	// Message is the error for the reader. A Gopher+ error may have
	// several lines; a plain one is one type 3 menu line, so it is one
	// line of at most MaxDisplay characters.
	Message string
	// MovedTo is where the item now is, for CodeMoved alone. A plain
	// request does not see it.
	MovedTo Item
}

func (Text) answer()          {}
func (Menu) answer()          {}
func (Document) answer()      {}
func (AttributeList) answer() {}
func (Failure) answer()       {}

// Code is a Gopher+ error code. The zero Code is no code, which Encode
// refuses.
type Code int

// The Gopher+ error codes.
const (
	// CodeUnavailable is "item is not available".
	CodeUnavailable Code = 1
	// CodeTryLater is "try again later".
	CodeTryLater Code = 2
	// CodeMoved is "item has moved", followed by the item where it now
	// lives.
	CodeMoved Code = 3
)

// framing is how an answer to a request is framed.
type framing uint8

const (
	// framePlain is RFC 1436's: CRLF, leading dots doubled, a final dot.
	framePlain framing = iota + 1
	// frameFetch is a Gopher+ answer with its length.
	frameFetch
	// frameOne is a Gopher+ answer with its length, holding one item's
	// attributes.
	frameOne
	// frameAll is a Gopher+ answer with its length, holding the
	// attributes of a menu's items.
	frameAll
)

// Encode writes a as the answer to a request that asked for ask.
//
// A plain request gets RFC 1436 framing: Text with its lines ended by
// CRLF, each leading dot doubled and a final line holding a dot; a Menu
// with the same final line; a Document as it is; a Failure as one type 3
// menu line and the final line. A Gopher+ request gets a "+" header
// stating the length in bytes, followed by the answer's lines as they
// are, with no dot doubled and no final line, or, for a Failure, "--1"
// and a period-ended error whose first line holds the code. ItemAttributes
// and AllAttributes take an AttributeList and a Failure alone, and the
// other asks take every answer but an AttributeList.
func Encode(a Answer, ask Ask) ([]byte, error) {
	var f framing
	var blocks []string
	switch ask := ask.(type) {
	case Plain:
		f = framePlain
	case Fetch:
		f = frameFetch
	case ItemAttributes:
		f, blocks = frameOne, ask.Blocks
	case AllAttributes:
		f, blocks = frameAll, ask.Blocks
	case nil:
		return nil, refuse("no ask")
	default:
		return nil, refuse("unknown ask %T", ask)
	}
	switch a := a.(type) {
	case Text:
		return encodeText(a, f)
	case Menu:
		return encodeMenu(a, f)
	case Document:
		return encodeDocument(a, f)
	case AttributeList:
		return encodeAttributes(a, f, blocks)
	case Failure:
		return encodeFailure(a, f)
	case nil:
		return nil, refuse("no answer")
	default:
		return nil, refuse("unknown answer %T", a)
	}
}

// refuse returns an error wrapping ErrAnswer that says why, as
// fmt.Sprintf formats format and args.
func refuse(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrAnswer, fmt.Sprintf(format, args...))
}

// withLength frames data as a Gopher+ answer of its exact length.
func withLength(data []byte) []byte {
	head := "+" + strconv.Itoa(len(data)) + "\r\n"
	return append([]byte(head), data...)
}

// stuffed writes line to b as RFC 1436 text does, a leading dot doubled
// so that the line cannot end the answer, and ends it with CRLF.
func stuffed(b *bytes.Buffer, line string) {
	if strings.HasPrefix(line, ".") {
		b.WriteByte('.')
	}
	b.WriteString(line)
	b.WriteString("\r\n")
}

// lines splits text into its lines. A line ends with LF or CRLF, and the
// line end after the last line is optional. A line holding a control
// character other than TAB, a CR that ends no line among them, is
// refused, and so is text that is not UTF-8.
func lines(text string) ([]string, error) {
	if text == "" {
		return nil, nil
	}
	ended := strings.HasSuffix(text, "\n")
	ls := strings.Split(text, "\n")
	if ended {
		ls = ls[:len(ls)-1]
	}
	for i, l := range ls {
		if ended || i < len(ls)-1 {
			l = strings.TrimSuffix(l, "\r")
		}
		if !cleanText(l) {
			return nil, refuse("line %d is not UTF-8 or holds a control character", i+1)
		}
		ls[i] = l
	}
	return ls, nil
}

// encodeText writes a text file framed by f.
func encodeText(t Text, f framing) ([]byte, error) {
	ls, err := lines(t.Body)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	switch f {
	case framePlain:
		for _, l := range ls {
			stuffed(&b, l)
		}
		b.WriteString(".\r\n")
		return b.Bytes(), nil
	case frameFetch:
		for _, l := range ls {
			b.WriteString(l)
			b.WriteString("\r\n")
		}
		return withLength(b.Bytes()), nil
	case frameOne, frameAll:
		return nil, refuse("text to an attribute request")
	}
	return nil, refuse("unknown framing %d", f)
}

// encodeMenu writes a menu framed by f.
func encodeMenu(m Menu, f framing) ([]byte, error) {
	var b bytes.Buffer
	for i, it := range m.Items {
		if !it.valid() {
			return nil, refuse("menu item %d was not made by NewItem", i+1)
		}
		b.WriteString(it.line())
		b.WriteString("\r\n")
	}
	switch f {
	case framePlain:
		b.WriteString(".\r\n")
		return b.Bytes(), nil
	case frameFetch:
		return withLength(b.Bytes()), nil
	case frameOne, frameAll:
		return nil, refuse("a menu to an attribute request")
	}
	return nil, refuse("unknown framing %d", f)
}

// encodeDocument writes a document framed by f.
func encodeDocument(d Document, f framing) ([]byte, error) {
	switch f {
	case framePlain:
		return append([]byte{}, d.Body...), nil
	case frameFetch:
		return withLength(d.Body), nil
	case frameOne, frameAll:
		return nil, refuse("a document to an attribute request")
	}
	return nil, refuse("unknown framing %d", f)
}

// encodeAttributes writes attribute blocks framed by f: those named in
// blocks, or every one when blocks is empty.
func encodeAttributes(l AttributeList, f framing, blocks []string) ([]byte, error) {
	switch f {
	case framePlain, frameFetch:
		return nil, refuse("attributes to a request for the item itself")
	case frameOne:
		if len(l.Of) != 1 {
			return nil, refuse("%d items' attributes to a request for one item's", len(l.Of))
		}
	case frameAll:
	default:
		return nil, refuse("unknown framing %d", f)
	}
	var b bytes.Buffer
	for i, at := range l.Of {
		if err := at.write(&b, blocks); err != nil {
			return nil, fmt.Errorf("item %d: %w", i+1, err)
		}
	}
	return withLength(b.Bytes()), nil
}

// checkFailure returns an error unless e has a known error code, with an
// item to move to exactly when the code is 3, a clean contact and a
// message.
func checkFailure(e Failure) error {
	switch e.Code {
	case CodeUnavailable, CodeTryLater:
		if e.MovedTo.valid() {
			return refuse("an item to move to with error code %d", e.Code)
		}
	case CodeMoved:
		if !e.MovedTo.valid() {
			return refuse("no item to move to with error code 3")
		}
	default:
		return refuse("error code %d", e.Code)
	}
	if !cleanLine(e.Contact) || strings.ContainsAny(e.Contact, "<>") {
		return refuse("contact %q", e.Contact)
	}
	if e.Message == "" {
		return refuse("no message")
	}
	return nil
}

// writeFailureHead writes to b the lines of e that come before its
// message, ls: the framing, the code, the place moved to and the
// contact.
func writeFailureHead(b *bytes.Buffer, e Failure, ls []string) error {
	b.WriteString("--1\r\n")
	b.WriteString(strconv.Itoa(int(e.Code)))
	if e.Code != CodeMoved {
		if e.Contact != "" {
			b.WriteString(" <" + e.Contact + ">")
		}
		b.WriteString("\r\n")
		return nil
	}
	// The line after the new place is where the contact goes, so a
	// message line there that looks like one cannot be told apart.
	if e.Contact == "" && strings.HasPrefix(ls[0], "<") {
		return refuse("a moved error with no contact, whose message starts with <")
	}
	b.WriteString(" " + e.MovedTo.line() + "\r\n")
	if e.Contact != "" {
		b.WriteString("<" + e.Contact + ">\r\n")
	}
	return nil
}

// encodeFailure writes an error framed by f.
func encodeFailure(e Failure, f framing) ([]byte, error) {
	if err := checkFailure(e); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	switch f {
	case framePlain:
		it, err := NewItem(TypeError, e.Message, "", errorHost, errorPort)
		if err != nil {
			return nil, fmt.Errorf("%w: the message as a plain error line: %w", ErrAnswer, err)
		}
		b.WriteString(it.line())
		b.WriteString("\r\n.\r\n")
		return b.Bytes(), nil
	case frameFetch, frameOne, frameAll:
	default:
		return nil, refuse("unknown framing %d", f)
	}
	ls, err := lines(e.Message)
	if err != nil {
		return nil, err
	}
	if err := writeFailureHead(&b, e, ls); err != nil {
		return nil, err
	}
	for _, l := range ls {
		if strings.Contains(l, "\t") {
			return nil, refuse("a tab in the message")
		}
		stuffed(&b, l)
	}
	b.WriteString(".\r\n")
	return b.Bytes(), nil
}
