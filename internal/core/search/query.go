// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package search

import (
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// The limits on a search and the numbers the store's queries take.
const (
	// MaxQueryRunes is the most characters a query has, once its control
	// characters are removed and its ends trimmed, and once written out
	// by String.
	MaxQueryRunes = 200
	// MaxTerms is the most terms a query has.
	MaxTerms = 10
	// MaxTermRunes is the most characters one term has.
	MaxTermRunes = 64
	// SnippetTokens is the most tokens a result's snippet has.
	SnippetTokens = 30
	// WeightTitle, WeightTags and WeightText are what a match in a
	// document's title, tags and text counts for, in its bm25 rank.
	WeightTitle = 10
	WeightTags  = 5
	WeightText  = 1
	// MarkOpen and MarkClose are what FTS5's snippet() puts before and
	// after each match: U+0002 and U+0003, which Clean removes from
	// every indexed text, so no document can hold one.
	MarkOpen  = "\x02"
	MarkClose = "\x03"
)

// The reasons ParseQuery refuses a text.
var (
	// ErrQueryEmpty is a text with no term left to search for.
	ErrQueryEmpty = errors.New("the search has no word to look for")
	// ErrQueryTooLong is a text of more than MaxQueryRunes characters,
	// with more than MaxTerms terms, or with a term of more than
	// MaxTermRunes characters.
	ErrQueryTooLong = errors.New("the search is too long")
)

// Kind is whether a term is a word or a phrase. The zero Kind is Word.
type Kind uint8

// The kinds of term.
const (
	// Word is a term typed with no quotes: it holds no white space.
	Word Kind = iota
	// Phrase is a term typed in double quotes: its words, single
	// spaces between them.
	Phrase
)

// Term is one thing a query looks for. Its text holds no control
// character and no double quote.
type Term struct {
	Text   string
	Phrase Kind
}

// Query is a search, as ParseQuery read it: 1 to MaxTerms terms, every
// one of which must match. The zero Query has no terms, and Words gives
// it no MATCH text; it stands for no search.
type Query struct {
	terms []Term
}

// ParseQuery reads the text of a search box. It removes every control
// character, a tab or line break becoming a space, normalises the text
// to NFC and trims it; then text between two double quotes is one phrase
// term, a double quote with no partner is dropped, and the rest splits
// on white space into word terms. A term the words index can hold no
// token of is dropped: one with no letter and no decimal digit once
// folded as the index folds it (see indexable), as a lone accent, a
// variation selector, a symbol or a number with no digit form is. It
// returns ErrQueryEmpty when no term is left, and ErrQueryTooLong for a
// text of more than MaxQueryRunes characters, for more than MaxTerms
// terms, for a term of more than MaxTermRunes characters, or for terms
// that String writes in more than MaxQueryRunes characters.
func ParseQuery(s string) (Query, error) {
	s = strings.TrimSpace(norm.NFC.String(withoutControls(s)))
	if s == "" {
		return Query{}, ErrQueryEmpty
	}
	if utf8.RuneCountInString(s) > MaxQueryRunes {
		return Query{}, ErrQueryTooLong
	}
	var terms []Term
	// Dropping a quote can bring two marks together out of NFC's order,
	// so each term is normalised again.
	add := func(text string, k Kind) {
		text = norm.NFC.String(text)
		if indexable(text) {
			terms = append(terms, Term{Text: text, Phrase: k})
		}
	}
	for s != "" {
		open := strings.IndexByte(s, '"')
		if open < 0 {
			break
		}
		closing := strings.IndexByte(s[open+1:], '"')
		if closing < 0 {
			// The quote has no partner: it is dropped.
			s = s[:open] + s[open+1:]
			break
		}
		for w := range strings.FieldsSeq(s[:open]) {
			add(w, Word)
		}
		add(strings.Join(strings.Fields(s[open+1:open+1+closing]), " "), Phrase)
		s = s[open+1+closing+1:]
	}
	for w := range strings.FieldsSeq(s) {
		add(w, Word)
	}
	if len(terms) == 0 {
		return Query{}, ErrQueryEmpty
	}
	if len(terms) > MaxTerms || slices.ContainsFunc(terms, func(t Term) bool {
		return utf8.RuneCountInString(t.Text) > MaxTermRunes
	}) {
		return Query{}, ErrQueryTooLong
	}
	q := Query{terms: terms}
	if utf8.RuneCountInString(q.String()) > MaxQueryRunes {
		return Query{}, ErrQueryTooLong
	}
	return q, nil
}

// withoutControls returns s with its tabs and line breaks made spaces,
// and every other control character, and every byte that is not UTF-8,
// removed.
func withoutControls(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i, r := range s {
		switch {
		case r == utf8.RuneError && !strings.HasPrefix(s[i:], "\ufffd"):
		case isBreak(r):
			b.WriteByte(' ')
		case unicode.IsControl(r):
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// isBreak reports whether r is a tab or a control character that breaks
// a line.
func isBreak(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', '\u0085':
		return true
	default:
		return false
	}
}

// tatweel lengthens a line of Arabic text, and the index drops it.
const tatweel = '\u0640'

// hangulFiller reports whether r is one of the Hangul fillers U+115F,
// U+1160, U+3164 and U+FFA0, which the tokenizer drops, as they stand for
// an empty part of a syllable.
func hangulFiller(r rune) bool {
	switch r {
	case '\u115f', '\u1160', '\u3164', '\uffa0':
		return true
	}
	return false
}

// indexable reports whether the words index can hold a token of text: it
// folds text as the tokenizer does, NFKC, full case folding, NFKC again,
// the removal of the tatweel, the variation selectors and the Hangul
// fillers, then NFKC once more, and looks for what the tokenizer makes
// its tokens of: a letter or a decimal digit, or a character of the Han,
// Hiragana, Katakana or Hangul script that is not a mark, as a CJK
// radical or a Hangzhou numeral is. The core cannot import the
// tokenizer, so the store's tests hold the two to the same answer for
// every character.
func indexable(text string) bool {
	folded := norm.NFKC.String(cases.Fold().String(norm.NFKC.String(text)))
	// The marks the tokenizer removes too are left in: a mark is never
	// what this looks for, and removing one composes nothing a letter
	// was not already.
	folded = norm.NFKC.String(strings.Map(func(r rune) rune {
		if r == tatweel || unicode.Is(unicode.Variation_Selector, r) || hangulFiller(r) {
			return -1
		}
		return r
	}, folded))
	return strings.ContainsFunc(folded, func(r rune) bool {
		switch {
		case unicode.Is(unicode.M, r):
			return false
		default:
			return unicode.In(r, unicode.L, unicode.Nd, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
		}
	})
}

// Terms returns the query's terms, in the order typed: a copy.
func (q Query) Terms() []Term {
	return slices.Clone(q.terms)
}

// String returns the query as a person would type it: its terms in
// order, phrases in double quotes, with single spaces between them. It
// is at most MaxQueryRunes characters, and ParseQuery reads it back as
// the same terms.
func (q Query) String() string {
	parts := make([]string, len(q.terms))
	for i, t := range q.terms {
		switch t.Phrase {
		case Phrase:
			parts[i] = `"` + t.Text + `"`
		case Word:
			parts[i] = t.Text
		}
	}
	return strings.Join(parts, " ")
}

// Words returns the text of an FTS5 MATCH on the words index: each term
// as an FTS5 string, in double quotes with every double quote inside it
// doubled, and single spaces between them, so that every term must match
// and none is read as an operator. It is "" for the zero Query, which is
// no MATCH text: a caller searches only with a Query ParseQuery gave.
func (q Query) Words() string {
	return quote(q.terms)
}

// Substrings returns the text of an FTS5 MATCH on the trigram index,
// written as Words writes it, from the terms of three characters or
// more, and true; or false when the query has none, as the trigram index
// matches nothing shorter.
func (q Query) Substrings() (string, bool) {
	long := slices.DeleteFunc(q.Terms(), func(t Term) bool {
		return utf8.RuneCountInString(t.Text) < 3
	})
	if len(long) == 0 {
		return "", false
	}
	return quote(long), true
}

// quote writes terms as FTS5 strings, single spaces between them.
func quote(terms []Term) string {
	parts := make([]string, len(terms))
	for i, t := range terms {
		parts[i] = `"` + strings.ReplaceAll(t.Text, `"`, `""`) + `"`
	}
	return strings.Join(parts, " ")
}

// Clean returns s ready to index: every tab and line break made a space,
// and every other control character, MarkOpen and MarkClose among them,
// and every byte that is not UTF-8, removed.
func Clean(s string) string {
	return withoutControls(s)
}
