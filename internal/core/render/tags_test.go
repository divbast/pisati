// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/core/render"
)

func TestHashtags(t *testing.T) {
	r := newRenderer(t)
	for _, tc := range []struct {
		name, text string
		// tags are the tags recorded, each as written=key.
		tags []string
		// link is a hashtag link the body must hold, if any.
		link string
	}{
		{"one", "#tag", []string{"tag=tag"}, `<a class="hashtag" href="/mira/tag/tag" rel="ugc nofollow">#tag</a>`},
		{"first spelling", "#Tag #tag", []string{"Tag=tag"}, `href="/mira/tag/tag" rel="ugc nofollow">#tag</a>`},
		{"digits only", "#123", nil, ""},
		{"inside a word", "a#b", nil, ""},
		{"an entity", "&#35;x", nil, ""},
		{"code", "`#x`", nil, ""},
		{"link text", "[#x](u)", nil, ""},
		{"inside a URL", "https://e.org/#x", nil, ""},
		{"Japanese", "#日本", []string{"日本=日本"}, `href="/mira/tag/%E6%97%A5%E6%9C%AC"`},
		{"underscore", "#a_b", []string{"a_b=a_b"}, ""},
		{"a non-joiner inside", "#می\u200Cخواهم", []string{"می\u200Cخواهم=میخواهم"}, ""},
		{"a non-joiner at the end", "#می\u200C x", []string{"می=می"}, ""},
		{"two non-joiners", "#می\u200C\u200Cخواهم", []string{"می=می"}, ""},
		{"a non-joiner first", "#\u200Cمی", nil, ""},
		{"folded", "#Straße", []string{"Straße=strasse"}, ""},
		{"after a bracket", "(#x)", []string{"x=x"}, ""},
		{"in a heading", "## About #go", []string{"go=go"}, `<a class="hashtag"`},
		{"too long", "#" + strings.Repeat("a", render.MaxTagRunes+1), nil, ""},
		{"longest", "#" + strings.Repeat("a", render.MaxTagRunes), []string{strings.Repeat("a", render.MaxTagRunes) + "=" + strings.Repeat("a", render.MaxTagRunes)}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := renderText(t, r, tc.text, render.TrustSafe)
			var got []string
			for _, tg := range out.Tags {
				got = append(got, tg.Written()+"="+tg.Key())
			}
			if !slices.Equal(got, tc.tags) {
				t.Errorf("%q records tags %v, want %v", tc.text, got, tc.tags)
			}
			if tc.link != "" && !strings.Contains(out.Body.String(), tc.link) {
				t.Errorf("%q renders as %q, want it to hold %q", tc.text, out.Body, tc.link)
			}
			if len(tc.tags) == 0 && strings.Contains(out.Body.String(), "hashtag") {
				t.Errorf("%q renders a hashtag: %q", tc.text, out.Body)
			}
		})
	}
	t.Run("at most MaxTags", func(t *testing.T) {
		var b strings.Builder
		for i := range render.MaxTags + 1 {
			fmt.Fprintf(&b, "#t%d ", i)
		}
		out := renderText(t, r, b.String(), render.TrustSafe)
		if len(out.Tags) != render.MaxTags {
			t.Fatalf("%d tags, want %d", len(out.Tags), render.MaxTags)
		}
		if got := strings.Count(out.Body.String(), `class="hashtag"`); got != render.MaxTags+1 {
			t.Fatalf("%d hashtag links, want %d", got, render.MaxTags+1)
		}
	})
	t.Run("base path at the root", func(t *testing.T) {
		root, err := render.ParseBasePath("/")
		if err != nil {
			t.Fatalf("ParseBasePath: %v", err)
		}
		in := input(t, "#x", render.TrustRich)
		in.Base = root
		out, err := r.Render(in, nil)
		if err != nil {
			t.Fatalf("Render: %v", err)
		}
		if want := `<a class="hashtag" href="/tag/x">#x</a>`; !strings.Contains(out.Body.String(), want) {
			t.Fatalf("%q does not hold %q", out.Body, want)
		}
	})
}

func TestMentions(t *testing.T) {
	r := newRenderer(t)
	for _, tc := range []struct {
		name, text, want string
		mentions         []string
	}{
		{"mention", "hi @alice@example.org.", `<span class="mention">@alice@example.org</span>.`, []string{"@alice@example.org"}},
		{"email", "alice@example.org", `<a href="mailto:alice@example.org" rel="ugc nofollow">alice@example.org</a>`, nil},
		{"no host", "@alice", "@alice", nil},
		{"one label", "@alice@host", "@alice@host", nil},
		{"twice", "@a@e.org @A@E.org", `<span class="mention">@A@E.org</span>`, []string{"@a@e.org"}},
		{"in a link", "[@a@e.org](https://e.org)", `>@a@e.org</a>`, nil},
		{"in code", "`@a@e.org`", `<code>@a@e.org</code>`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := renderText(t, r, tc.text, render.TrustSafe)
			if !strings.Contains(out.Body.String(), tc.want) {
				t.Errorf("%q renders as %q, want it to hold %q", tc.text, out.Body, tc.want)
			}
			var got []string
			for _, m := range out.Mentions {
				got = append(got, m.String())
			}
			if !slices.Equal(got, tc.mentions) {
				t.Errorf("%q records mentions %v, want %v", tc.text, got, tc.mentions)
			}
		})
	}
}

// TestTagsAsRenderRecords: Tags finds the tags Render records, in the
// same order and spellings, with maths off and on, for every font: none
// for the code font, which parses nothing; and it refuses a text too
// long, as Render does.
func TestTagsAsRenderRecords(t *testing.T) {
	r := newRenderer(t)
	for _, text := range []string{
		"", "#Garden and #moss, #Moss again", "`#code` and #real", "[#link](u) #after", "$#x$ and #y", "$a #inmaths b$ and #y",
		"## About #go\n\n- #list item\n\n> #quoted", "#" + strings.Repeat("a", render.MaxTagRunes+1) + " #ok",
		"before <!--more--> #after",
	} {
		for _, font := range []render.Font{
			render.FontSerif, render.FontSans, render.FontMono, render.FontWrap,
			render.FontCode,
		} {
			for _, sw := range []render.MathsSwitch{render.MathsOff, render.MathsOn} {
				in := input(t, text, render.TrustSafe)
				in.Font, in.Maths = font, sw
				out, err := r.Render(in, render.MathsFunc(fakeMaths))
				if err != nil {
					t.Fatalf("Render(%q): %v", text, err)
				}
				got, err := r.Tags(text, font, sw)
				if err != nil {
					t.Fatalf("Tags(%q, %v, %v): %v", text, font, sw, err)
				}
				if !slices.Equal(got, out.Tags) {
					t.Errorf("Tags(%q, %v, %v) = %v, want Render's %v", text, font, sw, got, out.Tags)
				}
			}
		}
	}
	if _, err := r.Tags(strings.Repeat("a", render.MaxTextBytes+1), render.FontSerif, render.MathsOff); !errors.Is(err,
		render.ErrTextTooLong) {
		t.Errorf("Tags of a text too long: %v, want ErrTextTooLong", err)
	}
	plain, err := render.New(render.Config{Clock: time.Now})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := plain.Tags("#x", render.FontSerif, render.MathsOn); !errors.Is(err, render.ErrNoMaths) {
		t.Errorf("Tags with maths on and no maths parser: %v, want ErrNoMaths", err)
	}
}
