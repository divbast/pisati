// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render

import (
	"bytes"

	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/extension"
	"github.com/yuin/goldmark/v2/parser"
)

const (
	// MaxTableCells is the most cells the tables of one text may have.
	// A text of MaxTextBytes can ask for thousands of times as many,
	// since every row is filled out to the width of its table.
	MaxTableCells = 200_000
	// MinReferenceBytes is how many bytes of addresses and titles the
	// reference links of even a short text may repeat. A longer text
	// may repeat as many bytes as it has, which is cmark's rule.
	MinReferenceBytes = 100_000
)

// bodyParser reads a post's text as goldmark does, within two bounds
// goldmark does not set. Without them the tree, and each page or editor
// document made from it, grows with the square of the text.
type bodyParser struct {
	tables   parser.Parser
	noTables parser.Parser
}

func newBoundedParser(maths parser.Extension) *bodyParser {
	return &bodyParser{tables: newBodyParser(extension.NewTableParser(), maths), noTables: newBodyParser(nil, maths)}
}

// Parse returns the tree of source. A text that asks for more than
// MaxTableCells is read without tables, so each stays the paragraph it
// is without them. A reference link past the text's allowance is read
// as its text alone, with no address.
func (p *bodyParser) Parse(source []byte) ast.Node { //nolint:ireturn // goldmark's tree is its Node interface
	root, _ := p.parse(source)
	return root
}

// parse also reports whether source stayed within both bounds.
func (p *bodyParser) parse(source []byte) (ast.Node, bool) { //nolint:ireturn // goldmark's tree is its Node interface
	if tableCells(source) > MaxTableCells {
		return p.noTables.Parse(source), false
	}
	root := p.tables.Parse(source)
	left := max(len(source), MinReferenceBytes)
	spare := spareReferences(root, source, &left, nil)
	for _, link := range spare {
		parent := link.Parent()
		for child := link.FirstChild(); child != nil; child = link.FirstChild() {
			link.RemoveChild(child)
			parent.InsertBefore(link, child)
		}
		parent.RemoveChild(link)
	}
	return root, len(spare) == 0
}

// tableCells returns no fewer cells than goldmark makes for the tables
// of source. It reads less closely than goldmark does, and every
// difference counts more cells, never fewer:
//
//   - A table's rows are lines of one paragraph, and no paragraph goes
//     past a line of only white space. Any other line counts as a row
//     of the widest table begun since the last such line.
//   - A table's width is that of its rule, the line of dashes, colons
//     and bars under its header, which has at most one column more than
//     it has bars. Goldmark takes a rule after the quote marks and the
//     indent of its block, and lets any white space stand in it.
//   - The lines of a code block count as any other, so a rule of hundreds
//     of bars in code, with hundreds of lines under it, takes the tables
//     from the whole text.
//
// FuzzRender holds the two to this.
func tableCells(source []byte) int {
	cells, columns := 0, 0
	for line := range bytes.Lines(source) {
		if len(bytes.Trim(line, " \t\r\n")) == 0 {
			columns = 0
			continue
		}
		rule := bytes.TrimLeft(line, " \t>")
		if bytes.IndexByte(rule, '-') >= 0 && len(bytes.Trim(rule, "-:| \t\r\n\v\f")) == 0 {
			columns = max(columns, bytes.Count(rule, []byte{'|'})+1)
			// The header's cells: the rule's own line is no row.
			cells += columns
			continue
		}
		cells += columns
	}
	return cells
}

// spareReferences adds to spare the reference links and images under
// node, in the text's order, from the first that takes more than left.
func spareReferences(node ast.Node, source []byte, left *int, spare []ast.Node) []ast.Node {
	for child := range node.Children() {
		used := -1
		switch n := child.(type) {
		case *ast.Link:
			if n.Reference != nil {
				used = len(n.Destination.Bytes(source)) + len(n.Title.Bytes(source))
			}
		case *ast.Image:
			if n.Reference != nil {
				used = len(n.Destination.Bytes(source)) + len(n.Title.Bytes(source))
			}
		}
		if used >= 0 {
			if *left -= used; *left < 0 {
				spare = append(spare, child)
			}
		}
		spare = spareReferences(child, source, left, spare)
	}
	return spare
}
