// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mail

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// The marks a TextForm puts where a converter to plain text needs help:
// characters a converter writes as they are, and that a mail's text
// never holds, since TextFormOf takes them out of it.
const (
	// preMark stands for a pre, whose text Finish puts back as written.
	preMark = '\ufffc'
	// quoteOpen and quoteClose stand at the start and the end of a
	// blockquote, whose lines Finish quotes.
	quoteOpen  = '\ufff9'
	quoteClose = '\ufffb'
)

// paragraphElements are the blocks a simple converter to plain text does
// not know, which a TextForm makes paragraphs, so their text does not
// run together, separated by spaces.
const paragraphElements = "address article aside caption dd details dialog div dl dt figcaption figure footer " +
	"header hgroup hr main nav section summary table tbody tfoot thead tr"

// TextForm is the HTML of a message made ready for a converter to plain
// text that knows paragraphs, headings, list items and line breaks, and
// no other block, such as k3a/html2text, then Finish to lay out what the
// converter writes. The zero TextForm is the form of no HTML.
type TextForm struct {
	html string
	pres preTexts
}

// preTexts is the text of each pre, in the order ready meets them.
type preTexts []string

// TextFormOf returns the text form of mailHTML, the HTML of a message,
// such as Content's mail form. Each link becomes its text followed by its
// address in brackets, or its address alone when its text is empty or is
// the address; a link with no address becomes its text. Each image
// becomes its alt text in square brackets, or nothing when it has none.
// Each item of an ordered list becomes a line that starts with its
// number, as a browser counts it. Each block the
// converter does not know becomes a paragraph, and a table cell ends in
// a space. Each pre becomes a mark, which Finish replaces with the pre's
// text as written, and each blockquote is marked at its start and its
// end, so Finish can quote its lines. Comments go. Text that is not
// UTF-8 is replaced. It returns ErrTooDeep for HTML nested deeper than
// the parser allows.
func TextFormOf(mailHTML string) (TextForm, error) {
	nodes, err := parse(strings.ToValidUTF8(mailHTML, "�"))
	if err != nil {
		return TextForm{}, err
	}
	holder := newElement(atom.Div, nil, nodes...)
	var f TextForm
	f.pres.ready(holder)
	var b strings.Builder
	for n := holder.FirstChild; n != nil; n = n.NextSibling {
		if err := html.Render(&b, n); err != nil {
			return TextForm{}, err
		}
	}
	f.html = b.String()
	return f, nil
}

// HTML returns the HTML to give the converter.
func (f TextForm) HTML() string {
	return f.html
}

// Finish returns the plain text of the message from text, what the
// converter wrote from HTML: each line trimmed of spaces, one blank line
// between paragraphs, each pre's text as it was written, and each line
// inside a blockquote quoted with one > for each blockquote around it,
// as RFC 3676 quotes, with a space after the quote marks when the line
// holds text. A line outside every blockquote that starts with ">" gets
// a space before it, as RFC 3676 space-stuffs a line, so it is not read
// as a quote: only a blockquote's lines start with ">". Line breaks are
// LF, and the text ends with no line break.
func (f TextForm) Finish(text string) string {
	var b strings.Builder
	pre := 0
	for i, g := range paragraphs(text) {
		if i > 0 {
			b.WriteString(quoted(min(g.depth, g.prev), ""))
			b.WriteByte('\n')
		}
		for _, line := range g.lines {
			for l := range strings.SplitSeq(f.fill(line, &pre), "\n") {
				b.WriteString(quoted(g.depth, strings.TrimRight(l, " \t")))
				b.WriteByte('\n')
			}
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// paragraph is lines of a converter's text with no blank line between
// them, inside depth blockquotes, after a paragraph inside prev.
type paragraph struct {
	depth, prev int
	lines       []string
}

// paragraphs splits text, a converter's text, into its paragraphs, each
// line trimmed of spaces and the blockquote marks taken out: a mark ends
// a paragraph, as a blank line does.
func paragraphs(text string) []paragraph {
	var ps []paragraph
	depth, open := 0, false
	add := func(piece string) {
		piece = strings.Trim(piece, " \t\r")
		if piece == "" {
			return
		}
		if !open {
			prev := 0
			if len(ps) > 0 {
				prev = ps[len(ps)-1].depth
			}
			ps = append(ps, paragraph{depth: depth, prev: prev})
			open = true
		}
		ps[len(ps)-1].lines = append(ps[len(ps)-1].lines, piece)
	}
	for line := range strings.SplitSeq(text, "\n") {
		if strings.Trim(line, " \t\r") == "" {
			open = false
			continue
		}
		start := 0
		for i, r := range line {
			if r != quoteOpen && r != quoteClose {
				continue
			}
			add(line[start:i])
			open = false
			if r == quoteOpen {
				depth++
			} else if depth > 0 {
				depth--
			}
			start = i + utf8.RuneLen(r)
		}
		add(line[start:])
	}
	return ps
}

// fill puts in line the text of each pre whose mark it holds, from the
// *next pre on; a mark with no pre left goes.
func (f TextForm) fill(line string, next *int) string {
	if !strings.ContainsRune(line, preMark) {
		return line
	}
	var b strings.Builder
	for _, r := range line {
		switch {
		case r != preMark:
			b.WriteRune(r)
		case *next < len(f.pres):
			b.WriteString(f.pres[*next])
			*next++
		}
	}
	return b.String()
}

// quoted returns line inside depth blockquotes; outside every
// blockquote, a line that starts with ">" has a space put before it.
func quoted(depth int, line string) string {
	switch {
	case depth == 0:
		return Unquoted(line)
	case line == "":
		return strings.Repeat(">", depth)
	}
	return strings.Repeat(">", depth) + " " + line
}

// ready makes the children of n ready for the converter, in place, and
// adds the text of each pre in them to p.
func (p *preTexts) ready(n *html.Node) {
	var next *html.Node
	for c := n.FirstChild; c != nil; c = next {
		next = c.NextSibling
		switch c.Type {
		case html.TextNode:
			c.Data = unmarked(c.Data)
		case html.ElementNode:
			p.element(c)
		case html.ErrorNode, html.DocumentNode, html.CommentNode, html.DoctypeNode, html.RawNode:
			n.RemoveChild(c)
		}
	}
}

// element makes the element n ready for the converter, in place, and
// adds the text of each pre in it to p.
func (p *preTexts) element(n *html.Node) {
	if n.DataAtom == atom.Pre {
		*p = append(*p, preText(n))
		replace(n, mark(preMark))
		return
	}
	p.ready(n)
	switch {
	case n.DataAtom == atom.A:
		link(n)
	case n.DataAtom == atom.Blockquote:
		n.Parent.InsertBefore(mark(quoteOpen), n)
		n.Parent.InsertBefore(mark(quoteClose), n.NextSibling)
	case n.DataAtom == atom.Img:
		image(n)
	case n.DataAtom == atom.Ol:
		numbered(n)
	case n.DataAtom == atom.Td || n.DataAtom == atom.Th:
		n.AppendChild(&html.Node{Type: html.TextNode, Data: " "})
	case named(paragraphElements, n.Data):
		n.Data, n.DataAtom, n.Attr = "p", atom.P, nil
	}
}

// image puts the image n's alt text in its place, in brackets, or takes
// it out when it has none: a converter writes nothing for an image.
func image(n *html.Node) {
	alt, _ := attrOf(n, "alt")
	alt = strings.Join(strings.Fields(unmarked(alt)), " ")
	if alt == "" {
		n.Parent.RemoveChild(n)
		return
	}
	replace(n, &html.Node{Type: html.TextNode, Data: "[" + alt + "]"})
}

// numbered writes each item of the ordered list n as a line break, then
// its number as a browser counts it, from the list's start, down when it
// is reversed, and from an item's own value, then the item's content: a
// converter writes every item of a list as a bullet.
func numbered(n *html.Node) {
	var items []*html.Node
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && c.DataAtom == atom.Li {
			items = append(items, c)
		}
	}
	_, reversed := attrOf(n, "reversed")
	step, next := 1, 1
	if reversed {
		step, next = -1, len(items)
	}
	if v, ok := numberOf(n, "start"); ok {
		next = v
	}
	for _, li := range items {
		if v, ok := numberOf(li, "value"); ok {
			next = v
		}
		n.InsertBefore(newElement(atom.Br, nil), li)
		n.InsertBefore(&html.Node{Type: html.TextNode, Data: strconv.Itoa(next) + ". "}, li)
		for c := li.FirstChild; c != nil; c = li.FirstChild {
			li.RemoveChild(c)
			n.InsertBefore(c, li)
		}
		n.RemoveChild(li)
		next += step
	}
	n.Attr = nil
}

// attrOf returns the value of n's attribute key, and whether n has it.
func attrOf(n *html.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if a.Key == key && a.Namespace == "" {
			return a.Val, true
		}
	}
	return "", false
}

// numberOf returns n's attribute key as an integer, and whether it is
// one.
func numberOf(n *html.Node, key string) (int, bool) {
	v, ok := attrOf(n, key)
	if !ok {
		return 0, false
	}
	i, err := strconv.Atoi(strings.TrimSpace(v))
	return i, err == nil
}

// mark returns a paragraph holding the mark r alone.
func mark(r rune) *html.Node {
	return newElement(atom.P, nil, &html.Node{Type: html.TextNode, Data: string(r)})
}

// link puts the link n's text and its address in its place.
func link(n *html.Node) {
	href := ""
	for _, a := range n.Attr {
		if a.Key == "href" && a.Namespace == "" {
			href = strings.TrimSpace(unmarked(a.Val))
		}
	}
	var text strings.Builder
	textOf(n, &text)
	label := strings.Join(strings.Fields(text.String()), " ")
	switch {
	case href == "":
	case label == "" || label == href:
		replace(n, &html.Node{Type: html.TextNode, Data: href})
		return
	default:
		n.AppendChild(&html.Node{Type: html.TextNode, Data: " (" + href + ")"})
	}
	for c := n.FirstChild; c != nil; c = n.FirstChild {
		n.RemoveChild(c)
		n.Parent.InsertBefore(c, n)
	}
	n.Parent.RemoveChild(n)
}

// preText returns the text of the pre n as written, a br as a line
// break, without the marks, each line's trailing spaces and the line
// breaks at its end.
func preText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		switch {
		case n.Type == html.TextNode:
			b.WriteString(unmarked(n.Data))
		case n.Type == html.ElementNode && n.DataAtom == atom.Br:
			b.WriteByte('\n')
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	lines := strings.Split(b.String(), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t\r")
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n")
}

// unmarked returns s without the marks a TextForm uses.
func unmarked(s string) string {
	return strings.Map(func(r rune) rune {
		if r == preMark || r == quoteOpen || r == quoteClose {
			return -1
		}
		return r
	}, s)
}

// Unquoted returns text with a space before each line that starts with
// ">", so that format=flowed text (RFC 3676), which reads a line's
// leading ">" as quote marks, shows the line as text.
func Unquoted(text string) string {
	if !strings.Contains(text, ">") {
		return text
	}
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, ">") {
			lines[i] = " " + l
		}
	}
	return strings.Join(lines, "\n")
}
