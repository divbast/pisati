// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"encoding/xml"
	"slices"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/access"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/site"
)

// sitemapDoc is what the tests read of a sitemap or a sitemap index:
// whether it is an index, and its addresses.
type sitemapDoc struct {
	index bool
	URLs  []struct {
		Loc     string `xml:"loc"`
		LastMod string `xml:"lastmod"`
	} `xml:"url"`
	Parts []struct {
		Loc string `xml:"loc"`
	} `xml:"sitemap"`
}

// locs returns d's addresses: its urls', or its files' for an index.
func (d sitemapDoc) locs() []string {
	var out []string
	for _, u := range d.URLs {
		out = append(out, u.Loc)
	}
	for _, p := range d.Parts {
		out = append(out, p.Loc)
	}
	return out
}

// sitemapPart returns the sitemap's file n, 0 for /sitemap.xml, failing
// the test on an error.
func (w *discoveryWorld) sitemapPart(t *testing.T, n int) sitemapDoc {
	t.Helper()
	doc, err := w.sitemaps.Part(t.Context(), sitemapNumber(t, n))
	if err != nil {
		t.Fatalf("Sitemaps.Part(%d): %v", n, err)
	}
	if doc.Type != "application/xml; charset=utf-8" {
		t.Errorf("the sitemap's type is %q", doc.Type)
	}
	var d sitemapDoc
	if err := xml.Unmarshal(doc.Body, &d); err != nil {
		t.Fatalf("the sitemap is not XML: %v", err)
	}
	d.index = strings.Contains(string(doc.Body), "<sitemapindex ")
	return d
}

// sitemapNumber returns the sitemap's file n, 0 for the sitemap itself.
func sitemapNumber(t *testing.T, n int) address.SitemapPart {
	t.Helper()
	if n == 0 {
		return address.SitemapPart{}
	}
	p, ok := address.SitemapPartOf(n)
	if !ok {
		t.Fatalf("SitemapPartOf(%d)", n)
	}
	return p
}

// TestSitemapListsPublicBlogsOnly: the sitemap lists each public blog of
// an active writer: its home, then its published posts and pages, each
// with its last public change; not a draft, nor an unlisted, private or
// password blog, nor a disabled writer's public one.
func TestSitemapListsPublicBlogsOnly(t *testing.T) {
	t.Parallel()
	w := newDiscoveryWorld(t)
	ann := w.blogOf(t, "ann", "blog")
	_, first := w.publish(t, ann, titled("First", "Plovers"))
	page := titled("About", "Me")
	page.Kind, page.Menu = post.KindPage, "1"
	_, about := w.publish(t, ann, page)
	w.create(t, ann, titled("Draft", "Not yet"), app.HowSave)
	for name, vis := range map[string]string{"ben": "unlisted", "cat": "private", "dan": "password", "eve": "public"} {
		bw := w.blogOf(t, name, "blog")
		w.publish(t, bw, titled(name+"'s post", "Terns"))
		w.settle(t, bw, func(f *app.SettingsForm) {
			if vis == "password" {
				*f = withPhrase(*f, "a long blog password")
			}
			f.Visibility = vis
		})
		if name == "eve" {
			exec(t, w.s, `UPDATE users SET state = 'disabled' WHERE id = ?`, bw.acct.ID)
		}
	}
	d := w.sitemapPart(t, 0)
	want := []string{httpsBase + "/ann/", httpsBase + "/ann/" + first.String(), httpsBase + "/ann/" + about.String()}
	got := d.locs()
	if d.index || len(got) != 3 || got[0] != want[0] || !slices.Contains(got, want[1]) ||
		!slices.Contains(got, want[2]) {
		t.Fatalf("the sitemap (an index: %t) lists %v, want a urlset of %v", d.index, got, want)
	}
	for _, u := range d.URLs {
		if u.LastMod == "" {
			t.Errorf("%s has no last change", u.Loc)
		}
	}
	if _, err := w.sitemaps.Part(t.Context(), sitemapNumber(t, 1)); !isNotFound(err) {
		t.Errorf("a numbered file of a sitemap of one file: %v, want *app.NotFoundError", err)
	}
}

// TestSitemapBecomesAnIndexPastTheLimit: with more addresses than a file
// holds, the sitemap is an index of numbered files, each full but the
// last, and a file past the last is *NotFoundError.
func TestSitemapBecomesAnIndexPastTheLimit(t *testing.T) {
	t.Parallel()
	w := newDiscoveryWorldWith(t, 3)
	ann := w.blogOf(t, "ann", "blog")
	for _, title := range []string{"One", "Two", "Three", "Four"} {
		w.publish(t, ann, titled(title, "Plovers"))
	}
	index := w.sitemapPart(t, 0)
	want := []string{httpsBase + "/sitemap-1.xml", httpsBase + "/sitemap-2.xml"}
	if !index.index || !slices.Equal(index.locs(), want) {
		t.Fatalf("the sitemap (an index: %t) lists %v, want an index of %v", index.index, index.locs(), want)
	}
	one, two := w.sitemapPart(t, 1), w.sitemapPart(t, 2)
	if len(one.URLs) != 3 || len(two.URLs) != 2 || one.locs()[0] != httpsBase+"/ann/" {
		t.Errorf("the files hold %v and %v, want the home and two posts, then two posts", one.locs(), two.locs())
	}
	all := append(one.locs(), two.locs()...)
	slices.Sort(all)
	if len(slices.Compact(all)) != 5 {
		t.Errorf("the files list %v, want five addresses, each once", all)
	}
	if _, err := w.sitemaps.Part(t.Context(), sitemapNumber(t, 3)); !isNotFound(err) {
		t.Errorf("the third file: %v, want *app.NotFoundError", err)
	}
}

// TestNoSitemapOnAMembersOnlySite: on a members-only site the sitemap
// and each of its files are *NotFoundError.
func TestNoSitemapOnAMembersOnlySite(t *testing.T) {
	t.Parallel()
	w := newDiscoveryWorldWith(t, 1)
	ann := w.blogOf(t, "ann", "blog")
	w.publish(t, ann, titled("One", "Plovers"))
	w.membersOnly(t, site.On)
	for _, n := range []int{0, 1, 2} {
		if _, err := w.sitemaps.Part(t.Context(), sitemapNumber(t, n)); !isNotFound(err) {
			t.Errorf("members-only, file %d: %v, want *app.NotFoundError", n, err)
		}
	}
}

// TestRobotsOnAMembersOnlySite: robots.txt names the sitemap and the
// approved paths on an open site, and asks crawlers to stay out of
// everything on a members-only one, naming no sitemap.
func TestRobotsOnAMembersOnlySite(t *testing.T) {
	t.Parallel()
	w := newDiscoveryWorld(t)
	doc, err := w.sitemaps.Robots(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	body := string(doc.Body)
	if doc.Type != "text/plain; charset=utf-8" || !strings.Contains(body, "Sitemap: "+httpsBase+"/sitemap.xml\n") ||
		!strings.Contains(body, "Disallow: /account$\n") || strings.Contains(body, "Disallow: /\n") ||
		doc.Robots != access.RobotsIndex {
		t.Errorf("an open site's robots.txt (%q, %v):\n%s", doc.Type, doc.Robots, body)
	}
	w.membersOnly(t, site.On)
	if doc, err = w.sitemaps.Robots(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := string(doc.Body); got != "User-agent: *\nDisallow: /\n" || doc.Robots != access.RobotsHide {
		t.Errorf("a members-only site's robots.txt (%v):\n%s", doc.Robots, got)
	}
}

// TestSitemapLeavesOutAnAddressTooLong: an address longer than a sitemap
// may hold is left out, never written broken; one at the limit is kept.
func TestSitemapLeavesOutAnAddressTooLong(t *testing.T) {
	t.Parallel()
	base := baseURL(t, httpsBase)
	room := app.MaxSitemapLoc - len(httpsBase)
	if loc, ok := app.SitemapLocOf(base, "/"+strings.Repeat("a", room-1)); !ok || len(loc) != app.MaxSitemapLoc {
		t.Errorf("an address at the limit: %d characters, kept %t", len(loc), ok)
	}
	if _, ok := app.SitemapLocOf(base, "/"+strings.Repeat("a", room)); ok {
		t.Error("an address past the limit was kept")
	}
}

// TestSitemapPercentEncodesAnAddress: a post whose slug is not ASCII is
// listed with its slug percent-encoded, as RFC 3986 spells it.
func TestSitemapPercentEncodesAnAddress(t *testing.T) {
	t.Parallel()
	w := newDiscoveryWorld(t)
	ann := w.blogOf(t, "ann", "blog")
	_, slug := w.publish(t, ann, titled("日記", "Plovers"))
	if slug.String() != "日記" {
		t.Fatalf("the post's slug is %q, want 日記", slug)
	}
	d := w.sitemapPart(t, 0)
	if want := httpsBase + "/ann/%E6%97%A5%E8%A8%98"; !slices.Contains(d.locs(), want) {
		t.Errorf("the sitemap lists %v, want %s among them", d.locs(), want)
	}
}

// TestNewSitemapsRefusesMissing: NewSitemaps names each missing part,
// and a file size past sitemap.MaxURLs.
func TestNewSitemapsRefusesMissing(t *testing.T) {
	t.Parallel()
	_, err := app.NewSitemaps(app.SitemapsDeps{Mode: site.Mode(9), PerFile: -1})
	for _, part := range []string{"Reading", "mode", "base URL", "addresses a file", "log"} {
		if err == nil || !strings.Contains(err.Error(), part) {
			t.Errorf("NewSitemaps of nothing: %v, want it to name %s", err, part)
		}
	}
}
