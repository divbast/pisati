// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieauth

import (
	"bytes"
	"net/url"
	"strings"

	"github.com/peterhellberg/link"
	"golang.org/x/net/html"
)

func clientLinks(base *url.URL, headers []string, body []byte) Client {
	c := Client{Fetched: true}
	for _, header := range headers {
		for header != "" {
			var value string
			value, header = cutLink(header)
			for _, item := range link.Parse(value) {
				if redirectRel(item.Rel) {
					addLink(&c, base, item.URI)
				}
			}
			if len(c.Redirects) >= MaxRedirects {
				return c
			}
		}
	}
	z := html.NewTokenizer(bytes.NewReader(body))
	for len(c.Redirects) < MaxRedirects {
		switch z.Next() {
		case html.TextToken, html.EndTagToken, html.CommentToken, html.DoctypeToken:
			continue
		case html.ErrorToken:
			return c
		case html.StartTagToken, html.SelfClosingTagToken:
			if href, ok := redirectHref(z.Token()); ok {
				addLink(&c, base, href)
			}
		}
	}
	return c
}

func redirectHref(tag html.Token) (string, bool) {
	if tag.Data != "link" {
		return "", false
	}
	var rel, href string
	var found bool
	for _, a := range tag.Attr {
		switch a.Key {
		case "rel":
			rel = a.Val
		case "href":
			href, found = a.Val, true
		}
	}
	return href, found && redirectRel(rel)
}

func redirectRel(rel string) bool {
	for field := range strings.FieldsSeq(rel) {
		if strings.EqualFold(field, "redirect_uri") {
			return true
		}
	}
	return false
}

func addLink(c *Client, base *url.URL, raw string) {
	c.declared = true
	if strings.ContainsAny(raw, "#\\ ") {
		return
	}
	u, err := url.Parse(raw)
	// ResolveReference removes dot segments, so check them before resolving.
	if err != nil || !validPath(u) {
		return
	}
	if !u.IsAbs() {
		raw = base.ResolveReference(u).String()
	}
	addRedirect(c, raw)
}

// cutLink separates link-values before link.Parse indexes them by relation.
// Otherwise a later redirect_uri would replace the earlier one.
func cutLink(s string) (string, string) {
	var end byte
	for i := 0; i < len(s); i++ {
		switch {
		case end == '"' && s[i] == '\\':
			i++
		case end != 0:
			if s[i] == end {
				end = 0
			}
		case s[i] == '<':
			end = '>'
		case s[i] == '"':
			end = '"'
		case s[i] == ',':
			return s[:i], s[i+1:]
		}
	}
	return s, ""
}
