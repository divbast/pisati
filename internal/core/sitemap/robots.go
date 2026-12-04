// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package sitemap

import "strings"

// Hide says what robots.txt asks crawlers to stay out of. The zero value
// is HideListed.
type Hide int

const (
	// HideListed asks crawlers to leave only the listed paths alone.
	HideListed Hide = iota
	// HideAll asks crawlers to leave the whole site alone.
	HideAll
)

// RobotsInput is what Robots writes.
type RobotsInput struct {
	// Sitemap is the sitemap's absolute address; empty writes no line.
	Sitemap string
	// Disallow lists the paths to leave alone, each starting with a slash.
	Disallow []string
	// All, when HideAll, replaces Disallow and Sitemap with one rule.
	All Hide
}

// DisallowedPaths returns the paths robots.txt asks crawlers to leave
// alone, as approved. Robots writes each so that it covers that page and
// what lies under it, and nothing else.
func DisallowedPaths() []string {
	return []string{
		"/account", "/blogs", "/posts", "/enrol", "/invite", "/link", "/login",
		"/logout", "/oidc", "/setup", "/signup", "/share/", "/_/", "/read/search",
	}
}

// Robots writes robots.txt (served as text/plain; charset=utf-8): the rule
// for every crawler, then the sitemap's address.
//
// A rule matches by prefix (RFC 9309), so "/blogs" alone would also hide a
// public blog called "blogsmith". A path that does not end in a slash is
// therefore written twice, as "/blogs$" (that page only) and "/blogs/"
// (what lies under it). One that ends in a slash is written once. An
// empty path is dropped, and a value never spans two lines.
func Robots(in RobotsInput) []byte {
	var b strings.Builder
	b.WriteString("User-agent: *\n")
	if in.All == HideAll {
		b.WriteString("Disallow: /\n")
		return []byte(b.String())
	}
	for _, p := range in.Disallow {
		p = oneLine(p)
		switch {
		case p == "":
		case strings.HasSuffix(p, "/"):
			b.WriteString("Disallow: " + p + "\n")
		default:
			b.WriteString("Disallow: " + p + "$\nDisallow: " + p + "/\n")
		}
	}
	if s := oneLine(in.Sitemap); s != "" {
		b.WriteString("Sitemap: " + s + "\n")
	}
	return []byte(b.String())
}

// oneLine returns s without its control characters, so that a value can't
// end its line and begin another.
func oneLine(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
}
