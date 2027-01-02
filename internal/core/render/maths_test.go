// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	xhtml "golang.org/x/net/html"

	"github.com/pisati-platform/pisati/internal/core/render"
)

func TestMathSwap(t *testing.T) {
	r := newRenderer(t)
	t.Run("drawn", func(t *testing.T) {
		out := renderMaths(t, r, "a $x<y$ b\n\n$$z$$\n\n```math\nw\n```")
		want := `<p>a <span class="math-box"><math display="inline"><mtext>x&lt;y</mtext></math></span> b</p>` + "\n" +
			`<p><span class="math-box" role="group" tabindex="0"><math display="block"><mtext>z</mtext></math></span></p>` +
			"\n" + `<div class="math-box" role="group" tabindex="0"><math display="block"><mtext>w</mtext></math></div>` +
			"\n"
		if out.Body.String() != want {
			t.Fatalf("body %q, want %q", out.Body, want)
		}
		if out.MathsFailed != 0 {
			t.Fatalf("MathsFailed %d", out.MathsFailed)
		}
	})
	t.Run("display maths in a link", func(t *testing.T) {
		h := renderMaths(t, r, "[$$z$$](https://example.org)").Body.String()
		if want := `<span class="math-box"><math display="block"><mtext>z</mtext></math></span></a>`; !strings.Contains(h, want) {
			t.Fatalf("body %q, want %q in it", h, want)
		}
	})
	t.Run("not drawn", func(t *testing.T) {
		out := renderMaths(t, r, "a $fail$ b\n\n```math\nfail\n```")
		want := `<p>a <code class="math-failed">fail</code> b</p>` + "\n" + `<code class="math-failed">fail</code>` + "\n"
		if out.Body.String() != want {
			t.Fatalf("body %q, want %q", out.Body, want)
		}
		if out.MathsFailed != 2 {
			t.Fatalf("MathsFailed %d, want 2", out.MathsFailed)
		}
	})
	t.Run("not drawn, escaped", func(t *testing.T) {
		in := input(t, "$a<b$", render.TrustSafe)
		in.Maths = render.MathsOn
		none := render.MathsFunc(func(spans []render.MathSpan) []render.MathResult {
			return make([]render.MathResult, len(spans))
		})
		out, err := r.Render(in, none)
		if err != nil {
			t.Fatalf("Render: %v", err)
		}
		if want := `<p><code class="math-failed">a&lt;b</code></p>` + "\n"; out.Body.String() != want {
			t.Fatalf("body %q, want %q", out.Body, want)
		}
	})
	t.Run("too few results", func(t *testing.T) {
		in := input(t, "$a$ $b$", render.TrustSafe)
		in.Maths = render.MathsOn
		short := render.MathsFunc(func(spans []render.MathSpan) []render.MathResult {
			return fakeMaths(spans[:1])
		})
		out, err := r.Render(in, short)
		if err != nil {
			t.Fatalf("Render: %v", err)
		}
		if out.MathsFailed != 1 || !strings.Contains(out.Body.String(), `<code class="math-failed">b</code>`) {
			t.Fatalf("body %q, MathsFailed %d", out.Body, out.MathsFailed)
		}
	})
	t.Run("spans the engine is given", func(t *testing.T) { checkEngineSpans(t, r) })
	t.Run("fence inside a raw paragraph", func(t *testing.T) { checkFenceInsideRawParagraph(t, r) })
	for _, tc := range []struct{ name, text, inside string }{
		{"in a heading", "## a $x$ b", "h2"},
		{"in a table cell", "| a |\n|---|\n| $x$ |", "td"},
		{"in a footnote", "a[^1]\n\n[^1]: $x$", "li"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := renderMaths(t, r, tc.text)
			h := out.Body.String()
			if mathElements(t, h) != 1 {
				t.Fatalf("%d maths in %q, want 1", mathElements(t, h), h)
			}
			for _, n := range elements(t, h) {
				for _, a := range n.Attr {
					if strings.Contains(a.Val, "math") && a.Key != "class" {
						t.Errorf("%s=%q in %q", a.Key, a.Val, h)
					}
				}
				if n.Data == "math" {
					in := false
					for p := n.Parent; p != nil; p = p.Parent {
						in = in || p.Data == tc.inside
					}
					if !in {
						t.Errorf("the maths is not inside %s: %q", tc.inside, h)
					}
				}
			}
		})
	}
	t.Run("excerpt spans drawn once", func(t *testing.T) { checkExcerptSpansDrawnOnce(t, r) })
	t.Run("maths off", func(t *testing.T) {
		out := renderText(t, r, "a $x$ b", render.TrustSafe)
		if want := "<p>a $x$ b</p>\n"; out.Body.String() != want {
			t.Fatalf("body %q, want %q", out.Body, want)
		}
	})
	t.Run("excerpt", func(t *testing.T) {
		out := renderMaths(t, r, "$x$\n\n<!--more-->\n\n$y$")
		want := `<p><span class="math-box"><math display="inline"><mtext>x</mtext></math></span></p>` + "\n"
		if out.Excerpt.String() != want {
			t.Fatalf("excerpt %q, want %q", out.Excerpt, want)
		}
	})
}

// checkExcerptSpansDrawnOnce fails t unless the engine is sent each span once, and the excerpt draws its own.
func checkExcerptSpansDrawnOnce(t *testing.T, r *render.Renderer) {
	t.Helper()
	var b strings.Builder
	for i := range 400 {
		if i == 300 {
			b.WriteString("\n\n<!--more-->\n\n")
		}
		fmt.Fprintf(&b, "$x_{%d}$ ", i)
	}
	in := input(t, b.String(), render.TrustSafe)
	in.Maths = render.MathsOn
	sent := 0
	// As the engine does, this draws at most 500 spans a call.
	capped := render.MathsFunc(func(spans []render.MathSpan) []render.MathResult {
		sent += len(spans)
		out := fakeMaths(spans)
		for i := 500; i < len(out); i++ {
			out[i] = render.MathResult{}
		}
		return out
	})
	out, err := r.Render(in, capped)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if sent != 400 {
		t.Errorf("the engine was sent %d spans, want 400", sent)
	}
	if n := strings.Count(out.Excerpt.String(), "<math"); n != 300 || strings.Contains(out.Excerpt.String(), "math-failed") {
		t.Errorf("%d of the excerpt's 300 spans drawn", n)
	}
	if out.MathsFailed != 0 || strings.Count(out.Body.String(), "<math") != 400 {
		t.Errorf("MathsFailed %d, %d drawn in the body", out.MathsFailed, strings.Count(out.Body.String(), "<math"))
	}
}

// checkFenceInsideRawParagraph fails t unless a math fence inside a raw paragraph is drawn outside it.
func checkFenceInsideRawParagraph(t *testing.T, r *render.Renderer) {
	t.Helper()
	out := renderMaths(t, r, "<p>\n\n```math\nx\n```\n\n</p>")
	h := out.Body.String()
	// A browser must build from the body exactly the tree it says,
	// with no paragraph closed early around the box.
	if again := serialise(t, parseBody(t, h)); again != h {
		t.Fatalf("%q parses as %q", h, again)
	}
	found := false
	for _, n := range elements(t, h) {
		if n.Data != "div" || !slices.Contains(n.Attr, xhtml.Attribute{Key: "class", Val: "math-box"}) {
			continue
		}
		found = true
		for p := n.Parent; p != nil; p = p.Parent {
			if p.Data == "p" {
				t.Fatalf("the box is inside a paragraph: %q", h)
			}
		}
	}
	if !found || mathElements(t, h) != 1 {
		t.Fatalf("no drawn fence in %q", h)
	}
	if !strings.Contains(h, `<div class="math-box" role="group" tabindex="0"><math display="block"><mtext>x</mtext>`+
		`</math></div>`) {
		t.Fatalf("the MathML is not placed byte for byte: %q", h)
	}
}

// checkEngineSpans fails t unless the engine is given the spans of the text, and none of an image's alt.
func checkEngineSpans(t *testing.T, r *render.Renderer) {
	t.Helper()
	in := input(t, "$a$ $$b$$\n\n```math\nc\n```\n\n![$d$](i.png)", render.TrustSafe)
	in.Maths = render.MathsOn
	var got []render.MathSpan
	spy := render.MathsFunc(func(spans []render.MathSpan) []render.MathResult {
		got = append(got, spans...)
		return fakeMaths(spans)
	})
	if _, err := r.Render(in, spy); err != nil {
		t.Fatalf("Render: %v", err)
	}
	want := []render.MathSpan{{TeX: "a"}, {TeX: "b", Mode: render.MathDisplay}, {TeX: "c", Mode: render.MathDisplay}}
	if !slices.Equal(got, want) {
		t.Fatalf("spans %v, want %v", got, want)
	}
}

func TestMathPlaceholderCannotBeForged(t *testing.T) {
	r := newRenderer(t)
	text := "$x$"
	nonce := render.MathNonceForTest(text)
	forged := `<span class="mathml-` + nonce + `-0"></span>`
	with := text + "\n\n" + forged
	if render.MathNonceForTest(with) == nonce {
		t.Fatal("adding the span left the nonce as it was")
	}
	out := renderMaths(t, r, with)
	if got := strings.Count(out.Body.String(), "<math"); got != 1 {
		t.Fatalf("%d maths in %q, want 1", got, out.Body)
	}
	if !strings.Contains(out.Body.String(), `<span class="mathml-`+nonce+`-0"></span>`) {
		t.Fatalf("the forged span is not left empty: %q", out.Body)
	}
	for _, trick := range []string{
		"&#xE000;0&#xE001;", "x",
		"&lt;span class=&quot;mathml-" + nonce + "-0&quot;&gt;&lt;/span&gt;",
		"mathml-" + nonce + "-0",
		`<span class="mathml-` + render.MathNonceForTest("$y$") + `-0"></span>`,
	} {
		out := renderMaths(t, r, "$y$ "+trick)
		if got := strings.Count(out.Body.String(), "<math"); got != 1 {
			t.Errorf("%q: %d maths in %q, want 1", trick, got, out.Body)
		}
	}
}

func TestMathInAttributeContextIsDropped(t *testing.T) {
	r := newRenderer(t)
	for _, text := range []string{
		"![$x$](i.png)",
		"[a]($x$)",
		`<a title="$x$">a</a>`,
		`<img alt="$x$" src="https://e.org/i.png">`,
		"[a](https://e.org \"$x$\")",
	} {
		t.Run(text, func(t *testing.T) {
			in := input(t, text, render.TrustSafe)
			in.Maths = render.MathsOn
			out, err := r.Render(in, render.MathsFunc(fakeMaths))
			if err != nil {
				t.Fatalf("Render: %v", err)
			}
			for _, n := range elements(t, out.Body.String()) {
				for _, a := range n.Attr {
					if strings.Contains(a.Val, "<math") || strings.Contains(a.Val, "mathml-") {
						t.Errorf("%s=%q in %q", a.Key, a.Val, out.Body)
					}
				}
				if n.Data == "math" {
					t.Errorf("maths drawn in %q", out.Body)
				}
			}
			if strings.Contains(out.Body.String(), "math-failed") || out.MathsFailed != 0 {
				t.Errorf("a span outside the text is counted: %q", out.Body)
			}
		})
	}
}

// mathElements counts the math elements of h, parsed as a post's body.
func mathElements(t testing.TB, h string) int {
	t.Helper()
	n := 0
	for _, e := range elements(t, h) {
		if e.Data == "math" && e.Namespace == "math" {
			n++
		}
	}
	return n
}
