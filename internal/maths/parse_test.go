// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package maths_test

import (
	"io"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/maths"
	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/parser"
	"github.com/yuin/goldmark/v2/renderer"
	"github.com/yuin/goldmark/v2/renderer/html"
)

// mathsNode is what the core knows of a maths node: it matches on these
// two methods and never imports this package.
type mathsNode interface {
	MathTeX() string
	MathDisplay() bool
}

// parse reads source as Markdown with the maths parser added.
func parse(t *testing.T, source string) *ast.Document {
	t.Helper()
	p := parser.New(parser.WithExtensions(maths.NewParser()))
	doc, ok := p.Parse([]byte(source)).(*ast.Document)
	if !ok {
		t.Fatalf("parse %q gave no document", source)
	}
	return doc
}

// render turns source into HTML, with each maths node written as
// [I:tex] or [D:tex], so a test can see where each node is and what it
// holds.
func render(t *testing.T, source string) string {
	t.Helper()
	// A maths node has no children, so goldmark's leaving call, which
	// carries entering false, writes nothing.
	renderMaths := func(w io.Writer, _ []byte, n ast.Node, entering bool, _ renderer.Context) (ast.WalkStatus, error) {
		m, ok := n.(mathsNode)
		if !ok || !entering {
			return ast.WalkContinue, nil
		}
		mark := "I"
		if m.MathDisplay() {
			mark = "D"
		}
		_, err := io.WriteString(w, "["+mark+":"+m.MathTeX()+"]")
		return ast.WalkSkipChildren, err
	}
	r := html.New(html.WithNodeRenderers(map[ast.NodeKind]html.NodeRenderer{
		maths.KindInline:  html.NodeRendererFunc(renderMaths),
		maths.KindDisplay: html.NodeRendererFunc(renderMaths),
	}))
	var b strings.Builder
	if err := r.Render(&b, []byte(source), parse(t, source)); err != nil {
		t.Fatalf("render %q: %v", source, err)
	}
	return b.String()
}

func TestDollarRules(t *testing.T) {
	for _, tc := range []struct {
		name, source, want string
	}{
		{"inline", "$x$", "<p>[I:x]</p>\n"},
		{"prices stay text", "$5 and $10", "<p>$5 and $10</p>\n"},
		{"space after the opener", "$ x$", "<p>$ x$</p>\n"},
		{"space before the closer", "$x $", "<p>$x $</p>\n"},
		{"digit after the closer", "$x$5", "<p>$x$5</p>\n"},
		{"punctuation after the closer", "$x$.", "<p>[I:x].</p>\n"},
		{"letter after the closer", "$x$a5", "<p>[I:x]a5</p>\n"},
		{"escaped opener", `\$x$`, "<p>$x$</p>\n"},
		{"escaped closer", `$x\$`, "<p>$x$</p>\n"},
		{"display", "$$a+b$$", "<p>[D:a+b]</p>\n"},
		{"display in its paragraph", "see $$a+b$$ here", "<p>see [D:a+b] here</p>\n"},
		{"display over a line break", "$$a\nb$$", "<p>[D:a\nb]</p>\n"},
		{"display over a blank line", "$$a\n\nb$$", "<p>$$a</p>\n<p>b$$</p>\n"},
		{"display keeps spaces", "$$ a $$", "<p>[D: a ]</p>\n"},
		{"display of spaces alone stays text", "$$ $$", "<p>$$ $$</p>\n"},
		{"display of a line break alone stays text", "$$\n$$", "<p>$$\n$$</p>\n"},
		{"display of spaces, then inline", "$$  $$ $x$", "<p>$$  $$ [I:x]</p>\n"},
		{"display holds a dollar", "$$a$b$$", "<p>[D:a$b]</p>\n"},
		{"display before a digit", "$$x$$5", "<p>[D:x]5</p>\n"},
		{"display starting with a dollar", "$$$a$$$", "<p>[D:$a]$</p>\n"},
		{"display in a quote", "> $$a\n> b$$", "<blockquote>\n<p>[D:a\nb]</p>\n</blockquote>\n"},
		{"inline over a line break", "$a\nb$", "<p>[I:a\nb]</p>\n"},
		{"inline over a blank line", "$a\n\nb$", "<p>$a</p>\n<p>b$</p>\n"},
		{"line break before the closer", "$x\n$", "<p>$x\n$</p>\n"},
		{"code span", "`$x$`", "<p><code>$x$</code></p>\n"},
		{"link", "[$x$](u)", "<p><a href=\"u\">[I:x]</a></p>\n"},
		{"emphasis", "*$x$*", "<p><em>[I:x]</em></p>\n"},
		{"three spans", "$a$b$c$", "<p>[I:a]b[I:c]</p>\n"},
		{"two spans touching", "$a$$b$", "<p>[I:a][I:b]</p>\n"},
		{"unclosed", "$x", "<p>$x</p>\n"},
		{"two dollars alone", "$$", "<p>$$</p>\n"},
		{"four dollars", "$$$$", "<p>$$$$</p>\n"},
		{"five dollars", "$$$$$", "<p>$$$$$</p>\n"},
		{"four dollars, then display", "$$$$x$$", "<p>$[D:$x]</p>\n"},
		{"unclosed display, then inline", "$$x$ y", "<p>$[I:x] y</p>\n"},
		{"three dollars, then inline", "$$$x$", "<p>$$[I:x]</p>\n"},
		{"escaped dollar inside", `$\$$`, "<p>[I:\\$]</p>\n"},
		{"escaped dollar inside display", `$$\$$$`, "<p>[D:\\$]</p>\n"},
		{"escaped space before the closer", `$a\ $`, "<p>[I:a\\ ]</p>\n"},
		{"backslash before the closer", `$a\\$`, "<p>[I:a\\\\]</p>\n"},
		{"no-break space after the opener", "$\u00a0x$", "<p>$\u00a0x$</p>\n"},
		{"no-break space before the closer", "$x\u00a0$", "<p>[I:x\u00a0]</p>\n"},
		{"tab after the opener", "$\tx$", "<p>$\tx$</p>\n"},
		{"after a word", "a$x$b", "<p>a[I:x]b</p>\n"},
		{"fence", "```math\nE=mc^2\n```", "[D:E=mc^2]"},
		{"fence of two lines", "```math\na\n\nb\n```\n", "[D:a\n\nb]"},
		{"tilde fence", "~~~math\nx\n~~~", "[D:x]"},
		{"fence named Math", "```Math\nE=mc^2\n```", "<pre><code class=\"language-Math\">E=mc^2\n</code></pre>\n"},
		{"fence with more words", "```math x\nE\n```", "<pre><code class=\"language-math\">E\n</code></pre>\n"},
		{"fence with no name", "```\n$x$\n```", "<pre><code>$x$\n</code></pre>\n"},
		{"indented code", "    $x$\n", "<pre><code>$x$\n</code></pre>\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := render(t, tc.source); got != tc.want {
				t.Errorf("render(%q)\n got %q\nwant %q", tc.source, got, tc.want)
			}
		})
	}
}

// TestNodes checks what each node says of itself: its kind, its TeX,
// whether it is display maths, and whether it sits inline or as a block.
func TestNodes(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		kind         ast.NodeKind
		tex          string
		display      bool
		block        bool
	}{
		{"inline", "$x$", maths.KindInline, "x", false, false},
		{"display", "$$y$$", maths.KindInline, "y", true, false},
		{"fence", "```math\nz\n```", maths.KindDisplay, "z", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var found []ast.Node
			source := []byte(tc.source)
			err := ast.Walk(parse(t, tc.source), func(n ast.Node, entering bool) (ast.WalkStatus, error) {
				if _, ok := n.(mathsNode); ok && entering {
					found = append(found, n)
				}
				return ast.WalkContinue, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if len(found) != 1 {
				t.Fatalf("found %d maths nodes in %q, want 1", len(found), tc.source)
			}
			n := found[0]
			m, ok := n.(mathsNode)
			if !ok {
				t.Fatalf("node %v is not maths", n.Kind())
			}
			if n.Kind() != tc.kind || m.MathTeX() != tc.tex || m.MathDisplay() != tc.display {
				t.Errorf("node %v %q display %v, want %v %q display %v",
					n.Kind(), m.MathTeX(), m.MathDisplay(), tc.kind, tc.tex, tc.display)
			}
			_, isBlock := n.(ast.BlockNode)
			_, isInline := n.(ast.InlineNode)
			if isBlock != tc.block || isInline == tc.block {
				t.Errorf("node is a block %v and inline %v, want a block %v", isBlock, isInline, tc.block)
			}
			dump := n.Dump(source)
			if dump.Node != n || dump.Properties["TeX"] != tc.tex || dump.Properties["Display"] != tc.display {
				t.Errorf("dump %v, want the node with its TeX %q and display %v", dump.Properties, tc.tex, tc.display)
			}
		})
	}
	if maths.KindInline.String() != "MathsInline" || maths.KindDisplay.String() != "MathsDisplay" {
		t.Errorf("kinds named %q and %q", maths.KindInline, maths.KindDisplay)
	}
}

// FuzzParser checks that the parser never panics, that each maths node's
// TeX comes from the source, line by line, and that no dollar span holds
// a blank line.
func FuzzParser(f *testing.F) {
	for _, seed := range []string{
		"$x$", "$5 and $10", "$$a\nb$$", "$$a\n\nb$$", `\$x$`, `$\$$`, "$a$b$c$", "$$x$ y",
		"> $$a\n> b$$", "- $$a\n  b$$", "```math\nE=mc^2\n```", "[$x](u)$", "\t$x$\n\t$$y\n\tz$$",
		"*$a*$", "$`a$`", "$a\r\nb$", "$$$$$", "$x\\\ny$",
		// Inputs the fuzzer found: neither holds a blank line.
		"$$ $$", "$0\n\f\n0$",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, source string) {
		err := ast.Walk(parse(t, source), func(n ast.Node, entering bool) (ast.WalkStatus, error) {
			m, ok := n.(mathsNode)
			if !ok || !entering {
				return ast.WalkContinue, nil
			}
			tex := m.MathTeX()
			for line := range strings.Lines(tex) {
				line = strings.TrimLeft(strings.TrimSuffix(line, "\n"), " ")
				if !strings.Contains(source, line) {
					t.Fatalf("node %v holds %q, whose line %q is not in the source %q", n.Kind(), tex, line, source)
				}
			}
			// A blank line, as CommonMark and Pandoc read one, is one
			// between two line breaks that holds only spaces and tabs.
			if lines := strings.Split(tex, "\n"); n.Kind() == maths.KindInline && len(lines) > 2 {
				for _, line := range lines[1 : len(lines)-1] {
					if strings.Trim(line, " \t\r") == "" {
						t.Fatalf("span %q holds a blank line, in %q", tex, source)
					}
				}
			}
			return ast.WalkContinue, nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})
}

func TestMathFencePosition(t *testing.T) {
	const source = "a\n\n```math\nx\n```"
	fence := parser.New().Parse([]byte(source)).LastChild()
	display := parse(t, source).LastChild()
	if display.Kind() != maths.KindDisplay || display.Pos() != fence.Pos() {
		t.Fatalf("got %v at %d, want display at %d", display.Kind(), display.Pos(), fence.Pos())
	}
}
