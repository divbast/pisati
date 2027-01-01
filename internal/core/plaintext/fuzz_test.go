// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package plaintext_test

import (
	"errors"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/pisati-platform/pisati/internal/core/plaintext"
	"github.com/pisati-platform/pisati/internal/core/render"
)

// width is the text's width in columns.
const width = 70

// codeIndent starts each line of code and display maths.
const codeIndent = "    "

// reMarker is a word that leads a line before its text: a quotation's
// mark, a list item's bullet or number, or a link's number.
var reMarker = regexp.MustCompile(`^(>|\*|[0-9]+\.|\[[0-9]+\])$`)

// checkText fails t unless text, laid out from the pieces of HTML parts,
// holds the layout's promises: valid UTF-8 with no control character but
// LF and TAB, no trailing spaces, one LF at the end, and every line at
// most 70 columns, or a line of the parts' code or display maths after
// the code indent, or one word that cannot be broken after its markers.
func checkText(t *testing.T, text string, parts ...string) {
	t.Helper()
	if !utf8.ValidString(text) {
		t.Fatalf("text is not UTF-8: %q", text)
	}
	if !strings.HasSuffix(text, "\n") || (text != "\n" && strings.HasSuffix(text, "\n\n")) {
		t.Errorf("text does not end in one line break: %q", text)
	}
	code := map[string]bool{}
	for _, h := range parts {
		addCodeLines(code, h)
	}
	for line := range strings.SplitSeq(strings.TrimSuffix(text, "\n"), "\n") {
		for _, r := range line {
			if unicode.IsControl(r) && r != '\t' {
				t.Errorf("line holds control character %U: %q", r, line)
			}
		}
		if strings.TrimRight(line, " \t") != line {
			t.Errorf("line ends in a space: %q", line)
		}
		if plaintext.Columns(line) <= width {
			continue
		}
		if isCode(line, code) {
			continue
		}
		// The layout separates words with spaces alone: a no-break
		// space is inside a word.
		fields := strings.FieldsFunc(line, func(r rune) bool { return r == ' ' })
		for _, f := range fields[:len(fields)-1] {
			if !reMarker.MatchString(f) {
				t.Errorf("line is %d columns wide, and not one word: %q", plaintext.Columns(line), line)
				break
			}
		}
	}
}

// isCode reports whether line is one of the lines in code after the
// marks of the quotations and list items it is in, their indents, and
// the code indent. An item's indent can stand between two quotations'
// marks.
func isCode(line string, code map[string]bool) bool {
	for i := len(codeIndent); i <= len(line); i++ {
		prefix := line[:i]
		if !strings.HasSuffix(prefix, codeIndent) {
			continue
		}
		for f := range strings.FieldsSeq(prefix) {
			if !reMarker.MatchString(f) {
				return false
			}
		}
		if code[strings.TrimLeft(line[i:], " ")] {
			return true
		}
	}
	return false
}

// FuzzLayout: Layout never panics, and its text keeps every promise
// checkText checks, whatever the HTML.
func FuzzLayout(f *testing.F) {
	data := os.DirFS("testdata")
	golden, err := fs.Glob(data, "*.html.in")
	if err != nil {
		f.Fatal(err)
	}
	for _, name := range golden {
		h, err := fs.ReadFile(data, name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add("A title", string(h), "")
	}
	f.Add("", "<ol start=\"99999999999999999999\"><li>x</li></ol>", "<p>sig</p>")
	f.Add("t", strings.Repeat("<blockquote><ul><li>", 60)+strings.Repeat("word ", 40), "")
	f.Add("t", "<pre>x</pre><ul><li>"+strings.Repeat("word ", 40)+"</li></ul>", "")
	f.Add("t", "<table><tr><td>"+strings.Repeat("cell ", 30)+"<td>b</table>", "")
	f.Add("\x1b[31m", "a\x1b[2Jb\u009b31mc<pre>\tx\x00</pre>", "\xff")
	f.Add("t", "<a href=\"#x\">a</a><a href=\"%zz\">b</a><img><video></video><math><mi>x</mi></math>", "")
	f.Fuzz(func(t *testing.T, title, body, sig string) {
		d := plaintext.Document{
			Title:     title,
			Body:      plaintext.Part{HTML: body, Page: page},
			Signature: plaintext.Part{HTML: sig, Page: page},
		}
		got, err := plaintext.Layout(d, labels)
		if errors.Is(err, plaintext.ErrTooDeep) {
			return
		}
		if err != nil {
			t.Fatalf("Layout: %v", err)
		}
		checkText(t, got, body, sig)
	})
}

// addCodeLines adds to lines the lines of the code and display maths in
// the HTML h, each without its control characters but tabs, the spaces
// and tabs at its end and the spaces at its start, as checkText reads a
// line after the code indent: a tab that starts a line of code stays, as
// the layout keeps it. These are the lines checkText lets run past the
// width. A pre inside a table's cell is laid flat, so its lines are not
// among them.
func addCodeLines(lines map[string]bool, h string) {
	ctx := &xhtml.Node{Type: xhtml.ElementNode, Data: "body", DataAtom: atom.Body}
	nodes, err := xhtml.ParseFragment(strings.NewReader(strings.ToValidUTF8(h, "\uFFFD")), ctx)
	if err != nil {
		return
	}
	add := func(text string) {
		for line := range strings.SplitSeq(text, "\n") {
			line = strings.Map(func(r rune) rune {
				if unicode.IsControl(r) && r != '\t' {
					return -1
				}
				return r
			}, line)
			lines[strings.TrimLeft(strings.TrimRight(line, " \t"), " ")] = true
		}
	}
	var walk func(*xhtml.Node, bool)
	walk = func(n *xhtml.Node, inCell bool) {
		switch {
		case n.Type != xhtml.ElementNode:
		case n.Data == "td" || n.Data == "th" || n.Data == "caption":
			inCell = true
		case n.Data == "pre" && !inCell:
			add(textOf(n))
			return
		case n.Data == "math" && !inCell:
			if tex, display := render.MathTeX(n); display {
				add(tex)
			}
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, inCell)
		}
	}
	for _, n := range nodes {
		walk(n, false)
	}
}

// textOf returns the text in n, with a line break for each br.
func textOf(n *xhtml.Node) string {
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		switch {
		case c.Type == xhtml.TextNode:
			b.WriteString(c.Data)
		case c.Type == xhtml.ElementNode && c.Data == "br":
			b.WriteByte('\n')
		default:
			b.WriteString(textOf(c))
		}
	}
	return b.String()
}
