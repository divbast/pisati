// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package maths

import "github.com/yuin/goldmark/v2/ast"

// KindInline is the kind of an [Inline] node.
var KindInline = ast.NewNodeKind("MathsInline") //nolint:gochecknoglobals // goldmark gives out node kinds only through ast.NewNodeKind, once, at start-up; it never changes after

// KindDisplay is the kind of a [Display] node.
var KindDisplay = ast.NewNodeKind("MathsDisplay") //nolint:gochecknoglobals // goldmark gives out node kinds only through ast.NewNodeKind, once, at start-up; it never changes after

// Inline is maths written between dollars: $…$, or $$…$$ for display
// maths. Both sit in their paragraph, among its text.
type Inline struct {
	ast.BaseInline

	tex     string
	display bool
}

// newInline returns an Inline node holding tex.
func newInline(tex string, display bool) *Inline {
	n := &Inline{tex: tex, display: display}
	n.Init(n)
	return n
}

// MathTeX returns the TeX between the dollars, as written.
func (n *Inline) MathTeX() string { return n.tex }

// MathDisplay reports whether the maths was written between double
// dollars, as display maths.
func (n *Inline) MathDisplay() bool { return n.display }

// Kind returns [KindInline].
func (*Inline) Kind() ast.NodeKind { return KindInline }

// Dump returns the node with its TeX and whether it is display maths.
func (n *Inline) Dump(_ []byte) *ast.NodeDump {
	return ast.NewNodeDump(n, map[string]any{"TeX": n.tex, "Display": n.display})
}

// Display is display maths written as a fenced code block whose info
// string is exactly "math". It is a block of its own.
type Display struct {
	ast.BaseBlock

	tex string
}

// newDisplay returns a Display node holding tex.
func newDisplay(tex string) *Display {
	n := &Display{tex: tex}
	n.Init(n)
	return n
}

// MathTeX returns the TeX inside the fence, as written, without the
// line break that ends its last line.
func (n *Display) MathTeX() string { return n.tex }

// MathDisplay reports true: a fence holds display maths.
func (*Display) MathDisplay() bool { return true }

// Kind returns [KindDisplay].
func (*Display) Kind() ast.NodeKind { return KindDisplay }

// Dump returns the node with its TeX and whether it is display maths.
func (n *Display) Dump(_ []byte) *ast.NodeDump {
	return ast.NewNodeDump(n, map[string]any{"TeX": n.tex, "Display": true})
}
