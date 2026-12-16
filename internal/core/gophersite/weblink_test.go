// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gophersite_test

import (
	"net/url"
	"strings"
	"testing"
	"unicode"

	"github.com/divbast/pisati/internal/core/gophersite"
)

// text is the visitor text of the URL: page.
var text = gophersite.WebLinkText{Title: "Web link", Lead: "This link leads to a web page:"}

// checkPage fails t when page holds a control character but LF, or the
// raw markup.
func checkPage(t *testing.T, name string, page []byte) {
	t.Helper()
	for _, r := range string(page) {
		if r != '\n' && unicode.IsControl(r) {
			t.Errorf("%s: page holds control character %U", name, r)
		}
	}
	if strings.Contains(string(page), "<script>") || strings.Contains(string(page), `"><`) {
		t.Errorf("%s: page holds raw markup from the address:\n%s", name, page)
	}
}

// TestWebLinkPage writes the page a URL: selector answers with, the
// address escaped.
func TestWebLinkPage(t *testing.T) {
	tests := []struct {
		name, raw, want string
	}{
		{"plain", "https://example.org/mia/", `<a href="https://example.org/mia/">https://example.org/mia/</a>`},
		{"markup in the path", `https://example.org/"><script>`, `https://example.org/%22%3E%3Cscript%3E`},
		{"markup in the query", `https://example.org/?q="><script>`, `https://example.org/?q=&#34;&gt;&lt;script&gt;`},
		{"markup in the host", `http://"><script>.example/`, `http://&#34;&gt;&lt;script&gt;.example/`},
	}
	for _, tt := range tests {
		l, ok := gophersite.ParseSelector(0, blogName(t, "mia"), "URL:"+tt.raw)
		if !ok {
			t.Errorf("%s: ParseSelector refused %q", tt.name, tt.raw)
			continue
		}
		wl, isLink := l.(gophersite.WebLink)
		if !isLink {
			t.Errorf("%s: ParseSelector gave %#v, not a WebLink", tt.name, l)
			continue
		}
		page := gophersite.WebLinkPage(wl, text)
		if !strings.Contains(string(page), tt.want) {
			t.Errorf("%s: page lacks %q:\n%s", tt.name, tt.want, page)
		}
		if !strings.Contains(string(page), "<title>Web link</title>") ||
			!strings.Contains(string(page), "<p>This link leads to a web page:</p>") {
			t.Errorf("%s: page lacks its text:\n%s", tt.name, page)
		}
		checkPage(t, tt.name, page)
	}
}

// TestWebLinkPageHoldsNoControl writes no control character from the
// address or the text.
func TestWebLinkPageHoldsNoControl(t *testing.T) {
	u := &url.URL{Scheme: "https", Host: "example.org", Path: "/a\u0085b\x1b", RawQuery: "q=1"}
	l, ok := gophersite.WebLinkTo(u)
	if !ok {
		t.Fatalf("WebLinkTo(%q) refused it", u)
	}
	page := gophersite.WebLinkPage(l, gophersite.WebLinkText{Title: "Web\x1b[2Jlink", Lead: "a\u009bb\tc"})
	checkPage(t, "controls", page)
	if !strings.Contains(string(page), "/a%C2%85b%1B?q=1") {
		t.Errorf("the address is not percent-encoded:\n%s", page)
	}
}

// TestWebLinkToRefuses refuses every address but an http or https one
// with a host and no user.
func TestWebLinkToRefuses(t *testing.T) {
	if _, ok := gophersite.WebLinkTo(nil); ok {
		t.Error("WebLinkTo(nil) = true")
	}
	for _, raw := range []string{
		"javascript:alert(1)",
		"file:///etc/passwd",
		"gopher://example.org/1/",
		"https://user:pass@example.org/",
		"mailto:me@example.org",
	} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("url.Parse(%q): %v", raw, err)
		}
		if _, ok := gophersite.WebLinkTo(u); ok {
			t.Errorf("WebLinkTo(%q) = true", raw)
		}
	}
	host := &url.URL{Scheme: "https", Host: "ex\u0085ample.org"}
	if l, ok := gophersite.WebLinkTo(host); ok {
		checkPage(t, "control in the host", gophersite.WebLinkPage(l, text))
	}
}

// TestWebLinkURLIsACopy returns the link's address as a copy, which the
// caller may change without changing the link.
func TestWebLinkURLIsACopy(t *testing.T) {
	l := linkTo(t, "https://example.org/a")
	l.URL().Path = "/b"
	if got := l.URL().String(); got != "https://example.org/a" {
		t.Errorf("URL() = %q after a change to a copy", got)
	}
}

// TestWebLinkPagePanicsOnTheZeroLink panics on a link WebLinkTo never
// gives.
func TestWebLinkPagePanicsOnTheZeroLink(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("WebLinkPage did not panic")
		}
	}()
	_ = gophersite.WebLinkPage(gophersite.WebLink{}, text)
}
