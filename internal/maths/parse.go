// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package maths

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/parser"
	"github.com/yuin/goldmark/v2/text"
	"github.com/yuin/goldmark/v2/util"
)

// dollarPriority puts the dollar parser before emphasis (500), so that
// an asterisk or underscore inside maths stays TeX.
const dollarPriority = 150

// fencePriority orders the fence transformer among any others; it
// depends on none of them.
const fencePriority = 100

// Extension is the goldmark parser extension [NewParser] returns. Its
// zero value is ready to use.
type Extension struct{}

// NewParser returns the extension that reads maths: an inline parser on
// "$" and a transformer that turns each fenced code block whose info
// string is exactly "math" into a [Display] node.
func NewParser() *Extension { return &Extension{} }

// ParserOptions implements parser.Extension.
func (*Extension) ParserOptions(_ *parser.Config) []parser.Option {
	return []parser.Option{
		parser.WithInlineParsers(util.Prioritized[parser.InlineParser](dollarParser{}, dollarPriority)),
		parser.WithASTTransformers(util.Prioritized[parser.ASTTransformer](fenceTransformer{}, fencePriority)),
	}
}

// dollarParser reads $…$ and $$…$$ with Pandoc's tex_math_dollars rules:
//   - a single "$" opens only before a character that is neither white
//     space nor "$";
//   - it closes at the first "$" after it that no backslash escapes, and
//     only if that "$" follows a character other than a space, a tab or
//     a line break, and comes before anything but a digit, so that
//     "$5 and $10" stays text;
//   - "$$" opens display maths, which holds at least one character that
//     is not white space and does not begin with "$$", and closes at the
//     first unescaped "$$", so that "$$ $$" and any row of dollars stay
//     text;
//   - either may run over a line break, and neither past the end of its
//     paragraph, which ends at a blank line.
//
// A backslash escapes the character after it inside maths, so "$\$$"
// is the TeX "\$". Outside maths, goldmark's own escape takes "\$" first,
// and the dollar is never offered to this parser.
type dollarParser struct{}

// Trigger implements parser.InlineParser.
func (dollarParser) Trigger() []byte { return []byte{'$'} }

// delimiter is the run of dollars that opens a span and closes it.
type delimiter int

const (
	// single is "$", around inline maths.
	single delimiter = 1
	// double is "$$", around display maths.
	double delimiter = 2
)

// Parse implements parser.InlineParser. It returns nil, leaving the
// reader where it was, when the dollar opens no maths, so goldmark keeps
// it as text and offers the next dollar on.
func (dollarParser) Parse(_ ast.Node, block text.Reader, _ parser.Context) ast.Node { //nolint:ireturn // goldmark's parser.InlineParser fixes this signature
	line, _ := block.PeekLine()
	if len(line) < 2 || line[0] != '$' {
		return nil
	}
	d := single
	if line[1] == '$' {
		d = double
	} else if r, _ := utf8.DecodeRune(line[1:]); unicode.IsSpace(r) {
		return nil
	}
	savedLine, savedPosition := block.Position()
	tex, ok := scan(block, d)
	if !ok || strings.TrimFunc(tex, unicode.IsSpace) == "" {
		block.SetPosition(savedLine, savedPosition)
		return nil
	}
	return newInline(tex, d == double)
}

// span is what scan knows of the maths it has read so far.
type span struct {
	open delimiter
	// content counts the characters read since the opener.
	content int
	// escaped is whether the last character read was an unescaped
	// backslash, which escapes the next.
	escaped bool
	// spaceBefore is whether the last character read was an unescaped
	// space, tab or line break, after which "$" cannot close inline
	// maths.
	spaceBefore bool
}

// step is what a character does to a span.
type step int

const (
	// next reads the character into the span.
	next step = iota
	// closed ends the span at the character, which begins its closer.
	closed
	// refused leaves the span unopened: its opener stays text.
	refused
)

// read reads raw[i] into the span and says what follows.
func (s *span) read(raw []byte, i int) step {
	c := raw[i]
	switch {
	case s.escaped:
		s.escaped = false
		s.spaceBefore = false
	case c == '\\':
		s.escaped = true
	case c == '$' && s.open == double:
		if byteAt(raw, i+1) == '$' {
			if s.content == 0 {
				return refused
			}
			return closed
		}
	case c == '$':
		// The first unescaped "$" ends inline maths, or, after a space
		// or before a digit, leaves its opener as text.
		if following := byteAt(raw, i+1); s.spaceBefore || '0' <= following && following <= '9' {
			return refused
		}
		return closed
	default:
		s.spaceBefore = isSpaceByte(c)
	}
	s.content++
	return next
}

// byteAt returns raw[i], or 0 past the end of raw.
func byteAt(raw []byte, i int) byte {
	if i < len(raw) {
		return raw[i]
	}
	return 0
}

// isSpaceByte reports whether c is a space, a tab or a line break.
func isSpaceByte(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

// scan reads from the opener at the reader's position to its closer. On
// success it returns the TeX between them, its lines joined as written,
// and leaves the reader just past the closer.
func scan(block text.Reader, open delimiter) (string, bool) {
	source := block.Source()
	s := span{open: open}
	var tex []byte
	for start := int(open); ; start = 0 {
		line, segment := block.PeekLine()
		if line == nil {
			return "", false
		}
		raw := source[segment.Start:segment.Stop]
		for i := start; i < len(raw); i++ {
			switch s.read(raw, i) {
			case next:
			case closed:
				tex = append(tex, raw[start:i]...)
				block.Advance(segment.Padding + i + int(open))
				return string(tex), true
			case refused:
				return "", false
			}
		}
		// Each line but a paragraph's last ends with its line break.
		tex = append(tex, raw[start:]...)
		block.AdvanceLine()
	}
}
