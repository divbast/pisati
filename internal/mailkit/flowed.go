// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mailkit

import "strings"

// FlowedWidth is the width, in characters, EncodeFlowed is meant to
// wrap at: short enough that a reader without format=flowed sees lines
// under the 78 characters RFC 5322 section 2.1.1 recommends.
const FlowedWidth = 72

// sigMark is the signature separator, which RFC 3676 section 4.3 says is
// never flowed.
const sigMark = "-- "

// EncodeFlowed lays text out as RFC 3676 format=flowed with DelSp=No,
// for a part sent as text/plain; format=flowed; delsp=no. Lines end in
// LF, in text and in the result.
//
// Each line of text is soft-broken at spaces into pieces of at most
// width characters, counted as runes and including any quote marks,
// stuffing space and the trailing space that marks a soft break. A word
// that does not fit stands alone, unbroken, and a text with no spaces,
// such as Chinese or Japanese, is never broken. A width below 1 puts
// each word on a line of its own.
//
// A line starting with ">" is quoted: its run of ">" is its quote depth,
// which every piece keeps (RFC 3676 section 4.5), along with the one
// space that followed the run, if there was one. A piece is
// space-stuffed when it would otherwise start with a space, with ">" or,
// unquoted, with "From ". Spaces at the end of a line are dropped, as
// they would make it flowed, except in the signature separator "-- ",
// which is kept as it is and never flowed.
//
// For every text with no CR and no line ending in a space,
// DecodeFlowed(EncodeFlowed(text, width)) is text.
func EncodeFlowed(text string, width int) string {
	var b strings.Builder
	b.Grow(len(text))
	for i, line := range strings.Split(text, "\n") {
		if i > 0 {
			b.WriteByte('\n')
		}
		encodeLine(&b, line, width)
	}
	return b.String()
}

// encodeLine writes one line of text, soft-broken, to b.
func encodeLine(b *strings.Builder, line string, width int) {
	depth := len(line) - len(strings.TrimLeft(line, ">"))
	quote := line[:depth]
	content := line[depth:]
	// A quoted line written "> text" keeps its space as the stuffing of
	// every piece, so each piece reads "> " the way the line did.
	spaced := depth > 0 && strings.HasPrefix(content, " ")
	if spaced {
		content = content[1:]
	}
	if content == sigMark {
		b.WriteString(line)
		return
	}
	content = strings.TrimRight(content, " ")
	if content == "" {
		b.WriteString(quote)
		return
	}
	for content != "" {
		stuff := spaced || needsStuffing(content, depth)
		lead := depth
		if stuff {
			lead++
		}
		n := breakAt(content, width-lead)
		b.WriteString(quote)
		if stuff {
			b.WriteByte(' ')
		}
		b.WriteString(content[:n])
		if n < len(content) {
			b.WriteByte('\n')
		}
		content = content[n:]
	}
}

// needsStuffing reports whether a piece must be space-stuffed so that a
// reader neither takes its first space as stuffing, its ">" as a quote,
// nor, at depth 0, its "From " as the start of a new message in an mbox
// file.
func needsStuffing(piece string, depth int) bool {
	return strings.HasPrefix(piece, " ") || strings.HasPrefix(piece, ">") ||
		(depth == 0 && strings.HasPrefix(piece, "From "))
}

// breakAt gives the length in bytes of the next piece of content: the
// longest prefix that ends in a space and fits in room runes, or else the
// shortest that ends in a space, or else all of content. It never ends a
// piece that is not the last as "-- ", which a reader would take for the
// signature separator. It reads content only up to the first space
// past room runes, so that laying out a line is linear in its length.
func breakAt(content string, room int) int {
	if fits(content, room) {
		return len(content)
	}
	best, runes := 0, 0
	for i, r := range content {
		runes++
		if r != ' ' || i+1 == len(content) || content[:i+1] == sigMark {
			continue
		}
		if runes > room {
			if best == 0 {
				return i + 1
			}
			return best
		}
		best = i + 1
	}
	if best == 0 {
		return len(content)
	}
	return best
}

// fits reports whether content is at most room runes long, reading at
// most room+1 of them.
func fits(content string, room int) bool {
	if len(content) <= room {
		return true
	}
	n := 0
	for range content {
		n++
		if n > room {
			return false
		}
	}
	return true
}

// DecodeFlowed reads RFC 3676 format=flowed text with DelSp=No back into
// lines. Lines end in LF, in text and in the result.
//
// A line's run of ">" is its quote depth, and one space after it is
// stuffing, which is removed. A line whose content ends in a space is
// flowed and joins the next line of the same depth; at a change of depth
// it ends as it is. "-- " is never flowed, and a flowed line before it
// ends there. A quoted line is written with its quote marks, and with
// the stuffing space of its first piece when that piece had one, so that
// it reads "> text" when it was sent so.
func DecodeFlowed(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	open, openDepth, first := false, 0, true
	for line := range strings.SplitSeq(text, "\n") {
		depth := len(line) - len(strings.TrimLeft(line, ">"))
		content := line[depth:]
		stuffed := strings.HasPrefix(content, " ")
		if stuffed {
			content = content[1:]
		}
		if open && (depth != openDepth || content == sigMark) {
			open = false
		}
		if !open {
			if !first {
				b.WriteByte('\n')
			}
			first = false
			b.WriteString(line[:depth])
			if depth > 0 && stuffed {
				b.WriteByte(' ')
			}
		}
		b.WriteString(content)
		open, openDepth = content != sigMark && strings.HasSuffix(content, " "), depth
	}
	return b.String()
}
