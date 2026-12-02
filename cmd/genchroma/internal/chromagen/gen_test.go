// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package chromagen_test

import (
	"bytes"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/alecthomas/chroma/v3"
	"github.com/alecthomas/chroma/v3/styles"

	"github.com/divbast/pisati/cmd/genchroma/internal/chromagen"
)

// style returns chroma's style name.
func style(t *testing.T, name string) *chroma.Style {
	t.Helper()
	s, ok := styles.Lookup(name)
	if !ok {
		t.Fatalf("chroma has no style %s", name)
	}
	return s
}

func TestOKLCH(t *testing.T) {
	// Each value is worked out apart from the generator, from the same
	// matrices, and red's matches CSS Color 4's own example,
	// oklch(62.8% 0.2577 29.23).
	for hex, want := range map[string]string{
		"#ff0000": "oklch(62.8% 0.2577 29.23)",
		"#0000ff": "oklch(45.2% 0.3132 264.1)",
		"#ffffff": "oklch(100% 0 0)",
		"#000000": "oklch(0% 0 0)",
		"#7f7f7f": "oklch(59.65% 0 0)",
		"#0d1117": "oklch(17.63% 0.01402 258.4)",
		"#e6edf3": "oklch(94.25% 0.01105 243.7)",
	} {
		c := chroma.ParseColour(hex)
		if !c.IsSet() {
			t.Fatalf("ParseColour(%s) is unset", hex)
		}
		if got := chromagen.OKLCH(c); got != want {
			t.Errorf("OKLCH(%s) = %s, want %s", hex, got, want)
		}
	}
}

// The parts of the stylesheet the test reads: each rule, with its
// selector and declarations, and each declaration.
var (
	reRule        = regexp.MustCompile(`(?m)^  (\.chroma(?: \.([a-z0-9]+))?) \{\n((?:    [^\n]*\n)*)  \}\n`)
	reDeclaration = regexp.MustCompile(`^    ([a-z-]+): (.*);$`)
	reColour      = regexp.MustCompile(`^light-dark\((oklch\([0-9.]+% [0-9.]+ [0-9.]+\)), (oklch\([0-9.]+% [0-9.]+ [0-9.]+\))\)$`)
	reHex         = regexp.MustCompile(`#[0-9A-Fa-f]{3,8}\b`)
)

// declared are the properties a rule may set: none of them physical.
var declared = []string{"color", "background-color", "font-weight", "font-style", "text-decoration"}

func TestGenerateCodeCSS(t *testing.T) {
	light, dark := style(t, chromagen.LightStyle), style(t, chromagen.DarkStyle)
	css, err := chromagen.CSS(light, dark)
	if err != nil {
		t.Fatalf("CSS: %v", err)
	}
	if again, err := chromagen.CSS(light, dark); err != nil || !bytes.Equal(css, again) {
		t.Fatalf("two runs write different stylesheets: %v", err)
	}
	generated, err := chromagen.Generate()
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if !bytes.Equal(css, generated) {
		t.Fatal("Generate does not write the stylesheet of github and github-dark")
	}
	text := string(css)
	if !strings.Contains(text, "\n@layer components {\n") || !strings.HasSuffix(text, "\n}\n") {
		t.Fatalf("the stylesheet is not one @layer components block:\n%s", text)
	}
	if hex := reHex.FindString(text); hex != "" {
		t.Errorf("the stylesheet holds the hex colour %s", hex)
	}

	colours := map[string]string{}
	classes := map[string]bool{}
	chromaRule := false
	for _, m := range reRule.FindAllStringSubmatch(text, -1) {
		selector, class, body := m[1], m[2], m[3]
		if class == "" {
			chromaRule = true
			if !strings.Contains(body, "    background-color: ") {
				t.Errorf(".chroma has no background colour:\n%s", body)
			}
		} else {
			if classes[class] {
				t.Errorf("%s has two rules", selector)
			}
			classes[class] = true
		}
		for line := range strings.Lines(strings.TrimSuffix(body, "\n")) {
			d := reDeclaration.FindStringSubmatch(strings.TrimSuffix(line, "\n"))
			if d == nil {
				t.Errorf("%s holds %q, not one declaration", selector, line)
				continue
			}
			if !slices.Contains(declared, d[1]) {
				t.Errorf("%s sets %s, which is not one of %v", selector, d[1], declared)
			}
			colours[selector+" "+d[1]] = d[2]
			if strings.HasSuffix(d[1], "color") && !reColour.MatchString(d[2]) {
				t.Errorf("%s's %s is %s, not light-dark() of two oklch() colours", selector, d[1], d[2])
			}
		}
	}
	if !chromaRule {
		t.Error("the stylesheet has no .chroma rule")
	}

	// Every token class either style styles apart from its background
	// has a rule, and no other class has one.
	want := map[string]bool{}
	lightBg, darkBg := light.Get(chroma.Background), dark.Get(chroma.Background)
	for tt, class := range chroma.StandardTypes {
		if class == "" || (tt < 0 && tt > chroma.Error) || tt == chroma.TextWhitespace {
			continue
		}
		if !light.Get(tt).Sub(lightBg).IsZero() || !dark.Get(tt).Sub(darkBg).IsZero() {
			want[class] = true
		}
	}
	if got, w := slices.Sorted(maps.Keys(classes)), slices.Sorted(maps.Keys(want)); !slices.Equal(got, w) {
		t.Errorf("rules for the classes\n%v\nwant\n%v", got, w)
	}
	for _, class := range []string{"k", "nf", "s", "c", "err"} {
		if !classes[class] {
			t.Errorf("no rule for .%s", class)
		}
	}
	if classes["w"] {
		t.Error("whitespace, which draws nothing, has a rule")
	}

	// Plain code's colours, and the colours of a token only the dark style
	// colours, are GitHub's text colour in light and github-dark's text
	// colour in dark; NameBuiltinPseudo is darkened in light alone.
	plain := "light-dark(" + oklch(t, chromagen.LightText) + ", " + oklch(t, "#e6edf3") + ")"
	for selector, want := range map[string]string{
		".chroma color":     plain,
		".chroma .ne color": "light-dark(" + oklch(t, chromagen.LightText) + ", " + oklch(t, "#f0883e") + ")",
		".chroma .bp color": "light-dark(oklch(54.96% 0.01899 251), " + oklch(t, "#e6edf3") + ")",
	} {
		if got := colours[selector]; got != want {
			t.Errorf("%s is %s, want %s", selector, got, want)
		}
	}
}

// oklch returns hex as OKLCH writes it.
func oklch(t *testing.T, hex string) string {
	t.Helper()
	c := chroma.ParseColour(hex)
	if !c.IsSet() {
		t.Fatalf("ParseColour(%s) is unset", hex)
	}
	return chromagen.OKLCH(c)
}

func TestCSSRefusesAChangedStyle(t *testing.T) {
	light, dark := style(t, chromagen.LightStyle), style(t, chromagen.DarkStyle)
	changed, err := light.Builder().Add(chroma.NameBuiltinPseudo, "#6a737e").Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if _, err := chromagen.CSS(changed, dark); !errors.Is(err, chromagen.ErrStaleOverride) {
		t.Errorf("CSS with a new NameBuiltinPseudo: %v, want ErrStaleOverride", err)
	}
	noText, err := dark.Builder().Add(chroma.Background, "bg:#0d1117").Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if _, err := chromagen.CSS(light, noText); !errors.Is(err, chromagen.ErrNoTextColour) {
		t.Errorf("CSS with no dark text colour: %v, want ErrNoTextColour", err)
	}
}
