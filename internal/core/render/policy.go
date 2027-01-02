// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render

import (
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/microcosm-cc/bluemonday"
	"github.com/tdewolff/parse/v2"
	"github.com/tdewolff/parse/v2/css"
	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// The lists the cleaning step allows, each as the plan gives it.
const (
	// safeElements are the elements every writer may use: those
	// CommonMark, GFM and the pipeline make, then the extra ones.
	safeElements = "a blockquote br code del div em h1 h2 h3 h4 h5 h6 hr img li ol p pre span strong sup " +
		"table tbody td th thead tr ul " +
		"abbr b bdi bdo caption cite col colgroup dd details dfn dl dt figcaption figure i ins kbd mark q " +
		"rp rt ruby s samp small sub summary tfoot time u var wbr"
	// embedElements are the elements that load what another site
	// serves: from the embed hosts alone for the safe set, from any
	// https origin for the rich set.
	embedElements = "iframe audio video source"
	// lineElements are the elements a line of inline Markdown may hold.
	lineElements = "a abbr b bdi bdo br cite code del dfn em i img ins kbd mark q rp rt ruby s samp small " +
		"span strong sub sup time u var wbr"
	// richProperties are the CSS properties the rich set's style
	// attributes may set.
	richProperties = "color background-color font font-family font-size font-style font-weight font-variant " +
		"line-height letter-spacing word-spacing text-align text-decoration text-decoration-line " +
		"text-decoration-color text-decoration-style text-decoration-thickness text-transform text-indent " +
		"white-space vertical-align margin margin-top margin-right margin-bottom margin-left margin-inline " +
		"margin-block padding padding-top padding-right padding-bottom padding-left padding-inline " +
		"padding-block border border-width border-style border-color border-radius width max-width " +
		"min-width height max-height min-height display float clear opacity list-style-type columns " +
		"column-count column-gap gap aspect-ratio object-fit writing-mode"
	// refusedInStyles are what no kept declaration holds, in any case:
	// what loads a URL or runs script in some browser, as blog CSS loses
	// them, CSS escapes, which spell those otherwise, comments, which hide
	// them, and braces, which end a declaration list.
	refusedInStyles = "url( " + loaderFunctions + " " + scriptFunctions + " \\ /* { }"
)

// LinkSchemes are the schemes a URL in a post's HTML may have, separated
// by spaces; relative URLs are allowed too.
const LinkSchemes = "http https mailto gopher gemini"

// sortedFields returns the words of s, sorted.
func sortedFields(s string) []string {
	f := strings.Fields(s)
	slices.Sort(f)
	return f
}

// The pieces of the CSS values the rich set's own checks read, written
// as bluemonday gives them, in lower case: a number; and a list of font
// families, each a quoted name with no quote, backslash or semicolon in
// it, or words of letters, digits and hyphens.
const (
	cssNumber   = `[0-9]*\.?[0-9]+`
	cssFamily   = `("[^"\\;]*"|'[^'\\;]*'|[a-z][a-z0-9-]*(\s+[a-z][a-z0-9-]*)*)`
	cssFamilies = cssFamily + `(\s*,\s*` + cssFamily + `)*`
)

// The forms of attribute values the policies allow.
var (
	reNumber = regexp.MustCompile(`^[0-9]{1,6}$`)
	// reHTTPS is an https URL whose host starts with a character that is
	// no separator, space or control character: bluemonday trims Unicode
	// space, the vertical tab among it, from a URL before it writes one,
	// so a URL that starts its host with one would come out with none.
	reHTTPS    = regexp.MustCompile(`(?i)^https://[^/?#\\\s\p{Z}\p{Cc}]`)
	reDir      = regexp.MustCompile(`^(ltr|rtl|auto)$`)
	reLang     = regexp.MustCompile(`^[A-Za-z]{1,8}(-[A-Za-z0-9]{1,8})*$`)
	reClass    = regexp.MustCompile(`^[\p{L}\p{M}\p{N}_ -]+$`)
	reID       = regexp.MustCompile(`^[\p{L}\p{M}\p{N}_:.-]+$`)
	reRole     = regexp.MustCompile(`^(doc-noteref|doc-backlink|doc-endnotes)$`)
	reBlank    = regexp.MustCompile(`^_blank$`)
	reListType = regexp.MustCompile(`^[1aAiI]$`)
	reAlign    = regexp.MustCompile(`^(left|center|right)$`)
	reScope    = regexp.MustCompile(`^(row|col|rowgroup|colgroup)$`)
	rePreload  = regexp.MustCompile(`^(none|metadata|auto)?$`)
	reMIME     = regexp.MustCompile(`(?i)^[a-z]+/[a-z0-9.+-]+$`)
	reLength   = regexp.MustCompile(`^-?([0-9]+(\.[0-9]+)?|\.[0-9]+)([a-z]{1,4}|%)?$`)
	reRatio    = regexp.MustCompile(`^(auto|[0-9]+(\.[0-9]+)?(/[0-9]+(\.[0-9]+)?)?)$`)
	reNoMatch  = regexp.MustCompile(`^\b$`)

	reSpaceColour = regexp.MustCompile(`^(rgb|rgba|hsl|hsla)\(\s*` + cssNumber + `(%|deg)?\s+` + cssNumber + `%?\s+` +
		cssNumber + `%?(\s*/\s*` + cssNumber + `%?)?\s*\)$`)
	reOKLCH = regexp.MustCompile(`^oklch\(\s*` + cssNumber + `%?\s+` + cssNumber + `%?\s+` + cssNumber +
		`(deg)?(\s*/\s*` + cssNumber + `%?)?\s*\)$`)
	reFontFamily = regexp.MustCompile(`^` + cssFamilies + `$`)
	reFont       = regexp.MustCompile(`^((normal|italic|oblique|small-caps|bold|bolder|lighter|[1-9]00)\s+){0,4}` +
		`(xx-small|x-small|small|medium|large|x-large|xx-large|smaller|larger|` + cssNumber + `(px|em|rem|ex|ch|pt|pc|cm|mm|in|vw|vh|%))` +
		`(\s*/\s*(normal|` + cssNumber + `(px|em|rem|ex|ch|pt|%)?))?\s+` + cssFamilies + `$`)
)

// set says which set of HTML a policy is for: a post's body, or a line
// of inline Markdown.
type set uint8

const (
	// setBody is a post's body.
	setBody set = iota
	// setLine is a line of inline Markdown, such as a blog's
	// description: inline elements alone, with no IDs and no embeds.
	setLine
)

// newPolicy returns the policy for trust t, embed hosts e and set s.
// Policies are built for each call: building one takes microseconds, and
// a policy shared between calls would have to be one per embed list.
func newPolicy(t Trust, e EmbedHosts, s set) *bluemonday.Policy {
	p := bluemonday.NewPolicy()
	p.AllowURLSchemes(strings.Fields(LinkSchemes)...)
	p.AllowRelativeURLs(true)
	p.RequireParseableURLs(true)

	if s == setLine {
		p.AllowElements(strings.Fields(lineElements)...)
	} else {
		p.AllowElements(strings.Fields(safeElements + " " + embedElements)...)
		p.AllowAttrs("id").Matching(reID).Globally()
		p.AllowAttrs("role").Matching(reRole).Globally()
	}
	p.AllowAttrs("class").Matching(reClass).Globally()
	p.AllowAttrs("lang").Matching(reLang).Globally()
	p.AllowAttrs("dir").Matching(reDir).Globally()
	p.AllowAttrs("title").Globally()

	p.AllowAttrs("href").OnElements("a")
	p.AllowAttrs("target").Matching(reBlank).OnElements("a")
	p.AllowAttrs("src").Matching(reHTTPS).OnElements("img")
	p.AllowAttrs("alt").OnElements("img")
	p.AllowAttrs("width", "height").Matching(reNumber).OnElements("img", "iframe", "audio", "video")
	p.AllowAttrs("start").Matching(reNumber).OnElements("ol")
	p.AllowAttrs("reversed").OnElements("ol")
	p.AllowAttrs("type").Matching(reListType).OnElements("ol")
	p.AllowAttrs("value").Matching(reNumber).OnElements("li")
	p.AllowAttrs("colspan", "rowspan").Matching(reNumber).OnElements("th", "td")
	p.AllowAttrs("align").Matching(reAlign).OnElements("th", "td")
	p.AllowAttrs("scope").Matching(reScope).OnElements("th")
	p.AllowAttrs("datetime").OnElements("time", "ins", "del")
	p.AllowAttrs("cite").OnElements("blockquote", "q", "ins", "del")
	p.AllowAttrs("open").OnElements("details")

	if s == setBody {
		p.AllowAttrs("src").Matching(embedSource(t, e)).OnElements(strings.Fields(embedElements)...)
		p.AllowAttrs("controls", "loop", "muted").OnElements("audio", "video")
		p.AllowAttrs("preload").Matching(rePreload).OnElements("audio", "video")
		p.AllowAttrs("type").Matching(reMIME).OnElements("source")
		// An empty sandbox, which the byte rewrites fill with the tokens
		// a frame has: no writer's own sandbox survives.
		p.RequireSandboxOnIFrame()
	}

	// Any trust but TrustRich gets the safe set, so a value that is
	// none of the constants fails closed.
	if t == TrustRich {
		allowStyles(p)
	} else {
		p.RequireNoFollowOnLinks(true)
	}
	return p
}

// embedSource returns the form of the src of a frame or media element:
// https from one of e's hosts, with no port or user, for the safe set;
// any https URL for the rich set.
func embedSource(t Trust, e EmbedHosts) *regexp.Regexp {
	if t == TrustRich {
		return reHTTPS
	}
	hosts := e.All()
	if len(hosts) == 0 {
		return reNoMatch
	}
	names := make([]string, len(hosts))
	for i, h := range hosts {
		names[i] = regexp.QuoteMeta(h.String())
	}
	return regexp.MustCompile(`(?i)^https://(` + strings.Join(names, "|") + `)([/?#]|$)`)
}

// allowStyles lets p keep the rich set's CSS properties, each with
// bluemonday's own check of its value. bluemonday has no check of its own
// for seven of them, so those get one here, as strict as its own. Its
// checks of font families and colours predate quoted family names with
// spaces, the space-separated rgb() and hsl() and oklch(), so those
// properties get a second check here beside bluemonday's, which a value
// passes by passing either.
func allowStyles(p *bluemonday.Policy) {
	own := map[string]func(string) bool{
		"text-decoration-thickness": func(v string) bool {
			return v == "auto" || v == "from-font" || isLengths(v, 1, paddingLengths)
		},
		"margin-inline":  func(v string) bool { return isLengths(v, 2, marginLengths) },
		"margin-block":   func(v string) bool { return isLengths(v, 2, marginLengths) },
		"padding-inline": func(v string) bool { return isLengths(v, 2, paddingLengths) },
		"padding-block":  func(v string) bool { return isLengths(v, 2, paddingLengths) },
		"gap":            func(v string) bool { return isLengths(v, 2, paddingLengths) },
		"aspect-ratio":   reRatio.MatchString,
	}
	var builtIn []string
	for prop := range strings.FieldsSeq(richProperties) {
		if check, ok := own[prop]; ok {
			p.AllowStyles(prop).MatchingHandler(check).Globally()
			continue
		}
		builtIn = append(builtIn, prop)
	}
	p.AllowStyles(builtIn...).Globally()
	p.AllowStyles("font-family").MatchingHandler(reFontFamily.MatchString).Globally()
	p.AllowStyles("font").MatchingHandler(reFont.MatchString).Globally()
	p.AllowStyles("color", "background-color", "border-color", "text-decoration-color").
		MatchingHandler(isModernColour).Globally()
}

// isModernColour reports whether v is a colour in rgb() or hsl() with
// space-separated values, or in oklch(), each with an optional alpha
// after a slash.
func isModernColour(v string) bool {
	return reSpaceColour.MatchString(v) || reOKLCH.MatchString(v)
}

// lengthForm is which lengths a property takes.
type lengthForm uint8

const (
	// paddingLengths are lengths that are never negative, and never auto.
	paddingLengths lengthForm = iota
	// marginLengths are lengths that may be negative, or auto.
	marginLengths
)

// isLengths reports whether v is one to most lengths of form f, separated
// by spaces.
func isLengths(v string, most int, f lengthForm) bool {
	fields := strings.Fields(v)
	if len(fields) == 0 || len(fields) > most {
		return false
	}
	for _, l := range fields {
		switch {
		case f == marginLengths && l == "auto":
		case reLength.MatchString(l) && (f == marginLengths || !strings.HasPrefix(l, "-")):
		default:
			return false
		}
	}
	return true
}

// filterStyle returns the declarations of s, a style attribute's value,
// that Pisati keeps, as property:value joined by semicolons: each of the
// rich set's properties, with a value of identifiers, numbers, lengths,
// percentages, colours, strings, commas, slashes and functions, and
// holding none of refusedInStyles in its source. It reads s with
// tdewolff's CSS parser in inline mode, as a browser reads a style
// attribute, so a declaration it keeps is one the browser sees.
func filterStyle(s string) string {
	allowed := strings.Fields(richProperties)
	refused := strings.Fields(refusedInStyles)
	p := css.NewParser(parse.NewInputString(s), true)
	var kept []string
	start := 0
	// Each grammar the parser returns reads at least one byte, so this
	// bounds the loop however the parser behaves.
	for range len(s) + 1 {
		gt, _, data := p.Next()
		end := min(p.Offset(), len(s))
		source := strings.ToLower(s[min(start, end):end])
		start = end
		if gt == css.ErrorGrammar && !p.HasParseError() && errors.Is(p.Err(), io.EOF) {
			return strings.Join(kept, ";")
		}
		// Every other grammar, an at-rule, a custom property or a broken
		// declaration among them, is dropped.
		if gt != css.DeclarationGrammar {
			continue
		}
		prop := string(data)
		if !slices.Contains(allowed, prop) || containsAny(source, refused) {
			continue
		}
		// The value is checked again as written, since joining its
		// tokens can make what the source did not hold, as / * does.
		if v, ok := styleValue(p.Values()); ok && !containsAny(strings.ToLower(v), refused) {
			kept = append(kept, prop+":"+v)
		}
	}
	return strings.Join(kept, ";")
}

// containsAny reports whether s holds any of subs.
func containsAny(s string, subs []string) bool {
	return slices.ContainsFunc(subs, func(sub string) bool { return strings.Contains(s, sub) })
}

// styleValue returns a declaration's value written from its tokens, and
// whether every token is one a kept value may hold.
func styleValue(tokens []css.Token) (string, bool) {
	if len(tokens) == 0 {
		return "", false
	}
	var b strings.Builder
	for _, tk := range tokens {
		if !valueToken(tk) {
			return "", false
		}
		b.Write(tk.Data)
	}
	return b.String(), true
}

// valueToken reports whether tk is one a kept value may hold: an
// identifier, a number, a percentage, a dimension, a hash, white space, a
// comma, a function's name or a parenthesis; a plain string; or the delimiter /, +, -, * or ., which
// sizes, ratios and calculations use. Every other, a URL, a bad string,
// a brace or !, as in !important, is refused.
func valueToken(tk css.Token) bool {
	plain := []css.TokenType{
		css.IdentToken, css.NumberToken, css.PercentageToken, css.DimensionToken, css.HashToken,
		css.WhitespaceToken, css.CommaToken, css.FunctionToken, css.LeftParenthesisToken, css.RightParenthesisToken,
	}
	switch {
	case slices.Contains(plain, tk.TokenType):
		return true
	case tk.TokenType == css.StringToken:
		return plainString(tk.Data)
	case tk.TokenType == css.DelimToken:
		return slices.Contains([]string{"/", "+", "-", "*", "."}, string(tk.Data))
	}
	return false
}

// plainString reports whether s, a CSS string token, is closed by the
// quote it opens with and holds no quote, semicolon or line break inside:
// such a string reads the same to every CSS parser after this one.
func plainString(s []byte) bool {
	if len(s) < 2 || s[0] != s[len(s)-1] {
		return false
	}
	return !strings.ContainsAny(string(s[1:len(s)-1]), "\"';\n\r\f")
}

// filterStyles runs filterStyle over the value of every style attribute
// in h, dropping one left empty. It reads h with x/net/html's tokenizer,
// as bluemonday does next, so it reaches exactly the attributes
// bluemonday sees; every other byte is passed on as it is.
func filterStyles(h string) string {
	z := xhtml.NewTokenizer(strings.NewReader(h))
	var b strings.Builder
	b.Grow(len(h))
	for {
		tt := z.Next()
		if tt == xhtml.ErrorToken {
			b.Write(z.Raw())
			return b.String()
		}
		if tt != xhtml.StartTagToken && tt != xhtml.SelfClosingTagToken {
			b.Write(z.Raw())
			continue
		}
		raw := string(z.Raw())
		tok := z.Token()
		if !slices.ContainsFunc(tok.Attr, func(a xhtml.Attribute) bool { return a.Key == "style" }) {
			b.WriteString(raw)
			continue
		}
		attrs := tok.Attr[:0]
		for _, a := range tok.Attr {
			if a.Key == "style" && a.Namespace == "" {
				a.Val = filterStyle(a.Val)
				if a.Val == "" {
					continue
				}
			}
			attrs = append(attrs, a)
		}
		tok.Attr = attrs
		b.WriteString(tok.String())
	}
}

// balance parses h as the body of a post is placed, inside a div, and
// writes it again with x/net/html, so every element it holds is closed
// inside it and none closes the div around it. It drops each frame left
// with no source, and for the rich set gives each link that opens a new
// window rel="noopener", which bluemonday adds only beside the nofollow
// it gives the safe set's links.
func balance(h string, t Trust) (string, error) {
	nodes, err := xhtml.ParseFragment(strings.NewReader(h), &xhtml.Node{
		Type: xhtml.ElementNode, Data: "div", DataAtom: atom.Div,
	})
	if err != nil {
		// Reading from a string never fails, so the parser's one error
		// is its bound on how deep elements nest.
		return "", fmt.Errorf("%w: %w", ErrTooDeep, err)
	}
	// The nodes go under one root, so that tidyTree can remove or replace
	// any of them as it does a node deeper down.
	root := &xhtml.Node{Type: xhtml.ElementNode, Data: "div", DataAtom: atom.Div}
	for _, n := range nodes {
		root.AppendChild(n)
	}
	tidyTree(root, t)
	var b strings.Builder
	b.Grow(len(h))
	for n := root.FirstChild; n != nil; n = n.NextSibling {
		if err := xhtml.Render(&b, n); err != nil {
			return "", fmt.Errorf("render: writing the cleaned HTML: %w", err)
		}
	}
	return b.String(), nil
}

// tidyTree removes every iframe under n that has no src, and the content
// of every other, gives every
// link under n that opens a new window rel="noopener" for the rich set,
// takes the frame's and the area's classes out of every class under n,
// and reports whether n is such an iframe itself. A link left with no
// attribute once its class is taken out is replaced by its content, as
// bluemonday replaces one, so cleaning the output again changes nothing.
func tidyTree(n *xhtml.Node, t Trust) bool {
	for c := n.FirstChild; c != nil; {
		next := c.NextSibling
		switch {
		case tidyTree(c, t):
			n.RemoveChild(c)
		case c.Type == xhtml.ElementNode && c.DataAtom == atom.A && len(c.Attr) == 0:
			for c.FirstChild != nil {
				g := c.FirstChild
				c.RemoveChild(g)
				n.InsertBefore(g, c)
			}
			n.RemoveChild(c)
		}
		c = next
	}
	if n.Type != xhtml.ElementNode {
		return false
	}
	n.Attr = withoutPisatiClasses(n.Attr)
	if n.DataAtom == atom.A && t == TrustRich && slices.Contains(n.Attr, xhtml.Attribute{Key: "target", Val: "_blank"}) {
		n.Attr = slices.DeleteFunc(n.Attr, func(a xhtml.Attribute) bool { return a.Key == "rel" })
		n.Attr = append(n.Attr, xhtml.Attribute{Key: "rel", Val: "noopener"})
		// x/net/html keeps a link's attributes sorted by name, so
		// parsing the output again gives them in this order.
		slices.SortFunc(n.Attr, func(a, b xhtml.Attribute) int { return strings.Compare(a.Key, b.Key) })
	}
	if n.DataAtom != atom.Iframe {
		return false
	}
	// A frame's content is raw text no browser shows, and one that
	// x/net/html writes unescaped, so it is dropped.
	for n.FirstChild != nil {
		n.RemoveChild(n.FirstChild)
	}
	return !slices.ContainsFunc(n.Attr, func(a xhtml.Attribute) bool { return a.Key == "src" })
}

// withoutPisatiClasses returns attrs with BlogAreaClass and
// BlogFrameClass taken out of its class, in any case, and the class
// dropped when nothing is left of it: those are Pisati's own, which a
// blog's rules and Pisati's frame rules rely on no writer's element
// having.
func withoutPisatiClasses(attrs []xhtml.Attribute) []xhtml.Attribute {
	i := slices.IndexFunc(attrs, func(a xhtml.Attribute) bool { return a.Key == "class" && a.Namespace == "" })
	if i < 0 {
		return attrs
	}
	kept := slices.DeleteFunc(strings.Fields(attrs[i].Val), func(c string) bool {
		return strings.EqualFold(c, BlogAreaClass) || strings.EqualFold(c, BlogFrameClass)
	})
	if len(kept) == 0 {
		return slices.Delete(attrs, i, i+1)
	}
	attrs[i].Val = strings.Join(kept, " ")
	return attrs
}

// cleanHTML is step (4): for the rich set, the style filter over every
// style attribute; then bluemonday, with the policy for t and e; then the
// balancing pass. Cleaning its output again changes nothing.
func cleanHTML(h string, t Trust, e EmbedHosts) (string, error) {
	return cleanSet(h, t, e, setBody)
}

// maxBalance is how many times cleanSet balances a post, most. Every post
// the fuzzer has made settles within four.
const maxBalance = 10

// cleanSet is cleanHTML for set s. It balances until nothing changes: in a
// raw table, a parser moves what may not stand there out in front of it,
// and the HTML written from that tree may read as another tree.
func cleanSet(h string, t Trust, e EmbedHosts, s set) (string, error) {
	if t == TrustRich {
		h = filterStyles(h)
	}
	h = newPolicy(t, e, s).Sanitize(h)
	for range maxBalance {
		balanced, err := balance(h, t)
		if err != nil || balanced == h {
			return balanced, err
		}
		h = balanced
	}
	return h, nil
}
