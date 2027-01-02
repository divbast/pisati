// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package feed

import (
	"errors"
	"net/url"
	"strings"

	"golang.org/x/net/html"
)

// ErrPageNotAbsolute is the error Absolute returns for a page that is
// nil or has no scheme or host.
var ErrPageNotAbsolute = errors.New("feed: the page's address is not absolute")

// asciiSpace is HTML's ASCII whitespace, which a URL attribute's value
// may start or end with.
const asciiSpace = "\t\n\f\r "

// Absolute returns content, HTML, with the value of every href, src,
// cite and poster attribute, and each address in a srcset, resolved
// against page as RFC 3986 says, so the HTML reads the same away from
// page. An in-page link, #…, becomes page with that fragment. A value
// that already has a scheme, or that is not an address, is left as it
// is. A tag with nothing to resolve, and all text, comments and other
// markup, are copied byte for byte; a tag with something resolved is
// written again in x/net/html's form. A tag that the end of content cuts
// off is left out, as a browser leaves it out, so that it cannot take in
// what is written after it. It returns ErrPageNotAbsolute for a page with
// no scheme or host.
func Absolute(content string, page *url.URL) (string, error) {
	if page == nil || page.Scheme == "" || page.Host == "" {
		return "", ErrPageNotAbsolute
	}
	var b strings.Builder
	b.Grow(len(content))
	z := html.NewTokenizer(strings.NewReader(content))
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			// The reader is a string, so the only error is its end.
			return b.String(), nil
		}
		raw := string(z.Raw())
		if tt != html.StartTagToken && tt != html.SelfClosingTagToken {
			b.WriteString(raw)
			continue
		}
		tok := z.Token()
		if !resolveAttrs(tok.Attr, page) {
			b.WriteString(raw)
			continue
		}
		b.WriteString(tok.String())
	}
}

// resolveAttrs resolves, in place, each address attrs holds against
// page, and reports whether any changed.
func resolveAttrs(attrs []html.Attribute, page *url.URL) bool {
	changed := false
	for i, a := range attrs {
		var v string
		switch a.Key {
		case "href", "src", "cite", "poster":
			v = resolve(a.Val, page)
		case "srcset":
			v = resolveSrcset(a.Val, page)
		default:
			continue
		}
		if v != a.Val {
			attrs[i].Val = v
			changed = true
		}
	}
	return changed
}

// resolve returns ref resolved against page, or ref itself when it has
// a scheme already or is not an address.
func resolve(ref string, page *url.URL) string {
	u, err := url.Parse(strings.Trim(ref, asciiSpace))
	if err != nil || u.Scheme != "" {
		return ref
	}
	return page.ResolveReference(u).String()
}

// resolveSrcset returns a srcset's value with each candidate's address
// resolved against page, read as HTML's srcset parsing reads it: an
// address runs to the next whitespace, less any commas it ends with, and
// its descriptors run to the next comma outside parentheses. A value
// with nothing to resolve is returned as it is.
func resolveSrcset(set string, page *url.URL) string {
	var parts []string
	changed := false
	for rest := set; ; {
		rest = strings.TrimLeft(rest, asciiSpace+",")
		if rest == "" {
			break
		}
		end := strings.IndexAny(rest, asciiSpace)
		if end < 0 {
			end = len(rest)
		}
		addr := rest[:end]
		rest = rest[end:]
		descriptors := ""
		if trimmed := strings.TrimRight(addr, ","); trimmed != addr {
			addr = trimmed
		} else {
			descriptors, rest = cutDescriptors(rest)
		}
		resolved := resolveSrcsetAddress(addr, page)
		changed = changed || resolved != addr
		parts = append(parts, strings.Trim(resolved+" "+descriptors, asciiSpace))
	}
	if !changed {
		return set
	}
	return strings.Join(parts, ", ")
}

// resolveSrcsetAddress resolves a srcset candidate's address against
// page, with any comma the result ends with written as %2C. Resolving can
// leave a comma at the end, as 0,# becomes .../0, when the empty fragment
// is dropped, and srcset parsing would take that comma for a separator.
func resolveSrcsetAddress(addr string, page *url.URL) string {
	resolved := resolve(addr, page)
	kept := strings.TrimRight(resolved, ",")
	return kept + strings.Repeat("%2C", len(resolved)-len(kept))
}

// cutDescriptors splits s, which follows a srcset candidate's address,
// at its first comma outside parentheses, and returns the descriptors
// before it, trimmed, and what follows the comma.
func cutDescriptors(s string) (descriptors, rest string) {
	depth := 0
	for i := range len(s) {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth = max(depth-1, 0)
		case ',':
			if depth == 0 {
				return strings.Trim(s[:i], asciiSpace), s[i+1:]
			}
		}
	}
	return strings.Trim(s, asciiSpace), ""
}
