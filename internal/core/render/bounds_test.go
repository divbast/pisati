// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// renderBound is the most time a render of the longest text may take in
// these tests, under the race detector on a loaded machine: a render
// whose cost grows with the square of its length takes minutes here.
const renderBound = 60 * time.Second

// renderWithin renders in with m, and fails the test unless it ends
// within renderBound.
func renderWithin(t *testing.T, r *render.Renderer, in render.Input, m render.Maths) render.Output {
	t.Helper()
	start := time.Now()
	out, err := r.Render(in, m)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if took := time.Since(start); took > renderBound {
		t.Fatalf("Render of %d bytes took %v, more than %v", len(in.Text), took, renderBound)
	}
	return out
}

// fill returns s repeated to MaxTextBytes, with mid, when not "", in the
// middle.
func fill(s, mid string) string {
	n := (render.MaxTextBytes - len(mid)) / len(s)
	return strings.Repeat(s, n/2) + mid + strings.Repeat(s, n-n/2)
}

func TestManyMathsRenderWithinBound(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	r := newRenderer(t)
	text := fill("$a$ ", "\n\n<!--more-->\n\n")
	written := strings.Count(text, "$a$")
	in := input(t, text, render.TrustSafe)
	in.Maths = render.MathsOn
	var asked int
	spy := render.MathsFunc(func(spans []render.MathSpan) []render.MathResult {
		asked += len(spans)
		return fakeMaths(spans)
	})
	out := renderWithin(t, r, in, spy)
	if asked > render.MaxMathSpans {
		t.Fatalf("the engine was asked for %d spans, more than MaxMathSpans (%d)", asked, render.MaxMathSpans)
	}
	body := out.Body.String()
	if got := strings.Count(body, `<span class="math-box">`); got != render.MaxMathSpans {
		t.Fatalf("%d spans drawn, want MaxMathSpans (%d)", got, render.MaxMathSpans)
	}
	if got, want := strings.Count(body, `<code class="math-failed">a</code>`), written-render.MaxMathSpans; got != want {
		t.Fatalf("%d spans shown as TeX, want %d", got, want)
	}
	if want := written - render.MaxMathSpans; out.MathsFailed != want {
		t.Fatalf("MathsFailed %d, want %d", out.MathsFailed, want)
	}
	if strings.Contains(body, "mathml-") || strings.Contains(out.Excerpt.String(), "mathml-") {
		t.Fatal("a placeholder is left in the HTML")
	}
	if got := strings.Count(out.Excerpt.String(), `<span class="math-box">`); got != render.MaxMathSpans {
		t.Fatalf("%d of the excerpt's spans drawn, want MaxMathSpans (%d)", got, render.MaxMathSpans)
	}
}

func TestManyHeadingsRenderWithinBound(t *testing.T) {
	t.Parallel()
	r := newRenderer(t)
	for _, tc := range []struct {
		name, line, first, last string
	}{
		{"one text", "# h\n", `id="` + prefix(t) + `h"`, `-65535"`},
		{"no text", "#\n", `id="` + prefix(t) + `heading"`, `-131071"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			text := fill(tc.line, "")
			out := renderWithin(t, r, input(t, text, render.TrustSafe), nil)
			body := out.Body.String()
			if !strings.Contains(body, tc.first) || !strings.Contains(body, tc.last) {
				t.Fatalf("the headings' IDs run from %q to %q? body starts %q", tc.first, tc.last, body[:200])
			}
		})
	}
}

func TestHeadingIDsSkipLiteralTitles(t *testing.T) {
	t.Parallel()
	r := newRenderer(t)
	out := renderText(t, r, "# a\n\n# a-1\n\n# a\n\n# a\n\n# a-3\n\n# a\n", render.TrustSafe)
	var ids []string
	for _, n := range elements(t, out.Body.String()) {
		if id, ok := attr(n, "id"); ok {
			ids = append(ids, strings.TrimPrefix(id, prefix(t)))
		}
	}
	want := []string{"a", "a-1", "a-2", "a-3", "a-3-1", "a-4"}
	if strings.Join(ids, " ") != strings.Join(want, " ") {
		t.Fatalf("heading IDs %q, want %q", ids, want)
	}
}

// Each text asked for a page or an editor document thousands of times
// its own length: from these 32 KiB, 90 MB, 38 MB and 1.4 GB.
func TestShortTextCannotAskForAHugeAnswer(t *testing.T) {
	r := newRenderer(t)
	const n = 32 << 10
	for name, text := range map[string]string{
		"one link":   "[" + strings.Repeat("a *b* ", n/12) + "](/" + strings.Repeat("x", n/2) + ")",
		"references": strings.Repeat("[a][x] ", n/14) + "\n\n[x]: /" + strings.Repeat("x", n/2),
		"table":      strings.Repeat("|a", n/8) + "\n" + strings.Repeat("|-", n/8) + "\n" + strings.Repeat("a\n", n/4),
		"table 2":    strings.Repeat("|a", n/8) + "\n" + strings.Repeat("|-", n/8) + "\n    >\n" + strings.Repeat("a\n", n/4),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := r.Document(render.DocumentInput{Text: text}, nil); !errors.Is(err, render.ErrDocumentTooLarge) {
				t.Errorf("Document: %v, want ErrDocumentTooLarge", err)
			}
			if got := len(renderText(t, r, text, render.TrustSafe).Body.String()); got > 8*len(text) {
				t.Errorf("a page of %d bytes from a text of %d", got, len(text))
			}
		})
	}
}

// cellsOf returns the table cells in a page, and no more than the text
// could have written as HTML of its own.
func cellsOf(page, text string) int {
	cells := func(html string) int {
		return strings.Count(html, "<td") + strings.Count(html, "<th") - strings.Count(html, "<thead")
	}
	return cells(page) - cells(strings.ToLower(text))
}

// The bound reads the text's lines itself, before goldmark does. It
// must never count fewer cells than goldmark then makes.
func TestTableBoundCountsEveryCell(t *testing.T) {
	t.Parallel()
	r := newRenderer(t)
	const table = "|a|b|c|\n|-|-|-|\n"
	for name, text := range map[string]string{
		"plain":              table + "x\ny\n",
		"quoted":             "> |a|b|\n> |-|-|\n> x\n>\n> y\n",
		"quote mark as text": table + "    >\nx\ny\n",
		"carriage returns":   "|a|b|c|\r\n|-|-|-|\r\nx\r\ny\r\n",
		"return in the rule": "|a|b|c|\n|-|\r-|-|\nx\ny\n",
		"in a list":          "- |a|b|\n  |-|-|\n  x\ny\n",
		"two tables":         table + "x\n\n" + table + "y\n",
	} {
		made := cellsOf(renderText(t, r, text, render.TrustSafe).Body.String(), text)
		if counted := render.TableCellsForTest(text); made == 0 || counted < made {
			t.Errorf("%s: the bound counts %d cells, goldmark makes %d", name, counted, made)
		}
	}
}
