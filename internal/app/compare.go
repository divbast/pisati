// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/sergi/go-diff/diffmatchpatch"
)

// DiffKind is what a comparison found of a paragraph or a part of one.
// The zero DiffKind is DiffSame.
type DiffKind uint8

// The kinds.
const (
	// DiffSame is in both texts.
	DiffSame DiffKind = iota
	// DiffChanged is a paragraph of the old text whose words changed in
	// the new one; its parts say which. No part is DiffChanged.
	DiffChanged
	// DiffAdded is in the new text alone.
	DiffAdded
	// DiffRemoved is in the old text alone.
	DiffRemoved
)

// Comparison is how a new text differs from an old one, paragraph by
// paragraph, in the order a reader meets them.
type Comparison struct {
	Paragraphs []ParagraphDiff

	// same is whether the two texts are the same, byte for byte.
	same bool
}

// ParagraphDiff is a paragraph of a Comparison: DiffSame, DiffAdded or
// DiffRemoved whole, with one part of that kind, or DiffChanged, with
// parts that are DiffSame, DiffAdded or DiffRemoved. The old paragraph
// is its parts but the added ones, and the new paragraph its parts but
// the removed ones.
type ParagraphDiff struct {
	Kind  DiffKind
	Parts []DiffPart
}

// DiffPart is a run of a paragraph's text, and what the comparison found
// of it.
type DiffPart struct {
	Kind DiffKind
	Text string
}

// Same reports whether the two texts are the same.
func (c Comparison) Same() bool { return c.same }

// SpacingOnly reports whether c found the texts to differ in nothing but
// what splits their paragraphs: blank lines, and how lines end.
func (c Comparison) SpacingOnly() bool {
	return !c.same && !slices.ContainsFunc(c.Paragraphs, func(p ParagraphDiff) bool { return p.Kind != DiffSame })
}

// CompareBudget is how long a comparison may take, all of it: go-diff's
// own default DiffTimeout. Its worst case ends with a coarser comparison,
// never a stuck request.
const CompareBudget = time.Second

// Compare returns how now differs from old. Each text is split into
// paragraphs at its blank lines, and the paragraphs are compared whole;
// then each changed paragraph, a removed one paired in order with an
// added one, is compared word by word, each run of spaces a word too,
// and each character of a script written without spaces, such as
// Japanese, a word of its own. The comparison is cleaned up as go-diff's
// DiffCleanupSemantic does, so that it reads as a person would mark it.
//
// One deadline, CompareBudget after clock first reads, covers the whole
// comparison, the paragraphs' and each paragraph's words alike; with no
// time left to compare the paragraphs, every one is shown whole. A
// paragraph not compared word by word when it passes is
// shown whole, removed, and its pair whole, added; so is any whose
// comparison cannot be read back. However coarse, the old text's
// paragraphs are always the comparison's parts but the added ones, and
// the new text's its parts but the removed ones.
func Compare(old, now string, clock func() time.Time) Comparison {
	c := comparer{clock: clock, deadline: clock().Add(CompareBudget), dmp: diffmatchpatch.New()}
	c.out.same = old == now
	olds, nows := paragraphs(old), paragraphs(now)
	// The paragraphs are compared first, with the time left to the
	// deadline once they are split: none left, and every one is whole.
	left := c.deadline.Sub(c.clock())
	if left <= 0 {
		c.flush(olds, nows)
		return c.out
	}
	diffs, ok := c.diff(olds, nows, left, rawDiff)
	if !ok {
		c.flush(olds, nows)
		return c.out
	}
	var removed, added []string
	for _, d := range diffs {
		switch d.op {
		case diffmatchpatch.DiffEqual:
			c.flush(removed, added)
			removed, added = nil, nil
			for _, p := range d.units {
				c.whole(DiffSame, p)
			}
		case diffmatchpatch.DiffDelete:
			removed = append(removed, d.units...)
		case diffmatchpatch.DiffInsert:
			added = append(added, d.units...)
		}
	}
	c.flush(removed, added)
	return c.out
}

// comparer is a comparison under way: its clock and deadline, go-diff,
// and the paragraphs compared so far.
type comparer struct {
	clock    func() time.Time
	deadline time.Time
	dmp      *diffmatchpatch.DiffMatchPatch
	out      Comparison
}

// whole adds p to the comparison as a paragraph of kind k, whole.
func (c *comparer) whole(k DiffKind, p string) {
	c.out.Paragraphs = append(c.out.Paragraphs, ParagraphDiff{Kind: k, Parts: []DiffPart{{Kind: k, Text: p}}})
}

// flush adds a run of removed paragraphs and the run of added ones that
// replaced them: each removed one paired, in order, with an added one,
// compared word by word while the deadline has not passed, and shown
// whole after it; then the removed and the added left unpaired, whole.
func (c *comparer) flush(removed, added []string) {
	n := min(len(removed), len(added))
	for i := range n {
		if !c.words(removed[i], added[i]) {
			c.whole(DiffRemoved, removed[i])
			c.whole(DiffAdded, added[i])
		}
	}
	for _, p := range removed[n:] {
		c.whole(DiffRemoved, p)
	}
	for _, p := range added[n:] {
		c.whole(DiffAdded, p)
	}
}

// words adds the comparison of the paragraph old with now, word by word,
// and reports whether it did: not when the deadline has passed.
func (c *comparer) words(old, now string) bool {
	left := c.deadline.Sub(c.clock())
	if left <= 0 {
		return false
	}
	diffs, ok := c.diff(wordsOf(old), wordsOf(now), left, semanticDiff)
	if !ok {
		return false
	}
	p := ParagraphDiff{Kind: DiffChanged}
	for _, d := range diffs {
		k := DiffSame
		switch d.op {
		case diffmatchpatch.DiffDelete:
			k = DiffRemoved
		case diffmatchpatch.DiffInsert:
			k = DiffAdded
		case diffmatchpatch.DiffEqual:
		}
		p.Parts = append(p.Parts, DiffPart{Kind: k, Text: strings.Join(d.units, "")})
	}
	c.out.Paragraphs = append(c.out.Paragraphs, p)
	return true
}

// unitDiff is a run of units go-diff found in one text or both.
type unitDiff struct {
	op    diffmatchpatch.Operation
	units []string
}

// cleanup is whether a comparison is cleaned up as a person would mark
// it. The zero cleanup is rawDiff.
type cleanup uint8

// The cleanups.
const (
	// rawDiff is go-diff's comparison as it is.
	rawDiff cleanup = iota
	// semanticDiff is cleaned up with DiffCleanupSemantic.
	semanticDiff
)

// diff compares the units a with b, each unit as one character, as
// go-diff's DiffLinesToRunes does with lines, within timeout; and for
// semanticDiff, cleans the comparison up, unless the deadline has passed
// by then. It returns false when it does not clean up as asked, when the
// units are too many to spell as characters, and when what go-diff
// returns cannot be read back.
func (c *comparer) diff(a, b []string, timeout time.Duration, clean cleanup) ([]unitDiff, bool) {
	var units []string
	index := make(map[string]rune, len(a)+len(b))
	encode := func(list []string) ([]rune, bool) {
		out := make([]rune, 0, len(list))
		for _, u := range list {
			r, ok := index[u]
			if !ok {
				if r, ok = unitRune(len(units)); !ok {
					return nil, false
				}
				index[u] = r
				units = append(units, u)
			}
			out = append(out, r)
		}
		return out, true
	}
	ra, okA := encode(a)
	rb, okB := encode(b)
	if !okA || !okB {
		return nil, false
	}
	c.dmp.DiffTimeout = timeout
	diffs := c.dmp.DiffMainRunes(ra, rb, false)
	if clean == semanticDiff {
		// go-diff stops at the deadline with what it has compared so
		// far: a paragraph it stopped in is shown whole instead, and is
		// not cleaned up, which can take long on a long one.
		if !c.clock().Before(c.deadline) {
			return nil, false
		}
		diffs = c.dmp.DiffCleanupSemantic(diffs)
	}
	out := make([]unitDiff, 0, len(diffs))
	for _, d := range diffs {
		var run []string
		for _, r := range d.Text {
			i, ok := runeUnit(r)
			if !ok || i >= len(units) {
				return nil, false
			}
			run = append(run, units[i])
		}
		out = append(out, unitDiff{op: d.Type, units: run})
	}
	return out, true
}

// unitRune returns the character that spells the unit numbered i, from
// 0 up, past the surrogates, which no string can hold, and past U+FFFD,
// which stands for bytes that are not UTF-8; false for an i too large to
// spell.
func unitRune(i int) (rune, bool) {
	if i >= surrogates {
		i += surrogateCount
	}
	if i >= utf8.RuneError {
		i++
	}
	if i < 0 || i > unicode.MaxRune {
		return 0, false
	}
	return rune(i), true
}

// runeUnit returns the number of the unit r spells, and false for a
// character unitRune never returns.
func runeUnit(r rune) (int, bool) {
	i := int(r)
	switch {
	case i < 0, i > unicode.MaxRune, i == utf8.RuneError, i >= surrogates && i < surrogates+surrogateCount:
		return 0, false
	case i > utf8.RuneError:
		i--
	}
	if i >= surrogates+surrogateCount {
		i -= surrogateCount
	}
	return i, true
}

// The surrogates: the first, and how many.
const (
	surrogates     = 0xD800
	surrogateCount = 0x800
)

// paragraphs returns the paragraphs of s: its runs of lines that are not
// blank, each joined by line breaks, a CR LF read as LF.
func paragraphs(s string) []string {
	var out, lines []string
	for line := range strings.SplitSeq(strings.ReplaceAll(s, "\r\n", "\n")+"\n", "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, line)
			continue
		}
		if len(lines) > 0 {
			out = append(out, strings.Join(lines, "\n"))
			lines = nil
		}
	}
	return out
}

// wordsOf returns the words of the paragraph p, which make it whole: each
// run of spaces, each character of a script written without spaces, and
// each run of other characters; a combining mark stays with the
// character before it.
func wordsOf(p string) []string {
	var out []string
	start, reading := 0, runeNone
	for i, r := range p {
		c := classOf(r)
		// A combining mark, as a Thai vowel sign, belongs to the
		// character before it, and so to its word.
		if c == runeMark && i > 0 {
			continue
		}
		if (c != reading || c == runeUnspaced) && i > start {
			out = append(out, p[start:i])
			start = i
		}
		reading = c
	}
	if start < len(p) {
		out = append(out, p[start:])
	}
	return out
}

// runeClass is what a character is to wordsOf. The zero runeClass is
// runeNone, which no character is.
type runeClass uint8

// The classes.
const (
	runeNone runeClass = iota
	// runeSpace is a space, which a run of others makes a word with.
	runeSpace
	// runeUnspaced is a character of a script written without spaces, a
	// word on its own.
	runeUnspaced
	// runeOther is any other, which a run of others makes a word with.
	runeOther
	// runeMark is a combining mark, which joins the word of the
	// character before it.
	runeMark
)

// classOf returns r's class.
func classOf(r rune) runeClass {
	switch {
	case unicode.In(r, unicode.Mn, unicode.Mc, unicode.Me):
		return runeMark
	case unicode.IsSpace(r):
		return runeSpace
	case unspaced(r):
		return runeUnspaced
	}
	return runeOther
}

// unspaced reports whether r is a letter of a script written without
// spaces between its words, whose every character is a word to compare.
func unspaced(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Thai, unicode.Lao, unicode.Khmer,
		unicode.Myanmar, unicode.Tibetan)
}
