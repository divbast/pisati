// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gophertest

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// errRefused is wrapped by every refusal, which says what departs from
// the standards.
var errRefused = errors.New("gophertest: refused")

// refuse returns an error wrapping errRefused that says why, as
// fmt.Sprintf formats format and args.
func refuse(format string, args ...any) error {
	return fmt.Errorf("%w: %s", errRefused, fmt.Sprintf(format, args...))
}

// Line is one menu line, read.
type Line struct {
	Type     byte
	Display  string
	Selector string
	Host     string
	Port     int
}

// Plus is a Gopher+ answer, read: Data for a success, or Failure when
// Failed.
type Plus struct {
	// Data is a success's data, exactly as many bytes as its header
	// stated.
	Data []byte
	// Failed is whether the answer is a Gopher+ error.
	Failed bool
	// Failure is the error, when Failed.
	Failure Failure
}

// Failure is a Gopher+ error, read.
type Failure struct {
	// Code is the error code: 1, 2 or 3.
	Code int
	// Contact is the address in angle brackets, without them, or empty.
	Contact string
	// MovedTo is the item an error 3 names.
	MovedTo Line
	// Message is the error's lines, each with its doubled leading dot
	// undone.
	Message []string
}

// Set is one item's attribute blocks, read.
type Set struct {
	// Info is the item its +INFO block describes.
	Info Line
	// Blocks are the blocks after +INFO, in the order they came.
	Blocks []Block
}

// Block is one attribute block other than +INFO.
type Block struct {
	// Name is the block's name, with its "+" and without its colon.
	Name string
	// Lines are its lines, each without its leading space.
	Lines []string
}

// Block returns the set's block of that name, and whether it has one.
func (s Set) Block(name string) (Block, bool) {
	i := slices.IndexFunc(s.Blocks, func(b Block) bool { return b.Name == name })
	if i < 0 {
		return Block{}, false
	}
	return s.Blocks[i], true
}

// ReadText reads a plain answer as an RFC 1436 text file: lines ended by
// CRLF, a leading dot doubled, and a final line holding a dot, with
// nothing after it. It returns the text with each line ended by LF.
func ReadText(b []byte) (string, error) {
	ls, err := dotLines(b)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	for i, l := range ls {
		if !textOK(l) {
			return "", refuse("text line %d holds a control character", i+1)
		}
		out.WriteString(l + "\n")
	}
	return out.String(), nil
}

// ReadMenu reads a plain answer as an RFC 1436 menu whose every line is
// marked as a Gopher+ item: five tab-separated fields after the type, the
// fifth "+", and a final line holding a dot.
func ReadMenu(b []byte) ([]Line, error) {
	ls, err := dotLines(b)
	if err != nil {
		return nil, err
	}
	return menuLines(ls)
}

// ReadPlus reads a Gopher+ answer: a "+" header stating the data's
// length in bytes, which must be exact, or a "--1" error, period-ended,
// whose first line holds the code. The "-1" and "-2" forms of a success
// are refused: a server built on this package never sends them.
func ReadPlus(b []byte) (Plus, error) {
	s := string(b)
	if rest, ok := strings.CutPrefix(s, "--1\r\n"); ok {
		f, err := readFailure(rest)
		if err != nil {
			return Plus{}, err
		}
		return Plus{Failed: true, Failure: f}, nil
	}
	rest, ok := strings.CutPrefix(s, "+")
	if !ok {
		return Plus{}, refuse("no Gopher+ header")
	}
	head, data, ok := strings.Cut(rest, "\r\n")
	if !ok || !digits(head) {
		return Plus{}, refuse("header %q is not a length", head)
	}
	n, err := strconv.Atoi(head)
	if err != nil || n != len(data) {
		return Plus{}, refuse("header states %s bytes, and %d came", head, len(data))
	}
	return Plus{Data: []byte(data)}, nil
}

// ReadAttributes reads a Gopher+ answer holding every attribute of one or
// more items, as a request for all of them gets: each item's blocks start
// with +INFO, and each holds an +ADMIN block with Admin and Mod-Date
// lines.
func ReadAttributes(b []byte) ([]Set, error) {
	p, err := ReadPlus(b)
	if err != nil {
		return nil, err
	}
	sets, err := p.Attributes()
	if err != nil {
		return nil, err
	}
	for i, s := range sets {
		if _, ok := s.Block("+ADMIN"); !ok {
			return nil, refuse("item %d has no +ADMIN block", i+1)
		}
	}
	return sets, nil
}

// Text reads a success's data as text sent under a length: lines ended
// by CRLF, with no dot doubled and no final line. It returns the text with
// each line ended by LF.
func (p Plus) Text() (string, error) {
	ls, err := p.lines()
	if err != nil {
		return "", err
	}
	var out strings.Builder
	for i, l := range ls {
		if !textOK(l) {
			return "", refuse("text line %d holds a control character", i+1)
		}
		out.WriteString(l + "\n")
	}
	return out.String(), nil
}

// Menu reads a success's data as a Gopher+ menu: lines as ReadMenu's,
// with no final line.
func (p Plus) Menu() ([]Line, error) {
	ls, err := p.lines()
	if err != nil {
		return nil, err
	}
	return menuLines(ls)
}

// Attributes reads a success's data as attribute blocks: those of one or
// more items, each starting with a one-line +INFO block naming the item,
// "+INFO: " and its descriptor. The blocks after it are +VIEWS, +ADMIN and
// +ABSTRACT, each at most once and in that order, as the Gopher+ grammar
// has it; each header is the name and a colon alone, as the standard's
// examples write it, and each line starts with a space. +ADMIN, when
// present, holds Admin and Mod-Date lines, and +VIEWS lines are views.
func (p Plus) Attributes() ([]Set, error) {
	ls, err := p.lines()
	if err != nil {
		return nil, err
	}
	sets := []Set{}
	for i, l := range ls {
		switch {
		case strings.HasPrefix(l, "+"):
			if sets, err = addBlockHeader(sets, i, l); err != nil {
				return nil, err
			}
		case strings.HasPrefix(l, " "):
			if err := addBlockLine(sets, i, l); err != nil {
				return nil, err
			}
		default:
			return nil, refuse("line %d is neither a block name nor led by a space", i+1)
		}
	}
	for i, s := range sets {
		if err := s.check(); err != nil {
			return nil, fmt.Errorf("item %d: %w", i+1, err)
		}
	}
	return sets, nil
}

// addBlockHeader reads l, line i+1 of the data, a line that starts with
// "+": the +INFO line of a new item, which it adds to sets, or the header
// of the next block of the last item.
func addBlockHeader(sets []Set, i int, l string) ([]Set, error) {
	name, rest, ok := strings.Cut(l, ":")
	if !ok || len(name) < 2 || strings.ContainsAny(name[1:], "+ ") || !lineOK(name) {
		return nil, refuse("line %d: block name %q", i+1, l)
	}
	if name == "+INFO" {
		it, err := descriptor(strings.TrimPrefix(rest, " "))
		if err != nil || !strings.HasPrefix(rest, " ") {
			return nil, refuse("line %d: +INFO does not name an item", i+1)
		}
		return append(sets, Set{Info: it}), nil
	}
	if len(sets) == 0 {
		return nil, refuse("line %d: a block before +INFO", i+1)
	}
	if rest != "" {
		return nil, refuse("line %d: block header %q is not the name and a colon", i+1, l)
	}
	s := &sets[len(sets)-1]
	rank := blockRank(name)
	if rank < 0 {
		return nil, refuse("line %d: block %s, which this server never sends", i+1, name)
	}
	if n := len(s.Blocks); n > 0 && blockRank(s.Blocks[n-1].Name) >= rank {
		return nil, refuse("line %d: %s out of the grammar's order, or twice", i+1, name)
	}
	s.Blocks = append(s.Blocks, Block{Name: name})
	return sets, nil
}

// addBlockLine adds l, line i+1 of the data, a line that starts with a
// space, to the last block of the last item in sets.
func addBlockLine(sets []Set, i int, l string) error {
	if len(sets) == 0 || len(sets[len(sets)-1].Blocks) == 0 {
		return refuse("line %d: a line outside a block", i+1)
	}
	if !lineOK(l) {
		return refuse("line %d holds a control character", i+1)
	}
	bs := sets[len(sets)-1].Blocks
	bs[len(bs)-1].Lines = append(bs[len(bs)-1].Lines, l[1:])
	return nil
}

// blockRank is the place of a block after +INFO, in the order the Gopher+
// grammar gives (AttrBlocks: InfoBlock ViewBlock {AttrBlock}) and the
// writer sends, or -1 for a block the writer never sends.
func blockRank(name string) int {
	return slices.Index([]string{"+VIEWS", "+ADMIN", "+ABSTRACT"}, name)
}

// lines splits a success's data into its lines, each ended by CRLF.
func (p Plus) lines() ([]string, error) {
	if p.Failed {
		return nil, refuse("an error, not data")
	}
	if len(p.Data) == 0 {
		return nil, nil
	}
	s := string(p.Data)
	body, ok := strings.CutSuffix(s, "\r\n")
	if !ok {
		return nil, refuse("the last line does not end with CRLF")
	}
	return crlfLines(body)
}

// check checks the contents of the set's +ADMIN and +VIEWS blocks.
func (s Set) check() error {
	if b, ok := s.Block("+ADMIN"); ok {
		if err := checkAdminBlock(b); err != nil {
			return err
		}
	}
	if b, ok := s.Block("+VIEWS"); ok {
		for _, l := range b.Lines {
			if !viewOK(l) {
				return refuse("view %q", l)
			}
		}
	}
	return nil
}

// checkAdminBlock checks that b, a +ADMIN block, holds an Admin line and
// a Mod-Date line, each well formed.
func checkAdminBlock(b Block) error {
	var admin, date bool
	for _, l := range b.Lines {
		switch {
		case strings.HasPrefix(l, "Admin:"):
			v, ok := bracketed(l)
			if !ok || v == "" {
				return refuse("Admin line %q has no address in angle brackets", l)
			}
			admin = true
		case strings.HasPrefix(l, "Mod-Date:"):
			v, ok := bracketed(l)
			if _, err := time.Parse("20060102150405", v); !ok || len(v) != 14 || !digits(v) || err != nil {
				return refuse("Mod-Date line %q has no <YYYYMMDDhhmmss>", l)
			}
			date = true
		}
	}
	if !admin || !date {
		return refuse("+ADMIN without both Admin and Mod-Date")
	}
	return nil
}

// bracketed is the text in the angle brackets that end l.
func bracketed(l string) (string, bool) {
	body, ok := strings.CutSuffix(l, ">")
	if !ok {
		return "", false
	}
	i := strings.LastIndexByte(body, '<')
	if i < 0 || strings.ContainsAny(body[i+1:], "<>") {
		return "", false
	}
	return body[i+1:], true
}

// viewOK reports whether l is a view: a content type, an optional
// language, a colon, and an optional size in kilobytes in angle
// brackets.
func viewOK(l string) bool {
	label, size, ok := strings.Cut(l, ":")
	if !ok {
		return false
	}
	words := strings.Split(label, " ")
	if len(words) > 2 || slices.Contains(words, "") || strings.ContainsAny(label, "<>") {
		return false
	}
	switch {
	case size == "" || size == " ":
		return true
	case strings.HasPrefix(size, " <") && (strings.HasSuffix(size, "k>") || strings.HasSuffix(size, "K>")):
		return digits(size[2 : len(size)-2])
	}
	return false
}

// readFailure reads a Gopher+ error's data, after its "--1" line.
func readFailure(rest string) (Failure, error) {
	ls, err := dotLines([]byte(rest))
	if err != nil {
		return Failure{}, err
	}
	if len(ls) == 0 {
		return Failure{}, refuse("an error with no lines")
	}
	code, after, spaced := strings.Cut(ls[0], " ")
	f := Failure{}
	ls = ls[1:]
	switch code {
	case "1", "2":
		f.Code = int(code[0] - '0')
		if spaced {
			if f.Contact, err = failureContact(after); err != nil {
				return Failure{}, err
			}
		}
	case "3":
		f.Code = 3
		if ls, err = readMoved(&f, after, ls); err != nil {
			return Failure{}, err
		}
	default:
		return Failure{}, refuse("error code %q", code)
	}
	if len(ls) == 0 {
		return Failure{}, refuse("an error with no message")
	}
	for i, l := range ls {
		if !textOK(l) {
			return Failure{}, refuse("error line %d holds a control character", i+2)
		}
	}
	f.Message = ls
	return f, nil
}

// failureContact reads the first line of an error 1 or 2 after its code,
// after: an address in angle brackets alone.
func failureContact(after string) (string, error) {
	v, ok := bracketed(after)
	if !ok || v == "" || after != "<"+v+">" || !lineOK(v) {
		return "", refuse("first line %q has text other than an address in angle brackets", after)
	}
	return v, nil
}

// readMoved reads an error 3 into f: the new place of the item, which is
// after the code, and the contact, which is the first of the lines ls
// when it is an address in angle brackets alone. It returns the lines
// that remain.
func readMoved(f *Failure, after string, ls []string) ([]string, error) {
	it, err := descriptor(after)
	if err != nil {
		return nil, refuse("error 3 does not name the item's new place: %v", err)
	}
	f.MovedTo = it
	if len(ls) > 0 {
		if v, ok := bracketed(ls[0]); ok && ls[0] == "<"+v+">" && v != "" && lineOK(v) {
			f.Contact = v
			ls = ls[1:]
		}
	}
	return ls, nil
}

// dotLines splits a period-ended answer into its lines, undoing each
// doubled leading dot: every line ends with CRLF, the last line is a
// lone dot, and nothing follows it.
func dotLines(b []byte) ([]string, error) {
	body, ok := strings.CutSuffix(string(b), ".\r\n")
	if !ok {
		return nil, refuse("no final line holding a dot")
	}
	if body == "" {
		return nil, nil
	}
	if body, ok = strings.CutSuffix(body, "\r\n"); !ok {
		return nil, refuse("the line before the final dot does not end with CRLF")
	}
	ls, err := crlfLines(body)
	if err != nil {
		return nil, err
	}
	for i, l := range ls {
		if !strings.HasPrefix(l, ".") {
			continue
		}
		if !strings.HasPrefix(l, "..") {
			return nil, refuse("line %d starts with a dot that is not doubled", i+1)
		}
		ls[i] = l[1:]
	}
	return ls, nil
}

// crlfLines splits body, its last CRLF removed, at each CRLF, refusing a
// bare CR or LF and text that is not UTF-8.
func crlfLines(body string) ([]string, error) {
	if !utf8.ValidString(body) {
		return nil, refuse("not UTF-8")
	}
	ls := strings.Split(body, "\r\n")
	for i, l := range ls {
		if strings.ContainsAny(l, "\r\n") {
			return nil, refuse("line %d holds a bare CR or LF", i+1)
		}
	}
	return ls, nil
}

// menuLines reads each line as a Gopher+ menu line.
func menuLines(ls []string) ([]Line, error) {
	out := make([]Line, 0, len(ls))
	for i, l := range ls {
		it, err := descriptor(l)
		if err != nil {
			return nil, fmt.Errorf("menu line %d: %w", i+1, err)
		}
		out = append(out, it)
	}
	return out, nil
}

// itemTypes are the types a menu line may have: RFC 1436's, Gopher+'s
// three, and the two in common use, "i" and "h".
const itemTypes = "0123456789+TgI:;<ih"

// descriptor reads l as a Gopher+ item descriptor: a type, then display,
// selector, host and port separated by tabs, then a tab and "+". The
// display is under 70 characters, the host is not empty and the port is
// a number from 0 to 65535.
func descriptor(l string) (Line, error) {
	if l == "" || !strings.ContainsRune(itemTypes, rune(l[0])) {
		return Line{}, refuse("item %q has no known type", l)
	}
	f := strings.Split(l[1:], "\t")
	if len(f) != 5 || f[4] != "+" {
		return Line{}, refuse("item %q does not have exactly four fields after its type and a fifth of +", l)
	}
	for _, s := range f[:4] {
		if !lineOK(s) {
			return Line{}, refuse("item %q holds a control character", l)
		}
	}
	if utf8.RuneCountInString(f[0]) >= 70 {
		return Line{}, refuse("item %q has a display of 70 characters or more", l)
	}
	if f[2] == "" {
		return Line{}, refuse("item %q has no host", l)
	}
	port, err := strconv.Atoi(f[3])
	if !digits(f[3]) || err != nil || port > 65535 {
		return Line{}, refuse("item %q has port %q", l, f[3])
	}
	return Line{Type: l[0], Display: f[0], Selector: f[1], Host: f[2], Port: port}, nil
}

// digits reports whether s is one or more ASCII digits, and few enough
// to be a number.
func digits(s string) bool {
	return s != "" && len(s) <= 18 && strings.Trim(s, "0123456789") == ""
}

// textOK reports whether a line of text is free of control characters
// but TAB.
func textOK(l string) bool {
	return utf8.ValidString(l) && !strings.ContainsFunc(l, func(r rune) bool {
		return r != '\t' && control(r)
	})
}

// lineOK reports whether a line, or field, is free of control
// characters, TAB included.
func lineOK(l string) bool {
	return utf8.ValidString(l) && !strings.ContainsFunc(l, control)
}

// control reports whether r is a C0 control, DEL or a C1 control.
func control(r rune) bool {
	return r < 0x20 || (r >= 0x7f && r <= 0x9f)
}
