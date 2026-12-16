// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gophersite

import (
	"strings"
	"unicode"
)

// The lengths of a language tag's subtags (BCP 47) that LangCode reads.
const (
	// languageMin and languageMax bound a language subtag's letters.
	languageMin = 2
	languageMax = 3
	// regionLetters is a region subtag's letters, a country's code.
	regionLetters = 2
)

// LangCode returns the language a BCP 47 tag names as a Gopher+ view
// writes it: the language with a capital, and, when the tag names a
// country, an underscore and the country in capitals. So "en-AU" is
// "En_AU", "zh-Hant-TW" is "Zh_TW" and "en" is "En": with no country, it
// writes the language alone rather than guess one. A region that is no
// country, such as 419, is left out the same way. It returns "" for a
// tag that does not start with a language of two or three letters, such
// as "", "und" or "x-private".
func LangCode(tag string) string {
	subtags := strings.FieldsFunc(tag, func(r rune) bool { return r == '-' || r == '_' })
	if len(subtags) == 0 || !letters(subtags[0], languageMin, languageMax) {
		return ""
	}
	lang := strings.ToLower(subtags[0])
	if lang == "und" {
		return ""
	}
	code := strings.ToUpper(lang[:1]) + lang[1:]
	for _, s := range subtags[1:] {
		if len(s) == 1 {
			// A singleton starts an extension or a private use part,
			// after which no region comes.
			break
		}
		if letters(s, regionLetters, regionLetters) {
			return code + "_" + strings.ToUpper(s)
		}
	}
	return code
}

// letters reports whether s is fewest to most ASCII letters.
func letters(s string, fewest, most int) bool {
	if len(s) < fewest || len(s) > most {
		return false
	}
	for i := range len(s) {
		c := s[i] | 0x20
		if c < 'a' || c > 'z' {
			return false
		}
	}
	return true
}

// abstract returns s as an +ABSTRACT block's text: text that is not
// UTF-8 replaced with U+FFFD, each tab a space, every other control
// character but the line breaks left out, and every direction character,
// so that no line can reorder itself; each line without spaces at its
// end, and no blank line at the start or end.
func abstract(s string) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		l = strings.Map(func(r rune) rune {
			switch {
			case r == '\t':
				return ' '
			case unicode.IsControl(r) || isDirection(r):
				return -1
			}
			return r
		}, l)
		lines[i] = strings.TrimRightFunc(l, unicode.IsSpace)
	}
	for len(lines) > 0 && lines[0] == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n")
}
