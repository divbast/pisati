// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/pisati-platform/pisati/internal/core/richdoc"
	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/extension"
	east "github.com/yuin/goldmark/v2/extension/ast"
)

// DocumentInput describes the text to open in the rich editor.
type DocumentInput struct {
	Text  string
	Font  Font
	Maths MathsSwitch
	Draw  bool
}

// MaxDocumentBytes is the largest [richdoc.Doc.Size] Document returns:
// 16 times MaxTextBytes. A link's address is written once in a page but
// once for every run of text inside the link in a document, so a short
// text can ask for a document thousands of times its length.
const MaxDocumentBytes = 16 * MaxTextBytes

// Document returns the editor's document of in.Text, read by the parser
// Render uses. Draw requests published maths and code drawings. With
// maths on, drawing requires a non-nil m. It returns ErrDocumentTooLarge
// for a text whose document would be larger than MaxDocumentBytes, and
// for one Render reads without its tables or some of its reference
// links: writing that document would change the text.
func (r *Renderer) Document(in DocumentInput, m Maths) (richdoc.Doc, error) {
	if len(in.Text) > MaxTextBytes {
		return richdoc.Doc{}, ErrTextTooLong
	}
	if in.Font == FontCode {
		return richdoc.Doc{}, ErrNoDocument
	}
	p := r.plain
	if in.Maths == MathsOn {
		if r.maths == nil || in.Draw && isNoMaths(m) {
			return richdoc.Doc{}, ErrNoMaths
		}
		p = r.maths
	}
	d := documentMapper{source: []byte(in.Text)}
	if in.Draw {
		d.draw = r.drawingWalk(d.source)
		if in.Maths == MathsOn {
			d.maths = m
		}
	}
	root, whole := p.parse(d.source)
	if !whole {
		return richdoc.Doc{}, ErrDocumentTooLarge
	}
	doc, err := d.document(root)
	if err == nil && doc.Size() > MaxDocumentBytes {
		return richdoc.Doc{}, ErrDocumentTooLarge
	}
	return doc, err
}

func (d documentMapper) document(root ast.Node) (richdoc.Doc, error) {
	// Check even descendants of blocks that will be kept as source.
	if tooDeep(root, 0) {
		return richdoc.Doc{}, fmt.Errorf("render: editor document: %w", ErrTooDeep)
	}
	if d.draw != nil {
		d.html = d.draw.drawings(root, d.maths)
	}
	blocks, ok := d.blocks(root)
	if !ok {
		// Without reliable boundaries, keeping just part of the source
		// could lose text or duplicate a neighbouring block.
		blocks = []richdoc.Block{richdoc.Kept{Source: string(d.source)}}
	}
	return richdoc.Doc{Blocks: blocks}, nil
}

// Match the nesting limit of x/net/html used to clean Render's output.
const maxDocumentDepth = 512

func tooDeep(n ast.Node, depth int) bool {
	if depth > maxDocumentDepth {
		return true
	}
	for child := range n.Children() {
		if tooDeep(child, depth+1) {
			return true
		}
	}
	return false
}

type documentMapper struct {
	source []byte
	maths  Maths
	html   map[ast.Node]string
	draw   *walk
}

// Only the outermost sequence can keep a block as source. A child that
// cannot be mapped makes its whole top-level block fall back with it.
func (d documentMapper) blocks(parent ast.Node) ([]richdoc.Block, bool) {
	var blocks []richdoc.Block
	top := parent.Kind() == ast.KindDocument
	for child := parent.FirstChild(); child != nil; child = child.NextSibling() {
		first := child
		var scope spaceScope
		if top {
			// Keep an element spanning several blocks together, including
			// the exact whitespace between them, through its closing tag.
			scope.visit(child, d.source)
			for scope.depth > 0 && child.NextSibling() != nil {
				child = child.NextSibling()
				scope.visit(child, d.source)
			}
		}
		if !scope.found {
			if block, ok := d.block(child); ok {
				blocks = append(blocks, block)
				continue
			}
			if !top {
				return nil, false
			}
		}
		source, known := d.lines(first, child)
		if !known {
			return nil, false
		}
		blocks = append(blocks, richdoc.Kept{Source: source})
	}
	if len(blocks) == 0 {
		blocks = []richdoc.Block{richdoc.Paragraph{}}
	}
	return blocks, true
}

func (d documentMapper) block(node ast.Node) (richdoc.Block, bool) {
	switch n := node.(type) {
	case *ast.Paragraph:
		content, ok := d.inlines(n)
		return richdoc.Paragraph{Inlines: content}, ok
	case *ast.Heading:
		content, ok := d.inlines(n)
		return richdoc.Heading{Level: n.Level, Inlines: content}, ok
	case *ast.Blockquote:
		blocks, ok := d.blocks(n)
		return richdoc.Quote{Blocks: blocks}, ok
	case *ast.ThematicBreak:
		return richdoc.Rule{}, true
	case *ast.List:
		return d.list(n)
	case *ast.CodeBlock:
		code := n.Value.Str(d.source)
		return richdoc.CodeBlock{Info: n.Info.Str(d.source), Text: withoutLastBreak(code), HTML: d.html[node]}, true
	case *east.Table:
		return d.table(n)
	case *east.FootnoteDefinition:
		blocks, ok := d.blocks(n)
		return richdoc.FootnoteText{Label: n.Label.Str(d.source), Blocks: blocks}, ok
	case mathsNode:
		return richdoc.MathsBlock{TeX: n.MathTeX(), HTML: d.html[node]}, true
	case *ast.HTMLBlock:
		return d.htmlBlock(n), true
	default:
		return nil, false
	}
}

func (d documentMapper) list(n *ast.List) (richdoc.List, bool) {
	list := richdoc.List{Ordered: n.IsOrdered(), Start: n.Start, Tight: n.IsTight}
	for item := range n.Children() {
		if item.Kind() != ast.KindListItem {
			return richdoc.List{}, false
		}
		blocks, ok := d.blocks(item)
		if !ok {
			return richdoc.List{}, false
		}
		task := richdoc.NoTask
		if status, found := extension.TaskStatusOf(item); found {
			task = richdoc.Todo
			if status == extension.TaskStatusCompleted {
				task = richdoc.Done
			}
		}
		list.Items = append(list.Items, richdoc.Item{Task: task, Blocks: blocks})
	}
	return list, true
}

func (d documentMapper) table(n *east.Table) (richdoc.Table, bool) {
	var table richdoc.Table
	for section := range n.Children() {
		switch section.(type) {
		case *east.TableHeader:
			row, ok := d.row(section)
			if !ok {
				return richdoc.Table{}, false
			}
			table.Rows = append(table.Rows, row)
		case *east.TableBody:
			for child := range section.Children() {
				if child.Kind() != east.KindTableRow {
					return richdoc.Table{}, false
				}
				row, ok := d.row(child)
				if !ok {
					return richdoc.Table{}, false
				}
				table.Rows = append(table.Rows, row)
			}
		default:
			return richdoc.Table{}, false
		}
	}
	return table, true
}

func (d documentMapper) row(n ast.Node) (richdoc.Row, bool) {
	var row richdoc.Row
	for child := range n.Children() {
		cell, ok := child.(*east.TableCell)
		if !ok {
			return richdoc.Row{}, false
		}
		content, ok := d.inlines(cell)
		if !ok {
			return richdoc.Row{}, false
		}
		align := richdoc.AlignNone
		if cell.Alignment != east.AlignNone {
			align = richdoc.Align(cell.Alignment.String())
		}
		row.Cells = append(row.Cells, richdoc.Cell{Align: align, Inlines: content})
	}
	return row, true
}

func (d documentMapper) htmlBlock(n *ast.HTMLBlock) richdoc.Block {
	source := n.Value.Str(d.source)
	if n.Parent().Kind() == ast.KindDocument {
		switch strings.TrimSpace(source) {
		case moreMark:
			return richdoc.Marker{Kind: richdoc.MarkerMore}
		case nosigMark:
			return richdoc.Marker{Kind: richdoc.MarkerNoSignature}
		case subscribeMark:
			return richdoc.Marker{Kind: richdoc.MarkerEmailSignUp}
		}
	}
	return richdoc.HTMLBlock{Source: withoutLastBreak(source)}
}

func withoutLastBreak(s string) string {
	if before, ok := strings.CutSuffix(s, "\n"); ok {
		return strings.TrimSuffix(before, "\r")
	}
	return s
}

// lines preserves indentation, trailing spaces and internal line endings,
// dropping only the final line break and blank lines between blocks.
func (d documentMapper) lines(n, through ast.Node) (string, bool) {
	start, end := d.lineStart(n), d.lineStart(through.NextSibling())
	if start < 0 || end <= start {
		return "", false
	}
	if prev := n.PreviousSibling(); prev != nil {
		if before := d.lineStart(prev); before < 0 || before >= start {
			return "", false
		}
	}
	s := string(d.source[start:end])
	for len(s) > 0 {
		s = withoutLastBreak(s)
		last := strings.LastIndexByte(s, '\n') + 1
		if strings.Trim(s[last:], " \t") != "" {
			break
		}
		s = s[:last]
	}
	return s, s != ""
}

// lineStart returns the source length after the last sibling and -1
// for a node without a position in the source.
func (d documentMapper) lineStart(n ast.Node) int {
	if n == nil {
		return len(d.source)
	}
	// A table split out of a paragraph inherits the paragraph's
	// position. Its header starts on the table's actual first line.
	if n.Kind() == east.KindTable && n.HasChildren() {
		n = n.FirstChild()
	}
	pos := n.Pos()
	if pos < 0 || pos >= len(d.source) {
		return -1
	}
	return bytes.LastIndexByte(d.source[:pos], '\n') + 1
}
