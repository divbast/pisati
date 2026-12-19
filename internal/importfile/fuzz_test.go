// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package importfile_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/divbast/pisati/internal/core/render"
	"github.com/divbast/pisati/internal/importfile"
)

// checkDraft fails unless a draft Read made holds valid UTF-8 and, but
// for a last line of added hashtags and the blank line before it, at
// most render.MaxTextBytes bytes.
func checkDraft(t *testing.T, d importfile.Draft, notes []importfile.Note, err error) {
	t.Helper()
	if err != nil {
		if refusal(err) == 0 {
			t.Fatalf("Read: %v; want a draft or a refusal", err)
		}
		return
	}
	if !utf8.ValidString(d.Text) {
		t.Errorf("text %q is not UTF-8", d.Text)
	}
	last := d.Text[strings.LastIndexByte(d.Text, '\n')+1:]
	if len(d.Text)-len(last) > render.MaxTextBytes+2 {
		t.Errorf("text holds %d bytes before its last line; want at most %d", len(d.Text)-len(last), render.MaxTextBytes+2)
	}
	if d.Date == nil {
		t.Error("Date is nil; want post.NoDate for none")
	}
	for _, n := range notes {
		if n == nil {
			t.Error("a note is nil")
		}
	}
}

func FuzzRead(f *testing.F) {
	f.Add("a.md", []byte("---\ntitle: A\ndate: 2024-01-02\ntags: [a, b]\n---\n\nText #a.\n"))
	f.Add("b.txt", []byte("\uFEFF---\r\nkind: page\r\n...\r\nText.\r\n"))
	f.Add("c.markdown", []byte("---\nx: &a [1]\ny: *a\n---\n"))
	f.Add("d.md", []byte("---\nk: [[[[[[[[[[[[[[[[[[[[]]]]]]]]]]]]]]]]]]]]\n---\n"))
	in := tagsIn(f)
	f.Fuzz(func(t *testing.T, name string, data []byte) {
		d, notes, err := importfile.Read(name, data, in)
		checkDraft(t, d, notes, err)
	})
}

func FuzzTags(f *testing.F) {
	f.Add("travel, food", "Text.\n")
	f.Add("#two words,c++", "A #travel note.")
	f.Add("\u00DF STRASSE", "")
	in := tagsIn(f)
	f.Fuzz(func(t *testing.T, tags, body string) {
		value, err := json.Marshal(tags)
		if err != nil {
			t.Skip("not text JSON can write")
		}
		file := "---\ntags: " + string(value) + "\n---\n" + body
		d, notes, err := importfile.Read("f.md", []byte(file), in)
		checkDraft(t, d, notes, err)
		// A block YAML cannot parse, such as one holding a character YAML
		// does not allow, is no front matter: the whole file is the text,
		// and no tags are read.
		if err == nil && slices.Contains(notes, importfile.Note(importfile.FrontMatterUnread{})) {
			if want := strings.ReplaceAll(file, "\r\n", "\n"); d.Text != want {
				t.Fatalf("text = %q; want the whole file %q", d.Text, want)
			}
			return
		}
		// The text Read gives for body alone: line ends made LF, and the
		// one blank line after the block dropped.
		read := strings.TrimPrefix(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
		if err != nil || d.Text == read {
			return
		}
		added, ok := strings.CutPrefix(d.Text, strings.TrimRight(read, "\n"))
		if !ok {
			t.Fatalf("text = %q; want the body %q with a line added", d.Text, body)
		}
		for word := range strings.FieldsSeq(strings.TrimLeft(added, "\n")) {
			if !strings.HasPrefix(word, "#") {
				t.Errorf("added word %q is no hashtag", word)
			}
		}
	})
}
