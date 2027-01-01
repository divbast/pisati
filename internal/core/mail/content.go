// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mail

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/pisati-platform/pisati/internal/core/feed"
	"github.com/pisati-platform/pisati/internal/core/render"
)

// ErrTooDeep is HTML whose elements nest deeper than x/net/html's parser
// allows, 512, which Pisati's renderer refuses too; or whose mail form
// would.
var ErrTooDeep = errors.New("mail: HTML nested deeper than the parser allows")

// The elements Content treats apart, by name, separated by spaces.
const (
	// droppedElements go with all they hold: code, styling, a page's
	// own markup, or what HTML hides, never words a reader sees in
	// mail.
	droppedElements = "script style template noscript noembed noframes title meta link base frame frameset applet"
	// embeddedElements load or post to another site, which mail cannot
	// show or should not: each becomes a link to the post.
	embeddedElements = "iframe video audio object embed form"
	// blockHolders are the elements a block, such as a pre, may stand in,
	// or that hold the elements it may stand in; at the top a block may
	// stand too.
	blockHolders = "div blockquote ul ol li dl dd details figure figcaption table thead tbody tfoot tr td th"
	// urlAttributes are the attributes whose value HTML reads as a URL.
	urlAttributes = "href src cite poster action formaction background data longdesc manifest codebase usemap " +
		"icon xlink:href dynsrc lowsrc"
	// droppedAttributes say nothing to a mail client, or ask it to load
	// more: the web page's referrer policy, other image sources, and
	// pings.
	droppedAttributes = "referrerpolicy srcset ping"
)

// Content returns the mail form of a post: storedHTML, the cleaned HTML
// of its public revision, made fit for a mail client, for the post at
// page. Each <math> becomes its TeX (render.MathTeX) in <code>, inside
// <pre> too for display maths where a block may stand. Every relative
// URL is made absolute against page (feed.Absolute). The web page's
// classes go, but chroma on a highlighted block's pre and the token
// classes of the spans inside it, which the mail's stylesheet colours.
// An iframe, video, audio, object, embed or form becomes a link to page,
// in a paragraph where a block may stand, or goes inside a link. Comments go, the
// subscribe placeholder among them. An image keeps its source and alt
// text, and loses its referrer policy. As a guard on HTML that was not
// cleaned, scripts, styles, SVG and the other elements a page alone
// uses go with what they hold, and so do event handlers and URLs whose
// scheme render.LinkSchemes does not name. Nothing else changes, and
// nothing is added: no image, no rewritten link. Text that is not UTF-8
// is replaced. It returns feed.ErrPageNotAbsolute for a page with no
// scheme or host, and ErrTooDeep for HTML, or a mail form, nested deeper
// than the parser allows.
func Content(storedHTML string, page *url.URL) (string, error) {
	if page == nil || page.Scheme == "" || page.Host == "" {
		return "", feed.ErrPageNotAbsolute
	}
	nodes, err := parse(render.RemoveSubscribe(strings.ToValidUTF8(storedHTML, "�")))
	if err != nil {
		return "", err
	}
	holder := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	for _, n := range nodes {
		holder.AppendChild(n)
	}
	post := page.String()
	mailForm(holder, post, place{blocks: true})
	var b strings.Builder
	for n := holder.FirstChild; n != nil; n = n.NextSibling {
		if err := html.Render(&b, n); err != nil {
			return "", err
		}
	}
	out, err := feed.Absolute(b.String(), page)
	if err != nil {
		return "", err
	}
	// A replacement adds an element, so the mail form can nest one or
	// two deeper than the input did.
	if _, err := parse(out); err != nil {
		return "", err
	}
	return out, nil
}

// parse reads s as the HTML of a body.
func parse(s string) ([]*html.Node, error) {
	body := &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
	nodes, err := html.ParseFragment(strings.NewReader(s), body)
	if err != nil {
		// Reading from a string never fails, so the parser's one error
		// is its bound on how deep elements nest.
		return nil, fmt.Errorf("%w: %w", ErrTooDeep, err)
	}
	return nodes, nil
}

// place is where mailForm is working.
type place struct {
	// blocks: a block element may stand here.
	blocks bool
	// link: inside a link, where no other link may stand.
	link bool
	// code: inside a pre highlighted by chroma, whose spans keep their
	// token classes.
	code bool
}

// chromaClass is the class chroma gives a highlighted block's pre, which
// the mail's stylesheet reads, with the token classes of the spans inside.
const chromaClass = "chroma"

// mailForm makes the children of n fit for mail, in place.
func mailForm(n *html.Node, post string, at place) {
	var next *html.Node
	for c := n.FirstChild; c != nil; c = next {
		next = c.NextSibling
		switch c.Type {
		case html.TextNode:
		case html.ElementNode:
			element(c, post, at)
		case html.ErrorNode, html.DocumentNode, html.CommentNode, html.DoctypeNode, html.RawNode:
			n.RemoveChild(c)
		}
	}
}

// element makes the element n fit for mail, in place.
func element(n *html.Node, post string, at place) {
	switch {
	case n.Namespace == "math" && n.Data == "math":
		maths(n, at)
	case n.Namespace != "" || named(droppedElements, n.Data):
		n.Parent.RemoveChild(n)
	case named(embeddedElements, n.Data):
		embedded(n, post, at)
	default:
		n.Attr = slices.DeleteFunc(n.Attr, unsafeAttr)
		code := classes(n, at)
		mailForm(n, post, place{
			blocks: at.blocks && named(blockHolders, n.Data),
			link:   at.link || n.DataAtom == atom.A,
			code:   code,
		})
	}
}

// classes leaves n the classes the mail's stylesheet reads, and no
// other: chroma alone on a pre that has it, and its classes on a span
// inside such a pre. It reports whether n's children are inside one.
func classes(n *html.Node, at place) bool {
	i := slices.IndexFunc(n.Attr, func(a html.Attribute) bool { return a.Key == "class" && a.Namespace == "" })
	switch {
	case at.code:
		if n.DataAtom != atom.Span && i >= 0 {
			n.Attr = slices.Delete(n.Attr, i, i+1)
		}
		return true
	case i < 0:
		return false
	case n.DataAtom == atom.Pre && slices.Contains(strings.Fields(n.Attr[i].Val), chromaClass):
		n.Attr[i].Val = chromaClass
		return true
	}
	n.Attr = slices.Delete(n.Attr, i, i+1)
	return false
}

// named reports whether list, names separated by spaces, holds name.
func named(list, name string) bool {
	return slices.Contains(strings.Fields(list), name)
}

// unsafeAttr reports whether mail loses a: an event handler, an
// attribute droppedAttributes names, or a URL whose scheme is not one of
// render.LinkSchemes.
func unsafeAttr(a html.Attribute) bool {
	switch {
	case strings.HasPrefix(a.Key, "on"), named(droppedAttributes, a.Key):
		return true
	case named(urlAttributes, a.Key):
		return !linkable(a.Val)
	}
	return false
}

// linkable reports whether v, as a browser reads it, with controls and
// spaces trimmed, is a relative URL or one whose scheme is one of
// render.LinkSchemes. A URL net/url refuses, such as one with a control
// character inside it, is not.
func linkable(v string) bool {
	u, err := url.Parse(strings.TrimFunc(v, func(r rune) bool { return r <= ' ' }))
	return err == nil && (u.Scheme == "" || named(render.LinkSchemes, u.Scheme))
}

// replace puts with where n stands, and takes n out.
func replace(n, with *html.Node) {
	n.Parent.InsertBefore(with, n)
	n.Parent.RemoveChild(n)
}

// newElement returns an element of the name a, holding children.
func newElement(a atom.Atom, attrs []html.Attribute, children ...*html.Node) *html.Node {
	e := &html.Node{Type: html.ElementNode, Data: a.String(), DataAtom: a, Attr: attrs}
	for _, c := range children {
		e.AppendChild(c)
	}
	return e
}

// maths puts the math element n's TeX in its place, as code, in a pre
// too when it is display maths where a block may stand.
func maths(n *html.Node, at place) {
	tex, display := render.MathTeX(n)
	code := newElement(atom.Code, nil, &html.Node{Type: html.TextNode, Data: tex})
	if display && at.blocks {
		code = newElement(atom.Pre, nil, code)
	}
	replace(n, code)
}

// embedded puts a link to the post in the place of n, in a paragraph
// where a block may stand; inside a link, where no link may stand, n
// just goes.
func embedded(n *html.Node, post string, at place) {
	if at.link {
		n.Parent.RemoveChild(n)
		return
	}
	link := newElement(atom.A, []html.Attribute{{Key: "href", Val: post}}, &html.Node{Type: html.TextNode, Data: post})
	if at.blocks {
		link = newElement(atom.P, nil, link)
	}
	replace(n, link)
}
