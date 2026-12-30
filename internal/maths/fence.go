// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package maths

import (
	"strings"

	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/parser"
	"github.com/yuin/goldmark/v2/text"
)

// fenceInfo is the info string that makes a fenced code block display
// maths. It is matched exactly, as written: "Math" or "math x" stays
// code.
const fenceInfo = "math"

// fenceTransformer replaces each fenced code block whose info string is
// exactly [fenceInfo] with a [Display] node holding its lines.
type fenceTransformer struct{}

// Transform implements parser.ASTTransformer.
func (fenceTransformer) Transform(doc *ast.Document, reader text.Reader, _ parser.Context) {
	source := reader.Source()
	// Collect first: replacing a node while walking past it would lose
	// its siblings.
	var fences []*ast.CodeBlock
	var walk func(ast.Node)
	walk = func(n ast.Node) {
		for c := n.FirstChild(); c != nil; c = c.NextSibling() {
			if cb, ok := c.(*ast.CodeBlock); ok &&
				cb.CodeBlockKind == ast.CodeBlockKindFenced && cb.Info.Str(source) == fenceInfo {
				fences = append(fences, cb)
				continue
			}
			walk(c)
		}
	}
	walk(doc)
	for _, cb := range fences {
		tex := strings.TrimSuffix(string(cb.Value.Bytes(source)), "\n")
		d := newDisplay(tex)
		d.SetPos(cb.Pos())
		d.SetBlankPreviousLines(cb.HasBlankPreviousLines())
		cb.Parent().ReplaceChild(cb, d)
	}
}
