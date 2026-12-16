// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yuin/goldmark/v2/ast"
	east "github.com/yuin/goldmark/v2/extension/ast"
)

// ellipsis ends a text cut short.
const ellipsis = "…"

// The characters that end a sentence: the full-width ones always, since
// the scripts that use them put no space after them; the others when a
// space or the end of the text follows, so v1.2 holds no sentence end.
const (
	fullWidthEnds = "。！？"
	sentenceEnds  = ".!?…"
)

// plainMode is what plainText writes the text for.
type plainMode uint8

// The modes of plainText.
const (
	// forSummary writes the text a summary is cut from: a space after
	// each block, with code blocks and footnotes left out.
	forSummary plainMode = iota
	// forIndex writes the text a search index holds: a line break after
	// each block, with code blocks and footnotes kept.
	forIndex
)

// plainText writes the text a reader sees of the tree under n to b: the
// words of its paragraphs, headings, lists and tables, the text of its
// links and images, its code spans and the TeX of its maths, with a
// space after each block in mode forSummary and a line break in mode
// forIndex. HTML and footnote references are left out; code blocks and
// footnotes are left out in mode forSummary, and kept in mode forIndex.
func plainText(n ast.Node, source []byte, b *strings.Builder, m plainMode) {
	end := byte(' ')
	if m == forIndex {
		end = '\n'
	}
	if plainLeaf(n, source, b, m, end) {
		return
	}
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		plainText(c, source, b, m)
	}
	if _, block := n.(ast.BlockNode); block {
		b.WriteByte(end)
	}
}

// plainLeaf writes the text of n to b when plainText takes it whole, with
// end after a block of it: a text, a code span, a link, a hashtag, a
// mention, maths, a code block, or what plainText leaves out. It returns
// false for a node that plainText reads through its children.
func plainLeaf(n ast.Node, source []byte, b *strings.Builder, m plainMode, end byte) bool {
	switch n := n.(type) {
	case *ast.Text:
		b.WriteString(n.Value.Value(source))
		if n.SoftLineBreak() || n.HardLineBreak() {
			b.WriteByte(' ')
		}
		return true
	case *ast.CodeSpan:
		b.WriteString(n.Value.Value(source))
		return true
	case *ast.AutoLink:
		b.WriteString(n.Label.Value(source))
		return true
	case *hashtag:
		b.WriteString("#" + n.written)
		return true
	case *mention:
		b.WriteString(n.written)
		return true
	case mathsNode:
		b.WriteString(n.MathTeX())
		if _, block := n.(ast.BlockNode); block {
			b.WriteByte(end)
		}
		return true
	case *ast.CodeBlock:
		if m == forIndex {
			b.WriteString(n.Value.Str(source))
			b.WriteByte(end)
		}
		return true
	case *east.FootnoteDefinition:
		return m == forSummary
	case *ast.HTMLBlock, *ast.RawHTML, *east.FootnoteReference:
		return true
	}
	return false
}

// tidy returns s as one line: each run of white space one space, with
// none at either end, and every other character that breaks a line, such
// as a control or a bidi override, dropped.
func tidy(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	space := false
	for _, r := range s {
		switch {
		case unicode.IsSpace(r):
			space = true
		case BreaksLine(r):
		default:
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			space = false
			b.WriteRune(r)
		}
	}
	return b.String()
}

// cutText returns s when it has at most most characters; else its start,
// cut at the last space before its most-th character, or with no space
// there, after its first most-1 characters, and ended with an ellipsis,
// so that it has at most most characters.
func cutText(s string, most int) string {
	if utf8.RuneCountInString(s) <= most {
		return s
	}
	runes := []rune(s)[:most-1]
	if i := lastSpace(runes); i > 0 {
		runes = runes[:i]
	}
	return strings.TrimRight(string(runes), " ") + ellipsis
}

// lastSpace returns the index of the last space in runes, or -1.
func lastSpace(runes []rune) int {
	for i, rune := range slices.Backward(runes) {
		if rune == ' ' {
			return i
		}
	}
	return -1
}

// firstSentence returns s up to and including its first sentence end:
// a character of fullWidthEnds, or one of sentenceEnds that a space or
// the end of s follows; or all of s when it has none.
func firstSentence(s string) string {
	for i, r := range s {
		end := i + utf8.RuneLen(r)
		switch {
		case strings.ContainsRune(fullWidthEnds, r):
			return s[:end]
		case strings.ContainsRune(sentenceEnds, r) && (end == len(s) || s[end] == ' '):
			return s[:end]
		}
	}
	return s
}

// summaryOf returns the summary and the display title of plain, a text's
// tidied plain text.
func summaryOf(plain string) (string, string) {
	return cutText(plain, SummaryRunes), cutText(firstSentence(plain), DisplayTitleRunes)
}
