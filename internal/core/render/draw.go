// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render

import (
	"strings"

	"github.com/yuin/goldmark/v2/ast"
)

// MathsForm identifies the delimiters a writer uses for an expression.
type MathsForm uint8

// The three forms read by the maths parser.
const (
	FormInline        MathsForm = iota + 1 // Single dollars.
	FormInlineDisplay                      // Double dollars.
	FormBlock                              // A math fence.
)

// DrawState says whether a drawing is available and why.
type DrawState uint8

// The outcomes of DrawMaths and DrawCode.
const (
	StateDrawn  DrawState = iota + 1 // The engine drew the expression or code.
	StatePlain                       // The source must stand in for a drawing.
	StateNotOne                      // The parser did not read exactly the proposed expression.
)

// Drawing holds checked MathML or highlighted code when drawn, else empty HTML.
type Drawing struct {
	HTML  string
	State DrawState
}

// DrawMaths draws tex only if the post parser reads it back as one
// expression of form f. It requires both a maths parser and a drawer.
func (r *Renderer) DrawMaths(tex string, f MathsForm, m Maths) (Drawing, error) {
	if r.maths == nil || isNoMaths(m) {
		return Drawing{}, ErrNoMaths
	}
	if len(tex) > MaxTextBytes {
		return Drawing{State: StateNotOne}, nil
	}
	root := r.maths.Parse([]byte(f.source(tex)))
	n := root.FirstChild()
	if root.ChildCount() != 1 {
		return Drawing{State: StateNotOne}, nil
	}
	if f != FormBlock {
		if n.Kind() != ast.KindParagraph || n.ChildCount() != 1 {
			return Drawing{State: StateNotOne}, nil
		}
		n = n.FirstChild()
	}
	expr, ok := n.(mathsNode)
	if !ok || expr.MathTeX() != tex || expr.MathDisplay() != (f != FormInline) {
		return Drawing{State: StateNotOne}, nil
	}
	results, _ := drawAll(m, []placedSpan{expression(expr)}, nil)
	if !results[0].Drawn {
		return Drawing{State: StatePlain}, nil
	}
	return Drawing{HTML: results[0].MathML, State: StateDrawn}, nil
}

func (f MathsForm) source(tex string) string {
	switch f {
	case FormInline:
		return "$" + tex + "$"
	case FormInlineDisplay:
		return "$$" + tex + "$$"
	case FormBlock:
		fence := fenceFor(tex)
		return fence + "math\n" + tex + "\n" + fence
	}
	return ""
}

// Leave every line of the writer's text inside the fence, even one
// that would close a shorter fence. Tildes permit backticks in info.
func fenceFor(s string) string {
	width, run := 3, 0
	for _, c := range s {
		if c == '~' {
			run++
			width = max(width, run+1)
		} else {
			run = 0
		}
	}
	return strings.Repeat("~", width)
}

func expression(n mathsNode) placedSpan {
	mode := MathInline
	if n.MathDisplay() {
		mode = MathDisplay
	}
	return placedSpan{span: MathSpan{TeX: n.MathTeX(), Mode: mode}}
}

// DrawCode colours code with the lexer Render selects for info. A block
// without a known language or beyond the highlighting budget stays plain.
func (r *Renderer) DrawCode(info, code string) Drawing {
	if len(info) > MaxTextBytes || len(code) > MaxTextBytes || strings.ContainsAny(info, "\r\n") {
		return Drawing{State: StatePlain}
	}
	// The end of the input closes the fence without adding a line break.
	source := []byte(fenceFor(code) + " " + info + "\n" + code)
	n, ok := r.plain.Parse(source).FirstChild().(*ast.CodeBlock)
	if !ok {
		return Drawing{State: StatePlain}
	}
	w := r.drawingWalk(source)
	html := w.codeHTML(n)
	if html == "" {
		return Drawing{State: StatePlain}
	}
	return Drawing{HTML: html, State: StateDrawn}
}

func (r *Renderer) drawingWalk(source []byte) *walk {
	return &walk{source: source, highlight: highlighting{h: r.highlighter, budget: newBudget(r.clock)}}
}

func (w *walk) codeHTML(n *ast.CodeBlock) string {
	w.highlightBlock(n)
	if attr, ok := n.Attribute(highlightedAttr); ok {
		return attr.Value(w.source)
	}
	return ""
}

// Image descriptions have no maths placeholders in the published HTML.
// Their expressions still count towards the limit before that filtering.
func inImageLabel(n ast.Node) bool {
	for p := n.Parent(); p != nil; p = p.Parent() {
		if _, ok := p.(*ast.Image); ok {
			return true
		}
	}
	return false
}

// Index results by node, so a block kept as source cannot shift later
// drawings. Count occurrences before drawAll deduplicates expressions.
func (w *walk) drawings(root ast.Node, m Maths) map[ast.Node]string {
	html := make(map[ast.Node]string)
	var nodes []ast.Node
	var spans []placedSpan
	var occurrences int
	var visit func(ast.Node)
	visit = func(parent ast.Node) {
		for n := range parent.Children() {
			switch child := n.(type) {
			case *ast.CodeBlock:
				if out := w.codeHTML(child); out != "" {
					html[n] = out
				}
			case mathsNode:
				occurrences++
				if occurrences <= MaxMathSpans && !inImageLabel(n) {
					nodes = append(nodes, n)
					spans = append(spans, expression(child))
				}
			default:
				visit(n)
			}
		}
	}
	visit(root)
	results, _ := drawAll(m, spans, nil)
	for i, result := range results {
		if result.Drawn {
			html[nodes[i]] = result.MathML
		}
	}
	return html
}
