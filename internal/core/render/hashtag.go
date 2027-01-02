// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render

import (
	stdhtml "html"
	"io"
	"unicode"
	"unicode/utf8"

	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/parser"
	"github.com/yuin/goldmark/v2/renderer"
	"github.com/yuin/goldmark/v2/renderer/html"
	"github.com/yuin/goldmark/v2/text"
)

// kindHashtag is the kind of a hashtag node.
var kindHashtag = ast.NewNodeKind("PisatiHashtag") //nolint:gochecknoglobals // goldmark gives out node kinds only through ast.NewNodeKind, once, at start-up; it never changes after

// hashtag is a #tag in a text: the tag as written, without its #, and
// the link to the blog's page of that tag, which the walk sets.
type hashtag struct {
	ast.BaseInline

	written string
	href    string
}

// newHashtag returns a hashtag node for the tag written.
func newHashtag(written string) *hashtag {
	n := &hashtag{written: written}
	n.Init(n)
	return n
}

// Kind returns kindHashtag.
func (*hashtag) Kind() ast.NodeKind { return kindHashtag }

// Dump returns the node with its tag.
func (n *hashtag) Dump(_ []byte) *ast.NodeDump {
	return ast.NewNodeDump(n, map[string]any{"Written": n.written})
}

// hashtagParser reads #tag: a # after the start of a line, white space or
// an opening bracket or quote, then letters, marks, decimal digits and
// underscores, at least one of them a letter, with a zero width
// non-joiner alone between two of them, as Persian writes many words, and
// at most MaxTagRunes characters in all. So a#b, &#35;x, #123 and a #
// inside a URL are not hashtags.
type hashtagParser struct{}

// Trigger implements parser.InlineParser.
func (hashtagParser) Trigger() []byte { return []byte{'#'} }

// Parse implements parser.InlineParser. It returns nil, leaving the
// reader where it was, when the # starts no hashtag.
func (hashtagParser) Parse(_ ast.Node, block text.Reader, _ parser.Context) ast.Node { //nolint:ireturn // goldmark's parser.InlineParser fixes this signature
	if !opensToken(block.PrecedingCharacter()) {
		return nil
	}
	line, _ := block.PeekLine()
	if len(line) < 2 || line[0] != '#' {
		return nil
	}
	end, runes, letter := 1, 0, false
	for end < len(line) {
		r, size := utf8.DecodeRune(line[end:])
		if r == nonJoiner && runes > 0 {
			// The character before it is a tag's, as no two come together.
			if next, _ := utf8.DecodeRune(line[end+size:]); !isTagRune(next) {
				break
			}
		} else if !isTagRune(r) {
			break
		}
		letter = letter || unicode.IsLetter(r)
		runes++
		end += size
	}
	if !letter || runes > MaxTagRunes {
		return nil
	}
	block.Advance(end)
	return newHashtag(string(line[1:end]))
}

// nonJoiner is the zero width non-joiner: it keeps two letters of a word
// from joining, and has no meaning beyond its look.
const nonJoiner = '\u200C'

// isTagRune reports whether r may be part of a tag.
func isTagRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsMark(r) || unicode.Is(unicode.Nd, r) || r == '_'
}

// opensToken reports whether a hashtag or a mention may start after r,
// the character before it: the start of a line, white space, or an
// opening bracket or quote.
func opensToken(r rune) bool {
	switch r {
	case '(', '[', '{', '"', '\'', '“', '‘', '«', '「', '（':
		return true
	}
	return unicode.IsSpace(r)
}

// renderHashtag writes a hashtag node as a link to its tag's page.
func renderHashtag(_ io.Writer, _ []byte, n ast.Node, entering bool, rc renderer.Context) (ast.WalkStatus, error) { //nolint:revive // goldmark's node renderer fixes this signature, entering among it
	h, ok := n.(*hashtag)
	if !ok || !entering {
		return ast.WalkSkipChildren, nil
	}
	// The link is the base path and the percent-encoded key, and the tag
	// letters, marks, digits and underscores: escaping is all either
	// needs.
	_, err := html.ContextHTMLWriter(rc).WriteString(`<a class="hashtag" href="` + stdhtml.EscapeString(h.href) +
		`">#` + stdhtml.EscapeString(h.written) + `</a>`)
	return ast.WalkSkipChildren, err
}

// Tag is a tag a post records: the spelling its first hashtag gave it,
// without the #, and the key two spellings of one tag share.
type Tag struct {
	written string
	key     string
}

// Written returns the tag as its first hashtag spelt it, as in Straße.
func (t Tag) Written() string { return t.written }

// Key returns the tag's key, as TagKey gives it, as in strasse.
func (t Tag) Key() string { return t.key }
