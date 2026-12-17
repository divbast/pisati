// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package maths

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// node is one piece of a MathML document: an element or a run of text.
//
//sumtype:decl
type node interface{ isNode() }

// element is an element with its attributes, in the order written, and
// its children.
type element struct {
	name     string
	attrs    []attr
	children []node
}

// attr is an attribute without a namespace.
type attr struct{ name, value string }

// chars is a run of text, unescaped.
type chars string

func (element) isNode() {}
func (chars) isNode()   {}

// maxNameInError caps the bytes of a name an error repeats.
const maxNameInError = 64

// quoteName quotes a name for an error, cut to [maxNameInError] bytes.
func quoteName(name string) string {
	if len(name) > maxNameInError {
		name = strings.ToValidUTF8(name[:maxNameInError], "") + "…"
	}
	return fmt.Sprintf("%q", name)
}

// parse reads s as one well-formed XML element, with encoding/xml in its
// strict mode, which knows only XML's five named entities. It refuses
// anything else in s: text, a comment, a processing instruction or a
// directive anywhere, and a second element after the first. An element
// or attribute name with a namespace prefix keeps the prefix as its
// space, which check refuses; parse leaves names to check.
func parse(s string) (element, error) {
	d := xml.NewDecoder(strings.NewReader(s))
	// open holds the elements begun and not yet ended; the root is first.
	var open []element
	var root element
	done := false
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			if !done {
				return element{}, fmt.Errorf("%w: no math element", ErrUnchecked)
			}
			return root, nil
		}
		if err != nil {
			return element{}, fmt.Errorf("%w: not well-formed XML", ErrUnchecked)
		}
		switch tok := tok.(type) {
		case xml.StartElement:
			if done {
				return element{}, fmt.Errorf("%w: element %s after the math element", ErrUnchecked, quoteName(tok.Name.Local))
			}
			el, err := start(tok)
			if err != nil {
				return element{}, err
			}
			open = append(open, el)
		case xml.EndElement:
			el := open[len(open)-1]
			open = open[:len(open)-1]
			if len(open) == 0 {
				root, done = el, true
				continue
			}
			parent := &open[len(open)-1]
			parent.children = append(parent.children, el)
		case xml.CharData:
			if err := addText(open, chars(tok)); err != nil {
				return element{}, err
			}
		case xml.Comment:
			return element{}, fmt.Errorf("%w: a comment", ErrUnchecked)
		case xml.ProcInst:
			return element{}, fmt.Errorf("%w: a processing instruction", ErrUnchecked)
		case xml.Directive:
			return element{}, fmt.Errorf("%w: a directive", ErrUnchecked)
		}
	}
}

// addText adds text to the innermost of the open elements, joined to the
// text before it when that is the last thing it holds. It refuses text
// when no element is open.
func addText(open []element, text chars) error {
	if len(open) == 0 {
		return fmt.Errorf("%w: text outside the math element", ErrUnchecked)
	}
	parent := &open[len(open)-1]
	// Join text split by a CDATA section, so writing it again gives the
	// same document.
	if n := len(parent.children); n > 0 {
		if prev, ok := parent.children[n-1].(chars); ok {
			parent.children[n-1] = prev + text
			return nil
		}
	}
	if len(text) > 0 {
		parent.children = append(parent.children, text)
	}
	return nil
}

// start returns the element tok begins, refusing a namespace on it or
// on an attribute, and an attribute given twice.
func start(tok xml.StartElement) (element, error) {
	if tok.Name.Space != "" {
		return element{}, fmt.Errorf("%w: element %s with a namespace", ErrUnchecked, quoteName(tok.Name.Local))
	}
	el := element{name: tok.Name.Local, attrs: make([]attr, 0, len(tok.Attr))}
	seen := make(map[string]bool, len(tok.Attr))
	for _, a := range tok.Attr {
		name := a.Name.Local
		if a.Name.Space != "" || name == "xmlns" {
			return element{}, fmt.Errorf("%w: attribute %s with a namespace", ErrUnchecked, quoteName(name))
		}
		if seen[name] {
			return element{}, fmt.Errorf("%w: attribute %s given twice", ErrUnchecked, quoteName(name))
		}
		seen[name] = true
		el.attrs = append(el.attrs, attr{name: name, value: a.Value})
	}
	return el, nil
}

// write writes el afresh: every element with an end tag, every
// attribute value in double quotes, and every text and value escaped.
func (el element) write(b *strings.Builder) {
	b.WriteByte('<')
	b.WriteString(el.name)
	for _, a := range el.attrs {
		b.WriteByte(' ')
		b.WriteString(a.name)
		b.WriteString(`="`)
		escape(b, a.value, escapeAttr)
		b.WriteByte('"')
	}
	b.WriteByte('>')
	for _, c := range el.children {
		switch c := c.(type) {
		case element:
			c.write(b)
		case chars:
			escape(b, string(c), escapeText)
		}
	}
	b.WriteString("</")
	b.WriteString(el.name)
	b.WriteByte('>')
}

// String returns el written afresh.
func (el element) String() string {
	var b strings.Builder
	el.write(&b)
	return b.String()
}

// escapeIn says where a string is written: as text or as an attribute
// value.
type escapeIn int

const (
	// escapeText keeps line breaks and tabs, which XML keeps in text.
	escapeText escapeIn = iota
	// escapeAttr escapes them too: XML turns each into a space in an
	// attribute value.
	escapeAttr
)

// escape writes s to b with &, <, >, " and ' escaped, and a carriage
// return, which XML would turn into a line break. Bytes that are not
// UTF-8, and characters XML 1.0 does not allow, become U+FFFD.
func escape(b *strings.Builder, s string, in escapeIn) {
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		switch {
		case r == '&':
			b.WriteString("&amp;")
		case r == '<':
			b.WriteString("&lt;")
		case r == '>':
			b.WriteString("&gt;")
		case r == '"':
			b.WriteString("&#34;")
		case r == '\'':
			b.WriteString("&#39;")
		case r == '\r':
			b.WriteString("&#xD;")
		case r == '\n' && in == escapeAttr:
			b.WriteString("&#xA;")
		case r == '\t' && in == escapeAttr:
			b.WriteString("&#x9;")
		case !allowedInXML(r) || (r == utf8.RuneError && size == 1):
			b.WriteRune(utf8.RuneError)
		default:
			b.WriteRune(r)
		}
	}
}

// allowedInXML reports whether XML 1.0's Char production holds r.
func allowedInXML(r rune) bool {
	return r == '\t' || r == '\n' || r == '\r' ||
		(r >= 0x20 && r <= 0xD7FF) || (r >= 0xE000 && r <= 0xFFFD) || (r >= 0x10000 && r <= utf8.MaxRune)
}
