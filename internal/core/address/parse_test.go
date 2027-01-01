// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package address_test

import (
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/site"
)

// parseRow is a path and what Parse makes of it in a mode, with ownName
// as the single blog's name.
type parseRow struct {
	mode site.Mode
	path string
	want address.Address
}

func check(t *testing.T, rows []parseRow) {
	t.Helper()
	own := mustName(t, ownName)
	for _, r := range rows {
		got, ok := address.Parse(r.mode, own, r.path)
		if r.want == nil {
			if ok || got != nil {
				t.Errorf("%s: Parse(%q) = %#v, %t; want it refused", r.mode, r.path, got, ok)
			}
			continue
		}
		if !ok || got != r.want {
			t.Errorf("%s: Parse(%q) = %#v, %t; want %#v", r.mode, r.path, got, ok, r.want)
		}
	}
}

func TestParseTable(t *testing.T) {
	ann, bob := mustName(t, ownName), mustName(t, "bob")
	cjk, hello := mustSlug(t, cjkSlug), mustSlug(t, "hello-world")
	space, cafe := mustTag(t, "foo bar"), mustTag(t, "café")
	two, nine := mustPage(t, 2), mustPage(t, 999_999)
	multi, single := site.ModeMulti, site.ModeSingle
	check(t, []parseRow{
		{multi, "/", address.Root{}},
		{multi, "/bob/", address.BlogHome{Blog: bob}},
		{multi, "/bob/page/2", address.BlogHome{Blog: bob, Page: two}},
		{multi, "/bob/page/999999", address.BlogHome{Blog: bob, Page: nine}},
		{multi, "/bob/hello-world", address.Post{Blog: bob, Slug: hello}},
		{multi, "/bob/" + cjkPath, address.Post{Blog: bob, Slug: cjk}},
		{multi, "/bob/tag/caf%C3%A9", address.Tag{Blog: bob, Tag: cafe}},
		{multi, "/bob/tag/foo%20bar", address.Tag{Blog: bob, Tag: space}},
		{multi, "/bob/tag/foo%20bar/page/2", address.Tag{Blog: bob, Tag: space, Page: two}},
		{multi, "/bob/tag/a%E1%8E%A0", address.Tag{Blog: bob, Tag: mustTag(t, "a\u13A0")}},
		{multi, "/bob/tag/l%C2%B7a", address.Tag{Blog: bob, Tag: mustTag(t, "l\u00B7a")}},
		{multi, "/bob/archive", address.Archive{Blog: bob}},
		{multi, "/bob/archive/page/2", address.Archive{Blog: bob, Page: two}},
		{multi, "/bob/feed/atom", address.BlogFeed{Blog: bob, Format: address.FeedAtom}},
		{multi, "/bob/feed/rss", address.BlogFeed{Blog: bob, Format: address.FeedRSS}},
		{multi, "/bob/tag/caf%C3%A9/feed/rss", address.BlogFeed{Blog: bob, Tag: cafe, Format: address.FeedRSS}},
		{multi, "/bob/search", address.BlogSearch{Blog: bob}},
		{multi, "/bob/unlock", address.Unlock{Blog: bob}},
		{multi, "/read", address.Reader{}},
		{multi, "/read/page/2", address.Reader{Page: two}},
		{multi, "/read/tag/foo%20bar", address.Reader{Tag: space}},
		{multi, "/read/tag/foo%20bar/page/2", address.Reader{Tag: space, Page: two}},
		{multi, "/read/feed/atom", address.ReaderFeed{Format: address.FeedAtom}},
		{multi, "/read/feed/rss", address.ReaderFeed{Format: address.FeedRSS}},
		{multi, "/read/search", address.ReaderSearch{}},
		{multi, "/sitemap.xml", address.Sitemap{}},
		{multi, "/sitemap-1.xml", address.Sitemap{Part: mustPart(t, 1)}},
		{multi, "/sitemap-99999.xml", address.Sitemap{Part: mustPart(t, 99_999)}},
		{multi, "/robots.txt", address.Robots{}},
		// An address may spell a character with a percent sign even where
		// it needs none.
		{multi, "/%62ob/hello%2Dworld", address.Post{Blog: bob, Slug: hello}},

		{single, "/", address.BlogHome{Blog: ann}},
		{single, "/page/2", address.BlogHome{Blog: ann, Page: two}},
		{single, "/hello-world", address.Post{Blog: ann, Slug: hello}},
		{single, "/" + cjkPath, address.Post{Blog: ann, Slug: cjk}},
		{single, "/bob", address.Post{Blog: ann, Slug: mustSlug(t, "bob")}},
		{single, "/tag/caf%C3%A9", address.Tag{Blog: ann, Tag: cafe}},
		{single, "/tag/foo%20bar", address.Tag{Blog: ann, Tag: space}},
		{single, "/tag/foo%20bar/page/2", address.Tag{Blog: ann, Tag: space, Page: two}},
		{single, "/archive", address.Archive{Blog: ann}},
		{single, "/archive/page/2", address.Archive{Blog: ann, Page: two}},
		{single, "/feed/atom", address.BlogFeed{Blog: ann, Format: address.FeedAtom}},
		{single, "/feed/rss", address.BlogFeed{Blog: ann, Format: address.FeedRSS}},
		{single, "/tag/caf%C3%A9/feed/atom", address.BlogFeed{Blog: ann, Tag: cafe, Format: address.FeedAtom}},
		{single, "/search", address.BlogSearch{Blog: ann}},
		{single, "/unlock", address.Unlock{Blog: ann}},
		{single, "/sitemap.xml", address.Sitemap{}},
		{single, "/sitemap-2.xml", address.Sitemap{Part: mustPart(t, 2)}},
		{single, "/robots.txt", address.Robots{}},
	})
}

func TestParseIgnoresOwnInMultiMode(t *testing.T) {
	bob := mustName(t, "bob")
	for _, own := range []blog.Name{{}, mustName(t, ownName)} {
		got, ok := address.Parse(site.ModeMulti, own, "/bob/")
		if !ok || got != (address.BlogHome{Blog: bob}) {
			t.Errorf("Parse(multi, %q, /bob/) = %#v, %t", own, got, ok)
		}
	}
}

func TestParseRedirectsToTheOneForm(t *testing.T) {
	ann, bob := mustName(t, ownName), mustName(t, "bob")
	hello, cjk := mustSlug(t, "hello-world"), mustSlug(t, cjkSlug)
	gopher, strasse := mustTag(t, "gopher"), mustTag(t, "strasse")
	three := mustPage(t, 3)
	multi, single := site.ModeMulti, site.ModeSingle
	to := func(a address.Address) address.Address { return address.Redirect{To: a} }
	check(t, []parseRow{
		{multi, "/bob", to(address.BlogHome{Blog: bob})},
		{multi, "/bob/hello-world/", to(address.Post{Blog: bob, Slug: hello})},
		{multi, "/bob/" + cjkPath + "/", to(address.Post{Blog: bob, Slug: cjk})},
		{multi, "/bob/page/1", to(address.BlogHome{Blog: bob})},
		{multi, "/bob/archive/page/1", to(address.Archive{Blog: bob})},
		{multi, "/bob/tag/gopher/page/1", to(address.Tag{Blog: bob, Tag: gopher})},
		{multi, "/bob/tag/Gopher", to(address.Tag{Blog: bob, Tag: gopher})},
		{multi, "/bob/tag/%23gopher", to(address.Tag{Blog: bob, Tag: gopher})},
		{multi, "/bob/tag/Stra%C3%9Fe/page/3", to(address.Tag{Blog: bob, Tag: strasse, Page: three})},
		{multi, "/bob/tag/GOPHER/page/1", to(address.Tag{Blog: bob, Tag: gopher})},
		{multi, "/bob/tag/Gopher/feed/rss", to(address.BlogFeed{Blog: bob, Tag: gopher, Format: address.FeedRSS})},
		{multi, "/bob/tag/a%EA%AD%B0", to(address.Tag{Blog: bob, Tag: mustTag(t, "a\u13A0")})},
		{multi, "/bob/tag/%C5%80a", to(address.Tag{Blog: bob, Tag: mustTag(t, "l\u00B7a")})},
		{multi, "/read/page/1", to(address.Reader{})},
		{multi, "/read/tag/Gopher", to(address.Reader{Tag: gopher})},
		{multi, "/read/tag/gopher/page/1", to(address.Reader{Tag: gopher})},

		{single, "/hello-world/", to(address.Post{Blog: ann, Slug: hello})},
		{single, "/page/1", to(address.BlogHome{Blog: ann})},
		{single, "/archive/page/1", to(address.Archive{Blog: ann})},
		{single, "/tag/Gopher", to(address.Tag{Blog: ann, Tag: gopher})},
		{single, "/tag/Gopher/page/3", to(address.Tag{Blog: ann, Tag: gopher, Page: three})},
	})
}

func TestParseRefuses(t *testing.T) {
	multi, single := site.ModeMulti, site.ModeSingle
	var rows []parseRow
	for _, p := range []string{
		// The brief's rows, with a blog name ParseName takes where the
		// row's reason is not the name.
		"/a/b/c/d/e/f", "/bob/b/c/d/e/f", "/A/", "/Bob/", "/bob/page/0", "/bob/page/01",
		"/bob/page/1000000", "/bob/feed/json", "/sitemap-0.xml", "/a/\x00", "/bob/\x00", "/bob/%00",
		// Not a path, or not one form of one.
		"", "bob", "//", "/bob//", "/bob/hello-world//", "/bob/archive/", "/bob/search/",
		"/bob/tag", "/bob/tag/", "/bob/tag/gopher/", "/bob/feed", "/bob/feed/", "/bob/feed/Atom",
		"/bob/page", "/bob/page/", "/bob/page/2/", "/bob/page/x", "/bob/archive/page",
		"/bob/tag/gopher/page/0", "/bob/tag/gopher/feed/json", "/bob/tag/gopher/rss", "/bob/x/y",
		"/bob/hello-world/x", "/bob/archive/x/2", "/bob/tag/gopher/page/2/x",
		// A name or a slug their parsers refuse, or would spell otherwise.
		"/admin/", "/read/x", "/x/", "/bob/Hello-World", "/bob/hello world", "/bob/tag", "/bob/login",
		"/bob/unlock/x", "/bob/-x", "/bob/" + strings.Repeat("a", 101),
		// A tag that is no tag.
		"/bob/tag/%23", "/bob/tag/a%2Fb", "/bob/tag/" + strings.Repeat("a", address.MaxTagKeyRunes+1),
		// Escapes that do not decode, or decode to what no address holds.
		"/bob/%zz", "/bob/%", "/bob/%2F", "/bob%2Fhello", "/bob/%FF", "/bob/\xff", "/bob/hello%0A",
		"/bob/tag/a%7F", "/bob/tag/a%C2%85",
		// The reader's forms that are not.
		"/read/", "/read/page/1x", "/read/feed/json", "/read/search/", "/read/tag/", "/read/x/y",
		"/read/tag/gopher/feed/rss", "/read/archive", "/read/tag/gopher/page/2/x",
		// The sitemap's.
		"/sitemap-100000.xml", "/sitemap-01.xml", "/sitemap-.xml", "/sitemap-1.xm", "/sitemap-x.xml",
		"/sitemap.xml/", "/robots.txt/", "/sitemap", "/Robots.txt",
	} {
		rows = append(rows, parseRow{multi, p, nil})
	}
	for _, p := range []string{
		"/read/", "/read", "/page/0", "/page/01", "//", "/x/y/z/w/v/u", "/Hello", "/login",
		"/tag/", "/feed/json", "/archive/", "/hello-world//", "/sitemap-0.xml",
	} {
		rows = append(rows, parseRow{single, p, nil})
	}
	check(t, rows)
}

func TestParseSingleWithNoBlog(t *testing.T) {
	for _, p := range []string{"/", "/hello-world", "/page/2", "/tag/gopher", "/feed/atom", "/unlock"} {
		if got, ok := address.Parse(site.ModeSingle, blog.Name{}, p); ok {
			t.Errorf("Parse(single, none, %q) = %#v, true; want it refused", p, got)
		}
	}
	for p, want := range map[string]address.Address{
		"/robots.txt":    address.Robots{},
		"/sitemap.xml":   address.Sitemap{},
		"/sitemap-3.xml": address.Sitemap{Part: mustPart(t, 3)},
	} {
		if got, ok := address.Parse(site.ModeSingle, blog.Name{}, p); !ok || got != want {
			t.Errorf("Parse(single, none, %q) = %#v, %t; want %#v", p, got, ok, want)
		}
	}
}

func TestSingleModeHasNoReader(t *testing.T) {
	own := mustName(t, ownName)
	for _, p := range []string{
		"/read", "/read/", "/read/page/2", "/read/tag/gopher", "/read/tag/gopher/page/2",
		"/read/feed/atom", "/read/feed/rss", "/read/search",
	} {
		if got, ok := address.Parse(site.ModeSingle, own, p); ok {
			t.Errorf("Parse(single, %q) = %#v, true; want it refused", p, got)
		}
	}
	if got, ok := address.Parse(site.ModeSingle, own, "/"); !ok || got != (address.BlogHome{Blog: own}) {
		t.Errorf("Parse(single, /) = %#v, %t; want the blog's home", got, ok)
	}
}

func TestParseUnknownMode(t *testing.T) {
	if got, ok := address.Parse(site.Mode(9), mustName(t, ownName), "/"); ok {
		t.Errorf("Parse(mode 9, /) = %#v, true; want it refused", got)
	}
}
