// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render_test

import (
	"errors"
	"fmt"
	"iter"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alecthomas/chroma/v3"

	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/maths"
)

func TestHighlightUsesClassesOnly(t *testing.T) {
	r := newRenderer(t)
	out := renderText(t, r, "```go\npackage main\n\nfunc main() {}\n```\n", render.TrustSafe)
	body := out.Body.String()
	for _, want := range []string{`<pre class="chroma"><code>`, `<span class="kn">package</span>`, `<span class="nf">main</span>`} {
		if !strings.Contains(body, want) {
			t.Errorf("%q does not hold %q", body, want)
		}
	}
	if strings.Contains(body, "style=") {
		t.Errorf("%q holds a style attribute", body)
	}
	if !out.Needs.Code {
		t.Error("a highlighted block does not need code")
	}
}

func TestHighlightEscapes(t *testing.T) {
	r := newRenderer(t)
	in := input(t, "```go\nx := \"</code><script>x</script>\"\n```\n", render.TrustSafe)
	cleaned, out, err := render.StagesForTest(r, in, nil)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	body := out.Body.String()
	if !strings.Contains(body, `<pre class="chroma">`) {
		t.Fatalf("%q is not highlighted", body)
	}
	if !strings.Contains(body, "&lt;/code&gt;&lt;script&gt;x&lt;/script&gt;") {
		t.Errorf("%q does not hold the code escaped", body)
	}
	if containsFold(body, "<script") || strings.Count(body, "</code>") != 1 {
		t.Errorf("%q holds markup the code wrote", body)
	}
	if again := render.CleanForTest(cleaned, render.TrustSafe, in.Embeds); again != cleaned {
		t.Errorf("cleaning again changes\n%q\nto\n%q", cleaned, again)
	}
}

func TestUnknownLanguageIsPlain(t *testing.T) {
	r := newRenderer(t)
	for name, text := range map[string]string{
		"unknown":  "```no-such-language\na <b>\n```\n",
		"none":     "```\na <b>\n```\n",
		"indented": "    a <b>\n",
	} {
		t.Run(name, func(t *testing.T) {
			out := renderText(t, r, text, render.TrustSafe)
			if got, want := out.Body.String(), "<pre><code>a &lt;b&gt;\n</code></pre>\n"; got != want {
				t.Errorf("renders as %q, want %q", got, want)
			}
			if out.Needs.Code {
				t.Error("a block not highlighted needs code")
			}
		})
	}
}

func TestMathFenceNotHighlighted(t *testing.T) {
	r := newRenderer(t)
	text := "```math\ne^{i\\pi}\n```\n"
	t.Run("maths on", func(t *testing.T) {
		out := renderMaths(t, r, text)
		body := out.Body.String()
		if strings.Contains(body, "chroma") || !strings.Contains(body, "<math") {
			t.Errorf("%q is highlighted, or not drawn", body)
		}
		if out.Needs.Code {
			t.Error("a maths fence needs code")
		}
	})
	t.Run("maths off", func(t *testing.T) {
		out := renderText(t, r, text, render.TrustSafe)
		if got, want := out.Body.String(), "<pre><code>e^{i\\pi}\n</code></pre>\n"; got != want {
			t.Errorf("renders as %q, want %q", got, want)
		}
		if out.Needs.Code {
			t.Error("a maths fence needs code")
		}
	})
}

// clockFrom returns a clock that starts at a fixed instant and moves on
// by step each time it is read.
func clockFrom(step time.Duration) render.Clock {
	now := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	return func() time.Time {
		t := now
		now = now.Add(step)
		return t
	}
}

// clockAfter returns a clock that reads a fixed instant once, then that
// instant plus d ever after.
func clockAfter(d time.Duration) render.Clock {
	start := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	read := false
	return func() time.Time {
		if read {
			return start.Add(d)
		}
		read = true
		return start
	}
}

// rendererWith returns a Renderer, maths offered, whose highlighting
// reads clock.
func rendererWith(t *testing.T, clock render.Clock) *render.Renderer {
	t.Helper()
	r, err := render.New(render.Config{MathsParser: maths.NewParser(), Clock: clock})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return r
}

// blocks returns n fenced blocks of Go, each holding a < to escape.
func blocks(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "```go\nx%d := a < b\n```\n\n", i)
	}
	return b.String()
}

// preKinds returns, for each block of body in order, whether chroma
// highlighted it, and fails the test on a plain block whose code is not
// escaped.
func preKinds(t *testing.T, body string) []bool {
	t.Helper()
	var kinds []bool
	for _, part := range strings.Split(body, "<pre")[1:] {
		switch {
		case strings.HasPrefix(part, ` class="chroma"><code>`):
			kinds = append(kinds, true)
		case strings.HasPrefix(part, "><code>x"):
			if !strings.Contains(part, " := a &lt; b\n</code></pre>") {
				t.Errorf("a plain block is not escaped: %q", part)
			}
			kinds = append(kinds, false)
		default:
			t.Errorf("a block is neither highlighted nor plain: %q", part)
		}
	}
	return kinds
}

func TestNewRefusesNoClock(t *testing.T) {
	if _, err := render.New(render.Config{MathsParser: maths.NewParser()}); !errors.Is(err, render.ErrNoClock) {
		t.Fatalf("New with no clock: %v, want ErrNoClock", err)
	}
}

func TestHighlightBudget(t *testing.T) {
	const n = 30
	text := blocks(n)
	t.Run("time left", func(t *testing.T) {
		out := renderText(t, rendererWith(t, clockFrom(0)), text, render.TrustSafe)
		if got := preKinds(t, out.Body.String()); len(got) != n || slices.Contains(got, false) {
			t.Fatalf("with the clock stopped, blocks highlighted %v, want all %d", got, n)
		}
	})
	t.Run("all but spent", func(t *testing.T) {
		out := renderText(t, rendererWith(t, clockAfter(render.HighlightBudget-time.Nanosecond)), text, render.TrustSafe)
		if got := preKinds(t, out.Body.String()); len(got) != n || slices.Contains(got, false) {
			t.Fatalf("with a nanosecond of the budget left, blocks highlighted %v, want all %d", got, n)
		}
	})
	t.Run("spent at the start", func(t *testing.T) {
		out := renderText(t, rendererWith(t, clockAfter(render.HighlightBudget)), text, render.TrustSafe)
		if got := preKinds(t, out.Body.String()); len(got) != n || slices.Contains(got, true) {
			t.Fatalf("with the budget spent, blocks highlighted %v, want none of %d", got, n)
		}
		if out.Needs.Code {
			t.Error("a post with no block highlighted needs code")
		}
	})
	t.Run("spent part way", func(t *testing.T) {
		// Each read of the clock moves it 10 ms on, so the budget runs out
		// within the post, after the first block.
		out := renderText(t, rendererWith(t, clockFrom(10*time.Millisecond)), text, render.TrustSafe)
		got := preKinds(t, out.Body.String())
		if len(got) != n || !got[0] || got[n-1] {
			t.Fatalf("blocks highlighted %v, want the first and not the last of %d", got, n)
		}
		if first := slices.Index(got, false); slices.Contains(got[first:], true) {
			t.Errorf("a block is highlighted after the budget ran out: %v", got)
		}
		if !out.Needs.Code {
			t.Error("a post with a highlighted block does not need code")
		}
	})
	t.Run("the excerpt shares it", func(t *testing.T) {
		// The body is highlighted first and spends the budget, so its
		// excerpt, the same blocks again, has none left.
		out := renderText(t, rendererWith(t, clockFrom(10*time.Millisecond)), text+"<!--more-->\n\nRest.\n", render.TrustSafe)
		if got := preKinds(t, out.Body.String()); len(got) != n || !got[0] {
			t.Fatalf("body blocks highlighted %v, want the first of %d", got, n)
		}
		if got := preKinds(t, out.Excerpt.String()); len(got) != n || slices.Contains(got, true) {
			t.Fatalf("excerpt blocks highlighted %v, want none of %d", got, n)
		}
	})
	t.Run("spent within a block", func(t *testing.T) {
		// One block of 500 tokens, read 10 ms apart, outlasts the budget
		// on its own, so it stays plain.
		code := strings.Repeat("a < b\n", 100)
		out := renderText(t, rendererWith(t, clockFrom(10*time.Millisecond)), "```go\n"+code+"```\n", render.TrustSafe)
		want := "<pre><code>" + strings.ReplaceAll(code, "<", "&lt;") + "</code></pre>\n"
		if got := out.Body.String(); got != want {
			t.Errorf("a block that outlasts the budget renders as %q, want it plain", got)
		}
	})
}

func TestNewSetsChromaMatchLimit(t *testing.T) {
	rendererWith(t, time.Now)
	if chroma.MatchTimeout != render.HighlightMatchLimit {
		t.Fatalf("after New, chroma bounds a match at %v, want %v", chroma.MatchTimeout, render.HighlightMatchLimit)
	}
}

// countingLexer is a lexer that counts how often it is asked to
// tokenise, and gives one token for any text.
type countingLexer struct {
	chroma.Lexer

	tokenised int
}

func (l *countingLexer) Tokenise(text string, _ ...chroma.TokeniseOption) (iter.Seq[chroma.Token], error) {
	l.tokenised++
	return func(yield func(chroma.Token) bool) { yield(chroma.Token{Type: chroma.Text, Value: text}) }, nil
}

// TestHighlightChecksTheBudgetFirst: a block met with the budget spent is
// never handed to the lexer, as one token can take a lexer's every rule
// HighlightMatchLimit long.
func TestHighlightChecksTheBudgetFirst(t *testing.T) {
	for _, c := range []struct {
		name      string
		clock     render.Clock
		tokenised int
		ok        bool
	}{
		{"time left", clockFrom(0), 1, true},
		{"spent", clockAfter(render.HighlightBudget), 0, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			l := &countingLexer{}
			_, ok, err := render.HighlightForTest(l, "a < b", c.clock)
			if err != nil {
				t.Fatal(err)
			}
			if ok != c.ok || l.tokenised != c.tokenised {
				t.Errorf("highlighted %v, tokenised %d times; want %v, %d", ok, l.tokenised, c.ok, c.tokenised)
			}
		})
	}
}
