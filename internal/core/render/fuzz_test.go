// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render_test

import (
	"errors"
	"html"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/core/richdoc"
	"github.com/pisati-platform/pisati/internal/maths"
)

// seeds are the texts every render fuzz target starts from: the switches
// into foreign content, raw text and comments that HTML parsers have
// disagreed on, and the pipeline's own markup.
var seeds = []string{
	"",
	"# a\n\nb *c* [d](https://e.org) #tag @a@e.org",
	"<template><script>alert(1)</script></template>",
	"<svg><math><mi>x</mi></math></svg>",
	"<noscript><p title=\"</noscript><img src=x onerror=alert(1)>\"></noscript>",
	"<!--><img src=x onerror=alert(1)>-->",
	"<math><mtext><table><mglyph><style><img src=x onerror=alert(1)>",
	"<a href=\"jav&#x09;ascript:alert(1)\">x</a>",
	"<iframe src=\"https://player.vimeo.com/v\" srcdoc=\"<script>x</script>\"></iframe>",
	"<p style=\"color:red;background:url(x)\" id=\"main\">a</p>\n\n[b](#main)",
	"</div></div><div class=\"x\">escape</div>",
	"<table><tr><td>a<div>b</table>c",
	"x[^1]\n\n[^1]: <!--more-->",
	"- [ ] a\n- [x] b\n\n| a | b |\n|:-|-:|\n| c | d |",
	"$x$ $$y$$\n\n```math\nz\n```\n\n![$a$](i.png) [b]($c$)",
	"<span class=\"mathml-0000000000000000-0\"></span>",
	"<!--more-->\n\n<!--nosig-->",
	"<p>a<p>b</p></p><b><i>c</b></i>",
	"<img src=\"https://e.org/i.png\" referrerpolicy=\"unsafe-url\"><iframe sandbox=\"\" allow=\"camera\">",
	"<a href=\"https://e.org\" target=\"_blank\" rel=\"opener\">x</a>",
}

// urlAttributes are the attributes whose value a browser loads or follows
// as a URL.
var urlAttributes = []string{"href", "src", "cite", "action", "formaction", "poster", "background", "xlink:href", "data"}

// parseBody parses h as a post's body is placed: inside a div.
func parseBody(t *testing.T, h string) []*xhtml.Node {
	t.Helper()
	nodes, err := xhtml.ParseFragment(strings.NewReader(h), &xhtml.Node{Type: xhtml.ElementNode, Data: "div", DataAtom: atom.Div})
	if err != nil {
		t.Fatalf("ParseFragment: %v", err)
	}
	return nodes
}

// serialise writes nodes as x/net/html writes them.
func serialise(t *testing.T, nodes []*xhtml.Node) string {
	t.Helper()
	var b strings.Builder
	for _, n := range nodes {
		if err := xhtml.Render(&b, n); err != nil {
			t.Fatalf("Render: %v", err)
		}
	}
	return b.String()
}

// checkSafeElement fails t when the element n of h is a script element,
// or holds an event handler or a URL a browser would run.
func checkSafeElement(t *testing.T, n *xhtml.Node, h string) {
	t.Helper()
	if slices.Contains([]string{"script", "style", "svg", "form", "base", "meta", "object", "embed"}, n.Data) {
		t.Fatalf("%s element in %q", n.Data, h)
	}
	for _, a := range n.Attr {
		if k := strings.ToLower(a.Key); strings.HasPrefix(k, "on") || k == "srcdoc" || k == "srcset" {
			t.Fatalf("attribute %s in %q", a.Key, h)
		}
		if !slices.Contains(urlAttributes, strings.ToLower(a.Key)) {
			continue
		}
		v := strings.Map(func(r rune) rune {
			if r <= ' ' {
				return -1
			}
			return r
		}, strings.ToLower(a.Val))
		for _, scheme := range []string{"javascript:", "data:", "vbscript:"} {
			if strings.HasPrefix(v, scheme) {
				t.Fatalf("%s=%q in %q", a.Key, a.Val, h)
			}
		}
	}
}

// checkSafe fails t when h, parsed as a post's body, holds a script
// element, an event handler or a URL a browser would run.
func checkSafe(t *testing.T, h string) {
	t.Helper()
	var walk func(*xhtml.Node)
	walk = func(n *xhtml.Node) {
		if n.Type == xhtml.ElementNode {
			checkSafeElement(t, n, h)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	for _, n := range parseBody(t, h) {
		walk(n)
	}
}

// checkRewrites fails t unless each byte rewrite was made exactly once
// on cleaned, the body as step (4) left it, to give out.
func checkRewrites(t *testing.T, cleaned, out, p string) {
	t.Helper()
	for _, tc := range []struct{ before, after string }{
		{` id="`, ` id="` + p},
		{` id="` + p, ` id="` + p + p},
		{` href="#`, ` href="#` + p},
		{` href="#` + p, ` href="#` + p + p},
		{`<img`, `<img referrerpolicy="no-referrer"`},
		{`<img referrerpolicy=`, `<img referrerpolicy="no-referrer" referrerpolicy=`},
		{` sandbox=""`, ` allow="fullscreen; picture-in-picture; encrypted-media"`},
	} {
		if b, a := strings.Count(cleaned, tc.before), strings.Count(out, tc.after); b != a {
			t.Fatalf("%q occurs %d times before the rewrites and %q %d times after, in %q", tc.before, b, tc.after, a, out)
		}
	}
}

// fuzzRender checks the properties every render keeps, for text rendered
// with in, by m; it returns the body as step (4) left it and the output,
// and false for a text Render refuses.
func fuzzRender(t *testing.T, r *render.Renderer, in render.Input, m render.Maths) (string, render.Output, bool) {
	t.Helper()
	cleaned, out, err := render.StagesForTest(r, in, m)
	if len(in.Text) > render.MaxTextBytes {
		if err == nil {
			t.Fatal("a long text rendered")
		}
		return "", render.Output{}, false
	}
	if errors.Is(err, render.ErrTooDeep) {
		return "", render.Output{}, false
	}
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if again := render.CleanForTest(cleaned, in.Trust, in.Embeds); again != cleaned {
		t.Fatalf("cleaning again gives\n%q\nnot\n%q", again, cleaned)
	}
	body := out.Body.String()
	if in.Maths == render.MathsOff {
		checkRewrites(t, cleaned, body, prefix(t))
	}
	for _, h := range []string{body, out.Excerpt.String()} {
		checkSafe(t, h)
		once := serialise(t, parseBody(t, h))
		if in.Maths == render.MathsOff && once != h {
			t.Fatalf("parsing and serialising gives\n%q\nnot\n%q", once, h)
		}
		if twice := serialise(t, parseBody(t, once)); twice != once {
			t.Fatalf("the parsed tree of\n%q\nis not that of\n%q", once, h)
		}
	}
	return cleaned, out, true
}

func FuzzRender(f *testing.F) {
	for _, s := range seeds {
		f.Add(s, false)
		f.Add(s, true)
	}
	f.Add("> |a|b|\n> |-|-|\n    >\nx\r\n\ny\n", false)
	r := newRenderer(f)
	f.Fuzz(func(t *testing.T, text string, rich bool) {
		tr := render.TrustSafe
		if rich {
			tr = render.TrustRich
		}
		_, out, ok := fuzzRender(t, r, input(t, text, tr), nil)
		if ok && mathElements(t, out.Body.String()) != 0 {
			t.Fatalf("maths off draws maths: %q", out.Body)
		}
		if !ok {
			return
		}
		if counted, made := render.TableCellsForTest(text), cellsOf(out.Body.String(), text); counted < made {
			t.Fatalf("the table bound counts %d cells, goldmark makes %d: %q", counted, made, text)
		}
	})
}

func FuzzRenderSeam(f *testing.F) {
	for _, s := range seeds {
		f.Add(s, false)
		f.Add(s, true)
	}
	r := newRenderer(f)
	f.Fuzz(func(t *testing.T, text string, rich bool) {
		in := input(t, text, render.TrustSafe)
		if rich {
			in.Trust = render.TrustRich
		}
		in.Maths = render.MathsOn
		sent := map[string]bool{}
		echo := render.MathsFunc(func(ss []render.MathSpan) []render.MathResult {
			res := make([]render.MathResult, len(ss))
			for i, s := range ss {
				res[i] = render.MathResult{MathML: "<math><mtext>" + html.EscapeString(s.TeX) + "</mtext></math>", Drawn: true}
				// Kept as a browser reads it, which drops a NUL, say.
				for _, e := range elements(t, res[i].MathML) {
					if e.Data == "math" {
						sent[textOf(e)] = true
					}
				}
			}
			return res
		})
		cleaned, out, ok := fuzzRender(t, r, in, echo)
		if !ok {
			return
		}
		// Each drawn span takes the place of one placeholder the cleaned
		// body holds, and holds what the engine drew for a TeX the text
		// gave it.
		placeholders := strings.Count(cleaned, `class="mathml-`+render.MathNonceForTest(text)+`-`)
		if n := mathElements(t, out.Body.String()); n > placeholders {
			t.Fatalf("%d maths drawn for %d placeholders: %q", n, placeholders, out.Body)
		}
		for _, h := range []string{out.Body.String(), out.Excerpt.String()} {
			for _, e := range elements(t, h) {
				if e.Data != "math" || e.Namespace != "math" {
					continue
				}
				if tex := textOf(e); !sent[tex] {
					t.Fatalf("maths holding %q, which the engine was not given, in %q", tex, h)
				}
			}
		}
	})
}

// textOf returns the text under n.
func textOf(n *xhtml.Node) string {
	if n.Type == xhtml.TextNode {
		return n.Data
	}
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		b.WriteString(textOf(c))
	}
	return b.String()
}

func FuzzFilterStyle(f *testing.F) {
	for _, s := range []string{
		"color:red", `color:red\9`, "color:/*x*/red", "width:expression(1)", "background:url(x)",
		"font:12px/1.5 serif;margin:0 auto", "color:red;}p{color:blue", "--x:1;color:var(--x)",
		"color:\"red\"", "@import 'x';color:red", "*color:red", "color:red !important",
	} {
		f.Add(s)
	}
	allowed := strings.Fields(approved)
	f.Fuzz(func(t *testing.T, s string) {
		out := render.FilterStyleForTest(s)
		if out == "" {
			return
		}
		for decl := range strings.SplitSeq(out, ";") {
			prop, _, ok := strings.Cut(decl, ":")
			if !ok || !slices.Contains(allowed, prop) {
				t.Fatalf("filterStyle(%q) = %q keeps %q", s, out, decl)
			}
		}
		for _, bad := range []string{"url(", "image(", "image-set(", "element(", "src(", "expression(", `\`, "/*"} {
			if strings.Contains(strings.ToLower(out), bad) {
				t.Fatalf("filterStyle(%q) = %q holds %q", s, out, bad)
			}
		}
		if again := render.FilterStyleForTest(out); again != out {
			t.Fatalf("filterStyle(%q) = %q, not %q", out, again, out)
		}
	})
}

func FuzzParseBasePath(f *testing.F) {
	for _, s := range []string{"/", "/b/", "/alice/", "/Alice/", "//", "/a/", "/a-b/", "/admin/", "b", "/b", "/b/c/", ""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		b, err := render.ParseBasePath(s)
		if err != nil {
			return
		}
		if b.String() != s {
			t.Fatalf("ParseBasePath(%q).String() = %q", s, b)
		}
		again, err := render.ParseBasePath(b.String())
		if err != nil || again != b {
			t.Fatalf("ParseBasePath(%q) = %v, %v; want %v", b, again, err, b)
		}
	})
}

func FuzzDocument(f *testing.F) {
	for _, s := range seeds {
		f.Add(s)
	}
	// The sanitiser's seeds have little that is hard for the mapper.
	golden, err := filepath.Glob("testdata/golden/*.md")
	if err != nil || len(golden) == 0 {
		f.Fatalf("golden files: %v", err)
	}
	for _, path := range golden {
		f.Add(string(fixtureBytes(f, path)))
	}
	r := newRenderer(f)
	f.Fuzz(func(t *testing.T, text string) {
		for _, sw := range []render.MathsSwitch{render.MathsOff, render.MathsOn} {
			in := render.DocumentInput{Text: text, Maths: sw}
			doc, err := r.Document(in, nil)
			if len(text) > render.MaxTextBytes {
				if !errors.Is(err, render.ErrTextTooLong) {
					t.Fatalf("long input: %v", err)
				}
				continue
			}
			if errors.Is(err, render.ErrTooDeep) {
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			wellFormed(t, doc, text)
			again, err := r.Document(in, nil)
			if err != nil || !doc.Same(again) {
				t.Fatalf("document changed: %#v, %#v, %v", doc, again, err)
			}
			if _, err := doc.JSON(sw == render.MathsOn); err != nil {
				t.Fatal(err)
			}
		}
	})
}

type documentCheck struct {
	marks, definitions map[string]bool
	kept               []string
}

func wellFormed(t *testing.T, doc richdoc.Doc, text string) {
	t.Helper()
	c := documentCheck{marks: make(map[string]bool), definitions: make(map[string]bool)}
	c.blocks(t, doc.Blocks, 0)
	// What the editor keeps as source is the writer's own text, unchanged.
	for _, kept := range c.kept {
		if !strings.Contains(text, kept) {
			t.Fatalf("kept source %q is not part of %q", kept, text)
		}
	}
	for label := range c.marks {
		if !c.definitions[label] && !slices.ContainsFunc(c.kept, func(s string) bool { return strings.Contains(s, "[^"+label+"]:") }) {
			t.Fatalf("missing footnote %q", label)
		}
	}
}

func (c *documentCheck) blocks(t *testing.T, blocks []richdoc.Block, depth int) {
	t.Helper()
	if len(blocks) == 0 {
		t.Fatal("empty block sequence")
	}
	for _, block := range blocks {
		switch n := block.(type) {
		case richdoc.Paragraph:
			c.inlines(t, n.Inlines, "paragraph")
		case richdoc.Heading:
			if n.Level < 1 || n.Level > 6 {
				t.Fatalf("heading level %d", n.Level)
			}
			c.inlines(t, n.Inlines, "heading")
		case richdoc.Quote:
			c.blocks(t, n.Blocks, depth+1)
		case richdoc.List:
			if len(n.Items) == 0 {
				t.Fatal("empty list")
			}
			for _, item := range n.Items {
				c.blocks(t, item.Blocks, depth+1)
			}
		case richdoc.Table:
			if len(n.Rows) == 0 || len(n.Rows[0].Cells) == 0 {
				t.Fatal("empty table")
			}
			for _, row := range n.Rows {
				if len(row.Cells) != len(n.Rows[0].Cells) {
					t.Fatal("ragged table")
				}
				for _, cell := range row.Cells {
					c.inlines(t, cell.Inlines, "cell")
				}
			}
		case richdoc.FootnoteText:
			c.definitions[n.Label] = true
			c.blocks(t, n.Blocks, depth+1)
		case richdoc.Kept:
			if depth != 0 {
				t.Fatal("nested kept block")
			}
			c.kept = append(c.kept, n.Source)
		case richdoc.Rule, richdoc.CodeBlock, richdoc.MathsBlock, richdoc.Marker, richdoc.HTMLBlock:
		default:
			t.Fatalf("unknown block %T", n)
		}
	}
}

func (c *documentCheck) inlines(t *testing.T, nodes []richdoc.Inline, parent string) {
	t.Helper()
	for _, node := range nodes {
		var m richdoc.Marks
		switch n := node.(type) {
		case richdoc.Text:
			if n.Text == "" {
				t.Fatal("empty text")
			}
			continue
		case richdoc.HardBreak:
			if parent != "paragraph" {
				t.Fatalf("hard break in %s", parent)
			}
			m = n.Marks
		case richdoc.FootnoteMark:
			c.marks[n.Label] = true
			m = n.Marks
		case richdoc.Maths:
			m = n.Marks
		case richdoc.Image:
			m = n.Marks
		case richdoc.HTMLInline:
			m = n.Marks
		case richdoc.Hashtag:
			m = n.Marks
			if m.Linked {
				t.Fatal("linked hashtag")
			}
		case richdoc.Mention:
			m = n.Marks
			if m.Linked {
				t.Fatal("linked mention")
			}
		default:
			t.Fatalf("unknown inline %T", n)
		}
		if m.Code {
			t.Fatalf("code on %T", node)
		}
	}
}

func FuzzKept(f *testing.F) {
	for _, s := range seeds {
		f.Add(s)
	}
	r, err := render.New(render.Config{MathsParser: maths.NewParser(), Clock: clockAfter(0)})
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, text string) {
		for _, trust := range []render.Trust{render.TrustSafe, render.TrustRich} {
			for _, sw := range []render.MathsSwitch{render.MathsOff, render.MathsOn} {
				in := input(t, text, trust)
				in.Maths = sw
				got, err := r.Kept(in, text, render.MathsFunc(fakeMaths))
				if err == nil && !got {
					t.Fatalf("Kept(%q) false with trust %v, maths %v", text, trust, sw)
				}
			}
		}
	})
}
