// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package importfile_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/importfile"
)

// tagsIn returns the hashtags a text in a font holds, as the import's
// use case reads them, with a real renderer, which finds none in the
// code font.
func tagsIn(tb testing.TB) func(string, render.Font) ([]string, error) {
	tb.Helper()
	r, err := render.New(render.Config{Clock: time.Now})
	if err != nil {
		tb.Fatalf("render.New: %v", err)
	}
	return func(text string, f render.Font) ([]string, error) {
		tags, err := r.Tags(text, f, render.MathsOff)
		if err != nil {
			return nil, err
		}
		out := make([]string, 0, len(tags))
		for _, tag := range tags {
			out = append(out, tag.Written())
		}
		return out, nil
	}
}

// sample reads a file of testdata.
func sample(tb testing.TB, path string) []byte {
	tb.Helper()
	data, err := fs.ReadFile(os.DirFS("testdata"), path)
	if err != nil {
		tb.Fatalf("ReadFile: %v", err)
	}
	return data
}

// atTime returns the instant d's date holds, failing unless it is an At.
func atTime(tb testing.TB, d importfile.Draft) time.Time {
	tb.Helper()
	at, ok := d.Date.(post.At)
	if !ok {
		tb.Fatalf("Date = %#v; want a post.At", d.Date)
	}
	return at.Time()
}

// refusal returns why err refused a file, or 0 for none.
func refusal(err error) importfile.Refusal {
	if r, ok := errors.AsType[*importfile.RefusedError](err); ok {
		return r.Why
	}
	return 0
}

func TestExportFormRoundTrip(t *testing.T) {
	d, notes, err := importfile.Read("every-field.md", sample(t, "pisati/every-field.md"), tagsIn(t))
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if len(notes) != 0 {
		t.Errorf("notes = %#v; want none", notes)
	}
	want := importfile.Draft{
		Kind:      post.KindPage,
		Title:     "Tom & Jerry: a \"quoted\" title \u0085 \u2028",
		Text:      "A body that names #go and #yaml already.\n\nA second paragraph.\n",
		Slug:      "tom-and-jerry",
		SlugGiven: true,
		Lang:      "fa",
		Font:      render.FontMono,
		Dir:       render.DirRTL,
	}
	got := d
	got.Date = nil
	if got != want {
		t.Errorf("Read = %#v; want %#v", got, want)
	}
	if at := atTime(t, d); !at.Equal(time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC)) {
		t.Errorf("date = %v; want 2024-05-06T07:08:09Z", at)
	}
}

func TestOtherToolsSamples(t *testing.T) {
	for _, c := range []struct {
		path, title, slug, tagsLine string
		date                        time.Time
		unused                      []string
	}{
		{
			path: "hugo/my-trip.md", title: "My Trip to Kyoto", slug: "kyoto-trip", tagsLine: "#travel #Japan",
			date: time.Date(2023, 4, 5, 8, 20, 30, 0, time.UTC), unused: []string{"categories", "draft"},
		},
		{
			path: "jekyll/2015-11-10-welcome.md", title: "Welcome to Jekyll!", slug: "2015-11-10-welcome",
			tagsLine: "#jekyll #update", date: time.Date(2015, 11, 10, 20, 4, 5, 0, time.UTC),
			unused: []string{"layout"},
		},
		{
			path: "obsidian/Daily Note.md", title: "Daily note", slug: "daily-note", tagsLine: "#daily #journal",
			date: time.Date(2024, 1, 15, 0, 0, 0, 0, time.UTC), unused: []string{"aliases"},
		},
	} {
		t.Run(c.path, func(t *testing.T) {
			d, notes, err := importfile.Read(filepath.Base(c.path), sample(t, c.path), tagsIn(t))
			if err != nil {
				t.Fatalf("Read: %v", err)
			}
			if d.Title != c.title || d.Slug != c.slug {
				t.Errorf("title, slug = %q, %q; want %q, %q", d.Title, d.Slug, c.title, c.slug)
			}
			if at := atTime(t, d); !at.Equal(c.date) {
				t.Errorf("date = %v; want %v", at, c.date)
			}
			if !strings.HasSuffix(d.Text, "\n\n"+c.tagsLine) {
				t.Errorf("text = %q; want it to end with a blank line and %q", d.Text, c.tagsLine)
			}
			if want := []importfile.Note{importfile.KeysNotUsed{Keys: c.unused}}; !notesEqual(notes, want) {
				t.Errorf("notes = %#v; want %#v", notes, want)
			}
		})
	}
}

// notesEqual reports whether a and b hold the same notes in the same
// order.
func notesEqual(a, b []importfile.Note) bool {
	return slices.EqualFunc(a, b, func(x, y importfile.Note) bool {
		switch x := x.(type) {
		case importfile.KeysNotUsed:
			y, ok := y.(importfile.KeysNotUsed)
			return ok && slices.Equal(x.Keys, y.Keys)
		case importfile.TagsLeftOut:
			y, ok := y.(importfile.TagsLeftOut)
			return ok && slices.Equal(x.Tags, y.Tags)
		case importfile.FrontMatterUnread:
			_, ok := y.(importfile.FrontMatterUnread)
			return ok
		}
		return false
	})
}

func TestFileNames(t *testing.T) {
	text := []byte("Some text.\n")
	for _, c := range []struct {
		name, slug string
		why        importfile.Refusal
	}{
		{name: "../../etc/x.md", slug: "x"},
		{name: `..\..\windows\Notes.MD`, slug: "notes"},
		{name: "CON.md", slug: "con"},
		{name: ".md", slug: ""},
		{name: strings.Repeat("a", 297) + ".md", slug: strings.Repeat("a", post.MaxSlugRunes)},
		{name: "My Trip.Markdown", slug: "my-trip"},
		{name: "recipe.txt", slug: "recipe"},
		{name: "photo.jpg", why: importfile.RefusedEnding},
		{name: "notes.md.exe", why: importfile.RefusedEnding},
		{name: "notes", why: importfile.RefusedEnding},
		{name: "", why: importfile.RefusedEnding},
		{name: "notes.md/", why: importfile.RefusedEnding},
		{name: "about.published.md", why: importfile.RefusedExtraCopy},
		{name: "posts/about.Scheduled.MD", why: importfile.RefusedExtraCopy},
	} {
		d, _, err := importfile.Read(c.name, text, tagsIn(t))
		if got := refusal(err); got != c.why {
			t.Errorf("Read(%q) refused as %v (%v); want %v", c.name, got, err, c.why)
			continue
		}
		if c.why == 0 && d.Slug != c.slug {
			t.Errorf("Read(%q).Slug = %q; want %q", c.name, d.Slug, c.slug)
		}
	}
}

func TestLineEndsAndBOM(t *testing.T) {
	for _, c := range []struct {
		name string
		data []byte
		text string
		why  importfile.Refusal
	}{
		{name: "BOM and CRLF", data: []byte("\uFEFF---\r\ntitle: A\r\n---\r\n\r\nOne\r\nTwo\r\n"), text: "One\nTwo\n"},
		{name: "BOM alone", data: []byte("\uFEFFJust text."), text: "Just text."},
		{name: "a lone CR stays", data: []byte("a\rb"), text: "a\rb"},
		{name: "UTF-16 with a BOM", data: []byte{0xFF, 0xFE, 'h', 0, 'i', 0}, why: importfile.RefusedNotText},
		{name: "UTF-16 big-endian", data: []byte{0xFE, 0xFF, 0, 'h', 0, 'i'}, why: importfile.RefusedNotText},
		{name: "a NUL", data: []byte("a\x00b"), why: importfile.RefusedNotText},
		{name: "not UTF-8", data: []byte("caf\xe9"), why: importfile.RefusedNotText},
		{name: "over the file's cap", data: []byte(strings.Repeat("a", importfile.MaxFile+1)), why: importfile.RefusedTooLarge},
		{name: "text at the cap", data: []byte(strings.Repeat("a", render.MaxTextBytes)), text: strings.Repeat("a", render.MaxTextBytes)},
		{name: "text over the cap", data: []byte(strings.Repeat("a", render.MaxTextBytes+1)), why: importfile.RefusedTooLarge},
		{
			name: "text at the cap after front matter",
			data: []byte("---\ntitle: A\n---\n" + strings.Repeat("a", render.MaxTextBytes)), text: strings.Repeat("a", render.MaxTextBytes),
		},
		{
			name: "text over the cap after front matter",
			data: []byte("---\ntitle: A\n---\n" + strings.Repeat("a", render.MaxTextBytes+1)), why: importfile.RefusedTooLarge,
		},
	} {
		d, _, err := importfile.Read("f.md", c.data, tagsIn(t))
		if got := refusal(err); got != c.why {
			t.Errorf("%s: refused as %v (%v); want %v", c.name, got, err, c.why)
			continue
		}
		if c.why == 0 && d.Text != c.text {
			t.Errorf("%s: text = %q; want %q", c.name, d.Text, c.text)
		}
	}
}
