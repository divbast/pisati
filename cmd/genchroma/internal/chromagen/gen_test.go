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

	"github.com/pisati-platform/pisati/cmd/genchroma/internal/chromagen"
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

	colours, classes := checkCodeRules(t, text)
	checkCodeClasses(t, light, dark, classes)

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

// checkCodeRules checks each rule of the stylesheet text and returns the
// declared values by selector and property, and the token classes with a
// rule.
func checkCodeRules(t *testing.T, text string) (map[string]string, map[string]bool) {
	t.Helper()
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
	return colours, classes
}

// checkCodeClasses checks that every token class either style styles
// apart from its background has a rule in classes, and no other class has
// one.
func checkCodeClasses(t *testing.T, light, dark *chroma.Style, classes map[string]bool) {
	t.Helper()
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

// reMailRule is one rule of a mail stylesheet: its selector, its class
// and its declarations, one to a line.
var reMailRule = regexp.MustCompile(`(?m)^(\.chroma(?: \.([a-z0-9]+))?) \{\n((?:  [^\n]*\n)*)\}\n`)

// mailRules returns each rule of the mail stylesheet css by its selector,
// as its declarations by property, failing the test on anything but
// comments and rules, or a rule twice.
func mailRules(t *testing.T, name, css string) map[string]map[string]string {
	t.Helper()
	rules := map[string]map[string]string{}
	rest := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(css, "")
	for _, m := range reMailRule.FindAllStringSubmatch(rest, -1) {
		if rules[m[1]] != nil {
			t.Errorf("%s has two rules for %s", name, m[1])
		}
		rules[m[1]] = map[string]string{}
		for line := range strings.Lines(m[3]) {
			d, ok := strings.CutSuffix(strings.TrimSpace(line), ";")
			property, value, found := strings.Cut(d, ": ")
			if !ok || !found || !slices.Contains(declared, property) {
				t.Errorf("%s: %s holds %q, not a declaration of %v", name, m[1], line, declared)
				continue
			}
			rules[m[1]][property] = value
		}
	}
	if left := strings.TrimSpace(reMailRule.ReplaceAllString(rest, "")); left != "" {
		t.Errorf("%s holds %q, neither a comment nor a rule", name, left)
	}
	return rules
}

// TestGenerateMailCSS: the mail's stylesheets of highlighted code hold
// the same rules as the page's, with each colour as the sRGB hex the
// style gives: the light one each class's colours, background and
// weight, slant or underline, for a mail client to inline, and the dark
// one each class's dark colours alone, for a mail client that asks for
// the dark scheme.
func TestGenerateMailCSS(t *testing.T) {
	light, dark := style(t, chromagen.LightStyle), style(t, chromagen.DarkStyle)
	lightCSS, darkCSS, err := chromagen.MailCSS(light, dark)
	if err != nil {
		t.Fatalf("MailCSS: %v", err)
	}
	genLight, genDark, err := chromagen.GenerateMail()
	if err != nil || !bytes.Equal(lightCSS, genLight) || !bytes.Equal(darkCSS, genDark) {
		t.Fatalf("GenerateMail does not write the stylesheets of github and github-dark: %v", err)
	}
	page, err := chromagen.CSS(light, dark)
	if err != nil {
		t.Fatalf("CSS: %v", err)
	}
	var pageSelectors []string
	for _, m := range reRule.FindAllStringSubmatch(string(page), -1) {
		pageSelectors = append(pageSelectors, m[1])
	}
	lightRules, darkRules := mailRules(t, "light", string(lightCSS)), mailRules(t, "dark", string(darkCSS))
	if got := slices.Sorted(maps.Keys(lightRules)); !slices.Equal(got, slices.Sorted(slices.Values(pageSelectors))) {
		t.Errorf("the light mail stylesheet has rules for\n%v\nwant the page's\n%v", got, pageSelectors)
	}
	for selector, decls := range darkRules {
		for property, value := range decls {
			if !strings.HasSuffix(property, "color") {
				t.Errorf("the dark mail stylesheet sets %s on %s, not a colour", property, selector)
			}
			v, ok := strings.CutSuffix(value, " !important")
			if !ok {
				t.Errorf("the dark mail stylesheet's %s on %s is %q, not !important", property, selector, value)
			}
			decls[property] = v
		}
		if lightRules[selector] == nil {
			t.Errorf("the dark mail stylesheet has a rule for %s, which the light one lacks", selector)
		}
	}
	for _, css := range [][]byte{lightCSS, darkCSS} {
		if strings.Contains(string(css), "oklch(") || regexp.MustCompile(`(?m)^\s*@`).Match(css) {
			t.Errorf("a mail stylesheet holds oklch() or an at-rule:\n%s", css)
		}
	}
	for _, c := range []struct {
		rules             map[string]map[string]string
		selector, p, want string
	}{
		{lightRules, ".chroma", "color", chromagen.LightText},
		{lightRules, ".chroma", "background-color", "#f7f7f7"},
		{darkRules, ".chroma", "color", "#e6edf3"},
		{darkRules, ".chroma", "background-color", "#0d1117"},
		{lightRules, ".chroma .k", "color", light.Get(chroma.Keyword).Colour.String()},
		{darkRules, ".chroma .k", "color", dark.Get(chroma.Keyword).Colour.String()},
		{lightRules, ".chroma .ne", "color", chromagen.LightText},
		{darkRules, ".chroma .ne", "color", "#f0883e"},
		{lightRules, ".chroma .bp", "color", "#69727c"},
		{lightRules, ".chroma .err", "background-color", "#82071e"},
		{lightRules, ".chroma .gs", "font-weight", "bold"},
	} {
		if got := c.rules[c.selector][c.p]; got != c.want {
			t.Errorf("%s's %s is %q, want %q", c.selector, c.p, got, c.want)
		}
	}
	if _, ok := darkRules[".chroma .gs"]["font-weight"]; ok {
		t.Error("the dark mail stylesheet sets a weight, which the light one already gives both schemes")
	}
}
