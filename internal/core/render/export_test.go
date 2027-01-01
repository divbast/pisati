// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render

import (
	"slices"
	"strings"

	"github.com/alecthomas/chroma/v3"
	"github.com/pisati-platform/pisati/internal/core/richdoc"
)

// CleanForTest runs step (4) of the pipeline on h: the style filter, for
// the rich set, then the policy for t and e, then the balancing pass.
func CleanForTest(h string, t Trust, e EmbedHosts) string {
	out, err := cleanHTML(h, t, e)
	if err != nil {
		return "cleaning failed: " + err.Error()
	}
	return out
}

// FilterStyleForTest returns the declarations of a style attribute's
// value s that the style filter keeps.
func FilterStyleForTest(s string) string {
	return filterStyle(s)
}

// MathNonceForTest returns the nonce the placeholders of text's maths
// carry.
func MathNonceForTest(text string) string {
	return mathNonce(text)
}

// StagesForTest renders in as Render does, and also returns the body as
// step (4) left it, before the byte rewrites and the maths swap.
func StagesForTest(r *Renderer, in Input, m Maths) (string, Output, error) {
	return r.render(in, m)
}

// RichPropertiesForTest returns the rich set's CSS properties, sorted.
func RichPropertiesForTest() []string {
	return sortedFields(richProperties)
}

// SafeElementsForTest returns the safe set's elements, sorted.
func SafeElementsForTest() []string {
	return sortedFields(safeElements + " " + embedElements)
}

// UnescapeCSSForTest returns s with every CSS escape in it replaced by
// the character it stands for, as the rewriter reads them.
func UnescapeCSSForTest(s string) string {
	return cssUnescape(s)
}

// PisatiFontFamiliesForTest returns the font families Pisati's own CSS
// names, which blog CSS can't take, sorted.
func PisatiFontFamiliesForTest() []string {
	f := strings.Split(pisatiFontFamilies, ",")
	slices.Sort(f)
	return f
}

// RefusedCounterStylesForTest returns the counter style names blog CSS
// can't take, sorted.
func RefusedCounterStylesForTest() []string {
	c := refusedCounterStyles()
	slices.Sort(c)
	return c
}

// AllowedPseudosForTest returns the pseudo-classes and pseudo-elements
// blog CSS may hold, sorted.
func AllowedPseudosForTest() []string {
	return sortedFields(allowedPseudos)
}

// HighlightForTest highlights code with l, as the walk highlights a
// block, within a budget of HighlightBudget read from clock, and returns
// the HTML and whether the block was highlighted.
func HighlightForTest(l chroma.Lexer, code string, clock Clock) (string, bool, error) {
	h, err := newHighlighter()
	if err != nil {
		return "", false, err
	}
	out, ok := h.highlight(codeLexer{lexer: l}, code, newBudget(clock))
	return out, ok, nil
}

// ReplacedBlockForTest simulates an extension replacing the second block
// with a reference definition whose position may no longer be known.
func ReplacedBlockForTest(r *Renderer, source string, pos int) (richdoc.Doc, error) {
	d := documentMapper{source: []byte(source)}
	root := r.plain.Parse(d.source)
	replacement := r.plain.Parse([]byte("[x]: u")).FirstChild()
	replacement.SetPos(pos)
	root.ReplaceChild(root.FirstChild().NextSibling(), replacement)
	return d.document(root)
}

// TableCellsForTest returns the cells the bound counts for text.
func TableCellsForTest(text string) int {
	return tableCells([]byte(text))
}
