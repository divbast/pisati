// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package importfile_test

import (
	"errors"
	"runtime"
	"strings"
	"testing"

	"github.com/divbast/pisati/internal/importfile"
	"github.com/divbast/pisati/internal/testtier"
)

func TestNotFrontMatter(t *testing.T) {
	unread := []importfile.Note{importfile.FrontMatterUnread{}}
	for _, c := range []struct {
		name, file string
		notes      []importfile.Note
	}{
		{name: "no closing line", file: "---\ntitle: A\n\nText.\n", notes: unread},
		{name: "a list at the top", file: "---\n- a\n- b\n---\nText.\n", notes: unread},
		{name: "a break between paragraphs", file: "---\nOne paragraph.\n\nAnother.\n---\nText.\n", notes: unread},
		{name: "a key twice in two cases", file: "---\ntitle: A\nTitle: B\n---\nText.\n", notes: unread},
		{name: "a merged alias", file: "---\nbase: &b {title: A}\n<<: *b\n---\nText.\n", notes: unread},
		{name: "TOML", file: "+++\ntitle = \"A\"\n+++\nText.\n"},
		{name: "JSON", file: "{\n\"title\": \"A\"\n}\nText.\n"},
		{name: "a dash line later on", file: "Text.\n---\ntitle: A\n---\n"},
	} {
		d, notes, err := importfile.Read("f.md", []byte(c.file), tagsIn(t))
		if err != nil {
			t.Errorf("%s: Read: %v", c.name, err)
			continue
		}
		if d.Text != c.file || d.Title != "" {
			t.Errorf("%s: text, title = %q, %q; want the whole file and no title", c.name, d.Text, d.Title)
		}
		if !notesEqual(notes, c.notes) {
			t.Errorf("%s: notes = %#v; want %#v", c.name, notes, c.notes)
		}
	}
}

func TestEmptyFrontMatter(t *testing.T) {
	d, notes, err := importfile.Read("f.md", []byte("---\n---\nText.\n"), tagsIn(t))
	if err != nil || len(notes) != 0 || d.Text != "Text.\n" {
		t.Errorf("Read = %q, %#v, %v; want the text after the block, no note", d.Text, notes, err)
	}
}

func TestHostileFrontMatter(t *testing.T) {
	testtier.Slow(t)
	const maxAlloc = 8 << 20
	deep := "---\nkey: " + strings.Repeat("[", 10_000) + strings.Repeat("]", 10_000) + "\n---\nText.\n"
	// The block, from the line after the opening one to the closing line,
	// is one key and its value: 65,537 bytes.
	line := "key: " + strings.Repeat("a", importfile.MaxFrontMatter+1-len("key: \n")) + "\n"
	over := "---\n" + line + "---\nText.\n"
	if len(line) != importfile.MaxFrontMatter+1 {
		t.Fatalf("the block holds %d bytes; want %d", len(line), importfile.MaxFrontMatter+1)
	}
	in := tagsIn(t)
	for _, c := range []struct{ name, file string }{
		{name: "an alias bomb", file: string(sample(t, "hostile/alias-bomb.md"))},
		{name: "10,000 levels of nesting", file: deep},
		{name: "a block of 65,537 bytes", file: over},
	} {
		data := []byte(c.file)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		d, notes, err := importfile.Read("f.md", data, in)
		runtime.ReadMemStats(&after)
		if err != nil {
			t.Errorf("%s: Read: %v", c.name, err)
			continue
		}
		if d.Text != c.file || !notesEqual(notes, []importfile.Note{importfile.FrontMatterUnread{}}) {
			t.Errorf("%s: notes = %#v; want the whole file as the text, front matter unread", c.name, notes)
		}
		if n := after.TotalAlloc - before.TotalAlloc; n >= maxAlloc {
			t.Errorf("%s: allocated %d bytes; want under %d", c.name, n, maxAlloc)
		}
	}
}

func TestRefusedValues(t *testing.T) {
	for _, c := range []struct{ file, key string }{
		{file: "---\nfont: comic\n---\nText.\n", key: "font"},
		{file: "---\nkind: note\n---\nText.\n", key: "kind"},
		{file: "---\ndir: up\n---\nText.\n", key: "dir"},
		{file: "---\ndate: tomorrow\n---\nText.\n", key: "date"},
		{file: "---\nDate: 2024-13-01\n---\nText.\n", key: "date"},
		{file: "---\ntitle: [a, b]\n---\nText.\n", key: "title"},
	} {
		_, _, err := importfile.Read("f.md", []byte(c.file), tagsIn(t))
		r, ok := refusedValue(err)
		if !ok || r.Key != c.key {
			t.Errorf("Read(%q) = %v; want a refused value of %q", c.file, err, c.key)
		}
	}
}

// refusedValue returns err as a refused value.
func refusedValue(err error) (*importfile.RefusedError, bool) {
	r, ok := errors.AsType[*importfile.RefusedError](err)
	return r, ok && r.Why == importfile.RefusedValue
}
