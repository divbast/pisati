// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package address_test

import (
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/site"
)

// FuzzParse holds Parse's promises for any path in either mode: it never
// panics; what it refuses is nil; an address that is not a Redirect is
// read back from its own Path; and a Redirect's target is read back from
// its Path as itself, never as another Redirect.
func FuzzParse(f *testing.F) {
	for _, p := range []string{
		"/", "/ann", "/ann/", "/ann/page/2", "/ann/page/1", "/ann/hello", "/ann/hello/",
		"/ann/" + cjkPath, "/ann/tag/foo%20bar", "/ann/tag/Gopher/page/1", "/ann/tag/%23go/feed/rss",
		"/ann/archive/page/2", "/ann/feed/atom", "/ann/search", "/ann/unlock", "/read",
		"/read/tag/Stra%C3%9Fe", "/read/feed/rss", "/read/search", "/sitemap.xml", "/sitemap-7.xml",
		"/robots.txt", "/ann/%2F", "/ann/%zz", "/ann/\xff", "/ann/tag/a%00", "/a/b/c/d/e/f",
		"/tag/%E2%84%AA", "/tag/%EF%AC%81", "/archive", "/page/999999",
		"/bob/tag/a%E1%8E%A0", "/bob/tag/a%EA%AD%B0", "/tag/%E1%8F%B8", "/bob/tag/%C5%80a",
		"/bob/tag/%CD%BA", "/read/tag/a%E2%80%AEb", "/bob/tag/a%20",
	} {
		f.Add(false, p)
		f.Add(true, p)
	}
	f.Fuzz(func(t *testing.T, single bool, path string) {
		m := site.ModeMulti
		if single {
			m = site.ModeSingle
		}
		own := mustName(t, ownName)
		a, ok := address.Parse(m, own, path)
		if !ok {
			if a != nil {
				t.Fatalf("%s: Parse(%q) refused it, but gave %#v", m, path, a)
			}
			return
		}
		if p := a.Pattern(m); !strings.HasPrefix(p, "/") {
			t.Fatalf("%s: Parse(%q) = %#v, whose pattern is %q", m, path, a, p)
		}
		want := a
		if r, isRedirect := a.(address.Redirect); isRedirect {
			if _, again := r.To.(address.Redirect); again {
				t.Fatalf("%s: Parse(%q) = %#v, a Redirect to a Redirect", m, path, a)
			}
			want = r.To
		}
		back := address.Path(m, want)
		if got, ok := address.Parse(m, own, back); !ok || got != want {
			t.Fatalf("%s: Parse(%q) = %#v, whose path %q Parse reads as %#v, %t", m, path, a, back, got, ok)
		}
	})
}
