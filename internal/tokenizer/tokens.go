// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package tokenizer

import (
	"unicode"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

const (
	// Version names the rules by which text becomes tokens. It changes
	// with any change to what Tokens yields, and an index built by
	// another version must be built again.
	Version = 5
	// Name is the name FTS5 knows the tokenizer by.
	Name = "pisati"
	// MaxTokenRunes is the most runes a token holds: a longer word is cut
	// into tokens of this many.
	MaxTokenRunes = 64
)

// Position says where a token stands relative to the one before it.
type Position uint8

const (
	// OwnPosition is a token at the position after the one before it.
	OwnPosition Position = iota
	// SamePosition is a token at the same position as the one before it:
	// a pair of CJK runes, which stands where its first rune does.
	SamePosition
)

// Token is a token of a text.
type Token struct {
	// Text is the folded token: never empty, and at most MaxTokenRunes
	// runes.
	Text string
	// Start and End are the byte offsets, in the text as given, of the
	// characters the token came from. Start never decreases from one
	// token to the next.
	Start, End int
	// Colocated says whether the token stands at the position of the
	// one before it.
	Colocated Position
}

// mode says what the tokens are for.
type mode uint8

const (
	// document tokens are stored in the index: every CJK rune and every
	// pair of neighbouring ones.
	document mode = iota
	// query tokens are looked up: a CJK run gives its pairs, each at its
	// own position, so that a phrase of pairs matches the run in order,
	// then its last rune.
	query
)

// Tokens yields the tokens of text, in order, until yield returns an
// error, which Tokens returns:
//
//   - invalid UTF-8 ends a token and is skipped;
//   - the text is folded: NFKC, full case folding, NFKC again, then the
//     marks IgnoredMarks names, the tatweel, every variation selector
//     and the Hangul fillers are removed, and what is left is NFKC once
//     more, so that runes a removed one kept apart compose. The rules
//     below read the folded runes;
//   - a mark belongs to the letter or digit before it. After a CJK rune
//     or a digit it is dropped, and with neither a letter nor a digit
//     before it, it is never a token;
//   - a rune of the Han, Hiragana, Katakana or Hangul script that is not
//     a mark is a CJK rune. In a run of CJK runes, every rune is a token,
//     and every pair of neighbours is a token too, at the same position
//     as its first rune: 東京都 gives 東, 東京, 京, 京都 and 都;
//   - outside CJK, a token is a longest run of letters, marks and decimal
//     digits, cut into tokens of MaxTokenRunes runes when it is longer.
//     A cut never parts a letter from its marks, nor the runes one
//     character folds to, and a letter with more marks than a token
//     holds keeps those that fit.
func Tokens(text string, yield func(Token) error) error {
	return tokenize(text, document, yield)
}

// tokenize yields the tokens of text for m.
func tokenize(text string, m mode, yield func(Token) error) error {
	f := folder{caser: cases.Fold(), cut: &cutter{mode: m, yield: yield}}
	return f.text(text)
}

// kind says what a rune of a word is.
type kind uint8

const (
	// letterRune is a letter or a decimal digit.
	letterRune kind = iota
	// markRune is a mark, which belongs to the letter before it.
	markRune
)

// cutter cuts folded runes into tokens.
type cutter struct {
	mode  mode
	yield func(Token) error

	// word is the word being read, outside CJK, from wordStart to
	// wordEnd in the text. Its last cluster, a base and its marks or
	// the runes one character folds to, begins at word[cluster], from
	// clusterStart in the text, and the word before it ends at
	// beforeCluster. A cut never splits a cluster. lastStart is where
	// the word's last rune came from.
	word                     []rune
	wordStart, wordEnd       int
	cluster                  int
	clusterStart             int
	beforeCluster, lastStart int

	// run is how many runes the CJK run being read holds. Its last rune
	// came from [cjkStart, cjkEnd) of the text, and the one before it
	// from prevStart: their tokens are yielded once the next rune shows
	// where the last one ends.
	run              int
	prev, last       rune
	prevStart        int
	cjkStart, cjkEnd int

	// dirty is whether folding has removed a rune since the word's last
	// cluster, or the CJK run's last rune, began: what follows may then
	// compose with it, as NFKC could not while the removed rune stood
	// between them.
	dirty bool
}

// rune reads the folded rune r, which came from [start, end) of the text.
func (c *cutter) rune(r rune, start, end int) error {
	// A mark is read as one before isCJK is asked, as four marks (U+302E,
	// U+302F, U+16FF0 and U+16FF1) are of the CJK scripts too.
	switch {
	case unicode.Is(unicode.M, r):
		return c.mark(r, start, end)
	case isCJK(r):
		if err := c.endWord(); err != nil {
			return err
		}
		return c.cjkRune(r, start, end)
	case unicode.In(r, unicode.L, unicode.Nd):
		if err := c.endRun(); err != nil {
			return err
		}
		return c.wordRune(r, start, end, letterRune)
	default:
		return c.boundary()
	}
}

// mark reads the mark r. A mark after a CJK rune belongs to it: NFKC has
// composed the two where it can, and what is left is dropped. A mark
// after a digit is dropped too, as digits take none, and a mark with no
// letter or digit before it is never a token.
func (c *cutter) mark(r rune, start, end int) error {
	switch {
	case c.run > 0:
		if c.dirty {
			c.composeCJK(r)
		}
		c.cjkEnd = end
		return nil
	case len(c.word) > 0 && !unicode.Is(unicode.Nd, c.word[len(c.word)-1]):
		return c.wordRune(r, start, end, markRune)
	default:
		c.dropped(end)
		return nil
	}
}

// dropped reads a rune folding removed, which ends at end in the text:
// the token being read, if any, now ends there, so that a highlight
// takes in what was dropped.
func (c *cutter) dropped(end int) {
	switch {
	case c.run > 0:
		c.cjkEnd, c.dirty = end, true
	case len(c.word) > 0:
		c.wordEnd, c.dirty = end, true
	}
}

// composeCJK composes the CJK run's last rune with r, after a removed
// rune, and reports whether the two made one rune.
func (c *cutter) composeCJK(r rune) bool {
	composed := []rune(norm.NFKC.String(string([]rune{c.last, r})))
	if len(composed) != 1 {
		return false
	}
	c.last = composed[0]
	return true
}

// wordRune adds r to the word being read. A word of MaxTokenRunes is cut
// before the cluster that would make it longer; a cluster that alone
// would hold more than MaxTokenRunes takes no more marks.
func (c *cutter) wordRune(r rune, start, end int, k kind) error {
	if len(c.word) > 0 && (k == markRune || start == c.lastStart) {
		return c.join(r, start, end, k)
	}
	if len(c.word) >= MaxTokenRunes {
		if err := c.endWord(); err != nil {
			return err
		}
	}
	c.begin(r, start, end)
	return nil
}

// begin starts a new cluster with r, which came from [start, end) of the
// text. The word has room for it.
func (c *cutter) begin(r rune, start, end int) {
	if len(c.word) == 0 {
		c.wordStart = start
	}
	c.cluster, c.clusterStart, c.beforeCluster = len(c.word), start, c.wordEnd
	c.dirty = false
	c.word = append(c.word, r)
	c.wordEnd, c.lastStart = end, start
}

// join adds r, a mark or another of the runes one character folds to, to
// the word's last cluster. After a removed rune, a mark is normalised
// again with the cluster, so that it composes with the base, and the
// marks stand in their canonical order.
//
// The length is checked on the cluster as it would be, since NFKC can
// make it longer than its parts: after 30 marks in a row, Go's NFKC adds
// the combining grapheme joiner, U+034F, as the Stream-Safe Text Format
// asks. So no path makes a word longer than MaxTokenRunes.
func (c *cutter) join(r rune, start, end int, k kind) error {
	n := len(c.word) - c.cluster + 1
	var composed []rune
	if k == markRune && c.dirty {
		composed = []rune(norm.NFKC.String(string(c.word[c.cluster:]) + string(r)))
		n = len(composed)
	}
	switch {
	case c.cluster+n <= MaxTokenRunes:
	case c.cluster > 0 && n <= MaxTokenRunes:
		tok := Token{Text: string(c.word[:c.cluster]), Start: c.wordStart, End: c.beforeCluster}
		c.word = append(c.word[:0], c.word[c.cluster:]...)
		c.wordStart, c.cluster = c.clusterStart, 0
		if err := c.yield(tok); err != nil {
			return err
		}
	case k == markRune:
		c.wordEnd = end
		return nil
	default:
		// r is a letter folded from the same characters as the
		// cluster, those of one NFKC segment, and the cluster has no
		// room for it even alone: the word ends before r rather than
		// grow past MaxTokenRunes.
		if err := c.endWord(); err != nil {
			return err
		}
		c.begin(r, start, end)
		return nil
	}
	if composed != nil {
		c.word = append(c.word[:c.cluster], composed...)
	} else {
		c.word = append(c.word, r)
	}
	c.wordEnd, c.lastStart = end, start
	return nil
}

// boundary ends the word or CJK run being read.
func (c *cutter) boundary() error {
	if err := c.endWord(); err != nil {
		return err
	}
	return c.endRun()
}

// endWord yields the word being read, if any.
func (c *cutter) endWord() error {
	if len(c.word) == 0 {
		return nil
	}
	tok := Token{Text: string(c.word), Start: c.wordStart, End: c.wordEnd}
	c.word, c.dirty = c.word[:0], false
	return c.yield(tok)
}

// cjkRune reads the CJK rune r, from [start, end) of the text, after
// yielding the tokens that end with the rune before it, whose end is now
// known: the pair it ends, then, in a document, the rune itself.
func (c *cutter) cjkRune(r rune, start, end int) error {
	// Hangul jamo a removed rune kept apart compose into a syllable.
	if c.run > 0 && c.dirty && c.composeCJK(r) {
		c.cjkEnd = end
		return nil
	}
	c.dirty = false
	if c.run > 0 {
		if err := c.pair(c.run); err != nil {
			return err
		}
		if c.mode == document {
			if err := c.yield(c.lastRune()); err != nil {
				return err
			}
		}
		c.prev, c.prevStart = c.last, c.cjkStart
	}
	c.last, c.cjkStart, c.cjkEnd = r, start, end
	c.run++
	return nil
}

// pair yields the pair the last rune of a CJK run of n runes ends, if
// there is one. A query yields it at its own position.
func (c *cutter) pair(n int) error {
	if n < 2 {
		return nil
	}
	tok := Token{Text: string([]rune{c.prev, c.last}), Start: c.prevStart, End: c.cjkEnd, Colocated: SamePosition}
	if c.mode == query {
		tok.Colocated = OwnPosition
	}
	return c.yield(tok)
}

// lastRune returns the token of the last rune of the CJK run.
func (c *cutter) lastRune() Token {
	return Token{Text: string(c.last), Start: c.cjkStart, End: c.cjkEnd}
}

// endRun ends the CJK run being read, if any: it yields the pair its last
// rune ends, then that rune. A query yields the rune here alone, so that
// FTS5's highlight(), which reads the offsets of the tokens at their own
// positions alone, marks the last rune of a phrase too. After pairs, that
// rune changes no match, since a document holds the last rune of a pair
// at the next position.
func (c *cutter) endRun() error {
	n := c.run
	c.run = 0
	if n == 0 {
		return nil
	}
	c.dirty = false
	if err := c.pair(n); err != nil {
		return err
	}
	return c.yield(c.lastRune())
}
