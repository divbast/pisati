// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package importfile_test

import (
	"testing"

	"github.com/pisati-platform/pisati/internal/importfile"
)

func TestTagsBecomeHashtags(t *testing.T) {
	for _, c := range []struct {
		name, tags, body, text, font string
		leftOut                      []string
	}{
		{name: "a list", tags: "[travel, \"#food\"]", body: "Text.\n", text: "Text.\n\n#travel #food"},
		{name: "one text with commas", tags: "travel, food,drink", body: "Text.", text: "Text.\n\n#travel #food #drink"},
		{name: "held already, in another case", tags: "[travel, food]", body: "A #TRAVEL note.\n", text: "A #TRAVEL note.\n\n#food"},
		{name: "two words", tags: "[\"two words\"]", body: "Text.\n", text: "Text.\n\n#twowords"},
		{name: "repeated", tags: "[food, Food, food]", body: "Text.\n", text: "Text.\n\n#food"},
		{name: "no text", tags: "[food]", body: "", text: "#food"},
		{name: "all held", tags: "[food]", body: "#food\n", text: "#food\n"},
		{name: "the code font", tags: "[a]", body: "Text.\n", text: "Text.\n", leftOut: []string{"a"}, font: "code"},
		{name: "an unclosed fence", tags: "[food]", body: "```go\nx := 1\n", text: "```go\nx := 1\n```\n\n#food"},
		{name: "an unclosed comment", tags: "[food]", body: "<!-- a\n", text: "<!-- a\n", leftOut: []string{"food"}},
		{name: "no hashtag", tags: "[\"c++\", food, \"#\", \"--\"]", body: "Text.\n", text: "Text.\n\n#food", leftOut: []string{"c++", "--"}},
	} {
		file := "---\ntags: " + c.tags + "\nfont: " + c.font + "\n---\n" + c.body
		d, notes, err := importfile.Read("f.md", []byte(file), tagsIn(t))
		if err != nil {
			t.Errorf("%s: Read: %v", c.name, err)
			continue
		}
		if d.Text != c.text {
			t.Errorf("%s: text = %q; want %q", c.name, d.Text, c.text)
		}
		var want []importfile.Note
		if c.leftOut != nil {
			want = []importfile.Note{importfile.TagsLeftOut{Tags: c.leftOut}}
		}
		if !notesEqual(notes, want) {
			t.Errorf("%s: notes = %#v; want %#v", c.name, notes, want)
		}
	}
}
