// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render

import (
	stdhtml "html"
	"io"

	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/parser"
	"github.com/yuin/goldmark/v2/renderer"
	"github.com/yuin/goldmark/v2/renderer/html"
	"github.com/yuin/goldmark/v2/text"
)

// Mention is an @user@host a text holds, as written. Stage 4 links it;
// until then it is kept as text.
type Mention struct {
	s string
}

// String returns the mention as written, as in @alice@example.org.
func (m Mention) String() string { return m.s }

// kindMention is the kind of a mention node.
var kindMention = ast.NewNodeKind("PisatiMention") //nolint:gochecknoglobals // goldmark gives out node kinds only through ast.NewNodeKind, once, at start-up; it never changes after

// mention is an @user@host in a text.
type mention struct {
	ast.BaseInline

	written string
}

// newMention returns a mention node for written.
func newMention(written string) *mention {
	n := &mention{written: written}
	n.Init(n)
	return n
}

// Kind returns kindMention.
func (*mention) Kind() ast.NodeKind { return kindMention }

// Dump returns the node with the mention.
func (n *mention) Dump(_ []byte) *ast.NodeDump {
	return ast.NewNodeDump(n, map[string]any{"Written": n.written})
}

// mentionParser reads @user@host after the start of a line, white space
// or an opening bracket or quote: a user of ASCII letters, digits and
// underscores, with dots and hyphens between them, then a host of two
// labels or more, each of ASCII letters, digits and inner hyphens, joined
// by single dots. A dot after the host, as at a sentence's end, is not
// part of it.
type mentionParser struct{}

// Trigger implements parser.InlineParser.
func (mentionParser) Trigger() []byte { return []byte{'@'} }

// Parse implements parser.InlineParser. It returns nil, leaving the
// reader where it was, when the @ starts no mention.
func (mentionParser) Parse(_ ast.Node, block text.Reader, _ parser.Context) ast.Node { //nolint:ireturn // goldmark's parser.InlineParser fixes this signature
	if !opensToken(block.PrecedingCharacter()) {
		return nil
	}
	line, _ := block.PeekLine()
	user := scanUser(line[1:])
	if user == 0 || 1+user >= len(line) || line[1+user] != '@' {
		return nil
	}
	start := 2 + user
	host := scanHost(line[start:])
	if host == 0 {
		return nil
	}
	end := start + host
	if end < len(line) && (isASCIIAlnum(line[end]) || line[end] == '_' || line[end] == '@' || line[end] == '-') {
		return nil
	}
	block.Advance(end)
	return newMention(string(line[:end]))
}

// scanUser returns the length of the user part at the start of b, or 0.
func scanUser(b []byte) int {
	end := 0
	for i := range b {
		c := b[i]
		switch {
		case isASCIIAlnum(c) || c == '_':
			end = i + 1
		case (c == '.' || c == '-') && end == i && i > 0:
		default:
			return end
		}
	}
	return end
}

// scanHost returns the length of the host at the start of b, of two
// labels or more, or 0.
func scanHost(b []byte) int {
	end, labels, i := 0, 0, 0
	for {
		n := scanLabel(b[i:])
		if n == 0 {
			break
		}
		labels++
		end = i + n
		if end >= len(b) || b[end] != '.' {
			break
		}
		i = end + 1
	}
	if labels < 2 {
		return 0
	}
	return end
}

// scanLabel returns the length of the host label at the start of b: ASCII
// letters and digits, with hyphens only between them; or 0.
func scanLabel(b []byte) int {
	end := 0
	for i := range b {
		switch c := b[i]; {
		case isASCIIAlnum(c):
			end = i + 1
		case c == '-' && i > 0:
		default:
			return end
		}
	}
	return end
}

// isASCIIAlnum reports whether c is an ASCII letter or digit.
func isASCIIAlnum(c byte) bool {
	return ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || ('0' <= c && c <= '9')
}

// renderMention writes a mention node as a span of class mention.
func renderMention(_ io.Writer, _ []byte, n ast.Node, entering bool, rc renderer.Context) (ast.WalkStatus, error) { //nolint:revive // goldmark's node renderer fixes this signature, entering among it
	m, ok := n.(*mention)
	if !ok || !entering {
		return ast.WalkSkipChildren, nil
	}
	_, err := html.ContextHTMLWriter(rc).WriteString(`<span class="mention">` + stdhtml.EscapeString(m.written) + `</span>`)
	return ast.WalkSkipChildren, err
}
