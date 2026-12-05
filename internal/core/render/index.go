// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render

import "strings"

// TextVersion is the version of what Text gives. It changes whenever
// Text gives another text for the same input, so that a search index of
// texts given by another version is written again.
const TextVersion = 1

// Text returns the plain text of text in font f with maths switched sw,
// for a search index: in reading order, the text of its paragraphs,
// headings, list items, table cells, quotes, code and footnotes, a
// link's text without its address, an image's alt text and a maths
// expression's TeX. It holds no markup, no raw HTML and no <!--more-->.
// Each block is one or more lines, with one line break between lines,
// none empty and none with white space at either end, each run of white
// space in it one space, and no control character or bidi override. In
// the code font the text is its own plain text, cut into lines. It
// returns ErrTextTooLong for a text of more than MaxTextBytes, and
// ErrNoMaths for maths on with no maths parser.
func (r *Renderer) Text(text string, f Font, sw MathsSwitch) (string, error) {
	if len(text) > MaxTextBytes {
		return "", ErrTextTooLong
	}
	p := r.plain
	if sw == MathsOn {
		if r.maths == nil {
			return "", ErrNoMaths
		}
		p = r.maths
	}
	// The code font parses nothing: the text is its own plain text.
	if f == FontCode {
		return lines(text), nil
	}
	source := []byte(text)
	var b strings.Builder
	plainText(p.Parse(source), source, &b, forIndex)
	return lines(b.String()), nil
}

// lines returns s with each of its lines tidied, and the lines left
// empty dropped.
func lines(s string) string {
	var out []string
	for line := range strings.Lines(s) {
		if t := tidy(line); t != "" {
			out = append(out, t)
		}
	}
	return strings.Join(out, "\n")
}
