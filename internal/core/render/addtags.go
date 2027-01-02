// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// AddTags appends the hashtags of words that text does not hold anywhere,
// as AddLineTags does. It returns the cleaned words that the font cannot
// render as one hashtag.
func AddTags(text string, font Font, words []string, tagsIn func(string, Font) ([]string, error)) (_ string, leftOut []string, _ error) {
	held, err := tagsIn(text, font)
	if err != nil {
		return "", nil, err
	}
	keys := make(map[string]bool, len(held))
	for _, h := range held {
		keys[TagKey(h)] = true
	}
	missing := make([]string, 0, len(words))
	for _, w := range words {
		if !keys[TagKey(bareTag(w))] {
			missing = append(missing, w)
		}
	}
	return AddLineTags(text, font, missing, tagsIn)
}

// AddLineTags appends the hashtags of words, in their given order and each
// once, to the text's final line when that holds hashtags alone, as
// SplitTags finds it, and otherwise on a final line of their own. One the
// line has already is not added again; one in the prose alone is. A code
// fence the text never closes is closed first, which changes nothing of
// the page, as the line would be code inside it. It returns the cleaned
// words that the font cannot render as one hashtag, or that the text has
// no place for, as one that ends inside an HTML comment has none.
func AddLineTags(text string, font Font, words []string, tagsIn func(string, Font) ([]string, error)) (_ string, leftOut []string, _ error) {
	_, own, err := SplitTags(text, font, tagsIn)
	if err != nil {
		return "", nil, err
	}
	keys := make(map[string]bool, len(own)+len(words))
	for _, tag := range own {
		keys[TagKey(bareTag(tag))] = true
	}
	var line []string
	for _, w := range words {
		tag := bareTag(w)
		if tag == "" {
			continue
		}
		got, err := tagsIn("#"+tag, font)
		if err != nil {
			return "", nil, err
		}
		key := TagKey(tag)
		if len(got) != 1 || TagKey(got[0]) != key {
			leftOut = append(leftOut, tag)
			continue
		}
		if !keys[key] {
			keys[key] = true
			line = append(line, "#"+tag)
		}
	}
	if len(line) == 0 {
		return text, leftOut, nil
	}
	place, ok, err := tagPlace(text, own, font, tagsIn)
	if err != nil {
		return "", nil, err
	}
	if !ok {
		for _, tag := range line {
			leftOut = append(leftOut, bareTag(tag))
		}
		return text, leftOut, nil
	}
	return place + strings.Join(line, " "), leftOut, nil
}

// tagPlace returns text with what joins it to more hashtags, so that one
// written after it is read as one: a space, when own, the hashtags of
// text's final line, holds any; else a blank line; or either after the
// fence that closes the text's open code. It reads a hashtag that text
// does not hold at each place, and returns false when none reads it, or
// the text would be too long with it. A text that holds MaxTags has no
// room for one more to be read, so its place is not checked.
func tagPlace(text string, own []string, font Font, tagsIn func(string, Font) ([]string, error)) (string, bool, error) {
	base := strings.TrimRight(text, "\n")
	before := base + "\n\n"
	switch {
	case len(own) > 0:
		before = strings.TrimRightFunc(text, unicode.IsSpace) + " "
	case base == "":
		return "", true, nil
	}
	held, err := tagsIn(text, font)
	if err != nil || len(held) >= MaxTags {
		return before, true, err
	}
	var probe string
	is := func(tag string) bool { return TagKey(tag) == probe }
	for n := 0; probe == "" || slices.ContainsFunc(held, is); n++ {
		probe = "probe" + strconv.Itoa(n)
	}
	for _, place := range []string{before, closeFence(base, "`"), closeFence(base, "~")} {
		got, err := tagsIn(place+"#"+probe, font)
		if errors.Is(err, ErrTextTooLong) {
			return "", false, nil
		}
		if err != nil || slices.ContainsFunc(got, is) {
			return place, true, err
		}
	}
	return "", false, nil
}

// closeFence returns text, a closing fence of char on a line of its own,
// as long as the longest run of char that starts a line of text, and a
// blank line.
func closeFence(text, char string) string {
	longest := 3
	for line := range strings.Lines(text) {
		line = strings.TrimLeft(line, " ")
		longest = max(longest, len(line)-len(strings.TrimLeft(line, char)))
	}
	return text + "\n" + strings.Repeat(char, longest) + "\n\n"
}

// bareTag returns the tag a program names as word: without its #, and
// without white space, which no hashtag holds.
func bareTag(word string) string {
	return strings.Map(dropSpace, strings.TrimPrefix(word, "#"))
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
// post's index is full. White space after the line does not hide it.
// Without such a line it returns text unchanged.
func SplitTags(text string, font Font, tagsIn func(string, Font) ([]string, error)) (string, []string, error) {
	base, line := "", strings.TrimRightFunc(text, unicode.IsSpace)
	if i := strings.LastIndex(line, "\n\n"); i >= 0 {
		base, line = line[:i], line[i+2:]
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
		remove[TagKey(bareTag(tag))] = true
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
	line := strings.Join(words, " ")
	return text[:strings.LastIndex(text, line)] + strings.Join(kept, " "), nil
}
