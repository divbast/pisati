// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render

import (
	"slices"
	"strings"

	"github.com/yuin/goldmark/v2/ast"
	xhtml "golang.org/x/net/html"
)

// spaceScope finds raw HTML whose style shows white space as written.
// The editor document holds a line break inside a paragraph as a space,
// which changes the page inside such an element, so a block with one is
// kept as source. It counts only the outer preserving tag and namesakes
// nested inside it: other descendants inherit the same need.
type spaceScope struct {
	tag   string
	depth int
	found bool
}

func (s *spaceScope) visit(node ast.Node, source []byte) {
	switch n := node.(type) {
	case *ast.RawHTML:
		s.read(n.Value.Str(source))
	case *ast.HTMLBlock:
		s.read(n.Value.Str(source))
	case *ast.Image:
		// A description's tags never become elements on the page.
	default:
		for child := range node.Children() {
			s.visit(child, source)
		}
	}
}

func (s *spaceScope) read(raw string) {
	if s.depth == 0 && !strings.Contains(raw, "=") {
		return
	}
	z := xhtml.NewTokenizer(strings.NewReader(raw))
	for {
		switch z.Next() {
		case xhtml.TextToken, xhtml.CommentToken, xhtml.DoctypeToken:
			continue
		case xhtml.ErrorToken:
			return
		case xhtml.StartTagToken, xhtml.SelfClosingTagToken:
			t := z.Token()
			if s.depth == 0 && preservesSpaces(t) {
				s.found = true
				s.tag = t.Data
				s.depth = 1
			} else if s.depth > 0 && t.Data == s.tag {
				s.depth++
			}
		case xhtml.EndTagToken:
			if s.depth > 0 && z.Token().Data == s.tag {
				s.depth--
			}
		}
	}
}

func preservesSpaces(t xhtml.Token) bool {
	// Void elements have no descendants to style.
	switch t.Data {
	case "br", "col", "hr", "img", "source", "wbr":
		return false
	}
	for _, a := range t.Attr {
		if a.Key == "style" {
			return preservingStyle(a.Val) && slices.Contains(strings.Fields(safeElements+" "+embedElements), t.Data)
		}
	}
	return false
}

// filterStyle excludes semicolons even inside strings. The last accepted
// white-space value wins. Keep this list in step with the rich policy.
func preservingStyle(style string) bool {
	preserve := false
	for decl := range strings.SplitSeq(filterStyle(style), ";") {
		if v, ok := strings.CutPrefix(decl, "white-space:"); ok {
			switch strings.ToLower(strings.TrimSpace(v)) {
			case "pre", "pre-wrap", "pre-line":
				preserve = true
			case "normal", "nowrap", "initial", "inherit":
				preserve = false
			}
		}
	}
	return preserve
}
