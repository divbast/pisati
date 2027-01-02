// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/core/render"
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

func TestAddTagsIsImportsRule(t *testing.T) {
	got, left, err := render.AddTags("A #travel note.\n", render.FontSerif, []string{"Travel", "#two words", "TwoWords", "#", "c++"}, tagsIn(t))
	if err != nil || got != "A #travel note.\n\n#twowords" || !slices.Equal(left, []string{"c++"}) {
		t.Fatalf("AddTags = %q, %v, %v", got, left, err)
	}
}

// TestAddTagsLeavesOutWhatHasNoRoom: a text with no room for one more
// hashtag keeps its words, and the tag is left out.
func TestAddTagsLeavesOutWhatHasNoRoom(t *testing.T) {
	text := strings.Repeat("a ", render.MaxTextBytes/2-2) + "end"
	got, left, err := render.AddTags(text, render.FontSerif, []string{"travel"}, tagsIn(t))
	if err != nil || got != text || !slices.Equal(left, []string{"travel"}) {
		t.Errorf("AddTags gives %d bytes, left out %v, %v; want the text as it was, and travel left out", len(got), left, err)
	}
}

func TestDropTags(t *testing.T) {
	read := tagsIn(t)
	for _, c := range []struct{ text, want string }{
		{"A #tag note.\n\n#tag #other", "A #tag note.\n\n#other"},
		{"A #tag note.\n\n#tag", "A #tag note."},
		{"#tag", ""},
		{"Text\n#tag", "Text\n#tag"},
		{"Text\n\n#tag prose", "Text\n\n#tag prose"},
		{"Text\n\n#tag #bad!", "Text\n\n#tag #bad!"},
		{"Text\n\n#tag #other\n", "Text\n\n#other"},
		{"Text\n\n#NewYork", "Text"},
	} {
		got, err := render.DropTags(c.text, render.FontSerif, []string{"TAG", "New York"}, read)
		if err != nil || got != c.want {
			t.Errorf("DropTags(%q) = %q, %v; want %q", c.text, got, err, c.want)
		}
	}
}

func TestSplitTags(t *testing.T) {
	read := tagsIn(t)
	base, words, err := render.SplitTags("Prose #tag\n\n#One #Two", render.FontSerif, read)
	if err != nil || base != "Prose #tag" || !slices.Equal(words, []string{"#One", "#Two"}) {
		t.Fatal("wrong trailing hashtags", err)
	}
	for _, text := range []string{"Prose #tag", "Prose\n\n#One #", "Prose\n\n#One #Two!"} {
		base, words, err = render.SplitTags(text, render.FontSerif, read)
		if err != nil || base != text || len(words) != 0 {
			t.Fatal("changed prose", err)
		}
	}
}
