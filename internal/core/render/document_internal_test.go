// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render

import (
	"testing"

	"github.com/pisati-platform/pisati/internal/core/richdoc"
)

// These kinds occur only after parsing. Neither belongs in the editor.
type (
	foreignBlock  struct{ blockPlaceholder }
	foreignInline struct{ placeholder }
)

func TestUnknownKindKeepsItsBlock(t *testing.T) {
	parser := newBoundedParser(nil).tables
	for _, tc := range []struct{ where, source string }{
		{"block", "first\r\nsecond"},
		{"list", "- first\r\n  second"},
		{"image", "- ![first](u)\r\n  second"},
		{"table", "*b*|c\r\n:-:|-"},
	} {
		// The table splits from a paragraph. The paragraph's source
		// must stay outside the kept table.
		var before string
		var want richdoc.Doc
		if tc.where == "table" {
			before = "a\r\n"
			want.Blocks = append(want.Blocks, richdoc.Paragraph{Inlines: []richdoc.Inline{richdoc.Text{Text: "a"}}})
		}
		want.Blocks = append(want.Blocks, richdoc.Kept{Source: tc.source})
		d := documentMapper{source: []byte(before + tc.source + "\r\n")}
		root := parser.Parse(d.source)
		outer := root.LastChild()
		block := &foreignBlock{}
		block.Init(block)
		inline := &foreignInline{}
		inline.Init(inline)
		switch tc.where {
		case "block":
			block.SetPos(0)
			root.ReplaceChild(outer, block)
		case "list", "table":
			outer.FirstChild().FirstChild().AppendChild(inline)
		case "image":
			outer.FirstChild().FirstChild().FirstChild().AppendChild(inline)
		}
		doc, err := d.document(root)
		if err != nil {
			t.Fatal(err)
		}
		if !doc.Same(want) {
			t.Errorf("%s: %#v", tc.where, doc)
		}
	}
}
