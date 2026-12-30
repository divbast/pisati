// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/divbast/pisati/internal/core/render"
	"github.com/divbast/pisati/internal/core/richdoc"
)

func docJSON(t *testing.T, r *render.Renderer, text string, sw render.MathsSwitch) string {
	t.Helper()
	doc, err := r.Document(render.DocumentInput{Text: text, Maths: sw}, nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := doc.JSON(sw == render.MathsOn)
	if err != nil {
		t.Fatal(err)
	}
	var envelope struct {
		Doc struct {
			Content json.RawMessage `json:"content"`
		} `json:"doc"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		t.Fatal(err)
	}
	return string(envelope.Doc.Content)
}

func TestDocumentBlocks(t *testing.T) {
	r := newRenderer(t)
	const (
		off     = render.MathsOff
		on      = render.MathsOn
		empty   = `{"type":"paragraph"}`
		heading = `{"type":"heading","attrs":{"level":1},"content":[{"type":"text","text":"a"}]}`
		maths   = `{"type":"mathsBlock","attrs":{"html":"","tex":"x"}}`
		ref     = `[x]: https://e.example "t"`
		fence   = "```math\nx\n```"
		quote   = "  > a\r\n>\r\n> [x]: u  "
	)
	withText := func(kind, text string) string {
		data, err := json.Marshal(text)
		if err != nil {
			t.Fatal(err)
		}
		return `{"type":"` + kind + `","content":[{"type":"text","text":` + string(data) + `}]}`
	}
	para := func(text string) string { return withText("paragraph", text) }
	kept := func(text string) string { return withText("kept", text) }
	item := func(task, block string) string {
		return `{"type":"listItem","attrs":{"task":"` + task + `"},"content":[` + block + `]}`
	}
	bullets := func(items ...string) string {
		return `{"type":"bulletList","attrs":{"tight":true},"content":[` + strings.Join(items, ",") + `]}`
	}
	const code = `{"type":"codeBlock","attrs":{"info":"","html":""},"content":[{"type":"text","text":"x"}]}`
	footnote := `{"type":"footnoteText","attrs":{"label":"1"},"content":[` + para("text") + `]}`
	pair := item("", para("a")) + "," + item("", para("b"))
	for _, tc := range []struct {
		text string
		sw   render.MathsSwitch
		want string
	}{
		{"# a", off, heading},
		{"a\n=", off, heading},
		{"- a\n- b", off, bullets(pair)},
		{"- a\n\n- b", off, `{"type":"bulletList","attrs":{"tight":false},"content":[` + pair + `]}`},
		{"3. a", off, `{"type":"orderedList","attrs":{"start":3,"tight":true},"content":[` + item("", para("a")) + `]}`},
		{"- [ ] a\n- [x] b\n- c", off, bullets(item("todo", para("a")), item("done", para("b")), item("", para("c")))},
		{"1. [x] a", off, `{"type":"orderedList","attrs":{"start":1,"tight":true},"content":[` + item("done", para("a")) + `]}`},
		{"- ```\n  x\n  ```", off, bullets(item("", code))},
		{"> - a\n> - b", off, `{"type":"blockquote","content":[` + bullets(pair) + `]}`},
		{"```go run=1\nx\n```", off, `{"type":"codeBlock","attrs":{"info":"go run=1","html":""},"content":[{"type":"text","text":"x"}]}`},
		{"    x", off, code},
		{"```\r\nx\r\n```", off, code},
		{"```\nx\n\n```", off, `{"type":"codeBlock","attrs":{"info":"","html":""},"content":[{"type":"text","text":"x\n"}]}`},
		{"```\n```", off, `{"type":"codeBlock","attrs":{"info":"","html":""}}`},
		{"---", off, `{"type":"horizontalRule"}`},
		{"a|b\n:-|-:\nc|d", off, `{"type":"table","content":[{"type":"tableRow","content":[` +
			`{"type":"tableHeader","attrs":{"align":"left"},"content":[{"type":"text","text":"a"}]},` +
			`{"type":"tableHeader","attrs":{"align":"right"},"content":[{"type":"text","text":"b"}]}]},` +
			`{"type":"tableRow","content":[{"type":"tableCell","attrs":{"align":"left"},"content":[{"type":"text","text":"c"}]},` +
			`{"type":"tableCell","attrs":{"align":"right"},"content":[{"type":"text","text":"d"}]}]}]}`},
		{"[^1]: text", off, footnote},
		{"[^1]: text\n\nsee[^1]", off, footnote + "," + kept("see[^1]")},
		{"<!--more-->", off, `{"type":"marker","attrs":{"kind":"more"}}`},
		{"<!--nosig-->", off, `{"type":"marker","attrs":{"kind":"nosig"}}`},
		{"<!--emailsub-->", off, `{"type":"marker","attrs":{"kind":"emailsub"}}`},
		{"> <!--more-->", off, `{"type":"blockquote","content":[` + withText("htmlBlock", "<!--more-->") + `]}`},
		{"<div>x</div>\r\n", off, withText("htmlBlock", "<div>x</div>")},
		{ref, off, kept(ref)},
		{ref + "\r\n  [y]: v\r\na", off, kept(ref) + "," + kept("  [y]: v") + "," + para("a")},
		{"  <div>\r\n  x\r\n</div>\r\n", off, withText("htmlBlock", "  <div>\r\n  x\r\n</div>")},
		{"a|b\n:-:|-", off, `{"type":"table","content":[{"type":"tableRow","content":[` +
			`{"type":"tableHeader","attrs":{"align":"center"},"content":[{"type":"text","text":"a"}]},` +
			`{"type":"tableHeader","attrs":{"align":""},"content":[{"type":"text","text":"b"}]}]}]}`},
		{ref + "\n\n" + fence, on, kept(ref) + "," + maths},
		{"> a\n>\n> [x]: u", off, kept("> a\n>\n> [x]: u")},
		{"a\n\n" + quote + "\r\n \t\r\n# a", off, para("a") + "," + kept(quote) + "," + heading},
		{"a\\\nb\n===", off, kept("a\\\nb\n===")},
		{fence, on, maths},
		{fence, off, `{"type":"codeBlock","attrs":{"info":"math","html":""},"content":[{"type":"text","text":"x"}]}`},
		{"", off, empty},
		{">", off, `{"type":"blockquote","content":[` + empty + `]}`},
		{"-", off, bullets(item("", empty))},
		{"plain words", off, para("plain words")},
		{"one\ntwo", off, para("one two")},
		{"a *b*", off, kept("a *b*")},
		{"- [x]: u", off, kept("- [x]: u")},
		{"a\n*b*|c\n:-:|-", off, para("a") + "," + kept("*b*|c\n:-:|-")},
	} {
		t.Run(tc.text, func(t *testing.T) {
			if got, want := docJSON(t, r, tc.text, tc.sw), "["+tc.want+"]"; got != want {
				t.Fatalf("got %s, want %s", got, want)
			}
		})
	}
}

func TestDocumentRefuses(t *testing.T) {
	r, err := render.New(render.Config{Clock: time.Now})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		in   render.DocumentInput
		want error
	}{
		{render.DocumentInput{Font: render.FontCode}, render.ErrNoDocument},
		{render.DocumentInput{Text: strings.Repeat("x", render.MaxTextBytes+1)}, render.ErrTextTooLong},
		{render.DocumentInput{Maths: render.MathsOn}, render.ErrNoMaths},
		{render.DocumentInput{Text: strings.Repeat(">", 513)}, render.ErrTooDeep},
		{render.DocumentInput{Text: strings.Repeat("*", 1026) + "x" + strings.Repeat("*", 1026)}, render.ErrTooDeep},
	} {
		if _, err := r.Document(tc.in, nil); !errors.Is(err, tc.want) {
			t.Errorf("got %v, want %v", err, tc.want)
		}
	}
	if _, err := r.Document(render.DocumentInput{Text: strings.Repeat(">", 512)}, nil); err != nil {
		t.Fatal(err)
	}
}

func TestDocumentUnknownBoundaries(t *testing.T) {
	r := newRenderer(t)
	const source = "before\r\n\r\n  middle\r\n\r\nafter  \r\n"
	for _, tc := range []struct {
		input string
		pos   int
	}{
		{source, -1},
		{"[x]: u\n\nmiddle\n\nafter\n", -1},
		{source, 0},
		{source, strings.Index(source, "\r\nafter")},
		{source, strings.Index(source, "after")},
		{source, len(source) + 1},
	} {
		doc, err := render.ReplacedBlockForTest(r, tc.input, tc.pos)
		if err != nil {
			t.Fatal(err)
		}
		want := richdoc.Doc{Blocks: []richdoc.Block{richdoc.Kept{Source: tc.input}}}
		if !doc.Same(want) {
			t.Errorf("position %d in %q gave %#v, want the entire input kept once", tc.pos, tc.input, doc)
		}
	}
}
