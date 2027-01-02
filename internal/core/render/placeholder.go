// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render

import (
	"crypto/sha256"
	"encoding/hex"
	"html"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/renderer"
	ghtml "github.com/yuin/goldmark/v2/renderer/html"
)

// MathMode says how a span of maths is drawn. The zero MathMode is
// MathInline.
type MathMode uint8

// The maths modes.
const (
	// MathInline draws the maths inside its line of text.
	MathInline MathMode = iota
	// MathDisplay draws the maths as a block of its own.
	MathDisplay
)

// MathSpan is one piece of maths a text holds: its TeX, as written, and
// how it is drawn.
type MathSpan struct {
	TeX  string
	Mode MathMode
}

// MathResult is what a Maths made of one span: MathML that has passed
// the maths library's allow-list, when Drawn, and nothing otherwise.
type MathResult struct {
	MathML string
	Drawn  bool
}

// Maths draws maths. RenderAll returns one result for each span, in
// order; a span it gives no result for, or a result not Drawn, is shown
// as its TeX. The MathML of a Drawn result is placed in the page byte for
// byte, so it must be MathML the maths library has checked.
type Maths interface {
	RenderAll(spans []MathSpan) []MathResult
}

// MathsFunc is a function that implements Maths, so the shell can bind a
// request's context in a closure and pass it in. A nil MathsFunc is no
// Maths: Render refuses it as it refuses a nil Maths.
type MathsFunc func(spans []MathSpan) []MathResult

// RenderAll returns f(spans).
func (f MathsFunc) RenderAll(spans []MathSpan) []MathResult { return f(spans) }

// isNoMaths reports whether m draws nothing: nil, or a nil MathsFunc.
func isNoMaths(m Maths) bool {
	if m == nil {
		return true
	}
	f, ok := m.(MathsFunc)
	return ok && f == nil
}

// drawAll draws the spans of body and of excerpt with m in one call,
// each distinct span once, so an excerpt's maths, which the body holds
// too, costs the engine nothing more. It returns the results of each, in
// order; a span m gave no result for has the zero MathResult.
func drawAll(m Maths, body, excerpt []placedSpan) ([]MathResult, []MathResult) {
	index := map[MathSpan]int{}
	var request []MathSpan
	for _, s := range slices.Concat(body, excerpt) {
		if _, ok := index[s.span]; !ok {
			index[s.span] = len(request)
			request = append(request, s.span)
		}
	}
	if len(request) == 0 {
		return nil, nil
	}
	results := m.RenderAll(request)
	of := func(spans []placedSpan) []MathResult {
		out := make([]MathResult, len(spans))
		for i, s := range spans {
			if j := index[s.span]; j < len(results) {
				out[i] = results[j]
			}
		}
		return out
	}
	return of(body), of(excerpt)
}

// mathsNode is what the core knows of the maths library's nodes: it
// finds them by these two methods and imports nothing of the library.
type mathsNode interface {
	MathTeX() string
	MathDisplay() bool
}

// MaxMathSpans is the most spans of maths one text has drawn: the maths
// engine's cap on the expressions of one call (500 a post). Each span
// past it is shown as its TeX, as one the engine did not draw.
const MaxMathSpans = 500

// nonceHexDigits is how many hex digits of the source's SHA-256 the
// placeholders carry.
const nonceHexDigits = 16

// mathNonce returns the nonce of text's placeholders: the first 16 hex
// digits of its SHA-256. A writer cannot write a placeholder of their
// own text, which would have to hold its own hash.
func mathNonce(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])[:nonceHexDigits]
}

// placeholderClass returns the class of the n-th placeholder of a text
// whose nonce is nonce.
func placeholderClass(nonce string, n int) string {
	return "mathml-" + nonce + "-" + strconv.Itoa(n)
}

// inlineTag returns the markup an inline placeholder of class c is
// written as, and is found by after cleaning.
func inlineTag(c string) string {
	return `<span class="` + c + `"></span>`
}

// blockTag returns the markup a block placeholder of class c is written
// as, and is found by after cleaning. It is a div, so the balancing pass
// places it where a div may stand, as it places the div of class
// math-box that takes its place: closing a writer's paragraph around it
// first, as a browser would.
func blockTag(c string) string {
	return `<div class="` + c + `"></div>`
}

// kindPlaceholder and kindBlockPlaceholder are the kinds of the nodes
// that stand in for maths until after cleaning.
var (
	kindPlaceholder      = ast.NewNodeKind("PisatiMathsPlaceholder")      //nolint:gochecknoglobals // goldmark gives out node kinds only through ast.NewNodeKind, once, at start-up; it never changes after
	kindBlockPlaceholder = ast.NewNodeKind("PisatiMathsBlockPlaceholder") //nolint:gochecknoglobals // goldmark gives out node kinds only through ast.NewNodeKind, once, at start-up; it never changes after
	kindUndrawn          = ast.NewNodeKind("PisatiMathsUndrawn")          //nolint:gochecknoglobals // goldmark gives out node kinds only through ast.NewNodeKind, once, at start-up; it never changes after
	kindBlockUndrawn     = ast.NewNodeKind("PisatiMathsBlockUndrawn")     //nolint:gochecknoglobals // goldmark gives out node kinds only through ast.NewNodeKind, once, at start-up; it never changes after
)

// placeholder stands in for maths inside a line of text.
type placeholder struct {
	ast.BaseInline

	class string
}

// Kind returns kindPlaceholder.
func (*placeholder) Kind() ast.NodeKind { return kindPlaceholder }

// Dump returns the node with its class.
func (n *placeholder) Dump(_ []byte) *ast.NodeDump {
	return ast.NewNodeDump(n, map[string]any{"Class": n.class})
}

// blockPlaceholder stands in for maths that is a block of its own.
type blockPlaceholder struct {
	ast.BaseBlock

	class string
}

// Kind returns kindBlockPlaceholder.
func (*blockPlaceholder) Kind() ast.NodeKind { return kindBlockPlaceholder }

// Dump returns the node with its class.
func (n *blockPlaceholder) Dump(_ []byte) *ast.NodeDump {
	return ast.NewNodeDump(n, map[string]any{"Class": n.class})
}

// newPlaceholder returns the node that stands in for maths node m, of
// class c: a block when m is one, else inline.
func newPlaceholder(m ast.Node, c string) ast.Node { //nolint:ireturn // the placeholder is a block or an inline node, as the node it replaces is
	if b, ok := m.(ast.BlockNode); ok {
		n := &blockPlaceholder{class: c}
		n.Init(n)
		n.SetBlankPreviousLines(b.HasBlankPreviousLines())
		return n
	}
	n := &placeholder{class: c}
	n.Init(n)
	return n
}

// undrawn stands in for maths inside a line of text that is past
// MaxMathSpans, so is never drawn: it is written as its TeX.
type undrawn struct {
	ast.BaseInline

	tex string
}

// Kind returns kindUndrawn.
func (*undrawn) Kind() ast.NodeKind { return kindUndrawn }

// Dump returns the node with its TeX.
func (n *undrawn) Dump(_ []byte) *ast.NodeDump {
	return ast.NewNodeDump(n, map[string]any{"TeX": n.tex})
}

// blockUndrawn is undrawn for maths that is a block of its own.
type blockUndrawn struct {
	ast.BaseBlock

	tex string
}

// Kind returns kindBlockUndrawn.
func (*blockUndrawn) Kind() ast.NodeKind { return kindBlockUndrawn }

// Dump returns the node with its TeX.
func (n *blockUndrawn) Dump(_ []byte) *ast.NodeDump {
	return ast.NewNodeDump(n, map[string]any{"TeX": n.tex})
}

// newUndrawn returns the node that shows maths node m, whose TeX is tex,
// as its TeX: a block when m is one, else inline.
func newUndrawn(m ast.Node, tex string) ast.Node { //nolint:ireturn // the node is a block or an inline node, as the node it replaces is
	if b, ok := m.(ast.BlockNode); ok {
		n := &blockUndrawn{tex: tex}
		n.Init(n)
		n.SetBlankPreviousLines(b.HasBlankPreviousLines())
		return n
	}
	n := &undrawn{tex: tex}
	n.Init(n)
	return n
}

// renderUndrawn writes an undrawn node as its TeX, escaped, in code of
// class math-failed, as the swap writes a span not drawn.
func renderUndrawn(_ io.Writer, _ []byte, n ast.Node, entering bool, rc renderer.Context) (ast.WalkStatus, error) { //nolint:revive // goldmark's node renderer fixes this signature, entering among it
	if !entering {
		return ast.WalkSkipChildren, nil
	}
	hw := ghtml.ContextHTMLWriter(rc)
	switch u := n.(type) {
	case *undrawn:
		_, err := hw.WriteString(mathFailedOpen + html.EscapeString(u.tex) + mathFailedClose)
		return ast.WalkSkipChildren, err
	case *blockUndrawn:
		_, err := hw.WriteString(mathFailedOpen + html.EscapeString(u.tex) + mathFailedClose + "\n")
		return ast.WalkSkipChildren, err
	}
	return ast.WalkSkipChildren, nil
}

// renderPlaceholder writes a placeholder node as its empty span.
func renderPlaceholder(_ io.Writer, _ []byte, n ast.Node, entering bool, rc renderer.Context) (ast.WalkStatus, error) { //nolint:revive // goldmark's node renderer fixes this signature, entering among it
	if !entering {
		return ast.WalkSkipChildren, nil
	}
	hw := ghtml.ContextHTMLWriter(rc)
	switch p := n.(type) {
	case *placeholder:
		_, err := hw.WriteString(inlineTag(p.class))
		return ast.WalkSkipChildren, err
	case *blockPlaceholder:
		_, err := hw.WriteString(blockTag(p.class) + "\n")
		return ast.WalkSkipChildren, err
	}
	return ast.WalkSkipChildren, nil
}

// placedSpan is a span of maths a text holds, with the markup of the
// placeholder that stands in for it, whether it is a block and whether it
// is in a link's text.
type placedSpan struct {
	span          MathSpan
	tag           string
	block, inLink bool
}

// The wrappers the swap puts each drawn span in, so that the page's
// stylesheet can clip everything the MathML draws to the box Pisati
// made for it. A display expression's box scrolls sideways when it is
// wider than its column, so it is in the tab order, for a keyboard to
// scroll it: WebKit focuses no scroll box on its own. It is a group,
// named by nothing of its own: what it holds is the maths element, which
// assistive technology reads by the maths' own name. In a link it is
// neither, as HTML allows nothing focusable there and the link is a tab
// stop already; a keyboard then cannot scroll a wide one in WebKit.
const (
	mathBoxInline        = `<span class="math-box">`
	mathBoxInlineDisplay = `<span class="math-box" role="group" tabindex="0">`
	mathBoxInlineEnd     = `</span>`
	mathBoxBlock         = `<div class="math-box" role="group" tabindex="0">`
	mathBoxBlockEnd      = `</div>`
	mathFailedOpen       = `<code class="math-failed">`
	mathFailedClose      = `</code>`
)

// found returns the spans whose placeholders h holds, in order: a span
// whose placeholder cleaning dropped, or that fell into an attribute's
// value, is not among them. It reads h once: at each class that starts
// with the placeholders' prefix, it reads the span's number and checks
// that the span's whole tag stands there.
func found(h, nonce string, spans []placedSpan) []placedSpan {
	if len(spans) == 0 {
		return nil
	}
	prefix := placeholderClass(nonce, 0)
	prefix = prefix[:len(prefix)-1]
	at := make([]bool, len(spans))
	for rest, from := h, 0; ; {
		i := strings.Index(rest, prefix)
		if i < 0 {
			break
		}
		start := from + i
		end := start + len(prefix)
		digits := end
		for digits < len(h) && digits-end < maxSpanDigits && h[digits] >= '0' && h[digits] <= '9' {
			digits++
		}
		if n, err := strconv.Atoi(h[end:digits]); err == nil && n < len(spans) {
			s := spans[n]
			if open := strings.Index(s.tag, prefix); start >= open && strings.HasPrefix(h[start-open:], s.tag) {
				at[n] = true
			}
		}
		from = end
		rest = h[from:]
	}
	var in []placedSpan
	for i, s := range spans {
		if at[i] {
			in = append(in, s)
		}
	}
	return in
}

// maxSpanDigits is the most digits a placeholder's number has: enough
// for any count of spans a text of MaxTextBytes can hold.
const maxSpanDigits = 7

// swap replaces each placeholder of spans in h with what results says of
// it: the MathML, byte for byte, in Pisati's wrapper when it was drawn,
// else the TeX, escaped, as code of class math-failed. It replaces in one
// pass, so nothing it places is searched again. It returns the HTML,
// whether any MathML was placed and how many spans were not drawn.
func swap(h string, spans []placedSpan, results []MathResult) (string, bool, int) {
	if len(spans) == 0 {
		return h, false, 0
	}
	drawn, failed := false, 0
	pairs := make([]string, 0, 2*len(spans))
	for i, s := range spans {
		var with string
		switch {
		case i < len(results) && results[i].Drawn && s.block:
			with = mathBoxBlock + results[i].MathML + mathBoxBlockEnd
			drawn = true
		case i < len(results) && results[i].Drawn && s.span.Mode == MathDisplay && !s.inLink:
			with = mathBoxInlineDisplay + results[i].MathML + mathBoxInlineEnd
			drawn = true
		case i < len(results) && results[i].Drawn:
			with = mathBoxInline + results[i].MathML + mathBoxInlineEnd
			drawn = true
		default:
			with = mathFailedOpen + html.EscapeString(s.span.TeX) + mathFailedClose
			failed++
		}
		pairs = append(pairs, s.tag, with)
	}
	return strings.NewReplacer(pairs...).Replace(h), drawn, failed
}
