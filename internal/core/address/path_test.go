// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package address_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/site"
)

// pathRow is an address, its one path in a mode, and its pattern there.
type pathRow struct {
	mode    site.Mode
	a       address.Address
	path    string
	pattern string
}

// pathRows returns every variant but Redirect in each mode it exists in,
// with ownName as the blog, and every field that changes its path set
// and unset.
func pathRows(t *testing.T) []pathRow {
	t.Helper()
	ann := mustName(t, ownName)
	cjk := mustSlug(t, cjkSlug)
	space, cafe := mustTag(t, "foo bar"), mustTag(t, "café")
	two := mustPage(t, 2)
	multi, single := site.ModeMulti, site.ModeSingle
	return []pathRow{
		{multi, address.Root{}, "/", "/{$}"},
		{multi, address.BlogHome{Blog: ann}, "/ann/", "/{blog}/"},
		{multi, address.BlogHome{Blog: ann, Page: two}, "/ann/page/2", "/{blog}/page/{n}"},
		{multi, address.Post{Blog: ann, Slug: cjk}, "/ann/" + cjkPath, "/{blog}/{slug}"},
		{multi, address.Tag{Blog: ann, Tag: space}, "/ann/tag/foo%20bar", "/{blog}/tag/{tag}"},
		{multi, address.Tag{Blog: ann, Tag: cafe, Page: two}, "/ann/tag/caf%C3%A9/page/2", "/{blog}/tag/{tag}/page/{n}"},
		{multi, address.Archive{Blog: ann}, "/ann/archive", "/{blog}/archive"},
		{multi, address.Archive{Blog: ann, Page: two}, "/ann/archive/page/2", "/{blog}/archive/page/{n}"},
		{multi, address.BlogFeed{Blog: ann}, "/ann/feed/atom", "/{blog}/feed/{format}"},
		{multi, address.BlogFeed{Blog: ann, Format: address.FeedRSS}, "/ann/feed/rss", "/{blog}/feed/{format}"},
		{multi, address.BlogFeed{Blog: ann, Tag: space, Format: address.FeedRSS}, "/ann/tag/foo%20bar/feed/rss", "/{blog}/tag/{tag}/feed/{format}"},
		{multi, address.BlogSearch{Blog: ann}, "/ann/search", "/{blog}/search"},
		{multi, address.Unlock{Blog: ann}, "/ann/unlock", "/{blog}/unlock"},
		{multi, address.Reader{}, "/read", "/read"},
		{multi, address.Reader{Page: two}, "/read/page/2", "/read/page/{n}"},
		{multi, address.Reader{Tag: cafe}, "/read/tag/caf%C3%A9", "/read/tag/{tag}"},
		{multi, address.Reader{Tag: space, Page: two}, "/read/tag/foo%20bar/page/2", "/read/tag/{tag}/page/{n}"},
		{multi, address.ReaderFeed{}, "/read/feed/atom", "/read/feed/{format}"},
		{multi, address.ReaderFeed{Format: address.FeedRSS}, "/read/feed/rss", "/read/feed/{format}"},
		{multi, address.ReaderSearch{}, "/read/search", "/read/search"},
		{multi, address.Sitemap{}, "/sitemap.xml", "/sitemap.xml"},
		{multi, address.Sitemap{Part: mustPart(t, 12)}, "/sitemap-12.xml", "/sitemap-{n}.xml"},
		{multi, address.Robots{}, "/robots.txt", "/robots.txt"},

		{single, address.BlogHome{Blog: ann}, "/", "/{$}"},
		{single, address.BlogHome{Blog: ann, Page: two}, "/page/2", "/page/{n}"},
		{single, address.Post{Blog: ann, Slug: cjk}, "/" + cjkPath, "/{slug}"},
		{single, address.Tag{Blog: ann, Tag: space}, "/tag/foo%20bar", "/tag/{tag}"},
		{single, address.Tag{Blog: ann, Tag: cafe, Page: two}, "/tag/caf%C3%A9/page/2", "/tag/{tag}/page/{n}"},
		{single, address.Archive{Blog: ann}, "/archive", "/archive"},
		{single, address.Archive{Blog: ann, Page: two}, "/archive/page/2", "/archive/page/{n}"},
		{single, address.BlogFeed{Blog: ann}, "/feed/atom", "/feed/{format}"},
		{single, address.BlogFeed{Blog: ann, Tag: cafe, Format: address.FeedRSS}, "/tag/caf%C3%A9/feed/rss", "/tag/{tag}/feed/{format}"},
		{single, address.BlogSearch{Blog: ann}, "/search", "/search"},
		{single, address.Unlock{Blog: ann}, "/unlock", "/unlock"},
		{single, address.Sitemap{}, "/sitemap.xml", "/sitemap.xml"},
		{single, address.Sitemap{Part: mustPart(t, 99_999)}, "/sitemap-99999.xml", "/sitemap-{n}.xml"},
		{single, address.Robots{}, "/robots.txt", "/robots.txt"},
	}
}

func TestPathRoundTrips(t *testing.T) {
	own := mustName(t, ownName)
	for _, r := range pathRows(t) {
		p := address.Path(r.mode, r.a)
		if p != r.path {
			t.Errorf("%s: Path(%#v) = %q, want %q", r.mode, r.a, p, r.path)
		}
		if got, ok := address.Parse(r.mode, own, p); !ok || got != r.a {
			t.Errorf("%s: Parse(Path(%#v)) = %#v, %t", r.mode, r.a, got, ok)
		}
	}
}

func TestPathOfARedirectIsItsTarget(t *testing.T) {
	a := address.Post{Blog: mustName(t, ownName), Slug: mustSlug(t, cjkSlug)}
	for _, m := range []site.Mode{site.ModeMulti, site.ModeSingle} {
		if got, want := address.Path(m, address.Redirect{To: a}), address.Path(m, a); got != want {
			t.Errorf("%s: Path(Redirect) = %q, want %q", m, got, want)
		}
	}
}

func TestPathOfAZeroTagIsTheList(t *testing.T) {
	ann := mustName(t, ownName)
	two := mustPage(t, 2)
	for _, tc := range []struct {
		mode site.Mode
		a    address.Address
		want string
	}{
		{site.ModeMulti, address.Tag{Blog: ann, Page: two}, "/ann/page/2"},
		{site.ModeSingle, address.Tag{Blog: ann}, "/"},
	} {
		if got := address.Path(tc.mode, tc.a); got != tc.want {
			t.Errorf("%s: Path(%#v) = %q, want %q", tc.mode, tc.a, got, tc.want)
		}
	}
}

func TestPathPanicsOnAnAddressNoParseGives(t *testing.T) {
	ann := mustName(t, ownName)
	for _, tc := range []struct {
		mode site.Mode
		a    address.Address
	}{
		{site.ModeMulti, nil},
		{site.ModeSingle, nil},
		{site.ModeMulti, address.Post{Blog: ann}},
		{site.ModeSingle, address.Post{Blog: ann}},
		{site.ModeMulti, address.BlogHome{}},
		{site.ModeMulti, address.Unlock{}},
		{site.ModeMulti, address.BlogFeed{Blog: ann, Format: 7}},
		{site.ModeSingle, address.BlogFeed{Blog: ann, Format: 7}},
		{site.ModeMulti, address.ReaderFeed{Format: 7}},
		{site.ModeMulti, address.Redirect{To: address.Post{Blog: ann}}},
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: Path(%#v) did not panic", tc.mode, tc.a)
				}
			}()
			got := address.Path(tc.mode, tc.a)
			t.Errorf("%s: Path(%#v) = %q", tc.mode, tc.a, got)
		}()
	}
}

func TestPatternsHoldNoNameOrSlug(t *testing.T) {
	for _, r := range pathRows(t) {
		got := r.a.Pattern(r.mode)
		if got != r.pattern {
			t.Errorf("%s: %#v.Pattern() = %q, want %q", r.mode, r.a, got, r.pattern)
		}
		for _, s := range []string{ownName, cjkSlug, cjkPath, "foo", "caf", "%", "2", "12", "99999"} {
			if strings.Contains(got, s) {
				t.Errorf("%s: %#v.Pattern() = %q, which holds %q", r.mode, r.a, got, s)
			}
		}
	}
	for _, m := range []site.Mode{site.ModeMulti, site.ModeSingle} {
		redirect := address.Redirect{To: address.Post{Blog: mustName(t, ownName), Slug: mustSlug(t, "hello")}}
		if got := redirect.Pattern(m); got != "/" {
			t.Errorf("%s: Redirect.Pattern() = %q, want /", m, got)
		}
	}
}

// ExamplePath shows a post's one address in each mode.
func ExamplePath() {
	ann, _ := address.Parse(site.ModeMulti, blog.Name{}, "/ann/caf%C3%A9-au-lait")
	fmt.Println(address.Path(site.ModeMulti, ann))
	fmt.Println(ann.Pattern(site.ModeMulti))
	// Output:
	// /ann/caf%C3%A9-au-lait
	// /{blog}/{slug}
}
