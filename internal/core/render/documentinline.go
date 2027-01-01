// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render

import (
	"strings"

	"github.com/pisati-platform/pisati/internal/core/richdoc"
	"github.com/yuin/goldmark/v2/ast"
	east "github.com/yuin/goldmark/v2/extension/ast"
)

func (d documentMapper) inlines(parent ast.Node) ([]richdoc.Inline, bool) {
	b := inlineBuilder{source: d.source, html: d.html, singleLine: parent.Kind() != ast.KindParagraph}
	if !b.children(parent, richdoc.Marks{}) {
		return nil, false
	}
	b.endLine()
	for b.afterBreak() {
		b.nodes = b.nodes[:len(b.nodes)-1]
	}
	return b.nodes, true
}

// Keep a run open across nested marks. A typographer can split one
// paragraph into thousands of adjacent pieces with the same marks.
type inlineBuilder struct {
	source     []byte
	html       map[ast.Node]string
	singleLine bool
	nodes      []richdoc.Inline
	run        strings.Builder
	marks      richdoc.Marks
	// added counts the texts and nodes taken so far.
	added int
}

func (b *inlineBuilder) children(parent ast.Node, m richdoc.Marks) bool {
	for child := range parent.Children() {
		if !b.node(child, m) {
			return false
		}
	}
	return true
}

func (b *inlineBuilder) node(node ast.Node, m richdoc.Marks) bool {
	switch n := node.(type) {
	case *ast.Strong:
		m.Bold = true
	case *ast.Emphasis:
		m.Italic = true
	case *east.Strikethrough:
		m.Strike = true
	case *ast.Link:
		m.Linked = true
		m.Link = richdoc.Link{Href: n.Destination.Value(b.source), Title: n.Title.Value(b.source)}
		// A link around nothing leaves no node to carry its address.
		before := b.added
		return b.children(node, m) && b.added > before
	case *ast.Image:
		var alt strings.Builder
		if !imageText(&alt, n, b.source) {
			return false
		}
		// HTML normalises line endings in the published attribute. A
		// CRLF pair can span two text nodes separated by emphasis.
		description := strings.ReplaceAll(alt.String(), "\r\n", "\n")
		description = strings.ReplaceAll(description, "\r", "\n")
		b.push(richdoc.Image{Src: n.Destination.Value(b.source), Alt: description, Title: n.Title.Value(b.source), Marks: m})
		return true
	default:
		return !node.HasChildren() && b.leaf(node, m)
	}
	return b.children(node, m)
}

func (b *inlineBuilder) leaf(node ast.Node, m richdoc.Marks) bool {
	switch n := node.(type) {
	case *ast.Text:
		b.text(typed(n, b.source), m)
		if n.HardLineBreak() {
			if b.singleLine {
				return false
			}
			b.endLine()
			b.push(richdoc.HardBreak{Marks: m})
		} else if n.SoftLineBreak() {
			b.text("\n", m)
		}
	case *ast.CodeSpan:
		m.Code = true
		b.text(n.Value.Value(b.source), m)
	case *ast.AutoLink:
		m.Linked = true
		m.Link = richdoc.Link{Href: n.Destination.Value(b.source)}
		b.text(n.Label.Value(b.source), m)
	case *hashtag:
		if m.Linked {
			b.text("#"+n.written, m)
		} else {
			b.push(richdoc.Hashtag{Text: n.written, Marks: m})
		}
	case *mention:
		if m.Linked {
			b.text(n.written, m)
		} else {
			b.push(richdoc.Mention{Text: n.written, Marks: m})
		}
	case *east.FootnoteReference:
		b.push(richdoc.FootnoteMark{Label: n.Label.Str(b.source), Marks: m})
	case mathsNode:
		b.push(richdoc.Maths{TeX: b.literal(n.MathTeX()), Display: n.MathDisplay(), HTML: b.html[node], Marks: m})
	case *ast.RawHTML:
		b.push(richdoc.HTMLInline{Source: b.literal(n.Value.Str(b.source)), Marks: m})
	default:
		return false
	}
	return true
}

// Only the typographer owns its substitutions. A source entity such as
// &mdash; is the character itself, even when it looks like a substitution.
func typed(n *ast.Text, source []byte) string {
	if n.Value.IsOwned() {
		switch n.Value.Str(source) {
		case "&lsquo;", "&rsquo;":
			return "'"
		case "&ldquo;", "&rdquo;":
			return `"`
		case "&ndash;":
			return "--"
		case "&mdash;":
			return "---"
		case "&hellip;":
			return "..."
		case "&laquo;":
			return "<<"
		case "&raquo;":
			return ">>"
		}
	}
	return n.Value.Value(source)
}

// Goldmark renders only text descendants into alt. Render first turns
// tags and mentions inside an image into text. Keep the block as source
// if alt would lose a destination, a formula or any other payload. The
// description is the text as typed, as body text is, so that writing
// it again publishes the same quotes and dashes.
func imageText(out *strings.Builder, parent ast.Node, source []byte) bool {
	for child := range parent.Children() {
		switch n := child.(type) {
		case *ast.Text:
			out.WriteString(typed(n, source))
			if n.HardLineBreak() {
				out.WriteString("<br>\n")
			} else if n.SoftLineBreak() {
				out.WriteByte('\n')
			}
		case *hashtag:
			out.WriteString("#" + n.written)
		case *mention:
			out.WriteString(n.written)
		case *ast.Emphasis, *ast.Strong, *east.Strikethrough:
			if !imageText(out, n, source) {
				return false
			}
			continue
		default:
			return false
		}
		if child.HasChildren() {
			return false
		}
	}
	return true
}

func (b *inlineBuilder) literal(s string) string {
	if b.singleLine {
		return joinLines(s)
	}
	return s
}

func joinLines(s string) string {
	var out strings.Builder
	for {
		i := strings.IndexAny(s, "\r\n")
		if i < 0 {
			break
		}
		out.WriteString(s[:i])
		out.WriteByte(' ')
		s = strings.TrimLeft(s[i:], "\r\n")
	}
	if out.Len() == 0 {
		return s
	}
	out.WriteString(s)
	return out.String()
}

func (b *inlineBuilder) text(s string, m richdoc.Marks) {
	if s == "" {
		return
	}
	b.added++
	if b.marks != m {
		b.flush()
		b.marks = m
	}
	b.run.WriteString(s)
}

func (b *inlineBuilder) push(node richdoc.Inline) {
	b.added++
	b.flush()
	b.nodes = append(b.nodes, node)
}

func (b *inlineBuilder) afterBreak() bool {
	if len(b.nodes) == 0 {
		return false
	}
	_, ok := b.nodes[len(b.nodes)-1].(richdoc.HardBreak)
	return ok
}

func (b *inlineBuilder) flush() {
	if b.run.Len() == 0 {
		return
	}
	s := joinLines(b.run.String())
	b.run.Reset()
	if !b.marks.Linked && !b.marks.Code && (len(b.nodes) == 0 || b.afterBreak()) {
		s = strings.TrimLeft(s, " \t")
	}
	if s != "" {
		b.nodes = append(b.nodes, richdoc.Text{Text: s, Marks: b.marks})
	}
}

// Whitespace can cross marks, so keep trimming if a whole run vanishes.
func (b *inlineBuilder) endLine() {
	b.flush()
	for len(b.nodes) > 0 {
		i := len(b.nodes) - 1
		t, ok := b.nodes[i].(richdoc.Text)
		if !ok || t.Marks.Linked || t.Marks.Code {
			return
		}
		t.Text = strings.TrimRight(t.Text, " \t")
		if t.Text != "" {
			b.nodes[i] = t
			return
		}
		b.nodes = b.nodes[:i]
	}
}
