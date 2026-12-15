// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mail

import (
	"strings"
	"unicode"

	"golang.org/x/net/html"
)

// ExcerptWords is how many words an excerpt reaches, when the post sets
// none of its own.
const ExcerptWords = 150

// wordBreakers are the elements whose start and end part words, though
// no space stands there in the HTML, separated by spaces.
const wordBreakers = "address blockquote br dd div dl dt figcaption figure h1 h2 h3 h4 h5 h6 hr li ol p pre table td th tr ul"

// Excerpt returns the part of a post a newsletter of excerpts sends.
// Both inputs are in mail form, as Content gives it: mailHTML, the whole
// post, and stored, the post's own excerpt, the text before its
// <!--more-->, or "" for a post without one. A stored excerpt that is not
// blank is the excerpt, as it is. Otherwise the excerpt is mailHTML's
// first top-level nodes, each written again as x/net/html writes it,
// until the words of those taken reach words, cut after the node that
// reaches it, and always at least the first that is not blank. A word is
// one that strings.Fields gives, with each character of the Han,
// Hiragana, Katakana or Hangul script a word of its own. It returns
// ErrTooDeep for HTML nested deeper than the parser allows, which
// Content never gives.
func Excerpt(mailHTML string, stored string, words int) (string, error) {
	if strings.TrimSpace(stored) != "" {
		return stored, nil
	}
	nodes, err := parse(mailHTML)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	count, seen := 0, false
	for _, n := range nodes {
		if seen && count >= words {
			break
		}
		if err := html.Render(&b, n); err != nil {
			return "", err
		}
		var text strings.Builder
		textOf(n, &text)
		count += countWords(text.String())
		if n.Type != html.TextNode || strings.TrimSpace(n.Data) != "" {
			seen = true
		}
	}
	return b.String(), nil
}

// textOf writes the text n holds to b, with a space at the start and the
// end of each element wordBreakers names.
func textOf(n *html.Node, b *strings.Builder) {
	if n.Type == html.TextNode {
		b.WriteString(n.Data)
		return
	}
	breaks := n.Type == html.ElementNode && named(wordBreakers, n.Data)
	if breaks {
		b.WriteByte(' ')
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		textOf(c, b)
	}
	if breaks {
		b.WriteByte(' ')
	}
}

// countWords counts the words in s: in each field strings.Fields gives,
// each CJK character is a word, and so is each run of other characters
// between them. A mark belongs to the character before it.
func countWords(s string) int {
	n := 0
	for field := range strings.FieldsSeq(s) {
		run := false
		for _, r := range field {
			switch {
			case unicode.Is(unicode.M, r):
			case unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul):
				n++
				run = false
			case !run:
				n++
				run = true
			}
		}
	}
	return n
}
