// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package tokenizer_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/pisati-platform/pisati/internal/tokenizer"
)

// own is a token at its own position; same, one at the position of the
// token before it.
func own(text string, start, end int) tokenizer.Token {
	return tokenizer.Token{Text: text, Start: start, End: end}
}

func same(text string, start, end int) tokenizer.Token {
	return tokenizer.Token{Text: text, Start: start, End: end, Colocated: tokenizer.SamePosition}
}

// collect returns every token Tokens yields for text.
func collect(t testing.TB, text string) []tokenizer.Token {
	t.Helper()
	var got []tokenizer.Token
	if err := tokenizer.Tokens(text, func(tok tokenizer.Token) error {
		got = append(got, tok)
		return nil
	}); err != nil {
		t.Fatalf("Tokens(%q): %v", text, err)
	}
	return got
}

// tableRows are the texts of TestTokensTable with the tokens each gives.
var tableRows = map[string]struct {
	text string
	want []tokenizer.Token
}{
	"words and punctuation": {"Hello, World", []tokenizer.Token{own("hello", 0, 5), own("world", 7, 12)}},
	"an apostrophe":         {"don't", []tokenizer.Token{own("don", 0, 3), own("t", 4, 5)}},
	"a decimal point":       {"3.14", []tokenizer.Token{own("3", 0, 1), own("14", 2, 4)}},
	"full-width letters":    {"Ｆｕｌｌ", []tokenizer.Token{own("full", 0, 12)}},
	"sharp s":               {"Straße", []tokenizer.Token{own("strasse", 0, 7)}},
	"composed accent":       {"café", []tokenizer.Token{own("cafe", 0, 5)}},
	"decomposed accent":     {"café", []tokenizer.Token{own("cafe", 0, 6)}},
	"greek tonos":           {"ά", []tokenizer.Token{own("α", 0, 2)}},
	"cyrillic short i":      {"й", []tokenizer.Token{own("й", 0, 2)}},
	"decomposed short i":    {"й", []tokenizer.Token{own("й", 0, 4)}},
	"arabic vowel points":   {"كِتَاب", []tokenizer.Token{own("كتاب", 0, 12)}},
	"arabic tatweel":        {"كـتاب", []tokenizer.Token{own("كتاب", 0, 10)}},
	"hebrew points": {
		"שָׁלוֹם",
		[]tokenizer.Token{own("שלום", 0, 14)},
	},
	// Unicode folds Cherokee to its capitals; cases.Fold swaps its cases.
	"cherokee small letter":   {"\uabbf", []tokenizer.Token{own("\u13ef", 0, 3)}},
	"cherokee capital letter": {"\u13ef", []tokenizer.Token{own("\u13ef", 0, 3)}},
	"a leading tatweel":       {"\u0640كتاب", []tokenizer.Token{own("كتاب", 2, 10)}},
	"a tatweel after a space": {"x \u0640كتاب", []tokenizer.Token{own("x", 0, 1), own("كتاب", 4, 12)}},
	"a mark at the start":     {"\u0301a", []tokenizer.Token{own("a", 2, 3)}},
	"a mark after a space":    {"a \u0301b", []tokenizer.Token{own("a", 0, 1), own("b", 4, 5)}},
	"a variation selector in han": {"葛\U000E0100城", []tokenizer.Token{
		own("葛", 0, 7), same("葛城", 0, 10), own("城", 7, 10),
	}},
	"an emoji's variation selector":       {"I \u2764\ufe0f cats", []tokenizer.Token{own("i", 0, 1), own("cats", 9, 13)}},
	"a variation selector after a letter": {"\u0431\ufe0e\u0431", []tokenizer.Token{own("\u0431\u0431", 0, 7)}},
	"a keycap":                            {"1\ufe0f\u20e3 x", []tokenizer.Token{own("1", 0, 7), own("x", 8, 9)}},
	// The Hangul fillers stand for an empty part of a syllable and are
	// read as nothing, as variation selectors are.
	"hangul fillers alone": {"\u115f \u1160 \u3164 \uffa0", nil},
	"a hangul filler in a run": {"\uac00\u3164\ub098", []tokenizer.Token{
		own("\uac00", 0, 6), same("\uac00\ub098", 0, 9), own("\ub098", 6, 9),
	}},
	// What is left once a rune is removed is normalised again, so a mark
	// a tatweel or a variation selector kept apart composes with the
	// letter before it, as it would have with nothing between them.
	"a hamza across a tatweel":            {"\u0627\u0640\u0654", []tokenizer.Token{own("\u0623", 0, 6)}},
	"a hamza across a variation selector": {"\u0627\ufe00\u0654", []tokenizer.Token{own("\u0623", 0, 7)}},
	"a voiced mark across a tatweel":      {"\u30ab\u0640\u3099", []tokenizer.Token{own("\u30ac", 0, 8)}},
	"hangul jamo across a tatweel":        {"\u1100\u0640\u1161", []tokenizer.Token{own("\uac00", 0, 8)}},
	"a voiced mark that composes":         {"\u30ab\u3099", []tokenizer.Token{own("\u30ac", 0, 6)}},
	"a voiced mark that does not":         {"\u30a2\u3099", []tokenizer.Token{own("\u30a2", 0, 6)}},
	"a voiced mark inside a run": {"\u30a2\u3099\u30a2", []tokenizer.Token{
		own("\u30a2", 0, 6), same("\u30a2\u30a2", 0, 9), own("\u30a2", 6, 9),
	}},
	"a mark that does not compose": {"a\u0332b", []tokenizer.Token{own("ab", 0, 4)}},
	"devanagari vowel sign":        {"की", []tokenizer.Token{own("की", 0, 6)}},
	"han": {"東京都", []tokenizer.Token{
		own("東", 0, 3), same("東京", 0, 6), own("京", 3, 6), same("京都", 3, 9), own("都", 6, 9),
	}},
	"han and hiragana in one run": {"日本語を話す", []tokenizer.Token{
		own("日", 0, 3), same("日本", 0, 6), own("本", 3, 6), same("本語", 3, 9),
		own("語", 6, 9), same("語を", 6, 12), own("を", 9, 12), same("を話", 9, 15),
		own("話", 12, 15), same("話す", 12, 18), own("す", 15, 18),
	}},
	"hangul": {"한국어", []tokenizer.Token{
		own("한", 0, 3), same("한국", 0, 6), own("국", 3, 6), same("국어", 3, 9), own("어", 6, 9),
	}},
	"half-width katakana":    {"ｶﾞ", []tokenizer.Token{own("ガ", 0, 6)}},
	"a space ends a cjk run": {"東 京", []tokenizer.Token{own("東", 0, 3), own("京", 4, 7)}},
	"latin around han":       {"a東b", []tokenizer.Token{own("a", 0, 1), own("東", 1, 4), own("b", 4, 5)}},
	"a run past 64 runes": {strings.Repeat("a", 130), []tokenizer.Token{
		own(strings.Repeat("a", 64), 0, 64), own(strings.Repeat("a", 64), 64, 128), own("aa", 128, 130),
	}},
	"folding that lengthens a run": {strings.Repeat("ß", 40), []tokenizer.Token{
		own(strings.Repeat("s", 64), 0, 64), own(strings.Repeat("s", 16), 64, 80),
	}},
	"an accented letter ends a run of 64": {strings.Repeat("a", 63) + "\u00e9b", []tokenizer.Token{
		own(strings.Repeat("a", 63)+"e", 0, 65), own("b", 65, 66),
	}},
	"a folded character stays whole at a cut": {strings.Repeat("a", 63) + "ß", []tokenizer.Token{
		own(strings.Repeat("a", 63), 0, 63), own("ss", 63, 65),
	}},
	"a letter keeps its mark at a cut": {strings.Repeat("a", 63) + "\u0431\u0301", []tokenizer.Token{
		own(strings.Repeat("a", 63), 0, 63), own("\u0431\u0301", 63, 67),
	}},
	"an accented letter after a run of 64": {strings.Repeat("a", 64) + "\u00e9", []tokenizer.Token{
		own(strings.Repeat("a", 64), 0, 64), own("e", 64, 66),
	}},
	"a letter with more marks than a token holds": {"\u0431" + strings.Repeat("\u0903", 70), []tokenizer.Token{
		own("\u0431"+strings.Repeat("\u0903", 63), 0, 212),
	}},
	// Go's NFKC follows the Stream-Safe Text Format: after 30 marks in a
	// row it adds U+034F, the combining grapheme joiner, itself a mark.
	// So normalising a cluster again after a removed rune can make it
	// longer, and the cluster stops at MaxTokenRunes all the same.
	"a ligature and 70 marks": {"\u0587" + strings.Repeat("\u0654", 70), []tokenizer.Token{
		own("\u0565\u0582"+strings.Repeat("\u0654", 30)+"\u034f"+strings.Repeat("\u0654", 30)+"\u034f", 0, 142),
	}},
	"a ligature, a tatweel and 70 marks": {"\u0587\u0640" + strings.Repeat("\u0654", 70), []tokenizer.Token{
		own("\u0565\u0582"+strings.Repeat("\u0654", 30)+"\u034f"+strings.Repeat("\u0654", 30)+"\u034f", 0, 144),
	}},
	"mixed marks after a ligature": {mixedMarks, []tokenizer.Token{own(
		"\u0565\u0582"+strings.Repeat("\u064e", 8)+strings.Repeat("\u0654", 7)+"\u0658\u0654\u0654\u0658"+
			strings.Repeat("\u0654", 11)+"\u034f"+strings.Repeat("\u064e", 10)+"\u0654\u0658\u0654\u0654\u0654\u0658"+
			strings.Repeat("\u0654", 7)+"\u0658"+strings.Repeat("\u0654", 6)+"\u034f", 0, 142,
	)}},
	// FuzzTokens found this: the tatweels have each mark normalised again
	// with the cluster, which grew past MaxTokenRunes.
	"mixed marks after a ligature and tatweels": {
		"\u0587\u0640" + mixedMarks[2:70] + "\u0640" + mixedMarks[70:],
		[]tokenizer.Token{own(
			"\u0565\u0582"+strings.Repeat("\u064e", 8)+strings.Repeat("\u0654", 7)+"\u0658\u0654\u0654\u0658"+
				strings.Repeat("\u0654", 11)+"\u034f"+strings.Repeat("\u064e", 11)+"\u0654\u0658\u0654\u0654\u0654\u0658"+
				strings.Repeat("\u0654", 7)+"\u0658"+strings.Repeat("\u0654", 5)+"\u034f", 0, 146,
		)},
	},
	"invalid utf-8 between words": {"foo\xffbar", []tokenizer.Token{own("foo", 0, 3), own("bar", 4, 7)}},
	"invalid utf-8 inside han":    {"東\xff京", []tokenizer.Token{own("東", 0, 3), own("京", 4, 7)}},
	"nothing":                     {"", nil},
}

// mixedMarks is a ligature that folds to two runes, then 70 Arabic
// marks of two canonical classes, which NFKC reorders.
const mixedMarks = "\u0587" +
	"\u0654\u0654\u0654\u0654\u064E\u0654\u0654\u0654\u064E\u0658\u0654\u0654\u064E\u0658\u0654\u064E\u0654" +
	"\u0654\u064E\u0654\u064E\u0654\u0654\u064E\u0654\u0654\u0654\u064E\u0654\u0654\u0654\u064E\u0658\u0654" +
	"\u0654\u0654\u064E\u0658\u0654\u064E\u0654\u0654\u064E\u0654\u064E\u0654\u0654\u064E\u0654\u064E\u0658" +
	"\u0654\u064E\u0654\u0654\u064E\u0654\u064E\u0654\u0654\u064E\u0654\u0654\u0654\u0654\u064E\u0658\u0654" +
	"\u064E\u0654"

func TestTokensTable(t *testing.T) {
	for name, tt := range tableRows {
		t.Run(name, func(t *testing.T) {
			if got := collect(t, tt.text); !slices.Equal(got, tt.want) {
				t.Errorf("Tokens(%q)\n got %+v\nwant %+v", tt.text, got, tt.want)
			}
		})
	}
}

// TestTokenizerKeepsCJKMarksWithTheirBase: the four marks of the CJK
// scripts, the Hangul tone marks and the Vietnamese reading marks, are
// marks before they are CJK runes: each belongs to the rune before it,
// as every other mark does, and never makes a token or a pair of its
// own. After a CJK rune it is dropped, the rune's token taking it in;
// after a letter it stays with the letter, unless the letter is Latin or
// Greek, whose marks are all dropped; alone it is no token.
func TestTokenizerKeepsCJKMarksWithTheirBase(t *testing.T) {
	for _, m := range []string{"\u302e", "\u302f", "\U00016ff0", "\U00016ff1"} {
		n := len(m)
		for _, tt := range []struct {
			name, text string
			want       []tokenizer.Token
		}{
			{"after han", "\u6771" + m, []tokenizer.Token{own("\u6771", 0, 3+n)}},
			{"after hangul", "\ud55c" + m, []tokenizer.Token{own("\ud55c", 0, 3+n)}},
			{"inside a run", "\u6771" + m + "\u4eac", []tokenizer.Token{
				own("\u6771", 0, 3+n), same("\u6771\u4eac", 0, 6+n), own("\u4eac", 3+n, 6+n),
			}},
			{"after a letter that keeps its marks", "\u0431" + m, []tokenizer.Token{own("\u0431"+m, 0, 2+n)}},
			{"after a latin letter, which drops them", "a" + m, []tokenizer.Token{own("a", 0, 1+n)}},
			{"alone", m, nil},
			{"after a space", "\u6771 " + m, []tokenizer.Token{own("\u6771", 0, 3)}},
		} {
			t.Run(fmt.Sprintf("U+%04X %s", []rune(m)[0], tt.name), func(t *testing.T) {
				if got := collect(t, tt.text); !slices.Equal(got, tt.want) {
					t.Errorf("Tokens(%q)\n got %+v\nwant %+v", tt.text, got, tt.want)
				}
			})
		}
	}
}

// TestOffsetsCutTheOriginalText checks that each token's offsets cut from
// the text exactly the characters that fold to the token.
func TestOffsetsCutTheOriginalText(t *testing.T) {
	for name, tt := range tableRows {
		t.Run(name, func(t *testing.T) {
			for _, tok := range collect(t, tt.text) {
				cut := tt.text[tok.Start:tok.End]
				whole := func(again tokenizer.Token) bool {
					return again.Text == tok.Text && again.Start == 0 && again.End == len(cut)
				}
				if again := collect(t, cut); !slices.ContainsFunc(again, whole) {
					t.Errorf("%q[%d:%d] = %q gives %+v, which holds no %q over all of it",
						tt.text, tok.Start, tok.End, cut, again, tok.Text)
				}
			}
		})
	}
}

func TestNoStopWordsNoStemming(t *testing.T) {
	want := []tokenizer.Token{own("the", 0, 3), own("running", 4, 11)}
	if got := collect(t, "The running"); !slices.Equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestIgnoredMarksMatchThePlan(t *testing.T) {
	want := []string{"Latin", "Greek", "Arabic", "Hebrew"}
	got := tokenizer.IgnoredMarks()
	if !slices.Equal(got, want) {
		t.Fatalf("IgnoredMarks() = %q, want %q", got, want)
	}
	got[0] = "changed"
	if again := tokenizer.IgnoredMarks(); !slices.Equal(again, want) {
		t.Errorf("a change to the returned list reached the next call: %q", again)
	}
}

// TestTokensReturnsTheCallbacksError stops each row at each of its
// tokens in turn.
func TestTokensReturnsTheCallbacksError(t *testing.T) {
	stop := stopError{}
	for name, tt := range tableRows {
		for k := 1; k <= len(tt.want); k++ {
			calls := 0
			err := tokenizer.Tokens(tt.text, func(tokenizer.Token) error {
				calls++
				if calls == k {
					return stop
				}
				return nil
			})
			if !errors.Is(err, stop) || calls != k {
				t.Errorf("%s: stopped at token %d, Tokens returned %v after %d calls", name, k, err, calls)
			}
		}
	}
}

type stopError struct{}

func (stopError) Error() string { return "stop" }

// wordlike reports whether every rune of s is a letter, a mark or a
// decimal digit.
func wordlike(s string) bool {
	for _, r := range s {
		if !unicode.In(r, unicode.L, unicode.M, unicode.Nd) {
			return false
		}
	}
	return true
}

func FuzzTokens(f *testing.F) {
	for _, tt := range tableRows {
		f.Add(tt.text)
	}
	f.Add("ﬃﷺ½㍿")
	f.Add("أَ ـَ אְ")
	f.Fuzz(func(t *testing.T, text string) {
		prevStart := 0
		for i, tok := range collect(t, text) {
			if tok.Start < prevStart || tok.Start >= tok.End || tok.End > len(text) {
				t.Fatalf("token %d %q has offsets [%d,%d) after a start of %d, in %d bytes",
					i, tok.Text, tok.Start, tok.End, prevStart, len(text))
			}
			if !utf8.ValidString(text[tok.Start:tok.End]) {
				t.Fatalf("token %d %q has offsets [%d,%d) off the rune boundaries", i, tok.Text, tok.Start, tok.End)
			}
			prevStart = tok.Start
			if n := utf8.RuneCountInString(tok.Text); n == 0 || n > tokenizer.MaxTokenRunes {
				t.Fatalf("token %d %q has %d runes", i, tok.Text, n)
			}
			if i == 0 && tok.Colocated != tokenizer.OwnPosition {
				t.Fatalf("the first token %q shares a position with none before it", tok.Text)
			}
			if tok.Colocated == tokenizer.SamePosition || !wordlike(tok.Text) {
				continue
			}
			cut := text[tok.Start:tok.End]
			if !slices.ContainsFunc(collect(t, cut), func(again tokenizer.Token) bool { return again.Text == tok.Text }) {
				t.Fatalf("token %d %q: its offsets cut %q, which gives no such token", i, tok.Text, cut)
			}
			want := []tokenizer.Token{own(tok.Text, 0, len(tok.Text))}
			if again := collect(t, tok.Text); !slices.Equal(again, want) {
				t.Fatalf("token %d %q tokenizes again as %+v", i, tok.Text, again)
			}
		}
	})
}
