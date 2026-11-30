// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render

import (
	"strings"

	"github.com/yuin/goldmark/v2/ast"
)

// The shortcodes WriteFreely reads, each an HTML comment that is exactly
// this.
const (
	// moreMark ends a post's excerpt, as an HTML block of its own.
	moreMark = "<!--more-->"
	// nosigMark hides the blog's signature under the post, as an HTML
	// block or as raw HTML in a line.
	nosigMark = "<!--nosig-->"
)

// SignatureRule is whether a post shows its blog's signature. The zero
// SignatureRule is SignatureShown.
type SignatureRule uint8

// The signature rules.
const (
	// SignatureShown is the default: the signature follows the post.
	SignatureShown SignatureRule = iota
	// SignatureHidden is a post that holds <!--nosig-->.
	SignatureHidden
)

// moreOffset returns where in the source the first HTML block at the top
// of doc that is exactly <!--more--> starts, and whether there is one.
// One inside code, or in a line of other text, is not found.
func moreOffset(doc ast.Node, source []byte) (int, bool) {
	for c := doc.FirstChild(); c != nil; c = c.NextSibling() {
		hb, ok := c.(*ast.HTMLBlock)
		if !ok || strings.TrimSpace(hb.Value.Str(source)) != moreMark {
			continue
		}
		if segs := hb.Value.Segments(); len(segs) > 0 {
			return segs[0].Start, true
		}
	}
	return 0, false
}

// isNosig reports whether n is an HTML block, or raw HTML in a line, that
// is exactly <!--nosig-->.
func isNosig(n ast.Node, source []byte) bool {
	switch n := n.(type) {
	case *ast.HTMLBlock:
		return strings.TrimSpace(n.Value.Str(source)) == nosigMark
	case *ast.RawHTML:
		return n.Value.Str(source) == nosigMark
	}
	return false
}
