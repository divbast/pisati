// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package tokenizer

import "unicode"

const (
	// tatweel lengthens a line of Arabic text and means nothing: it is
	// dropped wherever it is.
	tatweel = '\u0640'
	// The first and last of the Arabic vowel points ignored.
	arabicPointsFirst = '\u064b'
	arabicPointsLast  = '\u0652'
	// The first and last of the Hebrew points ignored.
	hebrewPointsFirst = '\u05b0'
	hebrewPointsLast  = '\u05c7'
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
	// arabic drops the vowel points.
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

// ignored reports whether the mark r, after a base of script s, is
// dropped.
func ignored(s script, r rune) bool {
	switch s {
	case latinOrGreek:
		return true
	case arabic:
		return r >= arabicPointsFirst && r <= arabicPointsLast
	case hebrew:
		return r >= hebrewPointsFirst && r <= hebrewPointsLast
	case otherScript:
		return false
	default:
		panic("tokenizer: a script with no rule for its marks")
	}
}

// hangulFiller reports whether r is one of the Hangul fillers, which
// stand for an empty part of a syllable and are letters to Unicode, but
// mean nothing alone: the choseong and jungseong fillers U+115F and
// U+1160, and the Hangul filler U+3164 and its half-width form U+FFA0,
// which NFKC folds to U+1160.
func hangulFiller(r rune) bool {
	switch r {
	case '\u115f', '\u1160', '\u3164', '\uffa0':
		return true
	}
	return false
}

// isCJK reports whether r is cut into single characters and pairs.
func isCJK(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
}
