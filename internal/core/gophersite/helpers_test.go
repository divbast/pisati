// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gophersite_test

import (
	"net/url"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/gophersite"
	"github.com/pisati-platform/pisati/internal/core/post"
)

// miaBlog returns the blog name mia, failing t when it is none.
func miaBlog(t testing.TB) blog.Name {
	t.Helper()
	n, err := blog.ParseName("mia")
	if err != nil {
		t.Fatalf("blog.ParseName(mia): %v", err)
	}
	return n
}

// slugOf returns the slug s, failing t when it is none.
func slugOf(t testing.TB, s string) post.Slug {
	t.Helper()
	sl, err := post.ParseSlug(s)
	if err != nil {
		t.Fatalf("post.ParseSlug(%q): %v", s, err)
	}
	return sl
}

// tagKey returns the tag key s, failing t when it is none.
func tagKey(t testing.TB, s string) address.TagKey {
	t.Helper()
	k, ok := address.ParseTagKey(s)
	if !ok {
		t.Fatalf("address.ParseTagKey(%q) refused it", s)
	}
	return k
}

// pageOf returns page n, failing t when it is none.
func pageOf(t testing.TB, n int) address.PageNumber {
	t.Helper()
	p, ok := address.PageNumberOf(n)
	if !ok {
		t.Fatalf("address.PageNumberOf(%d) refused it", n)
	}
	return p
}

// linkTo returns the web link to raw, failing t when it is none.
func linkTo(t testing.TB, raw string) gophersite.WebLink {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("url.Parse(%q): %v", raw, err)
	}
	l, ok := gophersite.WebLinkTo(u)
	if !ok {
		t.Fatalf("WebLinkTo(%q) refused it", raw)
	}
	return l
}

// clean reports whether s is UTF-8 with no control character, as every
// menu field must be.
func clean(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl)
}

// hasDirection reports whether s holds a directional formatting
// character.
func hasDirection(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool {
		return r == '\u061C' || r == '\u200E' || r == '\u200F' ||
			(r >= '\u202A' && r <= '\u202E') || (r >= '\u2066' && r <= '\u2069')
	})
}

// looksBlank reports whether s shows nothing a reader can see: it holds
// only whitespace, default-ignorable characters, format characters,
// marks with nothing to mark, and characters drawn as blanks.
func looksBlank(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool {
		return !unicode.In(r, unicode.White_Space, unicode.Other_Default_Ignorable_Code_Point,
			unicode.Variation_Selector, unicode.Cf, unicode.Mn, unicode.Me, unicode.Mc) &&
			r != '\u2800' && !unicode.IsControl(r)
	})
}
