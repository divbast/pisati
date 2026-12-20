// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render

import (
	"strings"
	"unicode"
)

// AddTags appends the missing hashtags on a final line in their given order.
// It returns the cleaned words that the font cannot render as one hashtag.
func AddTags(text string, font Font, words []string, tagsIn func(string, Font) ([]string, error)) (_ string, leftOut []string, _ error) {
	var tags []string
	for _, w := range words {
		tag := strings.Map(dropSpace, strings.TrimPrefix(w, "#"))
		if tag == "" {
			continue
		}
		got, err := tagsIn("#"+tag, font)
		if err != nil {
			return "", nil, err
		}
		if len(got) != 1 || TagKey(got[0]) != TagKey(tag) {
			leftOut = append(leftOut, tag)
			continue
		}
		tags = append(tags, tag)
	}
	if len(tags) == 0 {
		return text, leftOut, nil
	}
	held, err := tagsIn(text, font)
	if err != nil {
		return "", nil, err
	}
	keys := make(map[string]bool, len(held)+len(tags))
	for _, h := range held {
		keys[TagKey(h)] = true
	}
	var line []string
	for _, tag := range tags {
		if k := TagKey(tag); !keys[k] {
			keys[k] = true
			line = append(line, "#"+tag)
		}
	}
	if len(line) == 0 {
		return text, leftOut, nil
	}
	if base := strings.TrimRight(text, "\n"); base != "" {
		return base + "\n\n" + strings.Join(line, " "), leftOut, nil
	}
	return strings.Join(line, " "), leftOut, nil
}

// dropSpace drops white space from a tag.
func dropSpace(r rune) rune {
	if unicode.IsSpace(r) {
		return -1
	}
	return r
}

// SplitTags separates a final line in AddTags' format from the prose.
// It returns every hashtag on the line, including its #, even when the
// post's index is full. Without such a line it returns text unchanged.
func SplitTags(text string, font Font, tagsIn func(string, Font) ([]string, error)) (string, []string, error) {
	base, line := "", text
	if i := strings.LastIndex(text, "\n\n"); i >= 0 {
		base, line = text[:i], text[i+2:]
	}
	words := strings.Split(line, " ")
	for _, word := range words {
		name, ok := strings.CutPrefix(word, "#")
		if !ok || name == "" {
			return text, nil, nil
		}
		got, err := tagsIn(word, font)
		if err != nil {
			return "", nil, err
		}
		if len(got) != 1 || got[0] != name {
			return text, nil, nil
		}
	}
	return base, words, nil
}

// DropTags removes matching hashtags from the final line in AddTags' format.
func DropTags(text string, font Font, tags []string, tagsIn func(string, Font) ([]string, error)) (string, error) {
	base, words, err := SplitTags(text, font, tagsIn)
	if err != nil {
		return "", err
	}
	remove := make(map[string]bool, len(tags))
	for _, tag := range tags {
		remove[TagKey(tag)] = true
	}
	kept := make([]string, 0, len(words))
	for _, word := range words {
		name := strings.TrimPrefix(word, "#")
		if !remove[TagKey(name)] {
			kept = append(kept, word)
		}
	}
	if len(kept) == len(words) {
		return text, nil
	}
	if len(kept) == 0 {
		return base, nil
	}
	return strings.TrimSuffix(text, strings.Join(words, " ")) + strings.Join(kept, " "), nil
}
