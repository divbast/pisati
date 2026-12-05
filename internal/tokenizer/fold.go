// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package tokenizer

import (
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// folder folds text, a stretch of valid UTF-8 at a time, and hands each
// folded rune to a cutter with the byte offsets of the original
// characters it came from.
type folder struct {
	caser cases.Caser
	cut   *cutter
	// base is the script of the last base letter, which decides the
	// marks after it that are dropped.
	base script
	// seg holds the folded output of one original segment.
	seg []byte
}

// text folds and cuts all of text. Invalid UTF-8 ends a token and is
// skipped.
func (f *folder) text(text string) error {
	for start := 0; start < len(text); {
		end := validPrefix(text, start)
		if end > start {
			if err := f.valid(text[start:end], start); err != nil {
				return err
			}
		}
		if err := f.cut.boundary(); err != nil {
			return err
		}
		// The byte at end, if any, is not UTF-8.
		start = end + 1
	}
	return nil
}

// validPrefix returns where the valid UTF-8 that text holds from start
// ends.
func validPrefix(text string, start int) int {
	for i := start; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		if r == utf8.RuneError && size == 1 {
			return i
		}
		i += size
	}
	return len(text)
}

// valid folds s, which is valid UTF-8 found at offset at of the text.
// Each segment NFKC yields gets the offsets of the original characters it
// came from: a character that decomposes to several segments, as ﬃ and
// U+FDFA do, gives all of them its own offsets.
func (f *folder) valid(s string, at int) error {
	f.base = otherScript
	var it norm.Iter
	it.InitString(norm.NFKC, s)
	pending := f.seg[:0]
	from := 0
	for !it.Done() {
		pending = append(pending, it.Next()...)
		to := it.Pos()
		if to == from {
			continue
		}
		if err := f.segment(pending, at+from, at+to); err != nil {
			return err
		}
		pending = pending[:0]
		from = to
	}
	f.seg = pending
	return nil
}

// segment folds the NFKC form of the original bytes [start, end): case
// folding, NFKC again, then the removal of the ignored marks.
func (f *folder) segment(nfkc []byte, start, end int) error {
	if len(nfkc) == 1 && nfkc[0] < utf8.RuneSelf {
		r := rune(nfkc[0])
		if 'A' <= r && r <= 'Z' {
			r += 'a' - 'A'
		}
		return f.rune(r, start, end)
	}
	for _, r := range norm.NFKC.String(f.caser.String(string(nfkc))) {
		// Unicode's case folding maps Cherokee to its capitals, but
		// cases.Fold swaps its two cases, which would make the same word
		// two tokens. The capital is what Unicode folds to.
		if unicode.Is(unicode.Cherokee, r) {
			r = unicode.ToUpper(r)
		}
		if err := f.rune(r, start, end); err != nil {
			return err
		}
	}
	return nil
}

// rune drops r if it is a tatweel, a variation selector, a Hangul filler
// or an ignored mark, takes the marks off a Latin or Greek letter, and
// hands what is left to the cutter.
func (f *folder) rune(r rune, start, end int) error {
	if r == tatweel || unicode.Is(unicode.Variation_Selector, r) || hangulFiller(r) {
		f.cut.dropped(end)
		return nil
	}
	if unicode.Is(unicode.M, r) {
		if ignored(f.base, r) {
			f.cut.dropped(end)
			return nil
		}
		return f.cut.rune(r, start, end)
	}
	f.base = scriptOf(r)
	if f.base != latinOrGreek || r < utf8.RuneSelf {
		return f.cut.rune(r, start, end)
	}
	for _, d := range norm.NFD.String(string(r)) {
		if unicode.Is(unicode.M, d) {
			continue
		}
		if err := f.cut.rune(d, start, end); err != nil {
			return err
		}
	}
	return nil
}
