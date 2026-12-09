// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package apdoc

import (
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// KeptElements are the HTML elements Content keeps, by name, separated by
// spaces.
const KeptElements = "p br a span em strong b i u s del code pre blockquote ul ol li h1 h2 h3 h4 h5 h6 hr sup sub"

// LinkClasses are the classes Content keeps on a link, separated by
// spaces.
const LinkClasses = "mention hashtag u-url"

// asciiSpace is HTML's ASCII whitespace, which a URL attribute's value
// may start or end with.
const asciiSpace = "\t\n\f\r "

// cellGap separates a table row's cells once the table is a line of text.
const cellGap = " | "

// Content returns a post's HTML made fit for other servers. It keeps the
// elements KeptElements names; on a link, an href that is an absolute
// https or http address or a mailto address, and the classes LinkClasses
// names; on a span, its class; on an ol, a numeric start; and no other
// attribute. A <math> becomes its TeX annotation, or its text without one,
// as <code>, or as <pre><code> when it is display maths where a block may
// stand. An <img> becomes a link to its source named by its alt text, or
// by the source without one, or its alt text alone inside a link or for a
// source that is not https. A table keeps its cells' text, the cells of a
// row separated by " | " and each row a line. A script, a style and the
// like go with their text; every other element is unwrapped to its text. A
// block that would stand inside a paragraph, a heading, a pre or text is
// unwrapped too, so the result reads back as the same tree, and Content of
// its own result changes nothing. Text that is not UTF-8 is replaced. It
// returns ErrTooDeep for HTML whose elements nest deeper than x/net/html's
// parser allows, 512, which Pisati's renderer refuses too.
func Content(s string) (string, error) {
	body := &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
	nodes, err := html.ParseFragment(strings.NewReader(strings.ToValidUTF8(s, "\uFFFD")), body)
	if err != nil {
		// Reading from a string never fails, so the parser's one error
		// is its bound on how deep elements nest.
		return "", fmt.Errorf("%w: %w", ErrTooDeep, err)
	}
	out := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	for _, n := range nodes {
		clean(n, out, scope{blocks: true})
	}
	var b strings.Builder
	for n := out.FirstChild; n != nil; n = n.NextSibling {
		if err := html.Render(&b, n); err != nil {
			return "", err
		}
	}
	return b.String(), nil
}

// scope is what may be written where Content writes next.
type scope struct {
	// blocks: a block element may stand here, as it may at the top, in a
	// blockquote, a list or a list item; never in a paragraph, a
	// heading, a pre or text.
	blocks bool
	// list: the element written last is a ul or an ol, so a list item
	// may stand here.
	list bool
	// link: inside a link, where no other link may stand.
	link bool
}

// inline is the scope inside an element that holds text alone.
func (s scope) inline() scope {
	return scope{link: s.link}
}

// clean writes what Content keeps of n into out.
func clean(n, out *html.Node, s scope) {
	switch n.Type {
	case html.TextNode:
		text(out, n.Data)
	case html.ElementNode:
		element(n, out, s)
	case html.ErrorNode, html.DocumentNode, html.CommentNode, html.DoctypeNode, html.RawNode:
	}
}

// children writes what Content keeps of each of n's children into out.
func children(n, out *html.Node, s scope) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		clean(c, out, s)
	}
}

// element writes what Content keeps of the element n into out.
func element(n, out *html.Node, s scope) {
	if n.Namespace != "" || dropped(n.Data) {
		switch {
		case dropped(n.Data):
		case n.Namespace == "math" && n.Data == "math":
			maths(n, out, s)
		default:
			children(n, out, s)
		}
		return
	}
	switch n.Data {
	case "img":
		image(n, out, s)
	case "table":
		table(n, out, s)
	case "br":
		write(out, n, nil)
	case "hr":
		if s.blocks {
			write(out, n, nil)
		}
	case "a":
		if s.link {
			children(n, out, s)
			return
		}
		children(n, write(out, n, linkAttrs(n)), scope{link: true})
	case "span":
		children(n, write(out, n, spanAttrs(n)), s.inline())
	case "em", "strong", "b", "i", "u", "s", "del", "code", "sup", "sub":
		children(n, write(out, n, nil), s.inline())
	case "p", "pre", "h1", "h2", "h3", "h4", "h5", "h6":
		if !s.blocks {
			children(n, out, s)
			return
		}
		children(n, write(out, n, nil), s.inline())
	case "blockquote":
		if !s.blocks {
			children(n, out, s)
			return
		}
		children(n, write(out, n, nil), scope{blocks: true})
	case "ul", "ol":
		if !s.blocks {
			children(n, out, s)
			return
		}
		var attrs []html.Attribute
		if n.Data == "ol" {
			attrs = startAttr(n)
		}
		children(n, write(out, n, attrs), scope{blocks: true, list: true})
	case "li":
		if !s.list {
			children(n, out, s)
			return
		}
		children(n, write(out, n, nil), scope{blocks: true})
	default:
		children(n, out, s)
	}
}

// dropped reports whether an element of this name goes with its text:
// what it holds is code, styling or markup, never words a reader sees.
func dropped(name string) bool {
	switch name {
	case "script", "style", "template", "noscript", "iframe", "noembed", "noframes", "title":
		return true
	}
	return false
}

// write appends to out an element of n's name, with attrs, and returns
// it.
func write(out, n *html.Node, attrs []html.Attribute) *html.Node {
	e := &html.Node{Type: html.ElementNode, Data: n.Data, DataAtom: n.DataAtom, Attr: attrs}
	out.AppendChild(e)
	return e
}

// writeNew appends to out a new element of the given name, and returns
// it.
func writeNew(out *html.Node, a atom.Atom, attrs []html.Attribute) *html.Node {
	e := &html.Node{Type: html.ElementNode, Data: a.String(), DataAtom: a, Attr: attrs}
	out.AppendChild(e)
	return e
}

// text appends s to out as text. Text nodes side by side are left apart,
// as joining them would copy the text once for each, and Render writes
// them as one.
func text(out *html.Node, s string) {
	if s != "" {
		out.AppendChild(&html.Node{Type: html.TextNode, Data: s})
	}
}

// attr returns the value of n's attribute key, or "".
func attr(n *html.Node, key string) string {
	v, _ := attrOf(n, key)
	return v
}

// attrOf returns the value of n's attribute key, and whether n has it.
func attrOf(n *html.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if a.Namespace == "" && a.Key == key {
			return a.Val, true
		}
	}
	return "", false
}

// linkable returns ref, trimmed, and true when it is an absolute https
// or http address with a host or a mailto address.
func linkable(ref string) (string, bool) {
	ref = strings.Trim(ref, asciiSpace)
	u, err := url.Parse(ref)
	if err != nil {
		return "", false
	}
	return ref, (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" || u.Scheme == "mailto" && u.Opaque != ""
}

// linkAttrs returns the attributes Content keeps of the link n: its
// href, then its classes. The order is fixed, as x/net/html's parser
// reorders a link's attributes.
func linkAttrs(n *html.Node) []html.Attribute {
	var out []html.Attribute
	if ref, ok := linkable(attr(n, "href")); ok {
		out = append(out, html.Attribute{Key: "href", Val: ref})
	}
	var kept []string
	for c := range strings.FieldsSeq(attr(n, "class")) {
		if slices.Contains(strings.Fields(LinkClasses), c) && !slices.Contains(kept, c) {
			kept = append(kept, c)
		}
	}
	if len(kept) > 0 {
		out = append(out, html.Attribute{Key: "class", Val: strings.Join(kept, " ")})
	}
	return out
}

// spanAttrs returns the class of the span n, when it has one.
func spanAttrs(n *html.Node) []html.Attribute {
	if c, ok := attrOf(n, "class"); ok {
		return []html.Attribute{{Key: "class", Val: c}}
	}
	return nil
}

// startAttr returns the start of the ol n, when it is a number.
func startAttr(n *html.Node) []html.Attribute {
	if v, ok := attrOf(n, "start"); ok {
		if _, err := strconv.Atoi(v); err == nil {
			return []html.Attribute{{Key: "start", Val: v}}
		}
	}
	return nil
}

// image writes the img n as a link to its source named by its alt text,
// or by the source; inside a link, or for a source that is not https,
// as its alt text alone.
func image(n, out *html.Node, s scope) {
	alt := attr(n, "alt")
	src, ok := linkable(attr(n, "src"))
	if s.link || !ok || !strings.HasPrefix(strings.ToLower(src), "https:") {
		text(out, alt)
		return
	}
	name := alt
	if name == "" {
		name = src
	}
	text(writeNew(out, atom.A, []html.Attribute{{Key: "href", Val: src}}), name)
}

// table writes the table n as its cells' text, each row a line, in a
// paragraph where a block may stand.
func table(n, out *html.Node, s scope) {
	var rows []*html.Node
	tableRows(n, &rows)
	if len(rows) == 0 {
		return
	}
	if s.blocks {
		out = writeNew(out, atom.P, nil)
	}
	inner := s.inline()
	for i, r := range rows {
		if i > 0 {
			writeNew(out, atom.Br, nil)
		}
		if r.Data == "caption" {
			children(r, out, inner)
			continue
		}
		first := true
		for c := r.FirstChild; c != nil; c = c.NextSibling {
			if c.Type != html.ElementNode || c.Data != "td" && c.Data != "th" {
				continue
			}
			if !first {
				text(out, cellGap)
			}
			first = false
			children(c, out, inner)
		}
	}
}

// tableRows appends the table n's caption and rows to rows, in order.
func tableRows(n *html.Node, rows *[]*html.Node) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != html.ElementNode || c.Namespace != "" {
			continue
		}
		switch c.Data {
		case "caption", "tr":
			*rows = append(*rows, c)
		case "thead", "tbody", "tfoot":
			tableRows(c, rows)
		}
	}
}

// texEncoding is the encoding of a TeX annotation.
const texEncoding = "application/x-tex"

// maths writes the math element n as its TeX in code: in a pre too when
// it is display maths where a block may stand.
func maths(n, out *html.Node, s scope) {
	where := out
	if s.blocks && strings.EqualFold(attr(n, "display"), "block") {
		where = writeNew(out, atom.Pre, nil)
	}
	tex, ok := annotation(n)
	if !ok {
		tex = mathText(n)
	}
	text(writeNew(where, atom.Code, nil), tex)
}

// annotation returns the text of the first TeX annotation in n.
func annotation(n *html.Node) (string, bool) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != html.ElementNode {
			continue
		}
		if c.Data == "annotation" && strings.EqualFold(attr(c, "encoding"), texEncoding) {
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
func mathText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			switch {
			case c.Type == html.TextNode:
				b.WriteString(c.Data)
			case c.Type == html.ElementNode && (c.Data == "annotation" || c.Data == "annotation-xml"):
			default:
				walk(c)
			}
		}
	}
	walk(n)
	return b.String()
}
