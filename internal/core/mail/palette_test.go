// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mail_test

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/mail"
)

// cssDir is the folder of theme.css, from the repository's root.
var cssDir = filepath.Join("..", "..", "..", "web", "css")

// hue returns the accent hue of d degrees.
func hue(t *testing.T, d int) blog.AccentHue {
	t.Helper()
	h, err := blog.ParseAccentHue(strconv.Itoa(d))
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// TestPaletteMatchesTheme reads theme.css and fails when the lightness
// or chroma of a colour token the palette draws on, in either scheme, or
// the rule's share of the text colour, is not what the palette holds.
func TestPaletteMatchesTheme(t *testing.T) {
	dir, err := os.OpenRoot(cssDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := dir.Close(); err != nil {
			t.Error(err)
		}
	})
	raw, err := dir.ReadFile("theme.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(raw)
	// The more-contrast block sets the tokens again; the mail follows the
	// tokens as they stand without it.
	if at := strings.Index(css, "@media (prefers-contrast: more)"); at >= 0 {
		css = css[:at]
	}
	ok := `oklch\(\s*([\d.]+)%\s+([\d.]+)\s+var\(--accent-hue\)\s*\)`
	for name, want := range mail.ThemeTokensForTest() {
		re := regexp.MustCompile(`--color-` + regexp.QuoteMeta(name) + `:\s*light-dark\(\s*` + ok + `\s*,\s*` + ok + `\s*\)`)
		m := re.FindStringSubmatch(css)
		if m == nil {
			t.Errorf("theme.css has no --color-%s as light-dark() of two oklch() colours on the accent hue", name)
			continue
		}
		var got [4]float64
		for i := range got {
			v, err := strconv.ParseFloat(m[i+1], 64)
			if err != nil {
				t.Fatal(err)
			}
			if i%2 == 0 {
				v /= 100
			}
			got[i] = v
		}
		if got != want {
			t.Errorf("--color-%s: theme.css has L, C (light) and L, C (dark) %v, the palette %v", name, got, want)
		}
	}
	m := regexp.MustCompile(`--color-rule:\s*color-mix\(\s*in oklch\s*,\s*var\(--color-text\)\s+([\d.]+)%\s*,\s*transparent\s*\)`).
		FindStringSubmatch(css)
	if m == nil {
		t.Fatal("theme.css has no --color-rule as --color-text mixed with transparent")
	}
	if share, err := strconv.ParseFloat(m[1], 64); err != nil || share/100 != mail.RuleShareForTest {
		t.Errorf("--color-rule: theme.css has %s%% of the text colour, the palette %v", m[1], mail.RuleShareForTest)
	}
}

// rgbOf returns the channels of #rrggbb, from 0 to 255.
func rgbOf(t *testing.T, hex string) [3]float64 {
	t.Helper()
	var r, g, b uint8
	if len(hex) != 7 {
		t.Fatalf("%q is not #rrggbb", hex)
	}
	if _, err := fmt.Sscanf(hex, "#%02x%02x%02x", &r, &g, &b); err != nil {
		t.Fatalf("%q is not #rrggbb: %v", hex, err)
	}
	return [3]float64{float64(r), float64(g), float64(b)}
}

// luminance is WCAG 2.2's relative luminance of #rrggbb.
func luminance(t *testing.T, hex string) float64 {
	t.Helper()
	c := rgbOf(t, hex)
	var lin [3]float64
	for i, v := range c {
		v /= 255
		if v <= 0.04045 {
			lin[i] = v / 12.92
		} else {
			lin[i] = math.Pow((v+0.055)/1.055, 2.4)
		}
	}
	return 0.2126*lin[0] + 0.7152*lin[1] + 0.0722*lin[2]
}

// contrast is WCAG 2.2's contrast ratio of two colours.
func contrast(t *testing.T, a, b string) float64 {
	t.Helper()
	la, lb := luminance(t, a), luminance(t, b)
	return (max(la, lb) + 0.05) / (min(la, lb) + 0.05)
}

// TestPaletteContrast: at every hue from 0 to 359, in both schemes, text,
// muted text and links keep 4.5:1 on the canvas, and the rule 3:1, as
// theme.css's own contrast test holds the page.
func TestPaletteContrast(t *testing.T) {
	hexForm := regexp.MustCompile(`^#[0-9a-f]{6}$`)
	for d := range 360 {
		p := mail.PaletteFor(hue(t, d))
		for scheme, c := range map[string]mail.Colours{"light": p.Light, "dark": p.Dark} {
			for _, v := range []string{c.Canvas, c.Text, c.Muted, c.Accent, c.Rule} {
				if !hexForm.MatchString(v) {
					t.Fatalf("hue %d, %s: %q is not #rrggbb", d, scheme, v)
				}
			}
			for _, pair := range []struct {
				name, fore string
				least      float64
			}{{"text", c.Text, 4.5}, {"muted", c.Muted, 4.5}, {"accent", c.Accent, 4.5}, {"rule", c.Rule, 3}} {
				if r := contrast(t, pair.fore, c.Canvas); r < pair.least {
					t.Errorf("hue %d, %s: %s %s on %s is %.2f:1, want %v:1", d, scheme, pair.name, pair.fore, c.Canvas, r, pair.least)
				}
			}
		}
	}
}

// TestPaletteGolden writes the palette every 30 degrees, and Pisati's
// own hue, and compares it with testdata/palette/hues.golden.
func TestPaletteGolden(t *testing.T) {
	var b strings.Builder
	for _, d := range []int{0, 30, 60, 90, 120, 150, 180, 210, 240, 250, 270, 300, 330} {
		p := mail.PaletteFor(hue(t, d))
		fmt.Fprintf(&b, "%3d light %+v\n%3d dark  %+v\n", d, p.Light, d, p.Dark)
	}
	golden(t, openTestdata(t, "palette"), "hues.golden", b.String())
	if mail.PaletteFor(blog.DefaultAccentHue()) != mail.PaletteFor(hue(t, 250)) {
		t.Error("the default hue's palette is not hue 250's")
	}
}
