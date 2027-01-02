// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package feed_test

import (
	"errors"
	"net/url"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/feed"
)

// page is the post every TestAbsolute case sits on.
func page(t *testing.T) *url.URL {
	t.Helper()
	u, err := url.Parse("https://site.example/notes/post")
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestAbsolute(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"root path", `<a href="/notes/tag/go">#go</a>`, `<a href="https://site.example/notes/tag/go">#go</a>`},
		{"in-page link", `<a href="#u-1a2b3c4d-h">¶</a>`, `<a href="https://site.example/notes/post#u-1a2b3c4d-h">¶</a>`},
		{"parent", `<a href="../x">x</a>`, `<a href="https://site.example/x">x</a>`},
		{"no scheme", `<img src="//cdn.example/x.png" alt="x">`, `<img src="https://cdn.example/x.png" alt="x">`},
		{"mail", `<a href="mailto:a@b">a</a>`, `<a href="mailto:a@b">a</a>`},
		{"other site", `<a href="https://other/x">x</a>`, `<a href="https://other/x">x</a>`},
		{"absolute kept as written", `<a href="HTTPS://other.example/a b">x</a>`, `<a href="HTTPS://other.example/a b">x</a>`},
		{"cite", `<blockquote cite="q">q</blockquote>`, `<blockquote cite="https://site.example/notes/q">q</blockquote>`},
		{"poster", `<video poster="p.jpg" src="v.mp4"></video>`, `<video poster="https://site.example/notes/p.jpg" src="https://site.example/notes/v.mp4"></video>`},
		{
			"srcset of two",
			`<img srcset="a.png 1x, /b.png 2x" src="a.png">`,
			`<img srcset="https://site.example/notes/a.png 1x, https://site.example/b.png 2x" src="https://site.example/notes/a.png">`,
		},
		{"srcset without spaces is one address", `<img srcset="a.png,b.png">`, `<img srcset="https://site.example/notes/a.png,b.png">`},
		{"srcset without descriptors", `<img srcset="a.png, b.png,">`, `<img srcset="https://site.example/notes/a.png, https://site.example/notes/b.png">`},
		{"srcset with parentheses", `<img srcset="a.png f(1,2), b.png">`, `<img srcset="https://site.example/notes/a.png f(1,2), https://site.example/notes/b.png">`},
		{"srcset with a comma in a url", `<img srcset="a,b.png 1x">`, `<img srcset="https://site.example/notes/a,b.png 1x">`},
		{"a tag cut off at the end", `<p>text</p><a href="/x`, `<p>text</p>`},
		{"surrounding space", `<a href=" /x ">x</a>`, `<a href="https://site.example/x">x</a>`},
		{
			"text and other attributes untouched",
			`<p class='c' title="/x">see /x &amp; <code>href="/y"</code></p><!-- <a href="/z"> -->`,
			`<p class='c' title="/x">see /x &amp; <code>href="/y"</code></p><!-- <a href="/z"> -->`,
		},
		{"untouched tag keeps its form", `<A HREF='https://a.example/'>A</A>`, `<A HREF='https://a.example/'>A</A>`},
		{"other attributes in a changed tag", `<a class="x" href="/x" title="&quot;q&quot;">x</a>`, `<a class="x" href="https://site.example/x" title="&#34;q&#34;">x</a>`},
		{"no address", `<a href="%zz">x</a>`, `<a href="%zz">x</a>`},
		{"MathML", `<math><mi href="/m">x</mi></math>`, `<math><mi href="https://site.example/m">x</mi></math>`},
		{"empty", ``, ``},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := feed.Absolute(c.in, page(t))
			if err != nil {
				t.Fatalf("Absolute(%q): %v", c.in, err)
			}
			if got != c.want {
				t.Errorf("Absolute(%q)\n got %q\nwant %q", c.in, got, c.want)
			}
		})
	}
}

func TestAbsoluteNeedsAnAbsolutePage(t *testing.T) {
	for _, p := range []*url.URL{nil, {Path: "/notes/post"}, {Scheme: "https", Path: "/x"}} {
		if _, err := feed.Absolute(`<a href="/x">x</a>`, p); !errors.Is(err, feed.ErrPageNotAbsolute) {
			t.Errorf("Absolute with page %v: %v, want ErrPageNotAbsolute", p, err)
		}
	}
}
