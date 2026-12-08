// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render

import (
	stdhtml "html"
	"io"
	"net/url"
	"strings"

	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/parser"
	"github.com/yuin/goldmark/v2/renderer"
	"github.com/yuin/goldmark/v2/renderer/html"
	"github.com/yuin/goldmark/v2/text"
)

// Mention is an @user@host a text holds, as written. A mention found is
// linked through Input.Mentions; one not found is kept as text.
type Mention struct {
	s string
}

// String returns the mention as written, as in @alice@example.org.
func (m Mention) String() string { return m.s }

// maxLinkBytes is the longest link a mention may have: the longest
// address Pisati takes from another server.
const maxLinkBytes = 2048

// MentionLinks are the links of the mentions of a post that were found,
// each by the mention as written, its case aside, to the absolute https
// address of the account it names. The zero MentionLinks links none.
type MentionLinks struct {
	// m holds each link by its mention in lower case.
	m map[string]string
}

// NewMentionLinks returns the links m holds, by the mention as written,
// such as @alice@example.org, to the address it links to. It returns
// ErrMentionLink for a key that is not one mention as a post's text holds
// it; for two keys that are one mention in two cases; and for a link that
// is not an absolute https address of at most 2,048 bytes of printable
// ASCII, with a host and no user information. It keeps a copy of m.
func NewMentionLinks(m map[string]string) (MentionLinks, error) {
	out := make(map[string]string, len(m))
	for mention, link := range m {
		if !isMention(mention) || !isHTTPSLink(link) {
			return MentionLinks{}, ErrMentionLink
		}
		key := strings.ToLower(mention)
		if _, twice := out[key]; twice {
			return MentionLinks{}, ErrMentionLink
		}
		out[key] = link
	}
	return MentionLinks{m: out}, nil
}

// link returns the link of the mention written, in any case, and whether
// it has one.
func (l MentionLinks) link(written string) (string, bool) {
	s, ok := l.m[strings.ToLower(written)]
	return s, ok
}

// isMention reports whether s is one whole mention, as mentionParser
// reads it: @, a user, @ and a host.
func isMention(s string) bool {
	if s == "" || s[0] != '@' {
		return false
	}
	user := scanUser([]byte(s[1:]))
	if user == 0 || 1+user >= len(s) || s[1+user] != '@' {
		return false
	}
	start := 2 + user
	return start+scanHost([]byte(s[start:])) == len(s)
}

// isHTTPSLink reports whether s is an absolute https address of at most
// maxLinkBytes of printable ASCII, with a host and no user information.
func isHTTPSLink(s string) bool {
	if s == "" || len(s) > maxLinkBytes {
		return false
	}
	for i := range len(s) {
		if s[i] <= ' ' || s[i] > '~' {
			return false
		}
	}
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && u.Opaque == "" && u.User == nil && u.Hostname() != ""
}

// kindMention is the kind of a mention node.
var kindMention = ast.NewNodeKind("PisatiMention") //nolint:gochecknoglobals // goldmark gives out node kinds only through ast.NewNodeKind, once, at start-up; it never changes after

// mention is an @user@host in a text: as written, and the link the walk
// found for it, or "" for none.
type mention struct {
	ast.BaseInline

	written string
	href    string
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

// renderMention writes a mention node as a link of class u-url mention to
// its link, or, with none, as a span of class mention.
func renderMention(_ io.Writer, _ []byte, n ast.Node, entering bool, rc renderer.Context) (ast.WalkStatus, error) { //nolint:revive // goldmark's node renderer fixes this signature, entering among it
	m, ok := n.(*mention)
	if !ok || !entering {
		return ast.WalkSkipChildren, nil
	}
	s := `<span class="mention">` + stdhtml.EscapeString(m.written) + `</span>`
	if m.href != "" {
		s = `<a class="u-url mention" href="` + stdhtml.EscapeString(m.href) + `">` + stdhtml.EscapeString(m.written) + `</a>`
	}
	_, err := html.ContextHTMLWriter(rc).WriteString(s)
	return ast.WalkSkipChildren, err
}
