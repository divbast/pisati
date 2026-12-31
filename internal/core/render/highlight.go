// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render

import (
	"fmt"
	"html"
	"io"
	"strings"
	"sync"
	"time"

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

// matchLimitOnce sets chroma's per-match limit to HighlightMatchLimit
// once. New runs it before it returns, so every lexer a Renderer uses
// compiles after it, and Once orders New's callers after the write.
var matchLimitOnce sync.Once //nolint:gochecknoglobals // chroma's limit is one variable for the whole process, so it is set once for it

// setMatchLimit sets chroma's per-match limit to HighlightMatchLimit,
// the first time it is called.
func setMatchLimit() {
	matchLimitOnce.Do(func() {
		chroma.MatchTimeout = HighlightMatchLimit //nolint:reassign // chroma reads its per-match limit from this variable alone, when a lexer's rules compile
	})
}

// highlightedAttr is the attribute in which the walk leaves a code
// block's highlighted HTML for renderCodeBlock to write. No renderer
// writes a code block's attributes, so it never reaches the page as one.
const highlightedAttr = "pisati-highlighted"

// highlighter highlights a fenced block in a language chroma knows as
// chroma's classes, with no style attribute, which web/css/code.css
// colours. It is safe for concurrent use.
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

// renderCodeBlock is the node renderer of ast.KindCodeBlock: it writes
// the HTML the walk highlighted the block as, or else the block plain,
// as <pre><code> with its text escaped.
func renderCodeBlock(w io.Writer, source []byte, node ast.Node, entering bool, _ renderer.Context) (ast.WalkStatus, error) { //nolint:revive // goldmark's node renderer fixes this signature, entering among it
	if !entering {
		return ast.WalkContinue, nil
	}
	n, ok := node.(*ast.CodeBlock)
	if !ok {
		return ast.WalkStop, fmt.Errorf("render: a %s node reached the code block's renderer", node.Kind())
	}
	if out, ok := n.Attribute(highlightedAttr); ok {
		_, err := io.WriteString(w, out.Value(source))
		return ast.WalkSkipChildren, err
	}
	_, err := io.WriteString(w, "<pre><code>"+html.EscapeString(n.Value.Str(source))+"</code></pre>\n")
	return ast.WalkSkipChildren, err
}

// budget is the time one render's highlighting has left, of
// HighlightBudget, read from its clock, and what the render does when
// it runs out. It is not safe for concurrent use: each render makes its
// own.
type budget struct {
	now      Clock
	deadline time.Time
	// mode is the kind of render. A page for readers shows code the
	// budget cut short without colours; a comparison must not, as two
	// pages cut short at different places would differ for no reason.
	mode renderMode
	// interrupted records that the budget ran out during a block, for
	// a comparison to answer ErrHighlightBudget.
	interrupted bool
}

// newBudget returns HighlightBudget from now on, read from clock.
func newBudget(clock Clock) *budget {
	return &budget{now: clock, deadline: clock().Add(HighlightBudget)}
}

// spent reports whether the budget has run out.
func (b *budget) spent() bool {
	return !b.now().Before(b.deadline)
}

// highlight returns code highlighted by l, as <pre class="chroma"><code>
// holding a span with a class for each token, and false when the block
// stays plain: b is spent before the block is handed to the lexer, or
// before one of its tokens, or chroma cannot tokenise or write it. The
// budget is read between tokens, and chroma bounds each try of a rule
// at HighlightMatchLimit, but one token is found by trying a lexer's
// rules in turn, so it can take as long as the lexer's number of rules
// times HighlightMatchLimit: a render's highlighting can outlast
// HighlightBudget by that much.
func (h highlighter) highlight(l codeLexer, code string, b *budget) (string, bool) {
	if b.spent() {
		b.interrupted = true
		return "", false
	}
	tokens, err := l.lexer.Tokenise(code)
	if err != nil {
		return "", false
	}
	expired := false
	bounded := func(yield func(chroma.Token) bool) {
		for t := range tokens {
			if b.spent() {
				expired = true
				b.interrupted = true
				return
			}
			if !yield(t) {
				return
			}
		}
	}
	var out strings.Builder
	if err := h.formatter.Format(&out, h.style, bounded); err != nil || expired {
		return "", false
	}
	out.WriteString("\n")
	return out.String(), true
}
