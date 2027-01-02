// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package richdoc holds the rich editor's document model.
package richdoc

import "slices"

// Version identifies the editor document's wire format. The script's
// docVersion (web/ts/rich/shape.ts) is the same number: raise the two
// together, with json.go and the script's table of nodes.
const Version = 1

// Doc holds the document's top-level blocks.
type Doc struct{ Blocks []Block }

// Block is an element in a document's block sequence.
// A Doc holds the types below as values. A pointer to one satisfies the
// interface too, but no code puts one in a Doc, and the type switches over
// them know only values.
//
//sumtype:decl
type Block interface{ block() }

// Paragraph is a sequence of inline nodes.
type Paragraph struct{ Inlines []Inline }

// Heading is a heading with a level from 1 to 6.
type Heading struct {
	Level   int
	Inlines []Inline
}

// Quote is a block quotation.
type Quote struct{ Blocks []Block }

// Rule is a thematic break.
type Rule struct{}

// List is a bulleted or numbered list.
type List struct {
	Ordered bool
	Start   int
	Tight   bool
	Items   []Item
}

// Item is a list item with an optional task state.
type Item struct {
	Task   Task
	Blocks []Block
}

// Task is a list item's checkbox state.
type Task string

// Task states for list items.
const (
	NoTask Task = ""
	Todo   Task = "todo"
	Done   Task = "done"
)

// CodeBlock is a code block with its info string and rendered drawing.
type CodeBlock struct{ Info, Text, HTML string }

// Table is a table whose first row is the header.
type Table struct{ Rows []Row }

// Row contains one row's cells.
type Row struct{ Cells []Cell }

// Cell is a table cell with optional alignment.
type Cell struct {
	Align   Align
	Inlines []Inline
}

// Align is a table cell's alignment.
type Align string

// Alignment options for table cells.
const (
	AlignNone   Align = ""
	AlignLeft   Align = "left"
	AlignCenter Align = "center"
	AlignRight  Align = "right"
)

// FootnoteText holds a footnote definition.
type FootnoteText struct {
	Label  string
	Blocks []Block
}

// MathsBlock is a fenced formula with its rendered drawing.
type MathsBlock struct{ TeX, HTML string }

// Marker is a top-level marker.
type Marker struct{ Kind MarkerKind }

// MarkerKind identifies a marker.
type MarkerKind string

// The supported top-level markers.
const (
	MarkerMore        MarkerKind = "more"
	MarkerNoSignature MarkerKind = "nosig"
	MarkerEmailSignUp MarkerKind = "emailsub"
)

// HTMLBlock holds the source of a raw HTML block.
type HTMLBlock struct{ Source string }

// Kept holds Markdown that the editor preserves as source.
type Kept struct{ Source string }

func (Paragraph) block()    {}
func (Heading) block()      {}
func (Quote) block()        {}
func (Rule) block()         {}
func (List) block()         {}
func (CodeBlock) block()    {}
func (Table) block()        {}
func (FootnoteText) block() {}
func (MathsBlock) block()   {}
func (Marker) block()       {}
func (HTMLBlock) block()    {}
func (Kept) block()         {}

// Marks are the marks one inline node carries.
type Marks struct {
	Bold, Italic, Strike, Linked bool
	Link                         Link
	Code                         bool
}

// Link is an inline mark's destination and title.
type Link struct{ Href, Title string }

// Inline is an element in a sequence of inline nodes.
// A Doc holds the types below as values. A pointer to one satisfies the
// interface too, but no code puts one in a Doc, and the type switches over
// them know only values.
//
//sumtype:decl
type Inline interface{ inline() }

// Text is a run of text.
type Text struct {
	Text  string
	Marks Marks
}

// HardBreak is an explicit line break.
type HardBreak struct{ Marks Marks }

// Image is an inline image.
type Image struct {
	Src, Alt, Title string
	Marks           Marks
}

// FootnoteMark is a footnote reference.
type FootnoteMark struct {
	Label string
	Marks Marks
}

// Maths is an inline formula with its rendered drawing.
type Maths struct {
	TeX     string
	Display bool
	HTML    string
	Marks   Marks
}

// Hashtag is a hashtag without its leading hash.
type Hashtag struct {
	Text  string
	Marks Marks
}

// Mention is a mention with both at signs.
type Mention struct {
	Text  string
	Marks Marks
}

// HTMLInline holds the source of raw HTML in a line.
type HTMLInline struct {
	Source string
	Marks  Marks
}

func (Text) inline()         {}
func (HardBreak) inline()    {}
func (Image) inline()        {}
func (FootnoteMark) inline() {}
func (Maths) inline()        {}
func (Hashtag) inline()      {}
func (Mention) inline()      {}
func (HTMLInline) inline()   {}

// Same reports whether the documents have equal content, ignoring drawings.
func (d Doc) Same(other Doc) bool {
	return sameBlocks(d.Blocks, other.Blocks)
}

func sameBlocks(left, right []Block) bool {
	return slices.EqualFunc(left, right, sameBlock)
}

func sameBlock(left, right Block) bool {
	switch left := left.(type) {
	case Paragraph:
		return sameVariant(left, right, func(a, b Paragraph) bool {
			return sameInlines(a.Inlines, b.Inlines)
		})
	case Heading:
		return sameVariant(left, right, func(a, b Heading) bool {
			return a.Level == b.Level && sameInlines(a.Inlines, b.Inlines)
		})
	case Quote:
		return sameVariant(left, right, func(a, b Quote) bool {
			return sameBlocks(a.Blocks, b.Blocks)
		})
	case List:
		return sameVariant(left, right, sameList)
	case CodeBlock:
		return sameVariant(left, right, func(a, b CodeBlock) bool {
			return a.Info == b.Info && a.Text == b.Text
		})
	case Table:
		return sameVariant(left, right, func(a, b Table) bool {
			return slices.EqualFunc(a.Rows, b.Rows, sameRow)
		})
	case FootnoteText:
		return sameVariant(left, right, func(a, b FootnoteText) bool {
			return a.Label == b.Label && sameBlocks(a.Blocks, b.Blocks)
		})
	case MathsBlock:
		return sameVariant(left, right, func(a, b MathsBlock) bool {
			return a.TeX == b.TeX
		})
	case Rule, Marker, HTMLBlock, Kept:
		return left == right
	default:
		panic("unknown rich document block")
	}
}

func sameVariant[T Block](left T, right Block, same func(T, T) bool) bool {
	other, ok := right.(T)
	return ok && same(left, other)
}

func sameList(left, right List) bool {
	return left.Ordered == right.Ordered && left.Start == right.Start && left.Tight == right.Tight &&
		slices.EqualFunc(left.Items, right.Items, func(a, b Item) bool {
			return a.Task == b.Task && sameBlocks(a.Blocks, b.Blocks)
		})
}

func sameRow(left, right Row) bool {
	return slices.EqualFunc(left.Cells, right.Cells, func(a, b Cell) bool {
		return a.Align == b.Align && sameInlines(a.Inlines, b.Inlines)
	})
}

func sameInlines(left, right []Inline) bool {
	return slices.EqualFunc(left, right, sameInline)
}

func sameInline(left, right Inline) bool {
	switch left := left.(type) {
	case Maths:
		other, ok := right.(Maths)
		return ok && left.TeX == other.TeX && left.Display == other.Display && left.Marks == other.Marks
	case Text, HardBreak, Image, FootnoteMark, Hashtag, Mention, HTMLInline:
		return left == right
	default:
		panic("unknown rich document inline")
	}
}
