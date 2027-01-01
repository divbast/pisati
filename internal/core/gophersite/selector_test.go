// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gophersite_test

import (
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/gophersite"
	"github.com/pisati-platform/pisati/internal/core/site"
)

// TestSelectorRoundTrip writes each place's selector, in both modes, and
// reads it back as the same place.
func TestSelectorRoundTrip(t *testing.T) {
	mia := miaBlog(t)
	sea := tagKey(t, "海")
	long := tagKey(t, strings.Repeat("海", 100))
	tests := []struct {
		name   string
		p      gophersite.Place
		multi  string
		single string
	}{
		{"blog", gophersite.Web{Address: address.BlogHome{Blog: mia}}, "/mia/", "/"},
		{"blog page", gophersite.Web{Address: address.BlogHome{Blog: mia, Page: pageOf(t, 2)}}, "/mia/page/2", "/page/2"},
		{"post", gophersite.Web{Address: address.Post{Blog: mia, Slug: slugOf(t, "lighthouse-keeper")}}, "/mia/lighthouse-keeper", "/lighthouse-keeper"},
		{"page", gophersite.Web{Address: address.Post{Blog: mia, Slug: slugOf(t, "about")}}, "/mia/about", "/about"},
		{"tag in Japanese", gophersite.Web{Address: address.Tag{Blog: mia, Tag: sea}}, "/mia/tag/海", "/tag/海"},
		{"tag page", gophersite.Web{Address: address.Tag{Blog: mia, Tag: sea, Page: pageOf(t, 3)}}, "/mia/tag/海/page/3", "/tag/海/page/3"},
		{"long tag", gophersite.Web{Address: address.Tag{Blog: mia, Tag: long}}, "/mia/tag/" + long.String(), "/tag/" + long.String()},
		{"archive", gophersite.Web{Address: address.Archive{Blog: mia}}, "/mia/archive", "/archive"},
		{"search", gophersite.Web{Address: address.BlogSearch{Blog: mia}}, "/mia/search", "/search"},
		{"tags", gophersite.Tags{Blog: mia}, "/mia/tags", "/tags"},
		{"tags page", gophersite.Tags{Blog: mia, Page: pageOf(t, 4)}, "/mia/tags/page/4", "/tags/page/4"},
		{"caps", gophersite.CapsFile{}, "caps.txt", "caps.txt"},
		{"web link", linkTo(t, "https://example.org/a?b=c"), "URL:https://example.org/a?b=c", "URL:https://example.org/a?b=c"},
	}
	for _, tt := range tests {
		for _, mode := range []struct {
			m    site.Mode
			want string
		}{{site.ModeMulti, tt.multi}, {site.ModeSingle, tt.single}} {
			got := gophersite.Selector(mode.m, tt.p)
			if got != mode.want {
				t.Errorf("%s, %s: Selector = %q, want %q", tt.name, mode.m, got, mode.want)
			}
			if !clean(got) {
				t.Errorf("%s, %s: selector %q holds a control character", tt.name, mode.m, got)
			}
			back, ok := gophersite.ParseSelector(mode.m, mia, got)
			if !ok || back != tt.p {
				t.Errorf("%s, %s: ParseSelector(%q) = %#v, %v; want %#v", tt.name, mode.m, got, back, ok, tt.p)
			}
		}
	}
	if n := len(gophersite.Selector(site.ModeMulti, tests[6].p)); n <= 255 {
		t.Errorf("the long tag's selector is %d bytes, want over 255", n)
	}
}

// TestTopRoundTrip writes the top menu's selectors in multi mode, and in
// single mode before the blog exists, and reads them back.
func TestTopRoundTrip(t *testing.T) {
	tests := []struct {
		m    site.Mode
		p    gophersite.Top
		want string
	}{
		{site.ModeMulti, gophersite.Top{}, "/"},
		{site.ModeMulti, gophersite.Top{Page: pageOf(t, 2)}, "/blogs/page/2"},
		{site.ModeSingle, gophersite.Top{}, "/"},
	}
	for _, tt := range tests {
		got := gophersite.Selector(tt.m, tt.p)
		if got != tt.want {
			t.Errorf("%s: Selector(%#v) = %q, want %q", tt.m, tt.p, got, tt.want)
		}
		back, ok := gophersite.ParseSelector(tt.m, blog.Name{}, got)
		if !ok || back != tt.p {
			t.Errorf("%s: ParseSelector(%q) = %#v, %v; want %#v", tt.m, got, back, ok, tt.p)
		}
	}
}

// TestParseSelector reads selectors as clients send them.
func TestParseSelector(t *testing.T) {
	mia := miaBlog(t)
	sea := address.Tag{Blog: mia, Tag: tagKey(t, "海")}
	home := gophersite.Web{Address: address.BlogHome{Blog: mia}}
	keeper := gophersite.Web{Address: address.Post{Blog: mia, Slug: slugOf(t, "lighthouse-keeper")}}
	tests := []struct {
		name string
		m    site.Mode
		own  blog.Name
		s    string
		want gophersite.Place
	}{
		{"empty", site.ModeMulti, blog.Name{}, "", gophersite.Top{}},
		{"root", site.ModeMulti, blog.Name{}, "/", gophersite.Top{}},
		{"top page", site.ModeMulti, blog.Name{}, "/blogs/page/2", gophersite.Top{Page: pageOf(t, 2)}},
		{"top page 1", site.ModeMulti, blog.Name{}, "/blogs/page/1", gophersite.Top{}},
		{"blog without slash", site.ModeMulti, blog.Name{}, "/mia", home},
		{"blog", site.ModeMulti, blog.Name{}, "/mia/", home},
		{"post", site.ModeMulti, blog.Name{}, "/mia/lighthouse-keeper", keeper},
		{"post with slash", site.ModeMulti, blog.Name{}, "/mia/lighthouse-keeper/", keeper},
		{"tag encoded", site.ModeMulti, blog.Name{}, "/mia/tag/%E6%B5%B7", gophersite.Web{Address: sea}},
		{"tag plain", site.ModeMulti, blog.Name{}, "/mia/tag/海", gophersite.Web{Address: sea}},
		{"tag page 1", site.ModeMulti, blog.Name{}, "/mia/tag/海/page/1", gophersite.Web{Address: sea}},
		{"tags", site.ModeMulti, blog.Name{}, "/mia/tags", gophersite.Tags{Blog: mia}},
		{"tags page", site.ModeMulti, blog.Name{}, "/mia/tags/page/2", gophersite.Tags{Blog: mia, Page: pageOf(t, 2)}},
		{"tags page 1", site.ModeMulti, blog.Name{}, "/mia/tags/page/1", gophersite.Tags{Blog: mia}},
		{"feed", site.ModeMulti, blog.Name{}, "/mia/feed/atom", gophersite.Web{Address: address.BlogFeed{Blog: mia}}},
		{"reader", site.ModeMulti, blog.Name{}, "/read", gophersite.Web{Address: address.Reader{}}},
		{"caps", site.ModeMulti, blog.Name{}, "caps.txt", gophersite.CapsFile{}},
		{"caps with slash", site.ModeMulti, blog.Name{}, "/caps.txt", gophersite.CapsFile{}},
		{"caps in single mode", site.ModeSingle, mia, "/caps.txt", gophersite.CapsFile{}},
		{"web link", site.ModeMulti, blog.Name{}, "URL:https://example.org/", linkTo(t, "https://example.org/")},
		{"single empty", site.ModeSingle, mia, "", home},
		{"single root", site.ModeSingle, mia, "/", home},
		{"single post", site.ModeSingle, mia, "/lighthouse-keeper", keeper},
		{"single tags", site.ModeSingle, mia, "/tags", gophersite.Tags{Blog: mia}},
		{"single tags page", site.ModeSingle, mia, "/tags/page/3", gophersite.Tags{Blog: mia, Page: pageOf(t, 3)}},
		{"single with no blog", site.ModeSingle, blog.Name{}, "", gophersite.Top{}},
	}
	for _, tt := range tests {
		got, ok := gophersite.ParseSelector(tt.m, tt.own, tt.s)
		if !ok || got != tt.want {
			t.Errorf("%s: ParseSelector(%q) = %#v, %v; want %#v", tt.name, tt.s, got, ok, tt.want)
		}
	}
}

// TestParseSelectorRefuses names nothing for a selector no place has.
func TestParseSelectorRefuses(t *testing.T) {
	mia := miaBlog(t)
	tests := []struct {
		name string
		m    site.Mode
		own  blog.Name
		s    string
	}{
		{"a tab", site.ModeMulti, blog.Name{}, "/mia/%09x"},
		{"no slash", site.ModeMulti, blog.Name{}, "mia"},
		{"not UTF-8", site.ModeMulti, blog.Name{}, "/mia/tag/%E6%B5"},
		{"slash in a segment", site.ModeMulti, blog.Name{}, "/mia/tag/a%2Fb"},
		{"too many segments", site.ModeMulti, blog.Name{}, "/mia/tag/a/page/2/x"},
		{"blogs alone", site.ModeMulti, blog.Name{}, "/blogs"},
		{"blogs page 0", site.ModeMulti, blog.Name{}, "/blogs/page/0"},
		{"blogs page word", site.ModeMulti, blog.Name{}, "/blogs/x/2"},
		{"tags with slash", site.ModeMulti, blog.Name{}, "/mia/tags/"},
		{"tags page 0", site.ModeMulti, blog.Name{}, "/mia/tags/page/0"},
		{"tags word", site.ModeMulti, blog.Name{}, "/mia/tags/x/2"},
		{"tags of a blog spelt otherwise", site.ModeMulti, blog.Name{}, "/MIA/tags"},
		{"top page in single mode", site.ModeSingle, mia, "/blogs/page/2"},
		{"single with no blog", site.ModeSingle, blog.Name{}, "/lighthouse-keeper"},
		{"single tags with no blog", site.ModeSingle, blog.Name{}, "/tags"},
		{"unknown mode", site.Mode(9), mia, "/"},
		{"missing", site.ModeMulti, blog.Name{}, "/mia/archive/x"},
		{"javascript link", site.ModeMulti, blog.Name{}, "URL:javascript:alert(1)"},
		{"file link", site.ModeMulti, blog.Name{}, "URL:file:///etc/passwd"},
		{"link with a password", site.ModeMulti, blog.Name{}, "URL:https://u:p@example.org/"},
		{"link with a user", site.ModeMulti, blog.Name{}, "URL:https://u@example.org/"},
		{"link with no host", site.ModeMulti, blog.Name{}, "URL:https:///x"},
		{"opaque link", site.ModeMulti, blog.Name{}, "URL:http:example.org"},
		{"link with a space", site.ModeMulti, blog.Name{}, "URL:https://example.org/a b"},
		{"link with a direction mark", site.ModeMulti, blog.Name{}, "URL:https://example.org/a\u202Eb"},
		{"link that is no URL", site.ModeMulti, blog.Name{}, "URL:https://example.org:x/"},
	}
	for _, tt := range tests {
		if got, ok := gophersite.ParseSelector(tt.m, tt.own, tt.s); ok {
			t.Errorf("%s: ParseSelector(%q) = %#v, true; want false", tt.name, tt.s, got)
		}
	}
}

// TestSelectorPanicsOnABug panics on a place ParseSelector never gives.
func TestSelectorPanicsOnABug(t *testing.T) {
	tests := []struct {
		name string
		p    gophersite.Place
	}{
		{"nil", nil},
		{"zero web link", gophersite.WebLink{}},
		{"tags with no blog", gophersite.Tags{}},
	}
	for _, tt := range tests {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: Selector did not panic", tt.name)
				}
			}()
			_ = gophersite.Selector(site.ModeMulti, tt.p)
		}()
	}
}
