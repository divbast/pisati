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
	// subscribeMark asks for the blog's subscribe form where it stands,
	// as an HTML block of its own at the top of a text.
	subscribeMark = "<!--emailsub-->"
)

// SubscribePlaceholder is what Render writes where a text asks for the
// subscribe form: an empty block. The cleaning policy keeps no
// data-pisati attribute, so a writer's own HTML never holds it. A page
// that offers the form puts it in the placeholder's place; every other
// output, feeds, ActivityPub, mail among them, takes it out with
// RemoveSubscribe.
const SubscribePlaceholder = `<div data-pisati="subscribe"></div>`

// RemoveSubscribe returns h without its subscribe placeholders.
func RemoveSubscribe(h string) string {
	return strings.ReplaceAll(h, SubscribePlaceholder, "")
}

// subscribeClass returns the class of the block that stands in for the
// mark of a text whose nonce is nonce, until after cleaning.
func subscribeClass(nonce string) string {
	return "subscribe-" + nonce
}

// placeSubscribe puts the subscribe placeholder where the stand-in for
// the mark of a text whose nonce is nonce stands in h.
func placeSubscribe(h, nonce string) string {
	return strings.ReplaceAll(h, blockTag(subscribeClass(nonce)), SubscribePlaceholder)
}

// placeSubscribeMark replaces the first top-level HTML block of doc that
// is exactly <!--emailsub--> with the stand-in for the placeholder. One
// inside code, a list or a quote, or in a line of other text, is not
// found.
func placeSubscribeMark(doc ast.Node, source []byte, nonce string) {
	for c := doc.FirstChild(); c != nil; c = c.NextSibling() {
		hb, ok := c.(*ast.HTMLBlock)
		if !ok || strings.TrimSpace(hb.Value.Str(source)) != subscribeMark {
			continue
		}
		doc.ReplaceChild(c, newPlaceholder(c, subscribeClass(nonce)))
		return
	}
}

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
