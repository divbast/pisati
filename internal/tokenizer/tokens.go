// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package tokenizer

import "golang.org/x/text/cases"

const (
	// Version names the rules by which text becomes tokens. It changes
	// with any change to what Tokens yields, and an index built by
	// another version must be built again.
	Version = 1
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
//     marks IgnoredMarks names are removed. The rules below read the
//     folded runes;
//   - a rune of the Han, Hiragana, Katakana or Hangul script is a CJK
//     rune. In a run of CJK runes, every rune is a token, and every pair
//     of neighbours is a token too, at the same position as its first
//     rune: 東京都 gives 東, 東京, 京, 京都 and 都;
//   - outside CJK, a token is a longest run of letters, marks and decimal
//     digits, cut into tokens of MaxTokenRunes runes when it is longer.
func Tokens(text string, yield func(Token) error) error {
	return tokenize(text, document, yield)
}

// tokenize yields the tokens of text for m.
func tokenize(text string, m mode, yield func(Token) error) error {
	f := folder{caser: cases.Fold(), cut: &cutter{mode: m, yield: yield}}
	return f.text(text)
}

// cutter cuts folded runes into tokens.
type cutter struct {
	mode  mode
	yield func(Token) error

	// word is the word being read, outside CJK, from wordStart to
	// wordEnd in the text.
	word               []rune
	wordStart, wordEnd int

	// cjk is how many runes the CJK run being read holds; last is its
	// last rune, from lastStart to lastEnd in the text.
	cjk                int
	last               rune
	lastStart, lastEnd int
}

// rune reads the folded rune r, which came from [start, end) of the text.
func (c *cutter) rune(r rune, start, end int) error {
	switch {
	case isCJK(r):
		if err := c.endWord(); err != nil {
			return err
		}
		return c.cjkRune(r, start, end)
	case isWord(r):
		if err := c.endRun(); err != nil {
			return err
		}
		if len(c.word) == 0 {
			c.wordStart = start
		}
		c.word = append(c.word, r)
		c.wordEnd = end
		if len(c.word) == MaxTokenRunes {
			return c.endWord()
		}
		return nil
	default:
		return c.boundary()
	}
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
	c.word = c.word[:0]
	return c.yield(tok)
}

// cjkRune reads the CJK rune r, from [start, end) of the text.
func (c *cutter) cjkRune(r rune, start, end int) error {
	defer func() {
		c.cjk++
		c.last, c.lastStart, c.lastEnd = r, start, end
	}()
	if c.cjk > 0 {
		pair := Token{Text: string([]rune{c.last, r}), Start: c.lastStart, End: end, Colocated: SamePosition}
		if c.mode == query {
			pair.Colocated = OwnPosition
		}
		if err := c.yield(pair); err != nil {
			return err
		}
	}
	if c.mode == query {
		return nil
	}
	return c.yield(Token{Text: string(r), Start: start, End: end})
}

// endRun ends the CJK run being read. In a query it yields the run's last
// rune, at the position after its last pair. A run of one rune is that
// rune alone. After pairs, the rune changes no match, since a document
// holds the last rune of a pair at the next position; it is there so that
// FTS5's highlight(), which reads the offsets of a document's tokens at
// their own positions alone, marks the last rune of the phrase too.
func (c *cutter) endRun() error {
	n := c.cjk
	c.cjk = 0
	if c.mode == query && n > 0 {
		return c.yield(Token{Text: string(c.last), Start: c.lastStart, End: c.lastEnd})
	}
	return nil
}
