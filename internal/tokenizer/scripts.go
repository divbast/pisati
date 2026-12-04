// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package tokenizer

import "unicode"

const (
	// tatweel lengthens a line of Arabic text and means nothing.
	tatweel = 'ـ'
	// The first and last of the Arabic vowel points ignored.
	arabicPointsFirst = 'ً'
	arabicPointsLast  = 'ْ'
	// The first and last of the Hebrew points ignored.
	hebrewPointsFirst = 'ְ'
	hebrewPointsLast  = 'ׇ'
)

// script is the script of the letter a mark belongs to, as far as the
// marks ignored depend on it.
type script uint8

const (
	// otherScript keeps every mark: in Cyrillic й and и are different
	// letters, and in the Indic scripts the marks are the vowels.
	otherScript script = iota
	// latinOrGreek drops every combining mark.
	latinOrGreek
	// arabic drops the vowel points and the tatweel.
	arabic
	// hebrew drops the points.
	hebrew
)

// IgnoredMarks returns the names of the scripts some of whose marks the
// tokenizer ignores: every combining mark of Latin and Greek; the vowel
// points U+064B–U+0652 and the tatweel U+0640 of Arabic; and the points
// U+05B0–U+05C7 of Hebrew. The slice is the caller's own.
func IgnoredMarks() []string {
	return []string{"Latin", "Greek", "Arabic", "Hebrew"}
}

// scriptOf returns the script whose marks r takes, as a base letter.
func scriptOf(r rune) script {
	switch {
	case unicode.In(r, unicode.Latin, unicode.Greek):
		return latinOrGreek
	case unicode.Is(unicode.Arabic, r):
		return arabic
	case unicode.Is(unicode.Hebrew, r):
		return hebrew
	default:
		return otherScript
	}
}

// isMark reports whether r takes its script from the base before it: a
// combining mark, or the tatweel.
func isMark(r rune) bool {
	return r == tatweel || unicode.Is(unicode.M, r)
}

// ignored reports whether the mark r, after a base of script s, is
// dropped.
func ignored(s script, r rune) bool {
	switch s {
	case latinOrGreek:
		return r != tatweel
	case arabic:
		return r == tatweel || (r >= arabicPointsFirst && r <= arabicPointsLast)
	case hebrew:
		return r >= hebrewPointsFirst && r <= hebrewPointsLast
	case otherScript:
		return false
	default:
		panic("tokenizer: a script with no rule for its marks")
	}
}

// isCJK reports whether r is cut into single characters and pairs.
func isCJK(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
}

// isWord reports whether r is part of a word outside CJK.
func isWord(r rune) bool {
	return unicode.In(r, unicode.L, unicode.M, unicode.Nd)
}
