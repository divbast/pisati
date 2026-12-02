// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render

import (
	"fmt"
	"html"
	"io"
	"strings"

	"github.com/alecthomas/chroma/v3"
	chromahtml "github.com/alecthomas/chroma/v3/formatters/html"
	"github.com/alecthomas/chroma/v3/lexers"
	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/renderer"
)

// mathsLanguage is the language of a maths fence, which is never
// highlighted: with maths on, the maths parser takes the fence, and with
// it off the fence stays plain code.
const mathsLanguage = "math"

// highlighter writes a code block: a fenced block in a language chroma
// knows as chroma's classes, with no style attribute, which
// web/css/code.css colours; any other block as plain <pre><code>. It is
// safe for concurrent use.
type highlighter struct {
	formatter *chromahtml.Formatter
	// style is an empty style: with classes, the formatter reads none of
	// its colours, but it takes one all the same.
	style *chroma.Style
}

// newHighlighter returns a highlighter.
func newHighlighter() (highlighter, error) {
	style, err := chroma.NewStyle("pisati", chroma.StyleEntries{})
	if err != nil {
		return highlighter{}, fmt.Errorf("render: making the highlighter's style: %w", err)
	}
	return highlighter{formatter: chromahtml.New(chromahtml.WithClasses(true)), style: style}, nil
}

// codeLexer is the chroma lexer a code block is highlighted with.
type codeLexer struct {
	lexer chroma.Lexer
}

// lexerOf returns the lexer of the code block n of source, and false for
// a block that is not highlighted: an indented one, which has no info
// string, a fence with no language, a maths fence, or one whose language
// chroma does not know by name, alias or file extension. The language is
// never guessed from the code.
func lexerOf(n *ast.CodeBlock, source []byte) (codeLexer, bool) {
	lang, ok := n.Language(source)
	if !ok || strings.EqualFold(lang, mathsLanguage) {
		return codeLexer{}, false
	}
	l := lexers.Get(lang)
	return codeLexer{lexer: l}, l != nil
}

// render is the node renderer of ast.KindCodeBlock.
func (h highlighter) render(w io.Writer, source []byte, node ast.Node, entering bool, _ renderer.Context) (ast.WalkStatus, error) { //nolint:revive // goldmark's node renderer fixes this signature, entering among it
	if !entering {
		return ast.WalkContinue, nil
	}
	n, ok := node.(*ast.CodeBlock)
	if !ok {
		return ast.WalkStop, fmt.Errorf("render: a %s node reached the code block's renderer", node.Kind())
	}
	code := n.Value.Str(source)
	if l, ok := lexerOf(n, source); ok {
		if out, ok := h.highlight(l, code); ok {
			_, err := io.WriteString(w, out)
			return ast.WalkSkipChildren, err
		}
	}
	_, err := io.WriteString(w, "<pre><code>"+html.EscapeString(code)+"</code></pre>\n")
	return ast.WalkSkipChildren, err
}

// highlight returns code highlighted by l, as <pre class="chroma"><code>
// holding a span with a class for each token, and false when chroma
// cannot tokenise or write it, which leaves the block plain.
func (h highlighter) highlight(l codeLexer, code string) (string, bool) {
	tokens, err := l.lexer.Tokenise(code)
	if err != nil {
		return "", false
	}
	var b strings.Builder
	if err := h.formatter.Format(&b, h.style, tokens); err != nil {
		return "", false
	}
	b.WriteString("\n")
	return b.String(), true
}
