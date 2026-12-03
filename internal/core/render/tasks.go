// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render

import (
	"io"
	"strings"

	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/extension"
	"github.com/yuin/goldmark/v2/renderer"
	"github.com/yuin/goldmark/v2/renderer/html"
)

// The marks a task list item starts with, in place of the checkbox GFM
// writes, since no post may hold an input element.
const (
	taskOpen = `<span class="task">☐</span> `
	taskDone = `<span class="task done">☑</span> `
)

// taskMark returns the mark of the task list item n's first paragraph
// starts, and whether n is one.
func taskMark(n *ast.Paragraph) (string, bool) {
	parent := n.Parent()
	if parent == nil || parent.FirstChild() != n {
		return "", false
	}
	status, ok := extension.TaskStatusOf(parent)
	if !ok {
		return "", false
	}
	if status == extension.TaskStatusCompleted {
		return taskDone, true
	}
	return taskOpen, true
}

// renderParagraph writes a paragraph as CommonMark does, with no p in a
// tight list, and starts a task list item's with its mark.
func renderParagraph(w io.Writer, source []byte, node ast.Node, entering bool, rc renderer.Context) (ast.WalkStatus, error) {
	n, ok := node.(*ast.Paragraph)
	if !ok {
		return ast.WalkContinue, nil
	}
	mark, task := taskMark(n)
	var b strings.Builder
	switch {
	case html.IsInTightBlock(n):
		switch {
		case entering && task:
			b.WriteString(mark)
		case !entering && n.NextSibling() != nil && n.FirstChild() != nil:
			b.WriteByte('\n')
		}
	case !entering:
		b.WriteString("</p>\n")
	default:
		b.WriteString("<p")
		if n.Attributes() != nil {
			html.RenderAttributes(&b, source, n, html.ParagraphAttributeFilter, rc)
		}
		b.WriteByte('>')
		if task {
			b.WriteString(mark)
		}
	}
	_, err := io.WriteString(w, b.String())
	return ast.WalkContinue, err
}
