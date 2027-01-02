// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package search_test

import (
	"html/template"
	"slices"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/search"
)

func plain(s string) search.Segment   { return search.Segment{Text: s} }
func matched(s string) search.Segment { return search.Segment{Text: s, Marked: search.Matched} }

func TestSegments(t *testing.T) {
	const o, c = search.MarkOpen, search.MarkClose
	for _, tc := range []struct {
		name, snippet string
		want          []search.Segment
	}{
		{"nothing", "", nil},
		{"no marks", "plain", []search.Segment{plain("plain")}},
		{"one match", "a " + o + "b" + c + " c", []search.Segment{plain("a "), matched("b"), plain(" c")}},
		{"all matched", o + "a" + c, []search.Segment{matched("a")}},
		{"two matches", o + "a" + c + " " + o + "b" + c, []search.Segment{matched("a"), plain(" "), matched("b")}},
		{"neighbouring matches", o + "a" + c + o + "b" + c, []search.Segment{matched("ab")}},
		{"nested", o + "a" + o + "b" + c + "c" + c, []search.Segment{matched("ab"), plain("c")}},
		{"open alone", "a" + o + "b", []search.Segment{plain("ab")}},
		{"close alone", "a" + c + "b", []search.Segment{plain("ab")}},
		{"reversed", c + "a" + o + "b", []search.Segment{plain("ab")}},
		{"reversed then paired", c + "a" + o + "b" + c, []search.Segment{plain("a"), matched("b")}},
		{"empty pair", "a" + o + c + "b", []search.Segment{plain("ab")}},
		{"opens then one close", o + o + "a" + c, []search.Segment{matched("a")}},
		{"marks only", o + c + c + o, nil},
		{"Japanese", "東" + o + "京都" + c, []search.Segment{plain("東"), matched("京都")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := search.Segments(tc.snippet); !slices.Equal(got, tc.want) {
				t.Errorf("Segments(%q) = %q, want %q", tc.snippet, got, tc.want)
			}
		})
	}
}

// snippetPage writes segments as the search page does: each part's text
// escaped, the matched ones in <mark>.
var snippetPage = template.Must(template.New("snippet").Parse(
	`<p>{{range .}}{{if .Marked}}<mark>{{.Text}}</mark>{{else}}{{.Text}}{{end}}{{end}}</p>`))

func TestSegmentsNeverPassMarkup(t *testing.T) {
	const o, c = search.MarkOpen, search.MarkClose
	for _, snippet := range []string{
		"<script>" + o + "x" + c + "</script>",
		o + "<script>alert(1)</script>" + c,
		"<scr" + o + "ipt" + c + ">",
		`<img src=x onerror="` + o + "y" + c + `">`,
		o + "<" + c + "script>",
	} {
		segments := search.Segments(snippet)
		var b strings.Builder
		if err := snippetPage.Execute(&b, segments); err != nil {
			t.Fatalf("writing %q: %v", segments, err)
		}
		page := b.String()
		if !strings.Contains(page, "&lt;") {
			t.Errorf("Segments(%q) is written as %q, which lost its text", snippet, page)
		}
		if strings.Contains(page, "<script") || strings.Contains(page, "<scr<") || strings.Contains(page, "<img") {
			t.Errorf("Segments(%q) is written as %q, which holds markup", snippet, page)
		}
		for _, s := range segments {
			if strings.ContainsAny(s.Text, o+c) {
				t.Errorf("Segments(%q) gives %q, which holds a mark", snippet, s.Text)
			}
		}
	}
}
