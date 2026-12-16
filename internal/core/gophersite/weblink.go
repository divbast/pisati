// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gophersite

import (
	"html"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

// WebLink is a web page a menu links to, with a URL: selector: an http
// or https address with a host and no user name or password, holding no
// control, space or format character. Only WebLinkTo and ParseSelector
// make a valid WebLink; the zero WebLink is invalid, and Selector and
// WebLinkPage panic on it.
type WebLink struct {
	u url.URL
}

// WebLinkTo returns the web link to u and true, or the zero WebLink and
// false when u is nil or is not an address a WebLink may hold.
func WebLinkTo(u *url.URL) (WebLink, bool) {
	if u == nil {
		return WebLink{}, false
	}
	return parseWebLink(u.String())
}

// URL returns a copy of the link's address.
func (l WebLink) URL() *url.URL {
	u := l.u
	return &u
}

// valid reports whether WebLinkTo or ParseSelector made l.
func (l WebLink) valid() bool {
	return l.u.Host != ""
}

// parseWebLink reads raw as a web link's address. It keeps the address
// as url.URL writes it, once that form reads back as itself, so a
// link's selector always parses to the same link.
func parseWebLink(raw string) (WebLink, bool) {
	if !linkText(raw) {
		return WebLink{}, false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return WebLink{}, false
	}
	s := u.String()
	c, err := url.Parse(s)
	switch {
	case err != nil || c.String() != s || !linkText(s):
		return WebLink{}, false
	case c.Scheme != "http" && c.Scheme != "https":
		return WebLink{}, false
	case c.Opaque != "" || c.Host == "" || c.User != nil:
		return WebLink{}, false
	}
	return WebLink{u: *c}, true
}

// linkText reports whether s is UTF-8 and holds no control character,
// space or format character, which could move a terminal's cursor or
// reorder its line.
func linkText(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r) || unicode.Is(unicode.Cf, r)
	})
}

// WebLinkText is the visitor text of the page a URL: selector answers
// with.
type WebLinkText struct {
	// Title is the page's title.
	Title string
	// Lead is the sentence before the link.
	Lead string
}

// WebLinkPage returns the HTML page a URL: selector answers with: the
// title, the lead, and the address as a link, all escaped. It does not
// send the reader on by itself. Its only control characters are the
// line breaks it writes: the address holds none, and any in w is left
// out.
func WebLinkPage(l WebLink, w WebLinkText) []byte {
	if !l.valid() {
		panic("gophersite: the WebLink was not made by WebLinkTo, which is a bug in Pisati")
	}
	addr := html.EscapeString(l.u.String())
	var b strings.Builder
	b.WriteString("<!DOCTYPE html>\n<html>\n<head>\n<meta charset=\"utf-8\">\n")
	b.WriteString("<title>" + html.EscapeString(oneLine(w.Title)) + "</title>\n</head>\n<body>\n")
	b.WriteString("<p>" + html.EscapeString(oneLine(w.Lead)) + "</p>\n")
	b.WriteString("<p><a href=\"" + addr + "\">" + addr + "</a></p>\n</body>\n</html>\n")
	return []byte(b.String())
}
