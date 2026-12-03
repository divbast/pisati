// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render

import (
	"time"
	"unicode"
)

// The bounds on a post that rendering applies, declared here so that the
// renderer and the post core read one constant each.
const (
	// MaxTextBytes is the most bytes of UTF-8 a post's text has.
	MaxTextBytes = 262_144
	// MaxSlugRunes is the most characters a slug, or a heading's ID, has.
	MaxSlugRunes = 80
	// MaxTags is the most tags a post records.
	MaxTags = 100
	// MaxTagRunes is the most characters a tag has.
	MaxTagRunes = 100
	// SummaryRunes is the most characters of a post's summary.
	SummaryRunes = 200
	// DisplayTitleRunes is the most characters of the title shown for a
	// post that has none of its own.
	DisplayTitleRunes = 80
	// HighlightBudget is the time highlighting a post's code is given in
	// one render, its excerpt's included. It is read before each block
	// and between tokens; once it is spent, each block still to come is
	// written plain.
	HighlightBudget = time.Second
	// HighlightMatchLimit bounds one try of a lexer's rule. It is
	// chroma's own global, chroma.MatchTimeout, which chroma reads when a
	// lexer's rules compile, so New sets it once, before any lexer
	// compiles. One token is found by trying the lexer's rules in turn,
	// so a render's highlighting takes at most HighlightBudget plus the
	// lexer's number of rules times this limit.
	HighlightMatchLimit = 250 * time.Millisecond
)

// BreaksLine reports whether r is a control character, a line or
// paragraph separator, or a bidi embedding, override or isolate (U+202A
// to U+202E, U+2066 to U+2069): what one line of plain text, such as a
// title, never holds. An unclosed override would reorder the text shown
// after it, in a page title or a sentence that quotes it. The zero-width
// joiner and non-joiner and the two direction marks are not among them:
// they change no text but their own, and scripts such as Persian need
// them.
func BreaksLine(r rune) bool {
	return unicode.IsControl(r) || r == '\u2028' || r == '\u2029' ||
		(r >= '\u202A' && r <= '\u202E') || (r >= '\u2066' && r <= '\u2069')
}
