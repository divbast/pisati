// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render_test

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/render"
)

const editorDir = "testdata/editor/"

type example struct {
	Number   int    `json:"example"`
	Markdown string `json:"markdown"`
	Section  string `json:"section"`
}

type editorText struct {
	name string
	in   render.Input
	draw render.MathsFunc
}

func fixtureBytes(t testing.TB, path string) []byte {
	t.Helper()
	b, err := fs.ReadFile(os.DirFS("."), path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func decodeFixture[T any](t *testing.T, b []byte) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func editorTexts(t *testing.T) []editorText {
	t.Helper()
	files, err := filepath.Glob("testdata/golden/*.md")
	if err != nil || len(files) == 0 {
		t.Fatalf("golden files: %v", err)
	}
	var texts []editorText
	for _, path := range files {
		name := strings.TrimSuffix(filepath.Base(path), ".md")
		if name == "code-font" {
			continue
		}
		in, m := goldenInput(t, name, string(fixtureBytes(t, path)))
		texts = append(texts, editorText{"golden/" + name, in, m})
	}
	for _, ex := range decodeFixture[[]example](t, fixtureBytes(t, editorDir+"commonmark.json")) {
		texts = append(texts, editorText{"commonmark/" + strconv.Itoa(ex.Number), input(t, ex.Markdown, render.TrustRich), nil})
	}
	return texts
}

func editorDocument(t *testing.T, r *render.Renderer, in render.DocumentInput) json.RawMessage {
	t.Helper()
	d, err := r.Document(in, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := d.JSON(in.Maths == render.MathsOn)
	if err != nil {
		t.Fatal(err)
	}
	return decodeFixture[struct {
		Doc json.RawMessage `json:"doc"`
	}](t, b).Doc
}

func updateFixture(t *testing.T, path string, data []byte) {
	t.Helper()
	if *update {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestEditorDocumentsFixture(t *testing.T) {
	r := newRenderer(t)
	type entry struct {
		Name  string          `json:"name"`
		Maths bool            `json:"maths"`
		Doc   json.RawMessage `json:"doc"`
	}
	var documents []entry
	for _, tc := range editorTexts(t) {
		doc := editorDocument(t, r, render.DocumentInput{Text: tc.in.Text, Font: tc.in.Font, Maths: tc.in.Maths})
		documents = append(documents, entry{tc.name, tc.in.Maths == render.MathsOn, doc})
	}
	b, err := json.MarshalIndent(documents, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	const path = editorDir + "documents.json"
	updateFixture(t, path, append(b, '\n'))
	if !reflect.DeepEqual(decodeFixture[any](t, b), decodeFixture[any](t, fixtureBytes(t, path))) {
		t.Error("documents.json differs from Document, run just editor-fixtures and inspect the diff")
	}
}

func TestRewriteNeverChangesAPage(t *testing.T) {
	r := newRenderer(t)
	written := decodeFixture[map[string]string](t, fixtureBytes(t, editorDir+"written.json"))
	var pad []string
	for _, tc := range editorTexts(t) {
		md, ok := written[tc.name]
		if !ok {
			t.Fatalf("missing %s", tc.name)
		}
		delete(written, tc.name)
		kept, err := r.Kept(tc.in, md, tc.draw)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if !kept {
			if strings.HasPrefix(tc.name, "golden/") {
				t.Errorf("%s not kept: %q", tc.name, md)
				continue
			}
			pad = append(pad, tc.name)
		}
	}
	if len(written) != 0 {
		t.Errorf("unexpected entries: %v", written)
	}
	slices.Sort(pad)
	var lines bytes.Buffer
	for _, name := range pad {
		lines.WriteString(name + "\n")
	}
	const path = editorDir + "pad.txt"
	// A new line is a kind of post the rich editor has stopped opening.
	// An update must not accept that by itself: it would turn a writer
	// regression into a passing fixture.
	before := strings.Split(string(fixtureBytes(t, path)), "\n")
	for _, name := range pad {
		if !slices.Contains(before, name) {
			t.Fatalf("%s is no longer kept; if that is meant, add it to pad.txt by hand", name)
		}
	}
	updateFixture(t, path, lines.Bytes())
	if !bytes.Equal(fixtureBytes(t, path), lines.Bytes()) {
		t.Errorf("pad.txt differs, got:\n%s", lines.String())
	}
}

func TestWrittenDocumentsComeBack(t *testing.T) {
	r := newRenderer(t)
	type made struct {
		Name     string          `json:"name"`
		Maths    bool            `json:"maths"`
		Markdown string          `json:"markdown"`
		Doc      json.RawMessage `json:"doc"`
	}
	cases := slices.Concat(
		decodeFixture[[]made](t, fixtureBytes(t, editorDir+"made.json")),
		decodeFixture[[]made](t, fixtureBytes(t, editorDir+"marks.json")),
	)
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			in := render.DocumentInput{Text: tc.Markdown, Maths: render.MathsOff}
			if tc.Maths {
				in.Maths = render.MathsOn
			}
			got := editorDocument(t, r, in)
			if !reflect.DeepEqual(decodeFixture[any](t, got), decodeFixture[any](t, tc.Doc)) {
				t.Errorf("%q\ngot %s\nwant %s", tc.Markdown, got, tc.Doc)
			}
		})
	}
}
