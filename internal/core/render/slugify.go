// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// Slugify returns s as the part of an address that names it, of at most
// maxRunes characters: s in Unicode's NFKC form, in lower case, and in NFKC
// again; its letters, marks and decimal digits kept, and each run of
// anything else (spaces, punctuation, symbols, emoji, format characters
// such as bidi controls and the zero-width joiners, the characters
// Unicode lets a reader ignore, such as variation selectors, the
// combining grapheme joiner and the Hangul fillers, and bytes that are
// not UTF-8) one hyphen; with no hyphen at either end. When that is longer than
// maxRunes, it is cut at the last hyphen that leaves at most maxRunes
// characters, or, with none, after the most characters that end where
// NFKC would not join them to the next. It returns "" when nothing is
// left. Slugify of its own result returns it unchanged.
func Slugify(s string, maxRunes int) string {
	t := clean(s)
	if utf8.RuneCountInString(t) <= maxRunes {
		return t
	}
	return cut(t, maxRunes)
}

// clean normalises s and turns each run of what a slug never holds into
// one hyphen, with none at either end.
func clean(s string) string {
	// A byte that is not UTF-8 would keep NFKC from reading the
	// character after it, so it is replaced first.
	t := strings.ToValidUTF8(s, "\uFFFD")
	t = norm.NFKC.String(strings.ToLower(norm.NFKC.String(t)))
	var b strings.Builder
	b.Grow(len(t))
	gap := false
	for _, r := range t {
		if !kept(r) {
			gap = true
			continue
		}
		if gap && b.Len() > 0 {
			b.WriteByte('-')
		}
		gap = false
		b.WriteRune(r)
	}
	return b.String()
}

// kept reports whether a slug keeps r: a letter, a mark or a decimal
// digit that is not one a reader may ignore, which would leave two slugs
// that look alike apart.
func kept(r rune) bool {
	if unicode.In(r, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector) || r == cgj {
		return false
	}
	return unicode.IsLetter(r) || unicode.IsMark(r) || unicode.Is(unicode.Nd, r)
}

// cgj is the combining grapheme joiner, a mark that joins nothing a
// reader sees.
const cgj = '\u034F'

// cut returns the longest start of the clean slug t, of at most maxRunes
// characters, that ends just before a hyphen, or with no hyphen in reach,
// at a boundary of NFKC's: there, the start's form is its own, so cleaning
// it again changes nothing.
func cut(t string, maxRunes int) string {
	var it norm.Iter
	it.InitString(norm.NFKC, t)
	end, n := 0, 0
	for !it.Done() {
		it.Next()
		next := it.Pos()
		k := utf8.RuneCountInString(t[end:next])
		if n+k > maxRunes {
			break
		}
		n += k
		end = next
	}
	// t never starts with a hyphen, so a hyphen found is past its start.
	if end < len(t) && t[end] != '-' {
		if i := strings.LastIndexByte(t[:end], '-'); i > 0 {
			return t[:i]
		}
	}
	return t[:end]
}

// TagKey returns the key two spellings of a tag share when they are the
// same tag: s without a leading #, in NFKC form, then case-folded, so
// that #Straße, Strasse and STRASSE share one; and without its zero width
// non-joiners, which some write and some leave out. Cherokee letters fold to
// their capitals, as Unicode's CaseFolding.txt gives them, so the key of
// a key is that key.
func TagKey(s string) string {
	s = strings.ReplaceAll(strings.TrimPrefix(s, "#"), string(nonJoiner), "")
	return strings.Map(cherokeeCapital, cases.Fold().String(norm.NFKC.String(s)))
}

// cherokeeCapital returns r's Cherokee capital when r is a small Cherokee
// letter, and r otherwise. x/text's folding maps the capitals, which
// CaseFolding.txt leaves as they are, to the small letters instead, and
// the small letters back, so folding a key again would change it.
func cherokeeCapital(r rune) rune {
	switch {
	case r >= cherokeeSmallA && r <= cherokeeSmallMV:
		return r - cherokeeSmallA + cherokeeCapitalA
	case r >= cherokeeSmallYe && r <= cherokeeSmallMv:
		return r - cherokeeSmallYe + cherokeeCapitalYe
	}
	return r
}

// The ranges of Cherokee small letters and the capitals they fold to.
const (
	// cherokeeSmallA to cherokeeSmallMV, U+AB70 to U+ABBF, fold to
	// U+13A0 to U+13EF.
	cherokeeSmallA   = '\uAB70'
	cherokeeSmallMV  = '\uABBF'
	cherokeeCapitalA = '\u13A0'
	// cherokeeSmallYe to cherokeeSmallMv, U+13F8 to U+13FD, fold to
	// U+13F0 to U+13F5.
	cherokeeSmallYe   = '\u13F8'
	cherokeeSmallMv   = '\u13FD'
	cherokeeCapitalYe = '\u13F0'
)
