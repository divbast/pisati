// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package apdoc_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/apdoc"
	"github.com/pisati-platform/pisati/internal/core/render"
)

// contentCases are the inputs TestContentTable checks, and the seeds of
// FuzzContent.
func contentCases() []struct{ name, in, want string } {
	return []struct{ name, in, want string }{
		{
			"inline maths becomes code",
			`<p>a <span class="math-box"><math display="inline"><semantics><msup><mi>x</mi><mn>2</mn></msup>` +
				`<annotation encoding="application/x-tex">x^2</annotation></semantics></math></span> b</p>`,
			`<p>a <span class="math-box"><code>x^2</code></span> b</p>`,
		},
		{
			"display maths becomes pre and code",
			`<div class="math-box" role="group" tabindex="0"><math display="block"><semantics><mrow><mo>∑</mo><mi>x</mi></mrow>` +
				`<annotation encoding="application/x-tex">\sum x</annotation></semantics></math></div>`,
			`<pre><code>\sum x</code></pre>`,
		},
		{
			"display maths inside a paragraph becomes code",
			`<p>so <span class="math-box"><math display="block"><semantics><mi>y</mi>` +
				`<annotation encoding="application/x-tex">y</annotation></semantics></math></span></p>`,
			`<p>so <span class="math-box"><code>y</code></span></p>`,
		},
		{
			"maths without TeX keeps its text",
			`<p><math display="inline"><mtext>x&lt;y</mtext><annotation-xml encoding="MathML-Content">z</annotation-xml></math></p>`,
			`<p><code>x&lt;y</code></p>`,
		},
		{
			"a table keeps its cells' text, one row a line",
			`<table><thead><tr><th>A</th><th>B</th></tr></thead>` +
				`<tbody><tr><td>1</td><td><em>2</em></td></tr><tr><td><p>3</p></td><td></td></tr></tbody></table>`,
			`<p>A | B<br/>1 | <em>2</em><br/>3 | </p>`,
		},
		{
			"a table inside a paragraph's text",
			`<span><table><caption>C</caption><tr><td>1</td></tr></table></span>`,
			`<span>C<br/>1</span>`,
		},
		{
			"an empty table",
			`<table></table>x`,
			`x`,
		},
		{
			"an image with alt becomes a link named by it",
			`<p><img referrerpolicy="no-referrer" src="https://e.example/cat.png" alt="A cat"/></p>`,
			`<p><a href="https://e.example/cat.png">A cat</a></p>`,
		},
		{
			"an image without alt becomes a link named by its address",
			`<p><img src="https://e.example/cat.png"/></p>`,
			`<p><a href="https://e.example/cat.png">https://e.example/cat.png</a></p>`,
		},
		{
			"an image inside a link becomes its alt text",
			`<p><a href="https://e.example/">see <img src="https://e.example/cat.png" alt="A cat"/></a></p>`,
			`<p><a href="https://e.example/">see A cat</a></p>`,
		},
		{
			"an image from a plain http address becomes its alt text",
			`<p><img src="http://e.example/cat.png" alt="A cat"/></p>`,
			`<p>A cat</p>`,
		},
		{
			"script and style never survive",
			`<p>a<script>alert(1)</script>b<style>p{}</style>c</p><script src="https://e.example/x.js"></script>`,
			`<p>abc</p>`,
		},
		{
			"a javascript link loses its href",
			`<p><a href="javascript:x" onclick="y()">go</a></p>`,
			`<p><a>go</a></p>`,
		},
		{
			"a plain http link keeps its href",
			`<a href="http://e.example/" rel="nofollow">go</a>`,
			`<a href="http://e.example/">go</a>`,
		},
		{
			"an https link keeps its href",
			`<a href="https://e.example/" rel="nofollow">go</a>`,
			`<a href="https://e.example/">go</a>`,
		},
		{
			"an http link without a host loses its href",
			`<a href="http:e.example">go</a>`,
			`<a>go</a>`,
		},
		{
			"a data link loses its href",
			`<a href="data:text/html,x">go</a>`,
			`<a>go</a>`,
		},
		{
			"a relative link loses its href",
			`<a href="/about">go</a><a href="//e.example/">go</a>`,
			`<a>go</a><a>go</a>`,
		},
		{
			"a link of another scheme loses its href",
			`<a href="ftp://e.example/">go</a><a href="gopher://e.example/">go</a>`,
			`<a>go</a><a>go</a>`,
		},
		{
			"a mailto link keeps its href",
			`<a href="mailto:a@e.example">write</a>`,
			`<a href="mailto:a@e.example">write</a>`,
		},
		{
			"a mention link keeps its class",
			`<a href="https://m.example/@alice" class="u-url mention" rel="ugc nofollow">@alice@m.example</a>`,
			`<a href="https://m.example/@alice" class="u-url mention">@alice@m.example</a>`,
		},
		{
			"a link keeps only the classes on the list",
			`<a class="hashtag external hashtag" href=" https://e.example/tag/go ">#go</a><a class="x">y</a>`,
			`<a href="https://e.example/tag/go" class="hashtag">#go</a><a>y</a>`,
		},
		{
			"a span keeps its class alone",
			`<span class="mention" style="color:red" id="m">@bob@g.example</span>`,
			`<span class="mention">@bob@g.example</span>`,
		},
		{
			"a list keeps its start alone",
			`<ol start="3" type="a" reversed><li id="x">three</li></ol><ol start="three"><li>x</li></ol>`,
			`<ol start="3"><li>three</li></ol><ol><li>x</li></ol>`,
		},
		{
			"unwrapped elements keep their text in order",
			`<div><section><p>one <mark>two</mark> <abbr title="t">three</abbr></p></section>` +
				`<figure><figcaption>four</figcaption></figure><details><summary>five</summary>six</details></div>`,
			`<p>one two three</p>fourfivesix`,
		},
		{
			"every kept element",
			`<h1>1</h1><h2>2</h2><h3>3</h3><h4>4</h4><h5>5</h5><h6>6</h6><hr/>` +
				`<blockquote><p><b>b</b><i>i</i><u>u</u><s>s</s><del>d</del><em>e</em><strong>s</strong>` +
				`<sup>1</sup><sub>2</sub><code>c</code><br/></p></blockquote>` +
				`<ul><li>a<ul><li>b</li></ul></li></ul><pre><code>x
  y</code></pre>`,
			`<h1>1</h1><h2>2</h2><h3>3</h3><h4>4</h4><h5>5</h5><h6>6</h6><hr/>` +
				`<blockquote><p><b>b</b><i>i</i><u>u</u><s>s</s><del>d</del><em>e</em><strong>s</strong>` +
				`<sup>1</sup><sub>2</sub><code>c</code><br/></p></blockquote>` +
				`<ul><li>a<ul><li>b</li></ul></li></ul><pre><code>x
  y</code></pre>`,
		},
		{
			"a block inside text is unwrapped",
			`<span><p>x</p><hr/><blockquote>q</blockquote></span><em><ul><li>y</li></ul></em>`,
			`<span>xq</span><em>y</em>`,
		},
		{
			"a list item outside a list is unwrapped",
			`<li>x</li><div><li>y</li></div>`,
			`xy`,
		},
		{
			"a list's items through an unwrapped element",
			`<ul><div><li>x</li></div></ul>`,
			`<ul><li>x</li></ul>`,
		},
		{
			"a pre's leading newline",
			"<pre>\n\nx</pre>",
			"<pre>\n\nx</pre>",
		},
		{
			"comments and foreign elements go, their text stays",
			`<!-- note --><svg><a><text>drawn</text></a><script>x</script></svg>`,
			`drawn`,
		},
		{
			"text that is not UTF-8",
			"<p>a\xffb</p>",
			"<p>a\uFFFDb</p>",
		},
		{
			"text is escaped",
			`<p>a &amp; b &lt;c&gt; "d"</p>`,
			`<p>a &amp; b &lt;c&gt; &#34;d&#34;</p>`,
		},
	}
}

func TestContentTable(t *testing.T) {
	for _, c := range contentCases() {
		t.Run(c.name, func(t *testing.T) {
			got, err := apdoc.Content(c.in)
			if err != nil {
				t.Fatalf("Content: %v", err)
			}
			if got != c.want {
				t.Errorf("Content(%q)\n got %q\nwant %q", c.in, got, c.want)
			}
		})
	}
}

func TestContentTooDeep(t *testing.T) {
	out, err := apdoc.Content(strings.Repeat("<span>", 600) + "x")
	if !errors.Is(err, apdoc.ErrTooDeep) || out != "" {
		t.Errorf("Content = %q, %v; want ErrTooDeep", out, err)
	}
	if _, err := apdoc.Content(strings.Repeat("<span>", 400) + "x"); err != nil {
		t.Errorf("Content of 400 levels: %v", err)
	}
}

// TestKeptListsMatchThePlan checks the element and class lists against
// the plan's.
func TestKeptListsMatchThePlan(t *testing.T) {
	const elements = "p br a span em strong b i u s del code pre blockquote ul ol li h1 h2 h3 h4 h5 h6 hr sup sub"
	if apdoc.KeptElements != elements {
		t.Errorf("KeptElements %q, want %q", apdoc.KeptElements, elements)
	}
	if apdoc.LinkClasses != "mention hashtag u-url" {
		t.Errorf("LinkClasses %q", apdoc.LinkClasses)
	}
}

// TestAPContentDropsSubscribe: the subscribe placeholder never reaches
// another server.
func TestAPContentDropsSubscribe(t *testing.T) {
	got, err := apdoc.Content("<p>a</p>" + render.SubscribePlaceholder + "<p>b</p>")
	if err != nil {
		t.Fatalf("Content: %v", err)
	}
	if want := "<p>a</p><p>b</p>"; got != want {
		t.Errorf("Content = %q, want %q", got, want)
	}
}
