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

func TestSameMarkup(t *testing.T) {
	for _, pair := range [][2]string{
		{"<p>a</p>\n<p>b</p>", "<p>a</p><p>b</p>"},
		{"<p>a\nb</p>", "<p>a b</p>"},
		{"<p>a  b</p>", "<p>a b</p>"},
		{"<li>\ta\n</li>", "<li>a</li>"},
		{"a<br>\nb", "a<br>b"},
		{"<p><em>a</em> \n</p>", "<p><em>a</em></p>"},
		{"a\t\r\n\fb", "a b"},
	} {
		if !render.SameMarkup(pair[0], pair[1]) {
			t.Errorf("%q and %q differ", pair[0], pair[1])
		}
	}
	for _, pair := range [][2]string{
		{"<p>a b</p>", "<p>ab</p>"},
		{"<em>a</em> <em>b</em>", "<em>a</em><em>b</em>"},
		{"a <em>b</em>", "a<em>b</em>"},
		{"<em>a</em> b", "<em>a</em>b"},
		{"a\u00a0b", "a b"},
		{"a\vb", "a b"},
		{"<pre><code>a  b</code></pre>", "<pre><code>a b</code></pre>"},
		{"<pre><code>a\n</code></pre>", "<pre><code>a</code></pre>"},
		{"<pre><span>a  b</span></pre>", "<pre><span>a b</span></pre>"},
		{"<p><code>a  b</code></p>", "<p><code>a b</code></p>"},
		{`<a href="x">a</a>`, `<a href="y">a</a>`},
		{`<p id="a">a</p>`, "<p>a</p>"},
		{"<p>a</p>", "<p>b</p>"},
		{"<p>a</p>", "<div>a</div>"},
		{"<p>a</p>", "<p>a</p><p></p>"},
		{`<strong><a href="u">a</a></strong>`, `<a href="u"><strong>a</strong></a>`},
	} {
		if render.SameMarkup(pair[0], pair[1]) {
			t.Errorf("%q and %q compare equal", pair[0], pair[1])
		}
	}
}

func TestKeptComparesTheSpacesABlogShows(t *testing.T) {
	r := newRenderer(t)
	in := input(t, "Roses\nViolets", render.TrustSafe)
	for sp, want := range map[render.Spaces]bool{render.SpacesFolded: true, render.SpacesShown: false} {
		in.Spaces = sp
		if kept, err := r.Kept(in, "Roses Violets", nil); kept != want || err != nil {
			t.Errorf("spaces %d: kept %t, %v, want %t", sp, kept, err, want)
		}
		if kept, err := r.Kept(in, in.Text, nil); !kept || err != nil {
			t.Errorf("spaces %d: the same text: kept %t, %v", sp, kept, err)
		}
	}
	for css, want := range map[string]render.Spaces{
		"":                                          render.SpacesFolded,
		"p{color:red;white-space:nowrap}":           render.SpacesFolded,
		"p{white-space : NORMAL !important}":        render.SpacesFolded,
		"p{transition:white-space 1s}":              render.SpacesFolded,
		".poem p{white-space:pre-line}":             render.SpacesShown,
		"p{WHITE-SPACE:Pre}":                        render.SpacesShown,
		"p{white-space-collapse:preserve}":          render.SpacesShown,
		"p{white-space:var(--w)}":                   render.SpacesShown,
		`p{white\-space:pre}`:                       render.SpacesShown,
		"p{white-space:normal;white-space:pre-wrap": render.SpacesShown,
	} {
		if got := render.CSSSpaces(css); got != want {
			t.Errorf("CSSSpaces(%q) = %d, want %d", css, got, want)
		}
	}
}

func TestSamePageFields(t *testing.T) {
	r := newRenderer(t)
	page := func(s string) render.Output { return renderText(t, r, s, render.TrustRich) }
	a := page("a")
	if !render.SamePage(a, a) {
		t.Fatal("page differs from itself")
	}
	for _, pair := range [][2]string{
		{"a #x", "a #y"},
		{"a", "a\n\n<!--nosig-->"},
		{"@a@example.org", "@b@example.org"},
		{"First.", "Second."},
		{"a", `<span style="color:red">a</span>`},
	} {
		if render.SamePage(page(pair[0]), page(pair[1])) {
			t.Errorf("%q and %q compare equal", pair[0], pair[1])
		}
	}

	// Keep the markup fixed to check each field independently.
	for field, change := range map[string]func(*render.Output){
		"tags":      func(b *render.Output) { b.Tags = page("#x").Tags },
		"mentions":  func(b *render.Output) { b.Mentions = page("@a@example.org").Mentions },
		"title":     func(b *render.Output) { b.DisplayTitle = "other" },
		"signature": func(b *render.Output) { b.Signature = render.SignatureHidden },
		"maths":     func(b *render.Output) { b.Needs.Maths = true },
		"code":      func(b *render.Output) { b.Needs.Code = true },
		"styles":    func(b *render.Output) { b.Needs.Styles = true },
		"frames":    func(b *render.Output) { b.Needs.Frames = []render.Origin{{}} },
		"media":     func(b *render.Output) { b.Needs.Media = []render.Origin{{}} },
		"body":      func(b *render.Output) { b.Body = page("b").Body },
		"excerpt":   func(b *render.Output) { b.Excerpt = a.Body },
	} {
		b := a
		change(&b)
		if render.SamePage(a, b) {
			t.Errorf("missed change in %s", field)
		}
	}
	a.Excerpt = page("a b").Body
	b := a
	b.Excerpt = page("a\nb").Body
	b.Summary = "other"
	b.MathsFailed++
	b.Version++
	b.Fingerprint = render.NewFingerprint([]string{"other"})
	if !render.SamePage(a, b) {
		t.Error("excerpt spacing or bookkeeping changed the page")
	}
}

func TestKept(t *testing.T) {
	r := rendererWith(t, clockAfter(0))
	m := render.MathsFunc(fakeMaths)
	for _, tc := range []struct {
		original, written string
		want              bool
	}{
		{"*a*", "_a_", true},
		{"a\nb", "a b", true},
		{"    a\n", "```\na\n```", true},
		{"- a\n- b", "- a\n\n- b", false},
		{"```go x=1\na\n```", "```go\na\n```", false},
		{"a\n\n[^1]: note", "a", false},
		{"a\n\n[x]: u", "a", false},
		{"**[a](u)**", "[**a**](u)", false},
		{"$x$", "$y$", false},
		{"![a [x](hidden)](i)", "![a x](i)", false},
		{"![a <!-- hidden -->](i)", "![a ](i)", false},
		{"![a $y$](i)", "![a ](i)", false},
		{"![a [x](hidden)](i)", "![a [x](changed)](i)", false},
	} {
		in := input(t, tc.original, render.TrustSafe)
		in.Maths = render.MathsOn
		if got, err := r.Kept(in, tc.written, m); err != nil || got != tc.want {
			t.Errorf("Kept(%q, %q) = %t, %v, want %t", tc.original, tc.written, got, err, tc.want)
		}
	}
	for _, tc := range []struct {
		in      render.Input
		written string
		want    error
	}{
		{render.Input{Font: render.FontCode}, "", render.ErrNoDocument},
		{render.Input{Maths: render.MathsOn}, "", render.ErrNoMaths},
		{render.Input{}, strings.Repeat("x", render.MaxTextBytes+1), render.ErrTextTooLong},
		{render.Input{Text: strings.Repeat("<div>", 513)}, "", render.ErrTooDeep},
	} {
		if got, err := r.Kept(tc.in, tc.written, nil); got || !errors.Is(err, tc.want) {
			t.Errorf("Kept = %t, %v, want %v", got, err, tc.want)
		}
	}
}

func TestKeptDrawsBoth(t *testing.T) {
	r := newRenderer(t)
	for _, text := range []string{"$x$", "$fail$"} {
		calls := 0
		m := render.MathsFunc(func(spans []render.MathSpan) []render.MathResult {
			calls++
			return fakeMaths(spans)
		})
		in := render.Input{Text: text, Maths: render.MathsOn}
		if got, err := r.Kept(in, text, m); err != nil || !got || calls != 2 {
			t.Errorf("Kept(%q) = %t, %v with %d calls", text, got, err, calls)
		}
	}
}

func TestKeptWhenColouringRanOut(t *testing.T) {
	code := blocks(1)
	withExcerpt := code + "<!--more-->\n\nRest."
	// Check the clock step still lets the body finish before the
	// excerpt runs out of time, even if the lexer changes.
	const step = 60 * time.Millisecond
	out := renderText(t, rendererWith(t, clockFrom(step)), withExcerpt, render.TrustSafe)
	if !strings.Contains(out.Body.String(), "chroma") || strings.Contains(out.Excerpt.String(), "chroma") || out.Excerpt.IsZero() {
		t.Fatalf("expected only the body highlighted, got %q and %q", out.Body, out.Excerpt)
	}
	for _, tc := range []struct {
		original, written string
		clock             render.Clock
	}{
		{code, code, clockAfter(render.HighlightBudget)},
		{code, code, clockFrom(render.HighlightBudget / 2)},
		{code, code, clockFrom(render.HighlightBudget / 3)},
		{"plain", code, clockFrom(render.HighlightBudget)},
		{withExcerpt, code, clockFrom(step)},
	} {
		r := rendererWith(t, tc.clock)
		if got, err := r.Kept(render.Input{Text: tc.original}, tc.written, nil); got || !errors.Is(err, render.ErrHighlightBudget) {
			t.Errorf("Kept(%q, %q) = %t, %v, want ErrHighlightBudget", tc.original, tc.written, got, err)
		}
	}
}

func TestKeptPlainCodeAfterBudget(t *testing.T) {
	for _, text := range []string{"    x\n", "```no-such-language\nx\n```", "```math\nx\n```"} {
		r := rendererWith(t, clockAfter(render.HighlightBudget))
		if got, err := r.Kept(render.Input{Text: text}, text, nil); !got || err != nil {
			t.Errorf("Kept(%q) = %t, %v, want true", text, got, err)
		}
	}
}
