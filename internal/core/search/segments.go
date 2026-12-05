// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package search

import "strings"

// Mark is whether a part of a snippet matched the query. The zero Mark
// is Plain.
type Mark uint8

// The marks a part of a snippet has.
const (
	// Plain is text around the matches.
	Plain Mark = iota
	// Matched is text that matched a term.
	Matched
)

// Segment is one part of a snippet: text that holds no mark, which a
// page escapes as it does any text.
type Segment struct {
	Text   string
	Marked Mark
}

// Segments splits snippet, the text FTS5's snippet() gave with MarkOpen
// and MarkClose around each match, into its parts, in order. A MarkOpen
// pairs with the first MarkClose after it; a mark with no partner, or a
// MarkOpen inside a pair, is dropped. No segment is empty or holds a
// mark, and no two neighbours have the same Mark, so the texts joined
// are snippet with its marks removed. It returns nil for a snippet with
// no text.
func Segments(snippet string) []Segment {
	lastClose := strings.LastIndex(snippet, MarkClose)
	var segments []Segment
	var b strings.Builder
	mark := Plain
	flush := func() {
		if b.Len() == 0 {
			return
		}
		if n := len(segments); n > 0 && segments[n-1].Marked == mark {
			segments[n-1].Text += b.String()
		} else {
			segments = append(segments, Segment{Text: b.String(), Marked: mark})
		}
		b.Reset()
	}
	for i := range len(snippet) {
		switch c := snippet[i]; c {
		case MarkOpen[0]:
			// An open mark counts only outside a pair, and only with a
			// close mark after it.
			if mark == Plain && i < lastClose {
				flush()
				mark = Matched
			}
		case MarkClose[0]:
			if mark == Matched {
				flush()
				mark = Plain
			}
		default:
			b.WriteByte(c)
		}
	}
	flush()
	return segments
}
