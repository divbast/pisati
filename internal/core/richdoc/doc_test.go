// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package richdoc_test

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/richdoc"
)

func TestJSONShape(t *testing.T) {
	t.Parallel()

	doc := richdoc.Doc{Blocks: []richdoc.Block{
		richdoc.Paragraph{Inlines: []richdoc.Inline{
			richdoc.Text{Text: "Hello", Marks: richdoc.Marks{
				Bold: true, Italic: true, Strike: true, Code: true, Linked: true,
				Link: richdoc.Link{Href: "/post", Title: "Post"},
			}},
			richdoc.HardBreak{},
			richdoc.Image{Src: "https://example.com/photo.png", Alt: "Photo", Title: "A photo"},
			richdoc.FootnoteMark{Label: "note"},
			richdoc.Maths{TeX: "x", Display: true},
			richdoc.Hashtag{Text: "garden"},
			richdoc.Mention{Text: "@writer@example.com"},
			richdoc.HTMLInline{Source: "<span>raw</span>"},
		}},
		richdoc.Heading{Level: 2, Inlines: []richdoc.Inline{richdoc.Text{Text: "Heading"}}},
		richdoc.Quote{},
		richdoc.Rule{},
		richdoc.List{Tight: true, Items: []richdoc.Item{{Task: richdoc.Todo}}},
		richdoc.List{Ordered: true, Start: 3, Items: []richdoc.Item{{Task: richdoc.Done}}},
		richdoc.CodeBlock{Info: "go sample", Text: "line"},
		richdoc.Table{Rows: []richdoc.Row{
			{Cells: []richdoc.Cell{{Align: richdoc.AlignLeft}, {Align: richdoc.AlignCenter}}},
			{Cells: []richdoc.Cell{{Align: richdoc.AlignRight}, {Align: richdoc.AlignNone}}},
		}},
		richdoc.FootnoteText{Label: "note"},
		richdoc.MathsBlock{TeX: "y"},
		richdoc.Marker{Kind: richdoc.MarkerMore},
		richdoc.Marker{Kind: richdoc.MarkerNoSignature},
		richdoc.Marker{Kind: richdoc.MarkerEmailSignUp},
		richdoc.HTMLBlock{Source: "<div>raw</div>"},
		richdoc.Kept{Source: "original"},
	}}

	want, err := os.ReadFile("testdata/every.json")
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, doc, true, want)
	if size := doc.Size(); size > len(want) {
		t.Errorf("Size = %d, more than the %d bytes of the JSON", size, len(want))
	}
}

// A link's address is written once for each run of text inside it,
// which is how a short text can ask for a huge document.
func TestSizeCountsALinkOnEveryRun(t *testing.T) {
	t.Parallel()

	const runs, address = 50, 1000
	link := richdoc.Marks{Linked: true, Link: richdoc.Link{Href: strings.Repeat("x", address)}}
	inlines := make([]richdoc.Inline, runs)
	for i := range inlines {
		inlines[i] = richdoc.Text{Text: "a", Marks: link}
		link.Italic = !link.Italic
	}
	doc := withInlines(inlines...)
	encoded, err := doc.JSON(false)
	if err != nil {
		t.Fatal(err)
	}
	if size := doc.Size(); size < runs*address || size > len(encoded) {
		t.Errorf("Size = %d, want from %d to the JSON's %d", size, runs*address, len(encoded))
	}
}

func TestJSONPreservesDrawings(t *testing.T) {
	t.Parallel()

	doc := richdoc.Doc{Blocks: []richdoc.Block{
		richdoc.CodeBlock{HTML: "<pre>line</pre>"},
		richdoc.MathsBlock{HTML: "<math>y</math>"},
		richdoc.Paragraph{Inlines: []richdoc.Inline{richdoc.Maths{HTML: "<math>x</math>"}}},
	}}
	assertJSON(t, doc, true, []byte(`{"version":1,"maths":true,"doc":{"type":"doc","content":[
		{"type":"codeBlock","attrs":{"info":"","html":"<pre>line</pre>"}},
		{"type":"mathsBlock","attrs":{"tex":"","html":"<math>y</math>"}},
		{"type":"paragraph","content":[{"type":"maths","attrs":{"tex":"","display":false,"html":"<math>x</math>"}}]}
	]}}`))
}

func TestEveryAttributeIsWritten(t *testing.T) {
	t.Parallel()

	doc := richdoc.Doc{Blocks: []richdoc.Block{
		richdoc.List{Ordered: true, Items: []richdoc.Item{{}}},
		richdoc.Table{Rows: []richdoc.Row{{Cells: []richdoc.Cell{{}}}}},
		richdoc.Paragraph{Inlines: []richdoc.Inline{richdoc.Maths{}, richdoc.Text{}}},
		richdoc.CodeBlock{},
		richdoc.HTMLBlock{},
		richdoc.Kept{},
		richdoc.Paragraph{Inlines: []richdoc.Inline{richdoc.HTMLInline{}}},
	}}
	assertJSON(t, doc, false, []byte(`{"version":1,"maths":false,"doc":{"type":"doc","content":[
		{"type":"orderedList","attrs":{"start":0,"tight":false},"content":[
			{"type":"listItem","attrs":{"task":""},"content":[{"type":"paragraph"}]}]},
		{"type":"table","content":[{"type":"tableRow","content":[{"type":"tableHeader","attrs":{"align":""}}]}]},
		{"type":"paragraph","content":[{"type":"maths","attrs":{"tex":"","display":false,"html":""}}]},
		{"type":"codeBlock","attrs":{"info":"","html":""}},
		{"type":"htmlBlock"},{"type":"kept"},
		{"type":"paragraph","content":[{"type":"htmlInline"}]}
	]}}`))
	assertJSON(t, richdoc.Doc{}, false, []byte(`{"version":1,"maths":false,"doc":{"type":"doc","content":[{"type":"paragraph"}]}}`))
}

func TestMarkOrder(t *testing.T) {
	t.Parallel()

	marks := richdoc.Marks{Bold: true, Linked: true, Link: richdoc.Link{Href: "/post"}}
	textMarks := marks
	textMarks.Italic, textMarks.Strike, textMarks.Code = true, true, true
	doc := withInlines(richdoc.Text{Text: "text", Marks: textMarks},
		richdoc.Maths{Marks: marks}, richdoc.Image{Marks: marks}, richdoc.HardBreak{Marks: marks})
	assertJSON(t, doc, false, []byte(`{"version":1,"maths":false,"doc":{"type":"doc","content":[
		{"type":"paragraph","content":[
			{"type":"text","text":"text","marks":[{"type":"bold"},{"type":"italic"},{"type":"strike"},
				{"type":"link","attrs":{"href":"/post","title":""}},{"type":"code"}]},
			{"type":"maths","attrs":{"tex":"","display":false,"html":""},
				"marks":[{"type":"bold"},{"type":"link","attrs":{"href":"/post","title":""}}]},
			{"type":"image","attrs":{"src":"","alt":"","title":""},
				"marks":[{"type":"bold"},{"type":"link","attrs":{"href":"/post","title":""}}]},
			{"type":"hardBreak","marks":[{"type":"bold"},{"type":"link","attrs":{"href":"/post","title":""}}]}
		]}
	]}}`))
}

func assertJSON(t *testing.T, doc richdoc.Doc, maths bool, want []byte) {
	t.Helper()

	encoded, err := doc.JSON(maths)
	if err != nil {
		t.Fatal(err)
	}
	if got, expected := decodeJSON(t, encoded), decodeJSON(t, want); !reflect.DeepEqual(got, expected) {
		t.Errorf("JSON = %s, want %s", encoded, want)
	}
}

func decodeJSON(t *testing.T, data []byte) map[string]any {
	t.Helper()

	var value map[string]any
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatal(err)
	}
	return value
}

func withInlines(inlines ...richdoc.Inline) richdoc.Doc {
	return richdoc.Doc{Blocks: []richdoc.Block{richdoc.Paragraph{Inlines: inlines}}}
}

func TestSameIgnoresDrawings(t *testing.T) {
	t.Parallel()

	before := richdoc.Doc{Blocks: []richdoc.Block{
		richdoc.CodeBlock{Info: "go", Text: "line", HTML: "before"},
		richdoc.Quote{Blocks: []richdoc.Block{
			richdoc.MathsBlock{TeX: "y", HTML: "before"},
			richdoc.Paragraph{Inlines: []richdoc.Inline{richdoc.Maths{TeX: "x", HTML: "before"}}},
		}},
	}}
	after := richdoc.Doc{Blocks: []richdoc.Block{
		richdoc.CodeBlock{Info: "go", Text: "line", HTML: "after"},
		richdoc.Quote{Blocks: []richdoc.Block{
			richdoc.MathsBlock{TeX: "y", HTML: "after"},
			richdoc.Paragraph{Inlines: []richdoc.Inline{richdoc.Maths{TeX: "x", HTML: "after"}}},
		}},
	}}
	if !before.Same(after) {
		t.Error("changing only drawings changed the document")
	}
}

func TestSameComparesBlockFields(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name          string
		before, after richdoc.Block
	}{
		{"paragraph inlines", richdoc.Paragraph{}, richdoc.Paragraph{Inlines: []richdoc.Inline{richdoc.Text{Text: "text"}}}},
		{"heading level", richdoc.Heading{}, richdoc.Heading{Level: 2}},
		{"heading inlines", richdoc.Heading{}, richdoc.Heading{Inlines: []richdoc.Inline{richdoc.Text{Text: "text"}}}},
		{"quote blocks", richdoc.Quote{}, richdoc.Quote{Blocks: []richdoc.Block{richdoc.Rule{}}}},
		{"list order", richdoc.List{}, richdoc.List{Ordered: true}},
		{"list start", richdoc.List{}, richdoc.List{Start: 3}},
		{"list tightness", richdoc.List{}, richdoc.List{Tight: true}},
		{"list items", richdoc.List{}, richdoc.List{Items: []richdoc.Item{{}}}},
		{"item task", richdoc.List{Items: []richdoc.Item{{}}}, richdoc.List{Items: []richdoc.Item{{Task: richdoc.Done}}}},
		{"item blocks", richdoc.List{Items: []richdoc.Item{{}}}, richdoc.List{Items: []richdoc.Item{{Blocks: []richdoc.Block{richdoc.Rule{}}}}}},
		{"code info", richdoc.CodeBlock{}, richdoc.CodeBlock{Info: "go"}},
		{"code text", richdoc.CodeBlock{}, richdoc.CodeBlock{Text: "line"}},
		{"table rows", richdoc.Table{}, richdoc.Table{Rows: []richdoc.Row{{}}}},
		{"row cells", richdoc.Table{Rows: []richdoc.Row{{}}}, richdoc.Table{Rows: []richdoc.Row{{Cells: []richdoc.Cell{{}}}}}},
		{"cell alignment", richdoc.Table{Rows: []richdoc.Row{{Cells: []richdoc.Cell{{}}}}}, richdoc.Table{Rows: []richdoc.Row{{Cells: []richdoc.Cell{{Align: richdoc.AlignRight}}}}}},
		{"cell inlines", richdoc.Table{Rows: []richdoc.Row{{Cells: []richdoc.Cell{{}}}}}, richdoc.Table{Rows: []richdoc.Row{{Cells: []richdoc.Cell{{Inlines: []richdoc.Inline{richdoc.Text{Text: "text"}}}}}}}},
		{"footnote label", richdoc.FootnoteText{}, richdoc.FootnoteText{Label: "note"}},
		{"footnote blocks", richdoc.FootnoteText{}, richdoc.FootnoteText{Blocks: []richdoc.Block{richdoc.Rule{}}}},
		{"block maths tex", richdoc.MathsBlock{}, richdoc.MathsBlock{TeX: "x"}},
		{"marker kind", richdoc.Marker{}, richdoc.Marker{Kind: richdoc.MarkerMore}},
		{"block html source", richdoc.HTMLBlock{}, richdoc.HTMLBlock{Source: "<hr>"}},
		{"kept source", richdoc.Kept{}, richdoc.Kept{Source: "original"}},
		{"block type", richdoc.Rule{}, richdoc.Paragraph{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			before := richdoc.Doc{Blocks: []richdoc.Block{tc.before}}
			after := richdoc.Doc{Blocks: []richdoc.Block{tc.after}}
			if before.Same(after) {
				t.Error("changing the field did not change the document")
			}
			if !before.Same(before) {
				t.Error("the document differs from itself")
			}
		})
	}
}

func TestSameComparesInlineFields(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name          string
		before, after richdoc.Inline
	}{
		{"text content", richdoc.Text{}, richdoc.Text{Text: "text"}},
		{"image src", richdoc.Image{}, richdoc.Image{Src: "https://example.com/image.png"}},
		{"image alt", richdoc.Image{}, richdoc.Image{Alt: "image"}},
		{"image title", richdoc.Image{}, richdoc.Image{Title: "title"}},
		{"footnote mark label", richdoc.FootnoteMark{}, richdoc.FootnoteMark{Label: "note"}},
		{"inline maths tex", richdoc.Maths{}, richdoc.Maths{TeX: "x"}},
		{"inline maths display", richdoc.Maths{}, richdoc.Maths{Display: true}},
		{"hashtag content", richdoc.Hashtag{}, richdoc.Hashtag{Text: "hash"}},
		{"mention content", richdoc.Mention{}, richdoc.Mention{Text: "@name@example.com"}},
		{"inline html source", richdoc.HTMLInline{}, richdoc.HTMLInline{Source: "<br>"}},
		{"inline type", richdoc.HardBreak{}, richdoc.Image{}},
		{"Text marks", richdoc.Text{}, richdoc.Text{Marks: richdoc.Marks{Bold: true}}},
		{"HardBreak marks", richdoc.HardBreak{}, richdoc.HardBreak{Marks: richdoc.Marks{Bold: true}}},
		{"Image marks", richdoc.Image{}, richdoc.Image{Marks: richdoc.Marks{Bold: true}}},
		{"FootnoteMark marks", richdoc.FootnoteMark{}, richdoc.FootnoteMark{Marks: richdoc.Marks{Bold: true}}},
		{"Maths marks", richdoc.Maths{}, richdoc.Maths{Marks: richdoc.Marks{Bold: true}}},
		{"Hashtag marks", richdoc.Hashtag{}, richdoc.Hashtag{Marks: richdoc.Marks{Bold: true}}},
		{"Mention marks", richdoc.Mention{}, richdoc.Mention{Marks: richdoc.Marks{Bold: true}}},
		{"HTMLInline marks", richdoc.HTMLInline{}, richdoc.HTMLInline{Marks: richdoc.Marks{Bold: true}}},
		{"italic flag", richdoc.Text{}, richdoc.Text{Marks: richdoc.Marks{Italic: true}}},
		{"strike flag", richdoc.Text{}, richdoc.Text{Marks: richdoc.Marks{Strike: true}}},
		{"linked flag", richdoc.Text{}, richdoc.Text{Marks: richdoc.Marks{Linked: true}}},
		{"code flag", richdoc.Text{}, richdoc.Text{Marks: richdoc.Marks{Code: true}}},
		{"link href", richdoc.Text{}, richdoc.Text{Marks: richdoc.Marks{Link: richdoc.Link{Href: "/"}}}},
		{"link title", richdoc.Text{}, richdoc.Text{Marks: richdoc.Marks{Link: richdoc.Link{Title: "title"}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			before := withInlines(tc.before)
			after := withInlines(tc.after)
			if before.Same(after) {
				t.Error("changing the field did not change the document")
			}
			if !before.Same(before) {
				t.Error("the document differs from itself")
			}
		})
	}
}
