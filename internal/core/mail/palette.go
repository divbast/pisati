// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mail

import (
	"math"
	"strconv"

	"github.com/pisati-platform/pisati/internal/core/blog"
)

// The lightness (0 to 1) and chroma of web/css/theme.css's colour tokens,
// in the light and the dark scheme, each named after its token, which
// the mail's colours are drawn from at a blog's accent hue. A test reads
// theme.css and fails when they drift apart.
const (
	colorCanvasLightL, colorCanvasLightC       = 0.99, 0.004
	colorCanvasDarkL, colorCanvasDarkC         = 0.18, 0.012
	colorTextLightL, colorTextLightC           = 0.23, 0.02
	colorTextDarkL, colorTextDarkC             = 0.92, 0.01
	colorTextMutedLightL, colorTextMutedLightC = 0.45, 0.02
	colorTextMutedDarkL, colorTextMutedDarkC   = 0.72, 0.015
	colorAccentLightL, colorAccentLightC       = 0.47, 0.15
	colorAccentDarkL, colorAccentDarkC         = 0.78, 0.12
	// colorRuleShare is --color-rule's share of --color-text, mixed with
	// transparent, so laid over the canvas.
	colorRuleShare = 0.48
)

// Colours are one scheme's colours of an HTML message, each as #rrggbb.
type Colours struct {
	// Canvas is the background.
	Canvas string
	// Text is the body text.
	Text string
	// Muted is text that matters less, such as the footer.
	Muted string
	// Accent is links.
	Accent string
	// Rule is a line that only separates.
	Rule string
}

// Palette is the colours of an HTML message in the light scheme, and in
// the dark scheme for a mail client that asks for it.
type Palette struct {
	Light, Dark Colours
}

// PaletteFor returns the palette of a blog whose accent hue is hue: the
// colours theme.css gives the blog's pages, converted from OKLCH to sRGB,
// each channel clipped to sRGB as browsers show a colour outside it, and
// rounded to 8 bits. The rule is the text colour laid over the canvas at
// --color-rule's share, blended in sRGB as a browser blends it.
func PaletteFor(hue blog.AccentHue) Palette {
	h := float64(hue.Degrees())
	return Palette{
		Light: colours(h,
			oklch{colorCanvasLightL, colorCanvasLightC}, oklch{colorTextLightL, colorTextLightC},
			oklch{colorTextMutedLightL, colorTextMutedLightC}, oklch{colorAccentLightL, colorAccentLightC}),
		Dark: colours(h,
			oklch{colorCanvasDarkL, colorCanvasDarkC}, oklch{colorTextDarkL, colorTextDarkC},
			oklch{colorTextMutedDarkL, colorTextMutedDarkC}, oklch{colorAccentDarkL, colorAccentDarkC}),
	}
}

// oklch is a colour's OKLCH lightness, from 0 to 1, and chroma; its hue
// is the blog's.
type oklch struct {
	l, c float64
}

// srgb is a colour's sRGB channels, from 0 to 1, transfer function
// applied.
type srgb [3]float64

// colours returns one scheme's colours at hue h.
func colours(h float64, canvas, text, muted, accent oklch) Colours {
	back, fore := canvas.srgb(h), text.srgb(h)
	var rule srgb
	for i := range rule {
		rule[i] = colorRuleShare*fore[i] + (1-colorRuleShare)*back[i]
	}
	return Colours{
		Canvas: back.hex(),
		Text:   fore.hex(),
		Muted:  muted.srgb(h).hex(),
		Accent: accent.srgb(h).hex(),
		Rule:   rule.hex(),
	}
}

// srgb converts c at hue h to sRGB, by Björn Ottosson's OKLab matrices,
// clipping each channel to sRGB.
func (c oklch) srgb(h float64) srgb {
	rad := h * math.Pi / 180
	a, b := c.c*math.Cos(rad), c.c*math.Sin(rad)
	l := cube(c.l + 0.3963377774*a + 0.2158037573*b)
	m := cube(c.l - 0.1055613458*a - 0.0638541728*b)
	s := cube(c.l - 0.0894841775*a - 1.291485548*b)
	return srgb{
		encode(4.0767416621*l - 3.3077115913*m + 0.2309699292*s),
		encode(-1.2684380046*l + 2.6097574011*m - 0.3413193965*s),
		encode(-0.0041960863*l - 0.7034186147*m + 1.707614701*s),
	}
}

// cube returns v cubed.
func cube(v float64) float64 {
	return v * v * v
}

// encode clips the linear channel v to sRGB and applies sRGB's transfer
// function.
func encode(v float64) float64 {
	v = min(1, max(0, v))
	if v <= 0.0031308 {
		return 12.92 * v
	}
	return 1.055*math.Pow(v, 1/2.4) - 0.055
}

// hex writes c as #rrggbb, each channel rounded to 8 bits.
func (c srgb) hex() string {
	b := []byte{'#'}
	for _, v := range c {
		n := int64(math.Round(v * 255))
		if n < 16 {
			b = append(b, '0')
		}
		b = strconv.AppendInt(b, n, 16)
	}
	return string(b)
}
