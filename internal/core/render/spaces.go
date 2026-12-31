// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render

import (
	"slices"
	"strings"

	"github.com/tdewolff/parse/v2/css"
)

// Spaces is how the page a text is published on shows the line breaks
// and the runs of spaces of the text.
type Spaces uint8

const (
	// SpacesFolded is a page that shows each run as one space, as HTML
	// does unless a style says otherwise. It is the zero Spaces.
	SpacesFolded Spaces = iota
	// SpacesShown is a page whose styles may show them as written.
	SpacesShown
)

// CSSSpaces returns SpacesShown for rewritten, a blog's CSS as RewriteCSS
// left it, that declares white-space or white-space-collapse with any
// value but normal, nowrap and collapse, or that cannot be read; and
// SpacesFolded for any other. It does not ask which elements the
// declaration reaches: a blog that has one shows its spaces.
func CSSSpaces(rewritten string) Spaces {
	toks, err := lexCSS(rewritten)
	if err != nil {
		return SpacesShown
	}
	for i, tk := range toks {
		if tk.kind != css.IdentToken || !toks[min(i+1, len(toks)-1)].of(css.ColonToken) {
			continue
		}
		// An escape can spell either name, so any name with one counts.
		name := strings.ToLower(tk.text)
		if strings.Contains(name, `\`) {
			return SpacesShown
		}
		if name == "white-space" || name == "white-space-collapse" {
			if showsSpaces(toks[i+2:]) {
				return SpacesShown
			}
		}
	}
	return SpacesFolded
}

// showsSpaces reads a declaration's value from its first token.
func showsSpaces(value []cssToken) bool {
	for _, tk := range value {
		switch {
		case tk.of(css.SemicolonToken, css.RightBraceToken, css.ErrorToken), tk.isDelim("!"):
			return false
		case tk.of(css.WhitespaceToken):
		case !tk.of(css.IdentToken), !slices.Contains([]string{"normal", "nowrap", "collapse"}, strings.ToLower(tk.text)):
			return true
		}
	}
	return false
}
