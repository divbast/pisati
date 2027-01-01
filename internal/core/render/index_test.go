// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/core/render"
)

// post is a post with something of each kind Text reads or leaves out.
const post = "# Title *here*\n\n" +
	"Text with [a link](https://e.org/x) and ![an image](i.png),\n`code` and <b>bold</b>.\n\n" +
	"<!--more-->\n\n" +
	"- one\n- two #go\n  - nested @a@e.org\n\n" +
	"| h1 | h2 |\n|----|----|\n| c1 | c2 |\n\n" +
	"> quoted\n> more\n\n" +
	"```go\nfmt.Println(\"hi\")\n\n\treturn\n```\n\n" +
	"    indented code\n\n" +
	"Note[^1] and $x^2$ and <https://e.org/auto>.\n\n" +
	"$$\ny = 1\n$$\n\n" +
	"<div>\nblock HTML\n</div>\n\n" +
	"<!-- a comment -->\n\n" +
	"[^1]: the footnote\n"

func TestTextTable(t *testing.T) {
	r := newRenderer(t)
	for _, tc := range []struct {
		name, text string
		font       render.Font
		sw         render.MathsSwitch
		want       []string
	}{
		{"a post", post, render.FontSerif, render.MathsOn, []string{
			"Title here",
			"Text with a link and an image, code and bold.",
			"one",
			"two #go",
			"nested @a@e.org",
			"h1", "h2", "c1", "c2",
			"quoted more",
			`fmt.Println("hi")`,
			"return",
			"indented code",
			"Note and x^2 and https://e.org/auto.",
			"y = 1",
			"the footnote",
		}},
		{"maths off", "Note $x^2$.", render.FontSerif, render.MathsOff, []string{"Note $x^2$."}},
		{"empty", "", render.FontSerif, render.MathsOff, nil},
		{"HTML only", "<div>x</div>\n\n<!--more-->", render.FontSerif, render.MathsOff, nil},
		{"line breaks in a paragraph", "a\nb  \nc", render.FontSerif, render.MathsOff, []string{"a b c"}},
		{"bidi controls dropped", "a\u202eb\u2066c.", render.FontSerif, render.MathsOff, []string{"abc."}},
		{"tasks", "- [ ] to do\n- [x] done", render.FontSans, render.MathsOff, []string{"to do", "done"}},
		{"code font", "# not a heading\n\n  a\tb  \n\x00c", render.FontCode, render.MathsOn, []string{"# not a heading", "a b", "c"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := r.Text(tc.text, tc.font, tc.sw)
			if err != nil {
				t.Fatalf("Text: %v", err)
			}
			if want := strings.Join(tc.want, "\n"); got != want {
				t.Errorf("Text(%q) =\n%s\nwant\n%s", tc.text, got, want)
			}
		})
	}
}

func TestTextRefuses(t *testing.T) {
	r := newRenderer(t)
	if _, err := r.Text(strings.Repeat("a", render.MaxTextBytes+1), render.FontSerif, render.MathsOff); !errors.Is(err,
		render.ErrTextTooLong) {
		t.Errorf("Text of a text too long: %v, want ErrTextTooLong", err)
	}
	plain, err := render.New(render.Config{Clock: time.Now})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := plain.Text("$x$", render.FontSerif, render.MathsOn); !errors.Is(err, render.ErrNoMaths) {
		t.Errorf("Text with maths on and no maths parser: %v, want ErrNoMaths", err)
	}
	if render.TextVersion != 1 {
		t.Errorf("TextVersion = %d, want 1", render.TextVersion)
	}
}
