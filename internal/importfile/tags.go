// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package importfile

import (
	"strings"
	"unicode"

	"go.yaml.in/yaml/v4"

	"github.com/divbast/pisati/internal/core/render"
)

// addTags returns text with the tags n names that it does not hold yet
// added, in order and each once, as one last line of hashtags after a
// blank line, and the tags that are no hashtag. n is a list of text, or
// one text split at commas and white space; each tag loses a leading #
// and its white space. A tag that tagsIn does not give back as one
// hashtag in font, the same by its key, is left out, as every tag is in a
// font that has no hashtags. ok is false for an n that is neither.
func addTags(text string, font render.Font, n *yaml.Node, tagsIn func(string, render.Font) ([]string, error)) (_ string, leftOut []string, ok bool, _ error) {
	words, ok := tagWords(n)
	if !ok {
		return text, nil, false, nil
	}
	var tags []string
	for _, w := range words {
		tag := strings.Map(dropSpace, strings.TrimPrefix(w, "#"))
		if tag == "" {
			continue
		}
		got, err := tagsIn("#"+tag, font)
		if err != nil {
			return "", nil, false, err
		}
		if len(got) != 1 || render.TagKey(got[0]) != render.TagKey(tag) {
			leftOut = append(leftOut, tag)
			continue
		}
		tags = append(tags, tag)
	}
	if len(tags) == 0 {
		return text, leftOut, true, nil
	}
	held, err := tagsIn(text, font)
	if err != nil {
		return "", nil, false, err
	}
	keys := make(map[string]bool, len(held)+len(tags))
	for _, h := range held {
		keys[render.TagKey(h)] = true
	}
	var line []string
	for _, tag := range tags {
		if k := render.TagKey(tag); !keys[k] {
			keys[k] = true
			line = append(line, "#"+tag)
		}
	}
	if len(line) == 0 {
		return text, leftOut, true, nil
	}
	if base := strings.TrimRight(text, "\n"); base != "" {
		return base + "\n\n" + strings.Join(line, " "), leftOut, true, nil
	}
	return strings.Join(line, " "), leftOut, true, nil
}

// tagWords returns the tags n names before they are cleaned, and false
// for an n that is neither a list of text nor one text.
func tagWords(n *yaml.Node) ([]string, bool) {
	if s, ok := scalarText(n); ok {
		return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || unicode.IsSpace(r) }), true
	}
	if n.Kind != yaml.SequenceNode {
		return nil, false
	}
	words := make([]string, 0, len(n.Content))
	for _, c := range n.Content {
		s, ok := scalarText(c)
		if !ok {
			return nil, false
		}
		words = append(words, s)
	}
	return words, true
}

// dropSpace drops white space from a tag.
func dropSpace(r rune) rune {
	if unicode.IsSpace(r) {
		return -1
	}
	return r
}
