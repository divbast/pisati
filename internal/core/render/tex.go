// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render

import (
	"strings"

	xhtml "golang.org/x/net/html"
)

// texEncoding is the encoding of a TeX annotation.
const texEncoding = "application/x-tex"

// MathTeX returns what the math element n says in TeX, for a reader that
// does not draw MathML: the text of its first annotation whose encoding
// is application/x-tex, in any case and at any depth, or else the text n
// holds, leaving out every annotation. display reports whether n is
// display maths: whether its display attribute is block, in any case.
func MathTeX(n *xhtml.Node) (tex string, display bool) {
	display = strings.EqualFold(attrValue(n, "display"), "block")
	if tex, ok := annotation(n); ok {
		return tex, display
	}
	return mathText(n), display
}

// attrValue returns the value of n's attribute key, with no namespace,
// or "".
func attrValue(n *xhtml.Node, key string) string {
	for _, a := range n.Attr {
		if a.Namespace == "" && a.Key == key {
			return a.Val
		}
	}
	return ""
}

// annotation returns the text of the first TeX annotation in n.
func annotation(n *xhtml.Node) (string, bool) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != xhtml.ElementNode {
			continue
		}
		if c.Data == "annotation" && strings.EqualFold(attrValue(c, "encoding"), texEncoding) {
			return mathText(c), true
		}
		if tex, ok := annotation(c); ok {
			return tex, true
		}
	}
	return "", false
}

// mathText returns the text in n, leaving out annotations, which say
// again what the rest draws.
func mathText(n *xhtml.Node) string {
	var b strings.Builder
	var walk func(*xhtml.Node)
	walk = func(n *xhtml.Node) {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			switch {
			case c.Type == xhtml.TextNode:
				b.WriteString(c.Data)
			case c.Type == xhtml.ElementNode && (c.Data == "annotation" || c.Data == "annotation-xml"):
			default:
				walk(c)
			}
		}
	}
	walk(n)
	return b.String()
}
