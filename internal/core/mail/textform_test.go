// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mail_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/mail"
)

// TestTextFormHTML: each link becomes its text and its address, or the
// address alone when the text is the address or empty; an image becomes
// its alt text in brackets, or nothing without one; each item of an
// ordered list becomes a line that starts with its number; a block a
// simple converter does not know becomes a paragraph; a table cell ends
// in a space; and a pre and a blockquote's ends become marks, each in a
// paragraph of its own.
func TestTextFormHTML(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"link", `<p>See <a href="https://e.org/a">the <b>notes</b></a>.</p>`, `<p>See the <b>notes</b> (https://e.org/a).</p>`},
		{"link is its address", `<a href="https://e.org/a"> https://e.org/a </a>`, `https://e.org/a`},
		{"link with no text", `<a href=" https://e.org/a "><img src="x"></a>`, `https://e.org/a`},
		{"link with no address", `<a name="x">here</a>`, `here`},
		{"link with an empty address", `<a href=" ">here</a>`, `here`},
		{
			"blocks", `<div>a</div><section>b</section><hr><figure><figcaption>c</figcaption></figure>`,
			`<p>a</p><p>b</p><p></p><p><p>c</p></p>`,
		},
		{"table", `<table><tr><td>a</td><th>b</th></tr></table>`, `<p><p><p><td>a </td><th>b </th></p></p></p>`},
		{"pre", "<pre>x</pre>", "<p>\ufffc</p>"},
		{"blockquote", "<blockquote><p>q</p></blockquote>", "<p>\ufff9</p><blockquote><p>q</p></blockquote><p>\ufffb</p>"},
		{"marks in the text go", "<p>a\ufffcb\ufff9c&#xfffb;</p><!-- c -->", "<p>abc</p>"},
		{"image", `<p><img src="https://e.org/h.png" alt=" A  heron "> at dawn</p>`, `<p>[A heron] at dawn</p>`},
		{"image without alt", `<p><img src="https://e.org/h.png">x<img alt=" "></p>`, `<p>x</p>`},
		{"image in a link", `<a href="https://e.org/a"><img alt="A heron"></a>`, `[A heron] (https://e.org/a)`},
		{"ordered list", `<ol><li>a</li><li>b</li></ol>`, `<ol><br/>1. a<br/>2. b</ol>`},
		{"ordered list from 3", `<ol start="3"><li>a</li><li>b</li></ol>`, `<ol><br/>3. a<br/>4. b</ol>`},
		{"reversed list", `<ol reversed><li>a</li><li>b</li><li>c</li></ol>`, `<ol><br/>3. a<br/>2. b<br/>1. c</ol>`},
		{"reversed list from 10", `<ol reversed start="10"><li>a</li><li>b</li></ol>`, `<ol><br/>10. a<br/>9. b</ol>`},
		{"item with a value", `<ol><li>a</li><li value="7">b</li><li>c</li></ol>`, `<ol><br/>1. a<br/>7. b<br/>8. c</ol>`},
		{"bad numbers", `<ol start="x"><li value="">a</li></ol>`, `<ol><br/>1. a</ol>`},
		{
			"nested lists", `<ol><li>a<ul><li>b</li></ul></li><li>c<ol><li>d</li></ol></li></ol>`,
			`<ol><br/>1. a<ul><li>b</li></ul><br/>2. c<ol><br/>1. d</ol></ol>`,
		},
	} {
		f, err := mail.TextFormOf(c.in)
		if err != nil || f.HTML() != c.want {
			t.Errorf("%s: TextFormOf(%q).HTML() = %q, %v; want %q", c.name, c.in, f.HTML(), err, c.want)
		}
	}
	if _, err := mail.TextFormOf(strings.Repeat("<div>", 600)); !errors.Is(err, mail.ErrTooDeep) {
		t.Errorf("TextFormOf of 600 nested divs = %v, want ErrTooDeep", err)
	}
}

// TestTextFormFinish: Finish takes a converter's text of HTML() and
// trims each line; puts each pre back as it was written, its lines'
// trailing spaces and its last line breaks gone; quotes each line inside
// a blockquote with one > for each blockquote it is in; and leaves one
// blank line between paragraphs.
func TestTextFormFinish(t *testing.T) {
	for _, c := range []struct{ name, in, converted, want string }{
		{"lines", "<p>a</p>", "  a  \n\n\n\n b \nc\n", "a\n\nb\nc"},
		{
			"pre", "<p>x</p><pre>func f() {\n\treturn  \n}\n\n</pre><p>y</p>",
			"x\n\n\ufffc\n\ny", "x\n\nfunc f() {\n\treturn\n}\n\ny",
		},
		{"pre with a line break element", "<pre>a<br>b</pre>", "\ufffc", "a\nb"},
		{"pre in a list", "<ul><li><pre>a\nb</pre></li></ul>", "\n - \ufffc\n", "- a\nb"},
		{
			"quote", "<p>a</p><blockquote><p>q1</p><p>q2</p></blockquote><p>b</p>",
			"a\n\n\ufff9\n\nq1\n\nq2\n\n\ufffb\n\nb", "a\n\n> q1\n>\n> q2\n\nb",
		},
		{
			"nested quote", "<blockquote>a<blockquote>b</blockquote>c</blockquote>",
			"\ufff9\n\na \ufff9\n\nb\n\n\ufffb\n\nc\n\n\ufffb", "> a\n>\n>> b\n>\n> c",
		},
		{
			"pre in a quote", "<blockquote><pre>x\n\ny</pre></blockquote>",
			"\ufff9\n\n\ufffc\n\n\ufffb", "> x\n>\n> y",
		},
		{"marks on one line", "<blockquote>a</blockquote>", "\ufff9 a \ufffb b", "> a\n\nb"},
		{"a pre line starting with >", "<pre>&gt;&gt;&gt; x\n1</pre>", "\ufffc", " >>> x\n1"},
		{"a paragraph starting with >", "<p>&gt; not a quote</p>", "> not a quote", " > not a quote"},
		{"a quote's line starting with >", "<blockquote><p>&gt; q</p></blockquote>", "\ufff9\n\n> q\n\n\ufffb", "> > q"},
		{"a close with no open", "<p>a</p>", "\ufffb a", "a"},
		{"more marks than pres", "<p>a</p>", "a \ufffc", "a"},
		{"nothing", "", "", ""},
	} {
		f, err := mail.TextFormOf(c.in)
		if err != nil {
			t.Fatalf("%s: TextFormOf(%q) = %v", c.name, c.in, err)
		}
		if got := f.Finish(c.converted); got != c.want {
			t.Errorf("%s: Finish(%q) = %q, want %q", c.name, c.converted, got, c.want)
		}
	}
	if got := (mail.TextForm{}).Finish("a\ufffc"); got != "a" {
		t.Errorf("the zero TextForm's Finish(%q) = %q, want %q", "a\ufffc", got, "a")
	}
}

// TestUnquoted: Unquoted puts a space before each line that starts with
// ">", and changes no other line.
func TestUnquoted(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"", ""},
		{"a > b", "a > b"},
		{">", " >"},
		{"> a\nb\n>> c\n >d", " > a\nb\n >> c\n >d"},
	} {
		if got := mail.Unquoted(c.in); got != c.want {
			t.Errorf("Unquoted(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
