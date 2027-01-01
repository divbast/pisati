// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/core/richdoc"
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
		{"[^1]: text\n\nsee[^1]", off, footnote + `,{"type":"paragraph","content":[{"type":"text","text":"see"},{"type":"footnoteMark","attrs":{"label":"1"}}]}`},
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
		{"a *b*", off, `{"type":"paragraph","content":[{"type":"text","text":"a "},{"type":"text","marks":[{"type":"italic"}],"text":"b"}]}`},
		{"- [x]: u", off, kept("- [x]: u")},
		{"a\n*b*|c\n:-:|-", off, para("a") + "," + `{"type":"table","content":[{"type":"tableRow","content":[` +
			`{"type":"tableHeader","attrs":{"align":"center"},"content":[{"type":"text","marks":[{"type":"italic"}],"text":"b"}]},` +
			`{"type":"tableHeader","attrs":{"align":""},"content":[{"type":"text","text":"c"}]}]}]}`},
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

func checkDocument(t *testing.T, r *render.Renderer, source string, sw render.MathsSwitch, blocks ...richdoc.Block) {
	t.Helper()
	doc, err := r.Document(render.DocumentInput{Text: source, Maths: sw}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !doc.Same(richdoc.Doc{Blocks: blocks}) {
		t.Errorf("%q gave %#v, want %#v", source, doc.Blocks, blocks)
	}
}

func TestDocumentInlines(t *testing.T) {
	r := newRenderer(t)
	const off, on = render.MathsOff, render.MathsOn
	const img = "https://e.example/i.png"
	bold := richdoc.Marks{Bold: true}
	italic := richdoc.Marks{Italic: true}
	strike := richdoc.Marks{Strike: true}
	code := richdoc.Marks{Code: true}
	link := func(href string) richdoc.Marks { return richdoc.Marks{Linked: true, Link: richdoc.Link{Href: href}} }
	u := link("u")
	titled := u
	titled.Link.Title = "t"
	text := func(s string) richdoc.Text { return richdoc.Text{Text: s} }
	marked := func(s string, m richdoc.Marks) richdoc.Text { return richdoc.Text{Text: s, Marks: m} }
	p := func(xs ...richdoc.Inline) richdoc.Paragraph { return richdoc.Paragraph{Inlines: xs} }
	space := text(" ")
	br := richdoc.HardBreak{}
	note := p(text("a"), richdoc.FootnoteMark{Label: "1"})
	const quoted = "> [^1]: t\n>\n> [x]: u"
	for _, tc := range []struct {
		source string
		sw     render.MathsSwitch
		want   richdoc.Paragraph
	}{
		{"**a** *b* ~~c~~ ~d~ `e`", off, p(marked("a", bold), space, marked("b", italic), space, marked("c", strike), space, marked("d", strike), space, marked("e", code))},
		{"**a `b`**", off, p(marked("a ", bold), marked("b", richdoc.Marks{Bold: true, Code: true}))},
		{"`&copy; \\*`", off, p(marked(`&copy; \*`, code))},
		{`[a](u "t")`, off, p(marked("a", titled))},
		{"<https://e.example>", off, p(marked("https://e.example", link("https://e.example")))},
		{"https://e.example", off, p(marked("https://e.example", link("https://e.example")))},
		{"www.e.example", off, p(marked("www.e.example", link("http://www.e.example")))},
		{"a@e.example", off, p(marked("a@e.example", link("mailto:a@e.example")))},
		{"[$x$](u)", on, p(richdoc.Maths{TeX: "x", Marks: u})},
		{"[![a](" + img + ")](u)", off, p(richdoc.Image{Src: img, Alt: "a", Marks: u})},
		{"**a\\\nb**", off, p(marked("a", bold), richdoc.HardBreak{Marks: bold}, marked("b", bold))},
		{"**a #tag**", off, p(marked("a ", bold), richdoc.Hashtag{Text: "tag", Marks: bold})},
		{"**#tag**", off, p(marked("#tag", bold))},
		{"a  \nb", off, p(text("a"), br, text("b"))},
		{"a\\\nb", off, p(text("a"), br, text("b"))},
		{`&copy; \* &#35;`, off, p(text("© * #"))},
		{`"a" 'b' -- --- ... << >>`, off, p(text(`"a" 'b' -- --- ... << >>`))},
		{"&mdash;", off, p(text("—"))},
		{"#tag", off, p(richdoc.Hashtag{Text: "tag"})},
		{"[#tag](u)", off, p(marked("#tag", u))},
		{"@a@e.example", off, p(richdoc.Mention{Text: "@a@e.example"})},
		{"[@a@e.example](u)", off, p(marked("@a@e.example", u))},
		{"a[^1]", off, p(text("a[^1]"))},
		{"&#9;a", off, p(text("a"))},
		{"a **&#9;**", off, p(text("a"))},
		{"**&#32;** a", off, p(text("a"))},
		{"[&#9;a&#10;b&#9;](u)", off, p(marked("\ta b\t", u))},
		{"a <b\n title='x'>", off, p(text("a "), richdoc.HTMLInline{Source: "<b\ntitle='x'>"})},
		{"a&#10;&#10;b", off, p(text("a b"))},
		{"a&#9;  \n&#9;b&#32;", off, p(text("a"), br, text("b"))},
		{"a  \n&#9;", off, p(text("a"))},
		{"&nbsp;a", off, p(text("\u00a0a"))},
		{"[ a ](u)", off, p(marked(" a ", u))},
		{"` a`", off, p(marked(" a", code))},
		{"$x$ $$x$$", on, p(richdoc.Maths{TeX: "x"}, space, richdoc.Maths{TeX: "x", Display: true})},
		{"$x$ $$x$$", off, p(text("$x$ $$x$$"))},
		{"a <b>c</b>", off, p(text("a "), richdoc.HTMLInline{Source: "<b>"}, text("c"), richdoc.HTMLInline{Source: "</b>"})},
		{"x <!--nosig--> y", off, p(text("x "), richdoc.HTMLInline{Source: "<!--nosig-->"}, text(" y"))},
		{"*a *b* c*", off, p(marked("a b c", italic))},
	} {
		t.Run(tc.source, func(t *testing.T) { checkDocument(t, r, tc.source, tc.sw, tc.want) })
	}
	checkDocument(t, r, "a <b\n title='x'>\n===", off, richdoc.Heading{Level: 1, Inlines: []richdoc.Inline{text("a "), richdoc.HTMLInline{Source: "<b title='x'>"}}})
	checkDocument(t, r, "[a][x]\n\n[x]: u \"t\"", off, p(marked("a", titled)), richdoc.Kept{Source: `[x]: u "t"`})
	checkDocument(t, r, "a[^1]\n\n[^1]: t", off, note, richdoc.FootnoteText{Label: "1", Blocks: []richdoc.Block{p(text("t"))}})
	checkDocument(t, r, "a[^1]\n\n"+quoted, off, note, richdoc.Kept{Source: quoted})
}

func TestDocumentImageAlt(t *testing.T) {
	r := newRenderer(t)
	// Quotes and dashes stay as typed, as in body text: made.json has one.
	const img = "https://e.example/i.png"
	for _, s := range []string{
		"alt *x*", "#t", "a &copy; @a@e.example", "a\nb", "a  \nb",
		"a&#13;b", "a&#13;&#10;b", "a&#13;*&#10;b*",
	} {
		t.Run(s, func(t *testing.T) {
			source := "![" + s + "](" + img + ` "t")`
			for _, e := range elements(t, renderMaths(t, r, source).Body.String()) {
				if alt, ok := attr(e, "alt"); ok && e.Data == "img" {
					checkDocument(t, r, source, render.MathsOn, richdoc.Paragraph{Inlines: []richdoc.Inline{richdoc.Image{Src: img, Title: "t", Alt: alt}}})
					return
				}
			}
			t.Fatal("no image alt")
		})
	}
}

func TestTypographerTable(t *testing.T) {
	r := newRenderer(t)
	// Check both ends of each quotation and distinguish an apostrophe
	// from a closing quote, even though both become the same entity.
	for _, tc := range []struct{ typed, printed string }{
		{"'a'", "‘a’"}, {`"a"`, "“a”"}, {"a--b", "a–b"}, {"a---b", "a—b"}, {"a...", "a…"}, {"a<<b>>", "a«b»"}, {"don't", "don’t"},
	} {
		if body := renderText(t, r, tc.typed, render.TrustSafe).Body.String(); !strings.Contains(body, tc.printed) {
			t.Errorf("%q printed %q, want %q", tc.typed, body, tc.printed)
		}
		checkDocument(t, r, tc.typed, render.MathsOff, richdoc.Paragraph{Inlines: []richdoc.Inline{richdoc.Text{Text: tc.typed}}})
	}
}

func TestDocumentOfForeignText(t *testing.T) {
	r := newRenderer(t)
	const kept = "> a\r\n>\r\n> [x]: u"
	checkDocument(t, r, kept+"\r\n\r\n\t\tx", render.MathsOff, richdoc.Kept{Source: kept}, richdoc.CodeBlock{Text: "\tx"})
	// The page shows nothing of this link, and no node could hold its address.
	const empty = "a [](javascript:secret)b"
	checkDocument(t, r, empty, render.MathsOff, richdoc.Kept{Source: empty})
	const bom = "\ufeff# a"
	doc, err := r.Document(render.DocumentInput{Text: bom}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, heading := doc.Blocks[0].(richdoc.Heading)
	if body := renderText(t, r, bom, render.TrustSafe).Body.String(); heading != strings.HasPrefix(body, "<h1") {
		t.Fatalf("got %#v for %q", doc, body)
	}
}

func TestDocumentLongRun(t *testing.T) {
	r := newRenderer(t)
	source := strings.Repeat("a...", render.MaxTextBytes/4)
	doc, err := r.Document(render.DocumentInput{Text: source}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !doc.Same(richdoc.Doc{Blocks: []richdoc.Block{richdoc.Paragraph{Inlines: []richdoc.Inline{richdoc.Text{Text: source}}}}}) {
		t.Fatal("expected one unchanged text run")
	}
}

const drawingSource = "$x^2$ $$y$$ $fail$\n\n```math\nz\n```\n\n```go\npackage a\n```\n"

func documentDrawings(t *testing.T, doc richdoc.Doc) []string {
	t.Helper()
	p, ok := doc.Blocks[0].(richdoc.Paragraph)
	if !ok {
		t.Fatal(doc)
	}
	var drawings []string
	for _, n := range p.Inlines {
		if m, ok := n.(richdoc.Maths); ok {
			drawings = append(drawings, m.HTML)
		}
	}
	block, ok := doc.Blocks[1].(richdoc.MathsBlock)
	if !ok {
		t.Fatal(doc)
	}
	code, ok := doc.Blocks[2].(richdoc.CodeBlock)
	if !ok || len(drawings) != 3 {
		t.Fatal(doc)
	}
	return append(drawings, block.HTML, code.HTML)
}

func TestDocumentDrawsAsPublished(t *testing.T) {
	r := newRenderer(t)
	body := renderMaths(t, r, drawingSource).Body.String()
	doc, err := r.Document(render.DocumentInput{Text: drawingSource, Maths: render.MathsOn, Draw: true}, render.MathsFunc(fakeMaths))
	if err != nil {
		t.Fatal(err)
	}
	want := fakeMaths([]render.MathSpan{{TeX: "x^2", Mode: render.MathInline}, {TeX: "y", Mode: render.MathDisplay}, {TeX: "fail", Mode: render.MathInline}, {TeX: "z", Mode: render.MathDisplay}})
	for i, html := range documentDrawings(t, doc) {
		if i < len(want) && html != want[i].MathML {
			t.Errorf("drawing %d = %q, want %q", i, html, want[i].MathML)
		}
		if (html == "") != (i == 2) || !strings.Contains(body, html) {
			t.Errorf("drawing %d = %q in %q", i, html, body)
		}
	}
}

func TestDocumentWithoutDrawDrawsNothing(t *testing.T) {
	doc, err := newRenderer(t).Document(render.DocumentInput{Text: drawingSource, Maths: render.MathsOn}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, html := range documentDrawings(t, doc) {
		if html != "" {
			t.Errorf("unexpected drawing %q", html)
		}
	}
}

func TestDocumentColoursCodeWithMathsOff(t *testing.T) {
	r := rendererWith(t, clockFrom(10*time.Millisecond))
	doc, err := r.Document(render.DocumentInput{Text: blocks(30), Draw: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i, n := range doc.Blocks {
		code, ok := n.(richdoc.CodeBlock)
		if !ok || i == 0 && code.HTML == "" || i == len(doc.Blocks)-1 && code.HTML != "" {
			t.Fatalf("block %d: %+v", i, n)
		}
	}
}

func TestDocumentBoundsDrawings(t *testing.T) {
	calls := 0
	m := render.MathsFunc(func(spans []render.MathSpan) []render.MathResult {
		calls++
		if len(spans) != 1 || spans[0].TeX != "x" {
			t.Fatalf("batch = %v", spans)
		}
		return fakeMaths(spans)
	})
	source := strings.Repeat("$x$ ", render.MaxMathSpans) + "$y$"
	doc, err := newRenderer(t).Document(render.DocumentInput{Text: source, Maths: render.MathsOn, Draw: true}, m)
	if err != nil {
		t.Fatal(err)
	}
	p, ok := doc.Blocks[0].(richdoc.Paragraph)
	if !ok || calls != 1 {
		t.Fatalf("batch calls = %d, first block %T", calls, doc.Blocks[0])
	}
	for i, n := range p.Inlines {
		if span, ok := n.(richdoc.Maths); ok && (span.HTML == "") != (i == len(p.Inlines)-1) {
			t.Fatalf("drawing %d: %+v", i, span)
		}
	}
}

func TestDocumentSkipsImageMaths(t *testing.T) {
	r := newRenderer(t)
	for _, source := range []string{
		"![$hidden$](i.png)\n\n$visible$",
		"![" + strings.Repeat("$hidden$ ", render.MaxMathSpans-1) + "](i.png)\n\n$visible$ $past$",
	} {
		var got []render.MathSpan
		m := render.MathsFunc(func(spans []render.MathSpan) []render.MathResult {
			got = append(got, spans...)
			return fakeMaths(spans)
		})
		doc, err := r.Document(render.DocumentInput{Text: source, Maths: render.MathsOn, Draw: true}, m)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].TeX != "visible" {
			t.Errorf("engine got %v, want only visible", got)
		}
		image, _, _ := strings.Cut(source, "\n\n")
		if len(doc.Blocks) != 2 || doc.Blocks[0] != (richdoc.Kept{Source: image}) {
			t.Fatalf("want image source and a separate formula, got %#v", doc.Blocks)
		}
		p, ok := doc.Blocks[1].(richdoc.Paragraph)
		if !ok || len(p.Inlines) == 0 {
			t.Fatalf("expected formula in second block, got %#v", doc.Blocks[1])
		}
		span, ok := p.Inlines[0].(richdoc.Maths)
		if !ok || span.HTML == "" || !strings.Contains(renderMaths(t, r, source).Body.String(), span.HTML) {
			t.Errorf("visible drawing = %+v", span)
		}
	}
}

func TestDocumentKeepsHiddenImageSource(t *testing.T) {
	r := newRenderer(t)
	const image = "](https://e.example/i.png)"
	for _, label := range []string{
		"a [x](hidden)", "a <!-- hidden -->", "a `b`", "$y$", "<https://e.example>",
		"![inner](hidden)", "*a [x](hidden)*",
	} {
		source := "![" + label + image
		checkDocument(t, r, source, render.MathsOn, richdoc.Kept{Source: source})
	}
	const nested = "> - a\r\n>   ![a [x](hidden)](i.png)  "
	before := richdoc.Paragraph{Inlines: []richdoc.Inline{richdoc.Text{Text: "before"}}}
	after := richdoc.Paragraph{Inlines: []richdoc.Inline{richdoc.Text{Text: "after"}}}
	checkDocument(t, r, "before\r\n\r\n"+nested+"\r\n\r\nafter", render.MathsOff,
		before, richdoc.Kept{Source: nested}, after)
	const table = "| heading |\n| --- |\n| ![a <!-- hidden -->](i) |"
	checkDocument(t, r, table, render.MathsOff, richdoc.Kept{Source: table})
	const note = "![a[^1]](i)"
	checkDocument(t, r, note+"\n\n[^1]: b", render.MathsOff, richdoc.Kept{Source: note},
		richdoc.FootnoteText{Label: "1", Blocks: []richdoc.Block{richdoc.Paragraph{Inlines: []richdoc.Inline{richdoc.Text{Text: "b"}}}}})
}

func TestDocumentKeepsStyledWhitespace(t *testing.T) {
	r := newRenderer(t)
	before := richdoc.Paragraph{Inlines: []richdoc.Inline{richdoc.Text{Text: "before"}}}
	after := richdoc.Paragraph{Inlines: []richdoc.Inline{richdoc.Text{Text: "after"}}}
	for _, block := range []string{
		"<span style=\"white-space: pre\">left\nright</span>",
		"> - a <b STYLE='color:red; WHITE-SPACE: Pre-Wrap'>one\r\n>   two</b>  ",
		"a <span style='white-space:pre&#45;line'>one&#10;two</span>",
		"<div style='white-space:pre'>\r\n\r\n<div>nested</div>\r\n\r\n\r\nleft\r\nright\r\n\r\n</div>",
		"a <span style='white-space:pre'><span>one</span>\n\nleft\nright</span>",
		"<div style='white-space:pre-wrap'>\n\n> one\n> two\n\n</div>",
	} {
		checkDocument(t, r, "before\n\n"+block+"\n\nafter", render.MathsOff,
			before, richdoc.Kept{Source: block}, after)
		in := input(t, block, render.TrustRich)
		if ok, err := r.Kept(in, block, nil); !ok || err != nil {
			t.Errorf("unchanged %q: kept=%t, err=%v", block, ok, err)
		}
	}
	for _, style := range []string{
		"color:red", "white-space:normal", "white-space:nowrap",
		"white-space:break-spaces", "white-space:preserve nowrap", "white-space:pre;white-space:normal",
		`font-family:"white-space:pre"`, `font-family:"name;white-space:pre;"`,
	} {
		tag := "<span style='" + style + "'>"
		checkDocument(t, r, tag+"a\nb</span>", render.MathsOff, richdoc.Paragraph{Inlines: []richdoc.Inline{
			richdoc.HTMLInline{Source: tag}, richdoc.Text{Text: "a b"}, richdoc.HTMLInline{Source: "</span>"},
		}})
	}
	for _, tag := range []string{"<br style='white-space:pre'>", "<custom style='white-space:pre'>"} {
		checkDocument(t, r, "a "+tag+"b\nc", render.MathsOff, richdoc.Paragraph{Inlines: []richdoc.Inline{
			richdoc.Text{Text: "a "}, richdoc.HTMLInline{Source: tag}, richdoc.Text{Text: "b c"},
		}})
	}
	for _, value := range []string{"pre", "pre-wrap", "pre-line"} {
		in := input(t, "<span style='white-space:"+value+"'>a\nb</span>", render.TrustRich)
		if ok, err := r.Kept(in, strings.ReplaceAll(in.Text, "\n", " "), nil); ok || err != nil {
			t.Errorf("newline in %q: kept=%t, err=%v", in.Text, ok, err)
		}
	}
}
