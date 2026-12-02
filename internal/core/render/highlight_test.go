// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render_test

import (
	"strings"
	"testing"

	"github.com/divbast/pisati/internal/core/render"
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
