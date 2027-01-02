// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render

import (
	"slices"
	"strings"

	xhtml "golang.org/x/net/html"
)

// SameMarkup compares HTML tokens, folding runs of HTML space to one
// space and dropping them beside block tags. Text in pre and code
// keeps all its spaces, including those across nested inline elements.
func SameMarkup(a, b string) bool {
	return sameMarkup(a, b, SpacesFolded)
}

// sameMarkup folds no space of a page that shows its spaces as written.
func sameMarkup(a, b string, sp Spaces) bool {
	left, right := markup(a, sp), markup(b, sp)
	for {
		x, y := left.next(), right.next()
		if x.Type != y.Type || x.Data != y.Data || !slices.Equal(x.Attr, y.Attr) {
			return false
		}
		if x.Type == xhtml.ErrorToken {
			return true
		}
	}
}

// One token of lookahead tells us whether the last space of a text
// token touches a block tag.
type markupReader struct {
	z          *xhtml.Tokenizer
	current    xhtml.Token
	afterBlock bool
	verbatim   int
	spaces     Spaces
}

func markup(s string, sp Spaces) *markupReader {
	z := xhtml.NewTokenizer(strings.NewReader(s))
	z.Next()
	return &markupReader{z: z, current: z.Token(), spaces: sp}
}

func (r *markupReader) next() xhtml.Token {
	for r.current.Type != xhtml.ErrorToken {
		tok := r.current
		r.z.Next()
		r.current = r.z.Token()
		if tok.Type == xhtml.TextToken && r.verbatim == 0 && r.spaces == SpacesFolded {
			tok.Data = r.foldSpaces(tok.Data)
			if tok.Data == "" {
				continue
			}
		}
		r.afterBlock = isBlockTag(tok)
		if tok.Data == "pre" || tok.Data == "code" {
			if tok.Type == xhtml.StartTagToken {
				r.verbatim++
			}
			if tok.Type == xhtml.EndTagToken && r.verbatim > 0 {
				r.verbatim--
			}
		}
		return tok
	}
	return r.current
}

func isBlockTag(t xhtml.Token) bool {
	if t.Type != xhtml.StartTagToken && t.Type != xhtml.EndTagToken && t.Type != xhtml.SelfClosingTagToken {
		return false
	}
	switch t.Data {
	case "p", "div", "ul", "ol", "li", "blockquote", "h1", "h2", "h3", "h4", "h5", "h6",
		"pre", "table", "thead", "tbody", "tr", "th", "td", "hr", "br", "section",
		"details", "summary", "figure", "figcaption", "dl", "dt", "dd":
		return true
	}
	return false
}

// Unicode spaces such as a non-breaking space remain significant.
func (r *markupReader) foldSpaces(s string) string {
	var b strings.Builder
	space := false
	for i := range len(s) {
		switch s[i] {
		case ' ', '\t', '\r', '\n', '\f':
			space = b.Len() > 0 || !r.afterBlock
		default:
			if space {
				b.WriteByte(' ')
			}
			space = false
			b.WriteByte(s[i])
		}
	}
	if space && !isBlockTag(r.current) {
		b.WriteByte(' ')
	}
	return b.String()
}

// SamePage compares the published body and excerpt, the title, tags,
// mentions, signature rule and everything the page needs to load.
func SamePage(a, b Output) bool {
	return samePage(a, b, SpacesFolded)
}

func samePage(a, b Output, sp Spaces) bool {
	return a.DisplayTitle == b.DisplayTitle && a.Signature == b.Signature &&
		slices.Equal(a.Tags, b.Tags) && slices.Equal(a.Mentions, b.Mentions) &&
		a.Needs.Maths == b.Needs.Maths && a.Needs.Code == b.Needs.Code && a.Needs.Styles == b.Needs.Styles &&
		slices.Equal(a.Needs.Frames, b.Needs.Frames) && slices.Equal(a.Needs.Media, b.Needs.Media) &&
		sameMarkup(a.Body.s, b.Body.s, sp) && sameMarkup(a.Excerpt.s, b.Excerpt.s, sp)
}

// Kept reports whether written gives the same page and editor document
// as in.Text. It draws no maths and no code, so it never runs out of time:
// one source gives one drawing, and the pages are compared with each
// formula as its TeX, without mention links, and the documents with each
// block's code and language.
// With in.Spaces SpacesShown the pages' text must match space for space,
// so a paragraph of several lines is not kept by one line.
func (r *Renderer) Kept(in Input, written string) (bool, error) {
	if in.Font == FontCode {
		return false, ErrNoDocument
	}
	in.Mentions = MentionLinks{}
	_, original, err := r.renderPage(in, MathsFunc(drawNone), nil)
	if err != nil {
		return false, err
	}
	source := DocumentInput{Text: in.Text, Font: in.Font, Maths: in.Maths}
	in.Text = written
	_, rewrite, err := r.renderPage(in, MathsFunc(drawNone), nil)
	if err != nil {
		return false, err
	}

	// Even invisible source such as an unused link definition belongs
	// to the writer, so the documents must match too.
	a, err := r.Document(source, nil)
	if err != nil {
		return false, err
	}
	source.Text = written
	b, err := r.Document(source, nil)
	if err != nil {
		return false, err
	}
	return samePage(original, rewrite, in.Spaces) && a.Same(b), nil
}

// drawNone draws none of spans, which the page then shows as their TeX.
func drawNone(spans []MathSpan) []MathResult {
	return make([]MathResult, len(spans))
}
