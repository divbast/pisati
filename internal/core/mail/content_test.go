// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mail_test

import (
	"errors"
	"flag"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/pisati-platform/pisati/internal/core/feed"
	"github.com/pisati-platform/pisati/internal/core/mail"
)

// update rewrites the golden files from what the package gives now:
// go test ./internal/core/mail -run 'Golden' -args -update.
var update = flag.Bool("update", false, "rewrite the golden files from what the package gives now")

// page is the post every test's mail form links to.
var page = &url.URL{Scheme: "https", Host: "blog.example", Path: "/notes/a-post"}

// golden compares got with dir/name, or rewrites the file under -update.
func golden(t *testing.T, dir *os.Root, name, got string) {
	t.Helper()
	if *update {
		if err := dir.WriteFile(name, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := dir.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("%s differs:\n got: %q\nwant: %q", name, got, want)
	}
}

// openTestdata opens testdata/sub, closed when the test ends.
func openTestdata(t *testing.T, sub string) *os.Root {
	t.Helper()
	dir, err := os.OpenRoot(filepath.Join("testdata", sub))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := dir.Close(); err != nil {
			t.Error(err)
		}
	})
	return dir
}

// TestContentGolden gives each testdata/content/NAME.html.in to Content and
// compares the result byte for byte with NAME.html.golden: maths as TeX,
// relative addresses made absolute, embeds and forms as links to the
// post, comments gone, highlighted code and images kept, and script and
// script links gone.
func TestContentGolden(t *testing.T) {
	dir := openTestdata(t, "content")
	for _, name := range []string{"maths", "links", "embeds", "subscribe", "chroma", "image", "hostile"} {
		t.Run(name, func(t *testing.T) {
			in, err := dir.ReadFile(name + ".html.in")
			if err != nil {
				t.Fatal(err)
			}
			got, err := mail.Content(string(in), page)
			if err != nil {
				t.Fatalf("Content = %v", err)
			}
			golden(t, dir, name+".html.golden", got)
			checkMailForm(t, got)
		})
	}
}

// TestContentRefusals: Content refuses a page that is not absolute, and
// HTML nested deeper than the parser allows.
func TestContentRefusals(t *testing.T) {
	if _, err := mail.Content("<p>a</p>", &url.URL{Path: "/a"}); !errors.Is(err, feed.ErrPageNotAbsolute) {
		t.Errorf("Content with a relative page = %v, want ErrPageNotAbsolute", err)
	}
	if _, err := mail.Content("<p>a</p>", nil); !errors.Is(err, feed.ErrPageNotAbsolute) {
		t.Errorf("Content with no page = %v, want ErrPageNotAbsolute", err)
	}
	deep := strings.Repeat("<div>", 600) + "x"
	if _, err := mail.Content(deep, page); !errors.Is(err, mail.ErrTooDeep) {
		t.Errorf("Content of 600 nested divs = %v, want ErrTooDeep", err)
	}
	// Each replacement here adds an element, so the mail form would nest
	// deeper than the input, past what the parser reads back.
	for _, inner := range []string{`<iframe src="https://e.org/"></iframe>`, `<math display="block"><mi>x</mi></math>`} {
		for n := 505; n <= 512; n++ {
			s := strings.Repeat("<div>", n) + inner
			got, err := mail.Content(s, page)
			if err != nil {
				if !errors.Is(err, mail.ErrTooDeep) {
					t.Errorf("Content of %d divs around %s = %v, want ErrTooDeep or a result", n, inner, err)
				}
				continue
			}
			if _, err := html.ParseFragment(strings.NewReader(got), bodyNode()); err != nil {
				t.Errorf("Content of %d divs around %s gives HTML the parser refuses: %v", n, inner, err)
			}
		}
	}
	got, err := mail.Content("bad \xff byte", page)
	if err != nil || got != "bad � byte" {
		t.Errorf("Content of bad UTF-8 = %q, %v; want it replaced", got, err)
	}
}

// bodyNode is the context the mail form is parsed in.
func bodyNode() *html.Node {
	return &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
}

// urlAttrs are the attributes whose value HTML reads as an address.
var urlAttrs = map[string]bool{
	"href": true, "src": true, "cite": true, "poster": true, "action": true, "formaction": true,
	"srcset": true, "background": true, "data": true, "longdesc": true, "ping": true, "manifest": true,
	"codebase": true, "usemap": true, "icon": true, "xlink:href": true,
}

// checkMailForm fails the test when s, parsed, holds a script, a frame, an
// event handler, a script address, or a class but chroma's.
func checkMailForm(t *testing.T, s string) {
	t.Helper()
	nodes, err := html.ParseFragment(strings.NewReader(s), bodyNode())
	if err != nil {
		t.Fatalf("the mail form does not parse: %v\n%q", err, s)
	}
	var walk func(n *html.Node, code bool)
	walk = func(n *html.Node, code bool) {
		if n.Type == html.ElementNode {
			code = checkMailElement(t, n, code, s)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, code)
		}
	}
	for _, n := range nodes {
		walk(n, false)
	}
}

// checkMailElement fails the test when the element n of s, inside a pre
// of chroma's when code is true, is a script or a frame, or holds an
// event handler, a script address, or a class but chroma's. It reports
// whether n's children are inside a pre of chroma's.
func checkMailElement(t *testing.T, n *html.Node, code bool, s string) bool {
	t.Helper()
	for _, a := range n.Attr {
		if a.Key != "class" {
			continue
		}
		switch {
		case n.Data == "pre" && a.Val == "chroma" && !code:
			code = true
		case n.Data == "span" && code:
		default:
			t.Errorf("the mail form holds a class %q on a %s: %q", a.Val, n.Data, s)
		}
	}
	switch n.Data {
	case "script", "iframe", "object", "embed", "form", "frame", "frameset", "base", "meta", "link", "style":
		t.Errorf("the mail form holds a %s: %q", n.Data, s)
	}
	for _, a := range n.Attr {
		if strings.HasPrefix(strings.ToLower(a.Key), "on") {
			t.Errorf("the mail form holds an attribute %s: %q", a.Key, s)
		}
		if !urlAttrs[a.Key] {
			continue
		}
		// A browser drops tabs and line breaks from an address,
		// and controls and spaces from its start.
		v := strings.Map(func(r rune) rune {
			if r == '\t' || r == '\n' || r == '\r' {
				return -1
			}
			return r
		}, a.Val)
		v = strings.ToLower(strings.TrimLeftFunc(v, func(r rune) bool { return r <= ' ' }))
		if strings.HasPrefix(v, "javascript:") || strings.HasPrefix(v, "vbscript:") {
			t.Errorf("the mail form holds a script address in %s: %q", a.Key, s)
		}
	}
	return code
}

// FuzzMailContent: Content never panics, and what it gives parses and
// holds no script, frame, event handler or script address; its text form
// never fails, and Finish leaves none of the form's marks in the text.
func FuzzMailContent(f *testing.F) {
	for _, s := range []string{
		"", "<p>a</p>", `<a href="javascript:x">y</a>`, `<img src=x onerror=y>`, "<iframe></iframe>",
		`<math display="block"><annotation encoding="application/x-tex">x</annotation></math>`,
		"<svg><script>x</script></svg>", "<noscript><script>x</script></noscript>", "<!--emailsub-->",
		"<table><form><tr><td>x</td></tr></form></table>", "<select><script>x</script></select>",
		`<a href="java&#x09;script:x">t</a>`, "<math><mtext><table><mglyph><style><img src=x onerror=y>",
		`<pre class="chroma"><code class="c"><span class="k">x</span></code></pre><p class="p">y</p>`,
		"<blockquote><pre>\ufffc</pre><a href=\"https://e.org/\">\ufff9</a></blockquote>",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got, err := mail.Content(s, page)
		if err != nil {
			if !errors.Is(err, mail.ErrTooDeep) {
				t.Fatalf("Content(%q) = %v, want a result or ErrTooDeep", s, err)
			}
			return
		}
		checkMailForm(t, got)
		form, err := mail.TextFormOf(got)
		if err != nil {
			t.Fatalf("TextFormOf(%q) = %v", got, err)
		}
		if text := form.Finish(form.HTML()); strings.ContainsAny(text, "\ufffc\ufff9\ufffb") {
			t.Fatalf("Finish of the text form of %q = %q, which holds a mark", got, text)
		}
	})
}

// TestContentKeepsOnlyChromaClasses: the web page's classes say nothing
// to a mail client, so Content keeps a class only where the mail's
// stylesheet reads one: chroma on a highlighted block's pre, and the
// token classes of the spans inside it.
func TestContentKeepsOnlyChromaClasses(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`<p class="font-serif">a</p>`, `<p>a</p>`},
		{
			`<pre class="x chroma y"><code class="language-go"><span class="k">f</span></code></pre>`,
			`<pre class="chroma"><code><span class="k">f</span></code></pre>`,
		},
		{`<pre class="plain"><code><span class="k">f</span></code></pre>`, `<pre><code><span>f</span></code></pre>`},
		{`<span class="k">outside</span><div class="chroma"><span class="k">x</span></div>`, `<span>outside</span><div><span>x</span></div>`},
		{`<pre class="chroma"><b class="k">x</b></pre>`, `<pre class="chroma"><b>x</b></pre>`},
	} {
		got, err := mail.Content(c.in, page)
		if err != nil || got != c.want {
			t.Errorf("Content(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
}
