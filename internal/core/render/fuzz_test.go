// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render_test

import (
	"errors"
	"html"
	"slices"
	"strings"
	"testing"

	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/divbast/pisati/internal/core/render"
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
