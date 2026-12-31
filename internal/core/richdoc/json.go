// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package richdoc

import "encoding/json"

type envelope struct {
	Version int      `json:"version"`
	Maths   bool     `json:"maths"`
	Doc     wireNode `json:"doc"`
}

type wireNode struct {
	Type    string     `json:"type"`
	Attrs   *wireAttrs `json:"attrs,omitempty"`
	Content []wireNode `json:"content,omitempty"`
	Marks   []wireMark `json:"marks,omitempty"`
	Text    string     `json:"text,omitempty"`
}

// A non-nil attribute is present even when its value is zero.
type wireAttrs struct {
	Level   *int        `json:"level,omitempty"`
	Start   *int        `json:"start,omitempty"`
	Tight   *bool       `json:"tight,omitempty"`
	Task    *Task       `json:"task,omitempty"`
	Info    *string     `json:"info,omitempty"`
	HTML    *string     `json:"html,omitempty"`
	Align   *Align      `json:"align,omitempty"`
	Label   *string     `json:"label,omitempty"`
	TeX     *string     `json:"tex,omitempty"`
	Kind    *MarkerKind `json:"kind,omitempty"`
	Src     *string     `json:"src,omitempty"`
	Alt     *string     `json:"alt,omitempty"`
	Title   *string     `json:"title,omitempty"`
	Display *bool       `json:"display,omitempty"`
	Text    *string     `json:"text,omitempty"`
}

type wireMark struct {
	Type  string    `json:"type"`
	Attrs *wireLink `json:"attrs,omitempty"`
}

type wireLink struct {
	Href  string `json:"href"`
	Title string `json:"title"`
}

// JSON encodes the document in the editor's versioned wire format.
func (d Doc) JSON(maths bool) ([]byte, error) {
	return json.Marshal(envelope{
		Version: Version,
		Maths:   maths,
		Doc:     wireNode{Type: "doc", Content: blockContent(d.Blocks)},
	})
}

// Size returns no more than the length of d's JSON: the bytes of every
// node's name, text and attributes, and of every mark. A link's address
// and title count once for each run of text inside the link, as JSON
// writes them, so Size can be far larger than the text d was read from.
func (d Doc) Size() int {
	return wireNode{Type: "doc", Content: blockContent(d.Blocks)}.size()
}

func (n wireNode) size() int {
	size := len(`{"type":""}`) + len(n.Type) + len(n.Text)
	if a := n.Attrs; a != nil {
		size += len(`,"attrs":{"align":""}`)
		for _, s := range []*string{a.Info, a.HTML, a.Label, a.TeX, a.Src, a.Alt, a.Title, a.Text} {
			if s != nil {
				size += len(*s)
			}
		}
	}
	for _, m := range n.Marks {
		size += len(`{"type":""}`) + len(m.Type)
		if m.Attrs != nil {
			size += len(m.Attrs.Href) + len(m.Attrs.Title)
		}
	}
	for _, child := range n.Content {
		size += child.size()
	}
	return size
}

func blockContent(blocks []Block) []wireNode {
	if len(blocks) == 0 {
		return []wireNode{{Type: "paragraph"}}
	}
	content := make([]wireNode, len(blocks))
	for i, block := range blocks {
		content[i] = encodeBlock(block)
	}
	return content
}

func encodeBlock(block Block) wireNode {
	switch block := block.(type) {
	case Paragraph:
		return wireNode{Type: "paragraph", Content: inlineContent(block.Inlines)}
	case Heading:
		return wireNode{Type: "heading", Attrs: &wireAttrs{Level: &block.Level}, Content: inlineContent(block.Inlines)}
	case Quote:
		return wireNode{Type: "blockquote", Content: blockContent(block.Blocks)}
	case Rule:
		return wireNode{Type: "horizontalRule"}
	case List:
		return encodeList(block)
	case CodeBlock:
		return wireNode{Type: "codeBlock", Attrs: &wireAttrs{Info: &block.Info, HTML: &block.HTML}, Content: textContent(block.Text)}
	case Table:
		return wireNode{Type: "table", Content: tableContent(block.Rows)}
	case FootnoteText:
		return wireNode{Type: "footnoteText", Attrs: &wireAttrs{Label: &block.Label}, Content: blockContent(block.Blocks)}
	case MathsBlock:
		return wireNode{Type: "mathsBlock", Attrs: &wireAttrs{TeX: &block.TeX, HTML: &block.HTML}}
	case Marker:
		return wireNode{Type: "marker", Attrs: &wireAttrs{Kind: &block.Kind}}
	case HTMLBlock:
		return wireNode{Type: "htmlBlock", Content: textContent(block.Source)}
	case Kept:
		return wireNode{Type: "kept", Content: textContent(block.Source)}
	default:
		panic("unknown rich document block")
	}
}

func encodeList(list List) wireNode {
	node := wireNode{Type: "bulletList", Attrs: &wireAttrs{Tight: &list.Tight}}
	if list.Ordered {
		node.Type = "orderedList"
		node.Attrs.Start = &list.Start
	}
	node.Content = make([]wireNode, len(list.Items))
	for i, item := range list.Items {
		node.Content[i] = wireNode{Type: "listItem", Attrs: &wireAttrs{Task: &item.Task}, Content: blockContent(item.Blocks)}
	}
	return node
}

func tableContent(rows []Row) []wireNode {
	content := make([]wireNode, len(rows))
	for i, row := range rows {
		cellType := "tableCell"
		if i == 0 {
			cellType = "tableHeader"
		}
		cells := make([]wireNode, len(row.Cells))
		for j, cell := range row.Cells {
			cells[j] = wireNode{Type: cellType, Attrs: &wireAttrs{Align: &cell.Align}, Content: inlineContent(cell.Inlines)}
		}
		content[i] = wireNode{Type: "tableRow", Content: cells}
	}
	return content
}

func textContent(text string) []wireNode {
	if text == "" {
		return nil
	}
	return []wireNode{{Type: "text", Text: text}}
}

func inlineContent(inlines []Inline) []wireNode {
	content := make([]wireNode, 0, len(inlines))
	for _, inline := range inlines {
		node := encodeInline(inline)
		if node.Type == "text" && node.Text == "" {
			continue
		}
		content = append(content, node)
	}
	return content
}

func encodeInline(inline Inline) wireNode {
	switch inline := inline.(type) {
	case Text:
		return wireNode{Type: "text", Text: inline.Text, Marks: encodeMarks(inline.Marks)}
	case HardBreak:
		return wireNode{Type: "hardBreak", Marks: encodeMarks(inline.Marks)}
	case Image:
		return wireNode{Type: "image", Attrs: &wireAttrs{Src: &inline.Src, Alt: &inline.Alt, Title: &inline.Title}, Marks: encodeMarks(inline.Marks)}
	case FootnoteMark:
		return wireNode{Type: "footnoteMark", Attrs: &wireAttrs{Label: &inline.Label}, Marks: encodeMarks(inline.Marks)}
	case Maths:
		return wireNode{Type: "maths", Attrs: &wireAttrs{TeX: &inline.TeX, Display: &inline.Display, HTML: &inline.HTML}, Marks: encodeMarks(inline.Marks)}
	case Hashtag:
		return wireNode{Type: "hashtag", Attrs: &wireAttrs{Text: &inline.Text}, Marks: encodeMarks(inline.Marks)}
	case Mention:
		return wireNode{Type: "mention", Attrs: &wireAttrs{Text: &inline.Text}, Marks: encodeMarks(inline.Marks)}
	case HTMLInline:
		return wireNode{Type: "htmlInline", Content: textContent(inline.Source), Marks: encodeMarks(inline.Marks)}
	default:
		panic("unknown rich document inline")
	}
}

func encodeMarks(marks Marks) []wireMark {
	var out []wireMark
	if marks.Bold {
		out = append(out, wireMark{Type: "bold"})
	}
	if marks.Italic {
		out = append(out, wireMark{Type: "italic"})
	}
	if marks.Strike {
		out = append(out, wireMark{Type: "strike"})
	}
	if marks.Linked {
		out = append(out, wireMark{Type: "link", Attrs: &wireLink{Href: marks.Link.Href, Title: marks.Link.Title}})
	}
	if marks.Code {
		out = append(out, wireMark{Type: "code"})
	}
	return out
}
