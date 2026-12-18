// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package admin

import "unicode"

// TextRune reports whether r is a character the panel keeps of text
// another person wrote, a Reason or a fediverse report's comment: a
// letter, a mark, a number, punctuation, a symbol or a space separator,
// or the zero width non-joiner or joiner an emoji is made of. Anything
// else is refused: control characters, line breaks among them; the line
// and paragraph separators; format characters, such as the marks that
// change the order text is shown in; private-use characters; and code
// points Unicode has not assigned.
func TextRune(r rune) bool {
	return unicode.In(r, unicode.L, unicode.M, unicode.N, unicode.P, unicode.S, unicode.Zs) || r == '\u200c' || r == '\u200d'
}
