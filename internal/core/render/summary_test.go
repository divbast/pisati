// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/pisati-platform/pisati/internal/core/render"
)

func TestExcerptAndNosig(t *testing.T) {
	r := newRenderer(t)
	for _, tc := range []struct {
		name, text, excerpt string
		hidden              bool
	}{
		{"no more", "a\n\nb", "", false},
		{"more", "a #x\n\n<!--more-->\n\nb", `<p>a <a class="hashtag" href="/mira/tag/x" rel="ugc nofollow">#x</a></p>` + "\n", false},
		{"more in code", "a\n\n```\n<!--more-->\n```\n\nb", "", false},
		{"more inline", "a <!--more--> b", "", false},
		{"more with more text", "a\n\n<!--more--> x\n\nb", "", false},
		{"first more", "a\n\n<!--more-->\n\nb\n\n<!--more-->\n\nc", "<p>a</p>\n", false},
		{"nosig block", "a\n\n<!--nosig-->", "", true},
		{"nosig inline", "a <!--nosig--> b", "", true},
		{"nosig in code", "`<!--nosig-->`", "", false},
		{"nosig with more text", "<!--nosig x-->", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := renderText(t, r, tc.text, render.TrustSafe)
			if out.Excerpt.String() != tc.excerpt {
				t.Errorf("excerpt of %q = %q, want %q", tc.text, out.Excerpt, tc.excerpt)
			}
			if out.Excerpt.IsZero() != (tc.excerpt == "") {
				t.Errorf("excerpt of %q: IsZero %t", tc.text, out.Excerpt.IsZero())
			}
			if got := out.Signature == render.SignatureHidden; got != tc.hidden {
				t.Errorf("signature of %q hidden: %t, want %t", tc.text, got, tc.hidden)
			}
			if strings.Contains(out.Body.String(), "<!--") {
				t.Errorf("%q renders a comment: %q", tc.text, out.Body)
			}
		})
	}
}

func TestSummaryAndDisplayTitle(t *testing.T) {
	r := newRenderer(t)
	words := strings.Repeat("word ", 60)
	for _, tc := range []struct {
		name, text, summary, title string
	}{
		{"empty", "", "", ""},
		{"one sentence", "Hello world. More here.", "Hello world. More here.", "Hello world."},
		{"no end", "Hello world", "Hello world", "Hello world"},
		{"question", "Why? Because.", "Why? Because.", "Why?"},
		{"ellipsis", "Wait… then", "Wait… then", "Wait…"},
		{"full stop inside a word", "v1.2 is out. Yes.", "v1.2 is out. Yes.", "v1.2 is out."},
		{"Japanese at the end", "日本語です。", "日本語です。", "日本語です。"},
		{"Japanese mid text", "これは。あれ", "これは。あれ", "これは。"},
		{"full-width question mid text", "本当？はい", "本当？はい", "本当？"},
		{"full stop mid text", "a.b c", "a.b c", "a.b c"},
		{"full-width marks", "本当！ はい", "本当！ はい", "本当！"},
		{"Markdown", "# Title *here*\n\nText `code` [link](https://e.org).", "Title here Text code link.", "Title here Text code link."},
		{"code block left out", "```\ncode\n```\n\nText.", "Text.", "Text."},
		{"raw HTML left out", "<div>x</div>\n\na <b>b</b>", "a b", "a b"},
		{"line breaks", "a\nb  \nc", "a b c", "a b c"},
		{"bidi controls dropped", "a\u202Eb\u2066c.", "abc.", "abc."},
		{"joiners kept", "می\u200Cخواهم", "می\u200Cخواهم", "می\u200Cخواهم"},
		{"long title", words, strings.TrimSpace(strings.Repeat("word ", 39)) + "…", strings.TrimSpace(strings.Repeat("word ", 15)) + "…"},
		{"long word", strings.Repeat("x", 300), strings.Repeat("x", 199) + "…", strings.Repeat("x", 79) + "…"},
		{"footnote left out", "a[^1]\n\n[^1]: note", "a", "a"},
		{"hashtag and mention", "#go @a@e.org", "#go @a@e.org", "#go @a@e.org"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := renderText(t, r, tc.text, render.TrustSafe)
			if out.Summary != tc.summary {
				t.Errorf("summary of %q = %q, want %q", tc.text, out.Summary, tc.summary)
			}
			if out.DisplayTitle != tc.title {
				t.Errorf("display title of %q = %q, want %q", tc.text, out.DisplayTitle, tc.title)
			}
			if n := utf8.RuneCountInString(out.Summary); n > render.SummaryRunes {
				t.Errorf("summary of %d characters", n)
			}
			if n := utf8.RuneCountInString(out.DisplayTitle); n > render.DisplayTitleRunes {
				t.Errorf("display title of %d characters", n)
			}
			if strings.ContainsFunc(out.DisplayTitle, render.BreaksLine) {
				t.Errorf("display title %q breaks its line", out.DisplayTitle)
			}
		})
	}
	t.Run("code font", func(t *testing.T) {
		in := input(t, "a = b. c\nd", render.TrustSafe)
		in.Font = render.FontCode
		out, err := r.Render(in, nil)
		if err != nil {
			t.Fatalf("Render: %v", err)
		}
		if out.Summary != "a = b. c d" || out.DisplayTitle != "a = b." {
			t.Fatalf("summary %q, display title %q", out.Summary, out.DisplayTitle)
		}
	})
}

// TestSubscribeMarkOnlyTopLevel: <!--emailsub--> as an HTML block of its
// own at the top of a text becomes the subscribe placeholder; in a line
// of text, in code, in a list or a quote, or with more text, it stays
// text or goes with the comments. The placeholder's own bytes, written
// by a writer, are never kept.
func TestSubscribeMarkOnlyTopLevel(t *testing.T) {
	r := newRenderer(t)
	for _, tc := range []struct {
		name, text string
		trust      render.Trust
		want       int
	}{
		{"block", "a\n\n<!--emailsub-->\n\nb", render.TrustSafe, 1},
		{"block rich", "a\n\n<!--emailsub-->\n\nb", render.TrustRich, 1},
		{"padded", "a\n\n<!--emailsub-->  \n\nb", render.TrustSafe, 1},
		{"first only", "<!--emailsub-->\n\na\n\n<!--emailsub-->", render.TrustSafe, 1},
		{"in a paragraph", "a <!--emailsub--> b", render.TrustSafe, 0},
		{"in code", "a\n\n```\n<!--emailsub-->\n```", render.TrustSafe, 0},
		{"in a code span", "a `<!--emailsub-->` b", render.TrustSafe, 0},
		{"in a quote", "> <!--emailsub-->", render.TrustSafe, 0},
		{"in a list", "- <!--emailsub-->", render.TrustSafe, 0},
		{"with more text", "<!--emailsub--> x", render.TrustSafe, 0},
		{"another mark", "<!--emailsub x-->", render.TrustSafe, 0},
		{"written markup", `<div data-pisati="subscribe"></div>`, render.TrustSafe, 0},
		{"written markup rich", `<div data-pisati="subscribe"></div>`, render.TrustRich, 0},
		{"written markup in a link", `<a href="/x"><div data-pisati="subscribe"></div></a>`, render.TrustRich, 0},
		{"written markup in a table", "<table><tr><td><div data-pisati=\"subscribe\"></div></td></tr></table>", render.TrustRich, 0},
		{"written markup in text", "`<div data-pisati=\"subscribe\"></div>`", render.TrustSafe, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := renderText(t, r, tc.text, tc.trust)
			body := out.Body.String()
			if got := strings.Count(body, render.SubscribePlaceholder); got != tc.want {
				t.Errorf("Body of %q holds the placeholder %d times, want %d: %s", tc.text, got, tc.want, out.Body)
			}
			// A mark shown as code is escaped, and no leftover.
			if strings.Contains(body, "subscribe-") || strings.Contains(body, "<!--emailsub") {
				t.Errorf("Body of %q holds a leftover: %s", tc.text, out.Body)
			}
		})
	}
}

// TestSubscribeInExcerpt: a mark before <!--more--> is in the excerpt
// too, as the same placeholder.
func TestSubscribeInExcerpt(t *testing.T) {
	r := newRenderer(t)
	out := renderText(t, r, "a\n\n<!--emailsub-->\n\n<!--more-->\n\nb", render.TrustSafe)
	if !strings.Contains(out.Excerpt.String(), render.SubscribePlaceholder) {
		t.Errorf("Excerpt = %q, want the placeholder", out.Excerpt)
	}
}

func TestRemoveSubscribe(t *testing.T) {
	in := "<p>a</p>\n" + render.SubscribePlaceholder + "\n<p>b</p>"
	if got, want := render.RemoveSubscribe(in), "<p>a</p>\n\n<p>b</p>"; got != want {
		t.Errorf("RemoveSubscribe = %q, want %q", got, want)
	}
	if render.SubscribePlaceholder != `<div data-pisati="subscribe"></div>` {
		t.Errorf("SubscribePlaceholder = %q", render.SubscribePlaceholder)
	}
	if got := render.RemoveSubscribe("<p>a</p>"); got != "<p>a</p>" {
		t.Errorf("RemoveSubscribe changed text without it: %q", got)
	}
}
