// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package search_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/pisati-platform/pisati/internal/core/search"
)

// FuzzParseQuery holds ParseQuery's promises for any text: it never
// panics; it gives one of its two errors or a query of 1 to MaxTerms
// terms, each of 1 to MaxTermRunes characters, which ParseQuery keeps
// as it is when it is typed alone; Words is always quoted terms, and Substrings too when it gives
// any; and the query written out by String fits the box and reads back
// as the same terms.
func FuzzParseQuery(f *testing.F) {
	for _, tc := range queryCases {
		f.Add(tc.text)
	}
	for _, s := range []string{`"a""b"`, `"""a"`, "a\u2028b", `x"`, "NEAR(a b, 2)", "a:b:c", "\u0301\u0301", "\u0345", "\u2103 \u1372"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, text string) {
		q, err := search.ParseQuery(text)
		if err != nil {
			if !errors.Is(err, search.ErrQueryEmpty) && !errors.Is(err, search.ErrQueryTooLong) {
				t.Fatalf("ParseQuery(%q): %v, an error of no kind it names", text, err)
			}
			if len(q.Terms()) != 0 {
				t.Fatalf("ParseQuery(%q) refused it, but gave %q", text, q.Terms())
			}
			return
		}
		terms := q.Terms()
		if len(terms) == 0 || len(terms) > search.MaxTerms {
			t.Fatalf("ParseQuery(%q) gave %d terms", text, len(terms))
		}
		long := false
		for _, term := range terms {
			n := utf8.RuneCountInString(term.Text)
			if n == 0 || n > search.MaxTermRunes || !utf8.ValidString(term.Text) ||
				strings.ContainsFunc(term.Text, unicode.IsControl) {
				t.Fatalf("ParseQuery(%q) gave the term %q", text, term.Text)
			}
			if alone, err := search.ParseQuery(typedAlone(term)); err != nil || !slices.Equal(alone.Terms(), []search.Term{term}) {
				t.Fatalf("ParseQuery(%q) gave the term %q, which typed alone gives %q, %v", text, term.Text, alone.Terms(), err)
			}
			long = long || n >= 3
		}
		if w := q.Words(); !quoted.MatchString(w) {
			t.Fatalf("ParseQuery(%q).Words() = %q, not quoted terms", text, w)
		}
		if s, ok := q.Substrings(); ok != long || (ok && !quoted.MatchString(s)) {
			t.Fatalf("ParseQuery(%q).Substrings() = %q, %t", text, s, ok)
		}
		written := q.String()
		if utf8.RuneCountInString(written) > search.MaxQueryRunes {
			t.Fatalf("ParseQuery(%q).String() = %q, longer than the box takes", text, written)
		}
		again, err := search.ParseQuery(written)
		if err != nil {
			t.Fatalf("ParseQuery(%q), read back from %q: %v", written, text, err)
		}
		if !slices.Equal(again.Terms(), terms) {
			t.Fatalf("ParseQuery(%q) = %q, but its String %q reads back as %q", text, terms, written, again.Terms())
		}
	})
}

// typedAlone returns the term as a person would type it alone: a phrase
// in double quotes.
func typedAlone(term search.Term) string {
	if term.Phrase == search.Phrase {
		return `"` + term.Text + `"`
	}
	return term.Text
}

// FuzzSegments holds Segments' promises for any snippet: its texts
// joined are the snippet with its marks removed, and no segment is
// empty, holds a mark, or has the same mark as the one before it.
func FuzzSegments(f *testing.F) {
	const o, c = search.MarkOpen, search.MarkClose
	for _, s := range []string{
		"", "plain", "a " + o + "b" + c + " c", o + "a" + o + "b" + c + "c" + c, c + "a" + o + "b",
		"<script>" + o + "x" + c + "</script>", "\xff" + o + "\xfe" + c, o + c + o + c,
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, snippet string) {
		segments := search.Segments(snippet)
		var b strings.Builder
		for i, s := range segments {
			if s.Text == "" || strings.ContainsAny(s.Text, o+c) || (i > 0 && segments[i-1].Marked == s.Marked) {
				t.Fatalf("Segments(%q) = %q, whose part %d is %q", snippet, segments, i, s)
			}
			b.WriteString(s.Text)
		}
		if want := strings.NewReplacer(o, "", c, "").Replace(snippet); b.String() != want {
			t.Fatalf("Segments(%q) joined = %q, want %q", snippet, b.String(), want)
		}
	})
}
