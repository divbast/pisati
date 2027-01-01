// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package search_test

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/search"
)

// quoted is what Words always gives: one or more strings in double
// quotes, each " inside one doubled, joined by single spaces.
var quoted = regexp.MustCompile(`^("([^"]|"")*")( "([^"]|"")*")*$`)

func word(s string) search.Term   { return search.Term{Text: s} }
func phrase(s string) search.Term { return search.Term{Text: s, Phrase: search.Phrase} }

// longest is a query of exactly MaxQueryRunes characters: three terms of
// MaxTermRunes and one of five.
var longest = strings.Repeat("a", search.MaxTermRunes) + " " + strings.Repeat("b", search.MaxTermRunes) + " " +
	strings.Repeat("c", search.MaxTermRunes) + " ddddd"

// queryCases are the search box's texts, the hostile among them, with
// the terms each gives or the error it is refused with.
var queryCases = []struct {
	name, text string
	terms      []search.Term
	err        error
}{
	{"two words", "go lang", []search.Term{word("go"), word("lang")}, nil},
	{"a phrase and a word", `"exact phrase" x`, []search.Term{phrase("exact phrase"), word("x")}, nil},
	{"unbalanced quote", `"unbalanced`, []search.Term{word("unbalanced")}, nil},
	{"unbalanced after a phrase", `"a b" "c d`, []search.Term{phrase("a b"), word("c"), word("d")}, nil},
	{"AND", "AND", []search.Term{word("AND")}, nil},
	{"OR and NOT", "a OR NOT b", []search.Term{word("a"), word("OR"), word("NOT"), word("b")}, nil},
	{"column filter", "title:go", []search.Term{word("title:go")}, nil},
	{"bare column", "title:", []search.Term{word("title:")}, nil},
	{"column set", "{title body}:go", []search.Term{word("{title"), word("body}:go")}, nil},
	{"minus", "-go", []search.Term{word("-go")}, nil},
	{"prefix", "go*", []search.Term{word("go*")}, nil},
	{"caret", "^go", []search.Term{word("^go")}, nil},
	{"plus", "a + b", []search.Term{word("a"), word("b")}, nil},
	{"NEAR", "NEAR(a b)", []search.Term{word("NEAR(a"), word("b)")}, nil},
	{"open NEAR", "NEAR(", []search.Term{word("NEAR(")}, nil},
	{"brackets", "(a OR b)", []search.Term{word("(a"), word("OR"), word("b)")}, nil},
	{"quote inside a word", `a"b c"d`, []search.Term{word("a"), phrase("b c"), word("d")}, nil},
	{"phrase spaces", "\"  spaced \u3000 phrase \"", []search.Term{phrase("spaced phrase")}, nil},
	{"empty phrase", `"" go`, []search.Term{word("go")}, nil},
	{"punctuation phrase", `"!!!" go`, []search.Term{word("go")}, nil},
	{"punctuation", "!!!", nil, search.ErrQueryEmpty},
	{"star", "*", nil, search.ErrQueryEmpty},
	{"only quotes", `""""`, nil, search.ErrQueryEmpty},
	{"nothing", "", nil, search.ErrQueryEmpty},
	{"spaces", "  ", nil, search.ErrQueryEmpty},
	{"controls only", "\x00\x01\x7f", nil, search.ErrQueryEmpty},
	{"NUL", "a\x00b", []search.Term{word("ab")}, nil},
	{"other controls", "a\x02b\x03c\x1bd\u0080e", []search.Term{word("abcde")}, nil},
	{"tab and line break", "a\tb\nc\r\nd", []search.Term{word("a"), word("b"), word("c"), word("d")}, nil},
	{"invalid UTF-8", "a\xffb", []search.Term{word("ab")}, nil},
	{"NFC", "e\u0301té", []search.Term{word("été")}, nil},
	{"one CJK character", "京", []search.Term{word("京")}, nil},
	{"CJK and Latin", "東京 tokyo", []search.Term{word("東京"), word("tokyo")}, nil},
	{"Hebrew", "שלום עולם", []search.Term{word("שלום"), word("עולם")}, nil},
	{"Arabic", "مرحبا بالعالم", []search.Term{word("مرحبا"), word("بالعالم")}, nil},
	{"bidi override kept", "a\u202eb", []search.Term{word("a\u202eb")}, nil},
	{"a digit", "42", []search.Term{word("42")}, nil},
	{"marks brought together", "0\u035d\"\u0743", []search.Term{word("0\u0743\u035d")}, nil},
	{"longest", longest, []search.Term{
		word(strings.Repeat("a", search.MaxTermRunes)), word(strings.Repeat("b", search.MaxTermRunes)),
		word(strings.Repeat("c", search.MaxTermRunes)), word("ddddd"),
	}, nil},
	{"201 characters", longest + "e", nil, search.ErrQueryTooLong},
	{"10,000 characters", strings.Repeat("a ", 5000), nil, search.ErrQueryTooLong},
	{"long before trimming", " " + longest + " ", []search.Term{
		word(strings.Repeat("a", search.MaxTermRunes)), word(strings.Repeat("b", search.MaxTermRunes)),
		word(strings.Repeat("c", search.MaxTermRunes)), word("ddddd"),
	}, nil},
	{"long with dropped controls", longest + "\x00", []search.Term{
		word(strings.Repeat("a", search.MaxTermRunes)), word(strings.Repeat("b", search.MaxTermRunes)),
		word(strings.Repeat("c", search.MaxTermRunes)), word("ddddd"),
	}, nil},
	{"10 terms", "a b c d e f g h i j", []search.Term{
		word("a"), word("b"), word("c"), word("d"), word("e"), word("f"), word("g"), word("h"), word("i"), word("j"),
	}, nil},
	{"11 terms", "a b c d e f g h i j k", nil, search.ErrQueryTooLong},
	{"11 terms, one dropped", "a b c d e f g h i j !", []search.Term{
		word("a"), word("b"), word("c"), word("d"), word("e"), word("f"), word("g"), word("h"), word("i"), word("j"),
	}, nil},
	{"a term of 65", strings.Repeat("x", search.MaxTermRunes+1), nil, search.ErrQueryTooLong},
	{"a phrase of 65", `"` + strings.Repeat("x", 30) + " " + strings.Repeat("y", 34) + `"`, nil, search.ErrQueryTooLong},
	// Written out, the terms of this text of 200 characters take 201,
	// as a phrase gets a space on each side.
	{"written out too long", strings.Repeat("a", search.MaxTermRunes) + `"` + strings.Repeat("b", search.MaxTermRunes) + `" ` +
		strings.Repeat("c", search.MaxTermRunes) + " dddd", nil, search.ErrQueryTooLong},
}

func TestParseQueryTable(t *testing.T) {
	for _, tc := range queryCases {
		t.Run(tc.name, func(t *testing.T) {
			q, err := search.ParseQuery(tc.text)
			if !errors.Is(err, tc.err) {
				t.Fatalf("ParseQuery(%q): %v, want %v", tc.text, err, tc.err)
			}
			if got := q.Terms(); !slices.Equal(got, tc.terms) {
				t.Errorf("ParseQuery(%q) = %q, want %q", tc.text, got, tc.terms)
			}
		})
	}
}

// TestParseQueryDropsWordsWithNoLetterOrDigit: a term the index can hold
// no token of is dropped: one with no letter and no decimal digit, even
// after NFKC, as a mark, a symbol, a number with no digit form or a
// tatweel alone. A query left with none is ErrQueryEmpty, and a mixed
// one keeps its other terms.
func TestParseQueryDropsWordsWithNoLetterOrDigit(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		terms      []search.Term
		err        error
	}{
		{"a lone combining accent", "\u0301", nil, search.ErrQueryEmpty},
		{"a lone variation selector", "\ufe0f", nil, search.ErrQueryEmpty},
		{"the hangul fillers", "\u115f \u1160 \u3164 \uffa0", nil, search.ErrQueryEmpty},
		{"a run of marks", "\u0301\u0308\u20dd", nil, search.ErrQueryEmpty},
		{"a run of symbols", "\u2764\ufe0f \u2605+\u20ac", nil, search.ErrQueryEmpty},
		{"a phrase of marks", "\"\u0301 \u0302\"", nil, search.ErrQueryEmpty},
		{"marks beside words", "caf\u00e9 \u0301 \u2764\ufe0f tea", []search.Term{word("caf\u00e9"), word("tea")}, nil},
		{"a letter with a mark", "a\u0301", []search.Term{word("\u00e1")}, nil},
		{"a roman numeral", "\u216b", []search.Term{word("\u216b")}, nil},
		{"a superscript digit", "x \u00b2", []search.Term{word("x"), word("\u00b2")}, nil},
		{"a circled digit", "\u2460", []search.Term{word("\u2460")}, nil},
		{"a vulgar fraction", "\u00bd", []search.Term{word("\u00bd")}, nil},
		{"a symbol that folds to letters", "\u2103", []search.Term{word("\u2103")}, nil},
		{"an Ethiopic number", "\u1372", nil, search.ErrQueryEmpty},
		{"a runic number", "\u16ee", nil, search.ErrQueryEmpty},
		{"a cuneiform number", "\U00012400", nil, search.ErrQueryEmpty},
		{"a Tibetan half number", "\u0f2a", nil, search.ErrQueryEmpty},
		{"a Bengali currency numerator", "\u09f4", nil, search.ErrQueryEmpty},
		{"a Coptic fraction", "\u2cfd", nil, search.ErrQueryEmpty},
		{"an Aegean number", "\U00010107", nil, search.ErrQueryEmpty},
		{"numbers that give no token, beside a word", "\u1372 tea \u16ee", []search.Term{word("tea")}, nil},
		{"a tatweel", "\u0640", nil, search.ErrQueryEmpty},
		{"a CJK radical", "\u2e80", []search.Term{word("\u2e80")}, nil},
		{"a Hangzhou numeral", "\u3021", []search.Term{word("\u3021")}, nil},
		{"a mark that folds to a letter", "\u0345", []search.Term{word("\u0345")}, nil},
		{"a letter whose folded form is a mark", "\ufe70", nil, search.ErrQueryEmpty},
		{"a digit with a keycap", "1\ufe0f\u20e3", []search.Term{word("1\ufe0f\u20e3")}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q, err := search.ParseQuery(tc.text)
			if !errors.Is(err, tc.err) {
				t.Fatalf("ParseQuery(%q): %v, want %v", tc.text, err, tc.err)
			}
			if got := q.Terms(); !slices.Equal(got, tc.terms) {
				t.Errorf("ParseQuery(%q) = %q, want %q", tc.text, got, tc.terms)
			}
		})
	}
}

func TestQueryString(t *testing.T) {
	for _, tc := range []struct{ text, want string }{
		{"go lang", "go lang"},
		{`  "exact   phrase"x `, `"exact phrase" x`},
		{`"unbalanced`, "unbalanced"},
		{"a !!! b", "a b"},
	} {
		q, err := search.ParseQuery(tc.text)
		if err != nil {
			t.Fatalf("ParseQuery(%q): %v", tc.text, err)
		}
		if got := q.String(); got != tc.want {
			t.Errorf("ParseQuery(%q).String() = %q, want %q", tc.text, got, tc.want)
		}
	}
}

func TestWordsQuotesEveryTerm(t *testing.T) {
	for _, tc := range []struct{ text, want string }{
		{"go lang", `"go" "lang"`},
		{`"exact phrase" x`, `"exact phrase" "x"`},
		{"NEAR(a b)", `"NEAR(a" "b)"`},
		{"title:go -x AND y*", `"title:go" "-x" "AND" "y*"`},
	} {
		q, err := search.ParseQuery(tc.text)
		if err != nil {
			t.Fatalf("ParseQuery(%q): %v", tc.text, err)
		}
		if got := q.Words(); got != tc.want {
			t.Errorf("ParseQuery(%q).Words() = %q, want %q", tc.text, got, tc.want)
		}
	}
	for _, tc := range queryCases {
		q, err := search.ParseQuery(tc.text)
		if err != nil {
			continue
		}
		if w := q.Words(); !quoted.MatchString(w) {
			t.Errorf("ParseQuery(%q).Words() = %q, not quoted terms", tc.text, w)
		}
	}
}

func TestSubstringsNeedThreeCharacters(t *testing.T) {
	for _, tc := range []struct {
		text, want string
		ok         bool
	}{
		{"go", "", false},
		{"go lang", `"lang"`, true},
		{"東京都", `"東京都"`, true},
		{"東京", "", false},
		{`go "c d" lang`, `"c d" "lang"`, true},
		{"été", `"été"`, true},
	} {
		q, err := search.ParseQuery(tc.text)
		if err != nil {
			t.Fatalf("ParseQuery(%q): %v", tc.text, err)
		}
		got, ok := q.Substrings()
		if got != tc.want || ok != tc.ok {
			t.Errorf("ParseQuery(%q).Substrings() = %q, %t, want %q, %t", tc.text, got, ok, tc.want, tc.ok)
		}
	}
}

func TestTermsIsACopy(t *testing.T) {
	q, err := search.ParseQuery("a b")
	if err != nil {
		t.Fatal(err)
	}
	q.Terms()[0] = word("changed")
	if got := q.Terms(); !slices.Equal(got, []search.Term{word("a"), word("b")}) {
		t.Errorf("Terms after changing its result = %q", got)
	}
}

func TestZeroQuery(t *testing.T) {
	var q search.Query
	if len(q.Terms()) != 0 || q.String() != "" || q.Words() != "" {
		t.Errorf("zero Query: Terms %q, String %q, Words %q, want none", q.Terms(), q.String(), q.Words())
	}
	if s, ok := q.Substrings(); ok || s != "" {
		t.Errorf("zero Query: Substrings = %q, %t, want none", s, ok)
	}
}

func TestQueryValues(t *testing.T) {
	if search.MaxQueryRunes != 200 || search.MaxTerms != 10 || search.MaxTermRunes != 64 || search.SnippetTokens != 30 {
		t.Errorf("limits %d, %d, %d, %d, want 200, 10, 64, 30",
			search.MaxQueryRunes, search.MaxTerms, search.MaxTermRunes, search.SnippetTokens)
	}
	if search.WeightTitle != 10 || search.WeightTags != 5 || search.WeightText != 1 {
		t.Errorf("weights %d, %d, %d, want 10, 5, 1", search.WeightTitle, search.WeightTags, search.WeightText)
	}
	if search.MarkOpen != "\x02" || search.MarkClose != "\x03" {
		t.Errorf("marks %q, %q, want U+0002, U+0003", search.MarkOpen, search.MarkClose)
	}
}

func TestClean(t *testing.T) {
	for _, tc := range []struct{ text, want string }{
		{"", ""},
		{"plain text", "plain text"},
		{"a\nb\tc\r\nd\ve\ff\u0085g", "a b c  d e f g"},
		{"a\x00b\x01c\x1bd\x7fe\u0080f\u009fg", "abcdefg"},
		{"\u2028kept\u200d", "\u2028kept\u200d"},
		{"a\xffb", "ab"},
	} {
		if got := search.Clean(tc.text); got != tc.want {
			t.Errorf("Clean(%q) = %q, want %q", tc.text, got, tc.want)
		}
	}
}

func TestCleanRemovesMarks(t *testing.T) {
	text := "a" + search.MarkOpen + "b" + search.MarkClose + "c\n" + search.MarkClose
	got := search.Clean(text)
	if strings.Contains(got, search.MarkOpen) || strings.Contains(got, search.MarkClose) {
		t.Errorf("Clean(%q) = %q, which holds a mark", text, got)
	}
	if got != "abc " {
		t.Errorf("Clean(%q) = %q, want %q", text, got, "abc ")
	}
}
