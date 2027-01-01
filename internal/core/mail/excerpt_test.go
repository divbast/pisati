// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mail_test

import (
	"errors"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"github.com/pisati-platform/pisati/internal/core/mail"
)

// para returns a paragraph of n words.
func para(n int, word string) string {
	return "<p>" + strings.TrimSpace(strings.Repeat(word+" ", n)) + "</p>"
}

// TestExcerptTable: a stored excerpt wins; otherwise whole top-level
// blocks are taken until their words reach the count, always at least
// one, with a CJK character counted as a word.
func TestExcerptTable(t *testing.T) {
	p60 := para(60, "word")
	cjk100 := "<p>" + strings.Repeat("字", 100) + "</p>"
	cases := []struct {
		name, mail, stored string
		words              int
		want               string
	}{
		{"a stored excerpt wins", p60 + p60, "<p>Before the fold.</p>", mail.ExcerptWords, "<p>Before the fold.</p>"},
		{"a blank stored excerpt does not", p60, " \n", mail.ExcerptWords, p60},
		{
			"150 reached at the third of 60-word paragraphs", p60 + "\n" + p60 + "\n" + p60 + "\n" + p60, "", mail.ExcerptWords,
			p60 + "\n" + p60 + "\n" + p60,
		},
		{"exactly 150 stops there", para(75, "w") + para(75, "w") + p60, "", mail.ExcerptWords, para(75, "w") + para(75, "w")},
		{"one 400-word paragraph alone", para(400, "long") + p60, "", mail.ExcerptWords, para(400, "long")},
		{"at least one block", "\n" + p60 + p60, "", 0, "\n" + p60},
		{
			"CJK characters are words", cjk100 + "<p>" + strings.Repeat("字", 60) + "</p><p>more</p>", "", mail.ExcerptWords,
			cjk100 + "<p>" + strings.Repeat("字", 60) + "</p>",
		},
		{
			"a word beside CJK counts once", "<p>" + strings.Repeat("Go言語 ", 50) + "</p><p>next</p>", "", mail.ExcerptWords,
			"<p>" + strings.Repeat("Go言語 ", 50) + "</p>",
		},
		{
			"kana and hangul are CJK", "<p>" + strings.Repeat("かな한", 50) + "</p><p>next</p>", "", mail.ExcerptWords,
			"<p>" + strings.Repeat("かな한", 50) + "</p>",
		},
		{
			"markup between words is not a word", "<p>" + strings.Repeat("<em>a</em> ", 149) + "</p><p>b c</p><p>d</p>", "",
			mail.ExcerptWords, "<p>" + strings.Repeat("<em>a</em> ", 149) + "</p><p>b c</p>",
		},
		{
			"a list is one block", "<ul><li>" + strings.Repeat("x ", 200) + "</li></ul><p>after</p>", "", mail.ExcerptWords,
			"<ul><li>" + strings.Repeat("x ", 200) + "</li></ul>",
		},
		{"empty", "", "", mail.ExcerptWords, ""},
		{"short whole", "<p>a b</p>\n<p>c</p>\n", "", mail.ExcerptWords, "<p>a b</p>\n<p>c</p>\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := mail.Excerpt(c.mail, c.stored, c.words)
			if err != nil {
				t.Fatalf("Excerpt = %v", err)
			}
			if got != c.want {
				t.Errorf("Excerpt = %q, want %q", got, c.want)
			}
		})
	}
	if mail.ExcerptWords != 150 {
		t.Errorf("ExcerptWords = %d, want 150", mail.ExcerptWords)
	}
	if _, err := mail.Excerpt(strings.Repeat("<div>", 600), "", mail.ExcerptWords); !errors.Is(err, mail.ErrTooDeep) {
		t.Errorf("Excerpt of 600 nested divs = %v, want ErrTooDeep", err)
	}
}

// FuzzExcerpt: with no stored excerpt, what Excerpt gives is the input's
// first top-level nodes, each written again as the parser reads it, and
// at least the first that is not blank.
func FuzzExcerpt(f *testing.F) {
	for _, s := range []string{"", "<p>a</p><p>b</p>", "\n<p>x</p>\n", "text <b>bold</b> more", "<ul><li>a</li></ul>字字"} {
		f.Add(s, 2)
	}
	f.Fuzz(func(t *testing.T, s string, words int) {
		nodes, err := html.ParseFragment(strings.NewReader(s), bodyNode())
		got, xerr := mail.Excerpt(s, "", words)
		if err != nil {
			if !errors.Is(xerr, mail.ErrTooDeep) {
				t.Fatalf("Excerpt(%q) = %v, want ErrTooDeep", s, xerr)
			}
			return
		}
		if xerr != nil {
			t.Fatalf("Excerpt(%q) = %v", s, xerr)
		}
		var b strings.Builder
		seen := false
		for _, n := range nodes {
			if b.String() == got && seen {
				return
			}
			if err := html.Render(&b, n); err != nil {
				t.Fatal(err)
			}
			if n.Type != html.TextNode || strings.TrimSpace(n.Data) != "" {
				seen = true
			}
		}
		if b.String() != got {
			t.Fatalf("Excerpt(%q, %d) = %q, not a prefix of whole top-level nodes", s, words, got)
		}
	})
}
