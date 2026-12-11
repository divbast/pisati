// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mail

// RuleShareForTest is the palette's share of the text colour in the rule.
const RuleShareForTest = colorRuleShare

// ThemeTokensForTest returns the palette's lightness and chroma of each
// theme.css token it draws on, by the token's name after --color-: light
// L, light C, dark L, dark C.
func ThemeTokensForTest() map[string][4]float64 {
	return map[string][4]float64{
		"canvas":     {colorCanvasLightL, colorCanvasLightC, colorCanvasDarkL, colorCanvasDarkC},
		"text":       {colorTextLightL, colorTextLightC, colorTextDarkL, colorTextDarkC},
		"text-muted": {colorTextMutedLightL, colorTextMutedLightC, colorTextMutedDarkL, colorTextMutedDarkC},
		"accent":     {colorAccentLightL, colorAccentLightC, colorAccentDarkL, colorAccentDarkC},
	}
}
