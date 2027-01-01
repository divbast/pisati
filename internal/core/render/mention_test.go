// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/core/render"
)

// links returns the MentionLinks of m, and fails the test on an error.
func links(t testing.TB, m map[string]string) render.MentionLinks {
	t.Helper()
	l, err := render.NewMentionLinks(m)
	if err != nil {
		t.Fatalf("NewMentionLinks(%v): %v", m, err)
	}
	return l
}

// TestMentionRendersAsLink: a mention with a link renders as a link to it,
// of class u-url mention, as written, its key found whatever its case; one
// without stays a span; an @ inside code, or a mention inside a link,
// stays text. The safe set's links carry ugc nofollow, as every other
// link of it does.
func TestMentionRendersAsLink(t *testing.T) {
	r := newRenderer(t)
	l := links(t, map[string]string{
		"@alice@example.org": "https://example.org/users/alice",
		"@bob@Example.ORG":   "https://example.org/@bob?x=1&y=2",
	})
	for _, tc := range []struct {
		name, text string
		trust      render.Trust
		want       []string
		not        []string
	}{
		{
			name: "linked", text: "hi @alice@example.org.", trust: render.TrustSafe,
			want: []string{`<a class="u-url mention" href="https://example.org/users/alice" rel="ugc nofollow">@alice@example.org</a>.`},
			not:  []string{`<span class="mention">`},
		},
		{
			name: "linked whatever its case", text: "@Alice@EXAMPLE.org and @BOB@example.org", trust: render.TrustSafe,
			want: []string{
				`<a class="u-url mention" href="https://example.org/users/alice" rel="ugc nofollow">@Alice@EXAMPLE.org</a>`,
				`<a class="u-url mention" href="https://example.org/@bob?x=1&amp;y=2" rel="ugc nofollow">@BOB@example.org</a>`,
			},
		},
		{
			name: "rich set", text: "@alice@example.org", trust: render.TrustRich,
			want: []string{`<a class="u-url mention" href="https://example.org/users/alice">@alice@example.org</a>`},
			not:  []string{"nofollow"},
		},
		{
			name: "unlinked", text: "@carol@example.org and @alice@example.org", trust: render.TrustSafe,
			want: []string{`<span class="mention">@carol@example.org</span>`, `class="u-url mention"`},
		},
		{
			name: "inside code", text: "`@alice@example.org`", trust: render.TrustSafe,
			want: []string{`<code>@alice@example.org</code>`},
			not:  []string{"mention"},
		},
		{
			name: "inside a fenced block", text: "```\n@alice@example.org\n```", trust: render.TrustSafe,
			want: []string{`@alice@example.org`},
			not:  []string{"mention"},
		},
		{
			name: "inside a link", text: "[@alice@example.org](https://example.net/)", trust: render.TrustSafe,
			want: []string{`<a href="https://example.net/" rel="ugc nofollow">@alice@example.org</a>`},
			not:  []string{"mention"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := input(t, tc.text, tc.trust)
			in.Mentions = l
			out, err := r.Render(in, nil)
			if err != nil {
				t.Fatalf("Render: %v", err)
			}
			body := out.Body.String()
			for _, w := range tc.want {
				if !strings.Contains(body, w) {
					t.Errorf("%q renders as %q, want it to hold %q", tc.text, body, w)
				}
			}
			for _, n := range tc.not {
				if strings.Contains(body, n) {
					t.Errorf("%q renders as %q, which holds %q", tc.text, body, n)
				}
			}
		})
	}

	// The zero MentionLinks links nothing: every mention is a span.
	out := renderText(t, r, "@alice@example.org", render.TrustSafe)
	if want := `<span class="mention">@alice@example.org</span>`; !strings.Contains(out.Body.String(), want) {
		t.Errorf("with no links, a mention renders as %q, want %q", out.Body, want)
	}
}

// TestMentionLinksAreHTTPS: NewMentionLinks takes only mentions, each
// once whatever its case, to absolute https addresses of ASCII with a
// host and no user information, of at most 2,048 bytes; and it copies
// what it is given.
func TestMentionLinksAreHTTPS(t *testing.T) {
	for _, tc := range []struct {
		name, mention, link string
	}{
		{"http", "@a@e.org", "http://e.org/users/a"},
		{"relative", "@a@e.org", "/users/a"},
		{"no scheme", "@a@e.org", "//e.org/users/a"},
		{"another scheme", "@a@e.org", "javascript:alert(1)"},
		{"mailto", "@a@e.org", "mailto:a@e.org"},
		{"no host", "@a@e.org", "https:///users/a"},
		{"user information", "@a@e.org", "https://u:p@e.org/users/a"},
		{"not ASCII", "@a@e.org", "https://e.org/users/ä"},
		{"a space", "@a@e.org", "https://e.org/users/a b"},
		{"a control character", "@a@e.org", "https://e.org/users/a\n"},
		{"too long", "@a@e.org", "https://e.org/" + strings.Repeat("a", 2049-len("https://e.org/"))},
		{"empty", "@a@e.org", ""},
		{"not a mention", "a@e.org", "https://e.org/users/a"},
		{"no host in the mention", "@a", "https://e.org/users/a"},
		{"one label", "@a@e", "https://e.org/users/a"},
		{"more after the mention", "@a@e.org x", "https://e.org/users/a"},
		{"empty mention", "", "https://e.org/users/a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := render.NewMentionLinks(map[string]string{tc.mention: tc.link}); !errors.Is(err, render.ErrMentionLink) {
				t.Errorf("NewMentionLinks(%q: %q) = %v, want ErrMentionLink", tc.mention, tc.link, err)
			}
		})
	}
	if _, err := render.NewMentionLinks(map[string]string{
		"@a@e.org": "https://e.org/users/a", "@A@E.org": "https://e.org/users/a",
	}); !errors.Is(err, render.ErrMentionLink) {
		t.Errorf("one mention twice, in two cases: %v, want ErrMentionLink", err)
	}
	longest := "https://e.org/" + strings.Repeat("a", 2048-len("https://e.org/"))
	for _, ok := range []string{"https://e.org/users/a", "https://E.ORG/@a", "HTTPS://e.org/%C3%A4", longest, "https://xn--bcher-kva.example/@a"} {
		if _, err := render.NewMentionLinks(map[string]string{"@a@e.org": ok}); err != nil {
			t.Errorf("NewMentionLinks of %q: %v, want it taken", ok, err)
		}
	}
	if _, err := render.NewMentionLinks(nil); err != nil {
		t.Errorf("NewMentionLinks(nil): %v, want no links", err)
	}

	// The caller's map changed afterwards changes nothing.
	m := map[string]string{"@a@e.org": "https://e.org/users/a"}
	l := links(t, m)
	m["@a@e.org"] = "https://e.org/users/other"
	m["@b@e.org"] = "https://e.org/users/b"
	in := input(t, "@a@e.org @b@e.org", render.TrustSafe)
	in.Mentions = l
	out, err := newRenderer(t).Render(in, nil)
	if err != nil {
		t.Fatal(err)
	}
	if body := out.Body.String(); !strings.Contains(body, `href="https://e.org/users/a"`) ||
		!strings.Contains(body, `<span class="mention">@b@e.org</span>`) {
		t.Errorf("after the caller's map changed, the render is %q, want the links as given", body)
	}
}

// TestMentionsAsRenderRecords: Mentions finds the mentions Render records,
// in the same order and spellings, with maths off and on, for every font:
// none for the code font; and it refuses what Tags refuses.
func TestMentionsAsRenderRecords(t *testing.T) {
	r := newRenderer(t)
	for _, text := range []string{
		"", "@a@e.org and @b@e.org, @A@E.org again", "`@code@e.org` and @real@e.org", "[@link@e.org](u) @after@e.org",
		"$@x@e.org$ and @y@e.org", "## About @h@e.org\n\n- @l@e.org\n\n> @q@e.org", "before <!--more--> @after@e.org",
	} {
		for _, font := range []render.Font{
			render.FontSerif, render.FontSans, render.FontMono, render.FontWrap, render.FontCode,
		} {
			for _, sw := range []render.MathsSwitch{render.MathsOff, render.MathsOn} {
				in := input(t, text, render.TrustSafe)
				in.Font, in.Maths = font, sw
				out, err := r.Render(in, render.MathsFunc(fakeMaths))
				if err != nil {
					t.Fatalf("Render(%q): %v", text, err)
				}
				got, err := r.Mentions(text, font, sw)
				if err != nil {
					t.Fatalf("Mentions(%q, %v, %v): %v", text, font, sw, err)
				}
				if !slices.Equal(got, out.Mentions) {
					t.Errorf("Mentions(%q, %v, %v) = %v, want Render's %v", text, font, sw, got, out.Mentions)
				}
			}
		}
	}
	if _, err := r.Mentions(strings.Repeat("a", render.MaxTextBytes+1), render.FontSerif, render.MathsOff); !errors.Is(err,
		render.ErrTextTooLong) {
		t.Errorf("Mentions of a text too long: %v, want ErrTextTooLong", err)
	}
	plain, err := render.New(render.Config{Clock: time.Now})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := plain.Mentions("@a@e.org", render.FontSerif, render.MathsOn); !errors.Is(err, render.ErrNoMaths) {
		t.Errorf("Mentions with maths on and no maths parser: %v, want ErrNoMaths", err)
	}
}
