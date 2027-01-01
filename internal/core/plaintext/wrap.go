// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package plaintext

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/width"
)

// ellipsis ends text that Clip cut: one character, one column wide.
const ellipsis = "…"

// The characters a cluster is built around, beyond the combining marks.
const (
	// zwj, the zero-width joiner, joins the character after it to the
	// one before, as in an emoji sequence.
	zwj = '\u200D'
	// modifierFirst and modifierLast bound the emoji skin tone
	// modifiers, which change the emoji before them.
	modifierFirst = '\U0001F3FB'
	modifierLast  = '\U0001F3FF'
	// emojiStyle, variation selector 16, asks for the character before
	// it drawn as an emoji: two columns wide.
	emojiStyle = '\uFE0F'
	// regionalFirst and regionalLast bound the regional indicators, two
	// of which show as one flag.
	regionalFirst = '\U0001F1E6'
	regionalLast  = '\U0001F1FF'
)

// Columns returns how many columns a terminal gives s: two for each wide
// or fullwidth character, such as Japanese, none for a combining mark, a
// joiner or another invisible format character, and one for each other
// character. An emoji sequence joined by zero-width joiners, and a flag,
// count as the first character of it, and a character asked for as an
// emoji, with variation selector 16, as two. A space stays one: it is
// what lines are joined with, and the width of two texts joined by one
// is then the sum of theirs, whatever the second begins with.
func Columns(s string) int {
	cols := 0
	for i := 0; i < len(s); {
		n, c := cluster(s[i:])
		cols += c
		i += n
	}
	return cols
}

// Clip returns s when it has at most most characters and is at most
// most columns wide. Otherwise it returns the longest start of s that,
// with … after it, is within both, without the spaces at its end and
// with the …. It never parts a character from the marks and joiners
// that go with it. For most of zero or less it returns "".
func Clip(s string, most int) string {
	if most <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= most && Columns(s) <= most {
		return s
	}
	room := most - utf8.RuneCountInString(ellipsis)
	end, chars, cols := 0, 0, 0
	for end < len(s) {
		n, c := cluster(s[end:])
		k := utf8.RuneCountInString(s[end : end+n])
		if chars+k > room || cols+c > room {
			break
		}
		end, chars, cols = end+n, chars+k, cols+c
	}
	return strings.TrimRightFunc(s[:end], unicode.IsSpace) + ellipsis
}

// cluster returns the length in bytes of the character s starts with,
// with the combining marks, joiners and modifiers that go with it, and
// the columns it takes. s is not empty.
func cluster(s string) (n, cols int) {
	r, n := utf8.DecodeRuneInString(s)
	cols = runeColumns(r)
	regional := isRegional(r)
	joined := r == zwj
	for n < len(s) {
		next, size := utf8.DecodeRuneInString(s[n:])
		switch {
		case extends(next):
			joined = next == zwj
			if next == emojiStyle && cols > 0 && r != ' ' {
				cols = 2
			}
		case joined:
			joined = false
		case regional && isRegional(next):
			regional = false
		default:
			return n, cols
		}
		n += size
	}
	return n, cols
}

// runeColumns returns the columns r takes on its own.
func runeColumns(r rune) int {
	switch {
	case extends(r) || unicode.IsControl(r):
		return 0
	case isRegional(r):
		return 2
	}
	switch width.LookupRune(r).Kind() {
	case width.EastAsianWide, width.EastAsianFullwidth:
		return 2
	case width.Neutral, width.EastAsianAmbiguous, width.EastAsianNarrow, width.EastAsianHalfwidth:
	}
	return 1
}

// extends reports whether r belongs to the character before it: a
// combining mark, a variation selector among them, a format character
// such as a joiner, a direction mark or a tag, or a skin tone modifier.
func extends(r rune) bool {
	return unicode.In(r, unicode.Mn, unicode.Me, unicode.Mc, unicode.Cf) || (r >= modifierFirst && r <= modifierLast)
}

// isRegional reports whether r is a regional indicator.
func isRegional(r rune) bool {
	return r >= regionalFirst && r <= regionalLast
}

// joint is how a word joins the word before it.
type joint uint8

// The joints.
const (
	// jointSpace is a space, where the line may break.
	jointSpace joint = iota
	// jointKept is a space where the line breaks only when the two
	// words do not fit on a line together, as before a link's number.
	jointKept
	// jointLine is a line break: the word holds no text.
	jointLine
)

// word is text with no space in it, and how it joins the word before.
type word struct {
	text  string
	joint joint
}

// piece is a part of a line that is never broken: a word, or a part of
// one between two places a line may break inside a word.
type piece struct {
	text string
	cols int
	// kept: the piece follows the one before after a kept space.
	kept bool
}

// unit is pieces that start a new line together when they do not fit
// on the current one, or a line break.
type unit struct {
	pieces []piece
	// space: the unit follows the text before it after a space.
	space bool
	// brk: the unit is a line break.
	brk bool
}

// columns returns the columns a takes on a line, with its kept spaces.
func (a unit) columns() int {
	cols := 0
	for _, p := range a.pieces {
		cols += p.cols
		if p.kept {
			cols++
		}
	}
	return cols
}

// units returns ws as the units a line is filled with: each word, split
// before and after each wide character, so that text with no spaces,
// such as Japanese, breaks between its characters, with each word after
// a kept space put in the unit before it.
func units(ws []word) []unit {
	var as []unit
	for _, w := range ws {
		if w.joint == jointLine {
			as = append(as, unit{brk: true})
			continue
		}
		for i, s := range parts(w.text) {
			p := piece{text: s, cols: Columns(s)}
			switch {
			case i > 0:
				as = append(as, unit{pieces: []piece{p}})
			case w.joint == jointKept && len(as) > 0 && !as[len(as)-1].brk:
				p.kept = true
				as[len(as)-1].pieces = append(as[len(as)-1].pieces, p)
			default:
				as = append(as, unit{pieces: []piece{p}, space: true})
			}
		}
	}
	return as
}

// parts returns s split before and after each wide character that is no
// symbol: a line may break there with no space. Emoji, which are wide
// symbols, stay with the text around them.
func parts(s string) []string {
	var ps []string
	start, prev := 0, false
	for i := 0; i < len(s); {
		n, c := cluster(s[i:])
		r, _ := utf8.DecodeRuneInString(s[i:])
		breaks := c == 2 && !unicode.Is(unicode.So, r)
		if i > start && (breaks || prev) {
			ps = append(ps, s[start:i])
			start = i
		}
		prev = breaks
		i += n
	}
	return append(ps, s[start:])
}

// filler fills lines of at most a width of columns.
type filler struct {
	width int
	lines []string
	line  strings.Builder
	cols  int
	empty bool
}

// wrap returns the words ws filled into lines of at most w columns. A
// unit wider than a line has a line of its own; one of several pieces is
// first split into them. Line breaks at the start and the end go.
func wrap(ws []word, w int) []string {
	f := filler{width: w, empty: true}
	for _, a := range units(ws) {
		if a.brk {
			f.end()
			continue
		}
		f.place(a)
	}
	if !f.empty {
		f.end()
	}
	return trimBlank(f.lines)
}

// end ends the current line.
func (f *filler) end() {
	f.lines = append(f.lines, f.line.String())
	f.line.Reset()
	f.cols, f.empty = 0, true
}

// place puts a on the current line, or on a new one when it does not
// fit.
func (f *filler) place(a unit) {
	need := a.columns()
	sep := 0
	if a.space && !f.empty {
		sep = 1
	}
	if !f.empty && f.cols+sep+need > f.width {
		f.end()
		sep = 0
	}
	if f.empty && need > f.width && len(a.pieces) > 1 {
		for _, p := range a.pieces {
			p.kept = false
			f.place(unit{pieces: []piece{p}, space: true})
		}
		return
	}
	f.line.WriteString(strings.Repeat(" ", sep))
	for _, p := range a.pieces {
		if p.kept {
			f.line.WriteByte(' ')
		}
		f.line.WriteString(p.text)
	}
	f.cols += sep + need
	f.empty = false
}

// trimBlank returns lines without the empty lines at its start and end.
func trimBlank(lines []string) []string {
	for len(lines) > 0 && lines[0] == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}
