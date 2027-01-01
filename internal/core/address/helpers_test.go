// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package address_test

import (
	"testing"

	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/post"
)

// The names the tests' addresses hold. None is one of the fixed words of
// an address, so a pattern that held one would show.
const (
	ownName = "ann"
	cjkSlug = "你好世界"
	// cjkPath is cjkSlug as a path writes it.
	cjkPath = "%E4%BD%A0%E5%A5%BD%E4%B8%96%E7%95%8C"
)

func mustName(t testing.TB, s string) blog.Name {
	t.Helper()
	n, err := blog.ParseName(s)
	if err != nil {
		t.Fatalf("blog.ParseName(%q): %v", s, err)
	}
	return n
}

func mustSlug(t testing.TB, s string) post.Slug {
	t.Helper()
	sl, err := post.ParseSlug(s)
	if err != nil || sl.String() != s {
		t.Fatalf("post.ParseSlug(%q) = %q, %v", s, sl, err)
	}
	return sl
}

func mustTag(t testing.TB, s string) address.TagKey {
	t.Helper()
	k, ok := address.ParseTagKey(s)
	if !ok {
		t.Fatalf("ParseTagKey(%q) refused it", s)
	}
	return k
}

func mustPage(t testing.TB, n int) address.PageNumber {
	t.Helper()
	p, ok := address.PageNumberOf(n)
	if !ok {
		t.Fatalf("PageNumberOf(%d) refused it", n)
	}
	return p
}

func mustPart(t testing.TB, n int) address.SitemapPart {
	t.Helper()
	p, ok := address.SitemapPartOf(n)
	if !ok {
		t.Fatalf("SitemapPartOf(%d) refused it", n)
	}
	return p
}
