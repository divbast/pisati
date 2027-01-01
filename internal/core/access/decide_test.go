// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package access_test

import (
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/core/access"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/site"
)

var (
	published = post.Published{First: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	unread    = map[string]post.State{
		"draft":     post.Draft{},
		"scheduled": post.Scheduled{At: time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC)},
	}
)

func TestReadBlogTable(t *testing.T) {
	t.Parallel()
	for _, r := range readTable(t) {
		t.Run(r.name, func(t *testing.T) {
			t.Parallel()
			if got := access.ReadBlog(r.settings, r.blog, r.asker); got != r.read {
				t.Errorf("ReadBlog = %#v, want %#v", got, r.read)
			}
			if got := access.HasFeeds(r.settings, r.blog); got != r.feeds {
				t.Errorf("HasFeeds = %t, want %t", got, r.feeds)
			}
			if got := access.Listed(r.settings, r.blog); got != r.listed {
				t.Errorf("Listed = %t, want %t", got, r.listed)
			}
			if got := access.InSitemap(r.settings, r.blog); got != r.sitemap {
				t.Errorf("InSitemap = %t, want %t", got, r.sitemap)
			}
		})
	}
}

func TestReadPostOfAPublishedPostIsTheBlogs(t *testing.T) {
	t.Parallel()
	for _, r := range readTable(t) {
		if got := access.ReadPost(r.settings, r.blog, published, r.asker); got != r.read {
			t.Errorf("%s: ReadPost(published) = %#v, want %#v", r.name, got, r.read)
		}
	}
}

func TestReadPostHidesDraftsFromEveryone(t *testing.T) {
	t.Parallel()
	for _, r := range readTable(t) {
		want := r.read
		if _, ok := want.(access.Allowed); ok {
			want = access.Missing{}
		}
		for name, st := range unread {
			if got := access.ReadPost(r.settings, r.blog, st, r.asker); got != want {
				t.Errorf("%s: ReadPost(%s) = %#v, want %#v", r.name, name, got, want)
			}
		}
	}
}

// TestSearchBlogIsReadNeverShared: search results are the blog's answer, but
// kept by no shared cache and never indexed.
func TestSearchBlogIsReadNeverShared(t *testing.T) {
	t.Parallel()
	for _, r := range readTable(t) {
		want := r.read
		if a, ok := want.(access.Allowed); ok {
			a.Cache = access.CachePrivate
			a.Robots = access.RobotsHide
			want = a
		}
		if got := access.SearchBlog(r.settings, r.blog, r.asker); got != want {
			t.Errorf("%s: SearchBlog = %#v, want %#v", r.name, got, want)
		}
	}
}

func TestSurfacesNeverWiderThanPages(t *testing.T) {
	t.Parallel()
	everyCase(func(s site.Settings, b access.Blog, a access.Asker) {
		stranger := access.ReadBlog(s, b, access.Stranger{})
		_, strangerReads := stranger.(access.Allowed)
		if access.HasFeeds(s, b) && !strangerReads {
			t.Errorf("%+v %+v: HasFeeds, but a stranger's page is %#v", s, b, stranger)
		}
		if access.InSitemap(s, b) && !strangerReads {
			t.Errorf("%+v %+v: InSitemap, but a stranger's page is %#v", s, b, stranger)
		}
		// The reader, its feed and site-wide search show a listed blog to
		// whoever ReadSite lets in: each of them must read its pages.
		_, siteReads := access.ReadSite(s, a).(access.Allowed)
		page := access.ReadBlog(s, b, a)
		_, pageReads := page.(access.Allowed)
		if access.Listed(s, b) && siteReads && !pageReads {
			t.Errorf("%+v %+v %#v: Listed and the site reads, but the page is %#v", s, b, a, page)
		}
		if access.Listed(s, b) && s.MembersOnly == site.Off && !access.HasFeeds(s, b) {
			t.Errorf("%+v %+v: Listed with no feeds", s, b)
		}
		allowed, ok := page.(access.Allowed)
		if !ok {
			return
		}
		open := b.Visibility == blog.VisibilityPublic || b.Visibility == blog.VisibilityUnlisted
		if allowed.Cache == access.CacheShared &&
			(a != access.Asker(access.Stranger{}) || !open || s.MembersOnly == site.On) {
			t.Errorf("%+v %+v %#v: CacheShared", s, b, a)
		}
		if allowed.Robots == access.RobotsIndex &&
			(b.Visibility != blog.VisibilityPublic || s.MembersOnly == site.On) {
			t.Errorf("%+v %+v %#v: RobotsIndex", s, b, a)
		}
	})
}

func TestMembersOnlyAsksEveryStrangerToSignIn(t *testing.T) {
	t.Parallel()
	s := site.Settings{MembersOnly: site.On}
	if got := access.ReadSite(s, access.Stranger{}); got != (access.SignIn{}) {
		t.Errorf("ReadSite = %#v, want SignIn", got)
	}
	everyCase(func(_ site.Settings, b access.Blog, _ access.Asker) {
		if got := access.ReadBlog(s, b, access.Stranger{}); got != (access.SignIn{}) {
			t.Errorf("%+v: ReadBlog = %#v, want SignIn", b, got)
		}
		if got := access.SearchBlog(s, b, access.Stranger{}); got != (access.SignIn{}) {
			t.Errorf("%+v: SearchBlog = %#v, want SignIn", b, got)
		}
		for _, st := range []post.State{published, unread["draft"], unread["scheduled"]} {
			if got := access.ReadPost(s, b, st, access.Stranger{}); got != (access.SignIn{}) {
				t.Errorf("%+v %T: ReadPost = %#v, want SignIn", b, st, got)
			}
		}
	})
}

func TestReadSite(t *testing.T) {
	t.Parallel()
	open := access.Allowed{Cache: access.CacheShared, Robots: access.RobotsIndex}
	closed := access.Allowed{Cache: access.CachePrivate, Robots: access.RobotsHide}
	signedIn := access.Allowed{Cache: access.CachePrivate, Robots: access.RobotsIndex}
	tests := []struct {
		name  string
		mo    site.Switch
		asker access.Asker
		want  access.Decision
	}{
		{"open site, stranger", site.Off, access.Stranger{}, open},
		{"open site, member", site.Off, access.Member{User: other}, signedIn},
		{"members-only, stranger", site.On, access.Stranger{}, access.SignIn{}},
		{"members-only, member", site.On, access.Member{User: other}, closed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := access.ReadSite(site.Settings{MembersOnly: tt.mo}, tt.asker); got != tt.want {
				t.Errorf("ReadSite = %#v, want %#v", got, tt.want)
			}
		})
	}
}

// TestUnknownValuesAreBugs: a value outside its closed set, the zero
// Writer and Visibility included, is a bug in the caller, so the rule
// panics rather than guess an answer.
func TestUnknownValuesAreBugs(t *testing.T) {
	t.Parallel()
	good := access.Blog{
		Owner: owner, Writer: access.WriterActive, Standing: blog.StandingNormal, Visibility: blog.VisibilityPublic,
	}
	open := site.Settings{}
	tests := map[string]func(){
		"zero writer": func() {
			b := good
			b.Writer = 0
			access.ReadBlog(open, b, access.Stranger{})
		},
		"zero visibility": func() {
			b := good
			b.Visibility = 0
			access.ReadBlog(open, b, access.Stranger{})
		},
		"zero standing": func() {
			b := good
			b.Standing = 0
			access.ReadBlog(open, b, access.Stranger{})
		},
		"zero standing, writer off": func() {
			b := good
			b.Writer, b.Standing = access.WriterOff, 0
			access.ReadBlog(open, b, access.Member{User: owner})
		},
		"unknown standing, members-only stranger": func() {
			b := good
			b.Standing = 9
			access.ReadBlog(site.Settings{MembersOnly: site.On}, b, access.Stranger{})
		},
		"zero visibility, members-only stranger": func() {
			b := good
			b.Visibility = 0
			access.ReadBlog(site.Settings{MembersOnly: site.On}, b, access.Stranger{})
		},
		"unknown visibility for the owner": func() {
			b := good
			b.Visibility = 9
			access.ReadBlog(open, b, access.Member{User: owner})
		},
		"unknown lock": func() {
			b := good
			b.Lock = 9
			access.ReadBlog(open, b, access.Stranger{})
		},
		"unknown members-only": func() {
			access.ReadSite(site.Settings{MembersOnly: 9}, access.Stranger{})
		},
		"no asker": func() { access.ReadSite(open, nil) },
		"no state": func() { access.ReadPost(open, good, nil, access.Stranger{}) },
		"feeds, zero writer": func() {
			b := good
			b.Writer = 0
			access.HasFeeds(open, b)
		},
		"feeds, zero visibility": func() {
			b := good
			b.Visibility = 0
			access.HasFeeds(open, b)
		},
		"feeds, zero standing": func() {
			b := good
			b.Standing = 0
			access.HasFeeds(open, b)
		},
		"feeds, zero standing, writer off": func() {
			b := good
			b.Writer, b.Standing = access.WriterOff, 0
			access.HasFeeds(open, b)
		},
		"listed, zero standing": func() {
			b := good
			b.Standing = 0
			access.Listed(open, b)
		},
		"admin reads, zero standing": func() {
			b := good
			b.Standing = 0
			access.AdminReads(b, published)
		},
		"admin reads, zero visibility": func() {
			b := good
			b.Visibility = 0
			access.AdminReads(b, published)
		},
		"admin reads, no state": func() { access.AdminReads(good, nil) },
		"listed, zero visibility": func() {
			b := good
			b.Visibility = 0
			access.Listed(open, b)
		},
		"sitemap, unknown members-only": func() {
			access.InSitemap(site.Settings{MembersOnly: 9}, good)
		},
	}
	for name, call := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			defer func() {
				if recover() == nil {
					t.Error("no panic")
				}
			}()
			call()
		})
	}
}

// TestAdminReadsTable: an admin reads, in the panel, a published post of
// a blog that is not private, and nothing else, whatever the blog's
// standing and its writer's state.
func TestAdminReadsTable(t *testing.T) {
	t.Parallel()
	draft, scheduled := unread["draft"], unread["scheduled"]
	tests := []struct {
		visibility blog.Visibility
		state      post.State
		want       bool
	}{
		{blog.VisibilityPublic, published, true},
		{blog.VisibilityPublic, draft, false},
		{blog.VisibilityPublic, scheduled, false},
		{blog.VisibilityUnlisted, published, true},
		{blog.VisibilityUnlisted, draft, false},
		{blog.VisibilityUnlisted, scheduled, false},
		{blog.VisibilityPassword, published, true},
		{blog.VisibilityPassword, draft, false},
		{blog.VisibilityPassword, scheduled, false},
		{blog.VisibilityPrivate, published, false},
		{blog.VisibilityPrivate, draft, false},
		{blog.VisibilityPrivate, scheduled, false},
	}
	for _, tt := range tests {
		for _, st := range standings {
			for _, w := range writers {
				for _, l := range locks {
					b := access.Blog{Owner: owner, Writer: w, Standing: st, Visibility: tt.visibility, Lock: l}
					if got := access.AdminReads(b, tt.state); got != tt.want {
						t.Errorf("AdminReads(%+v, %T) = %t, want %t", b, tt.state, got, tt.want)
					}
				}
			}
		}
	}
}
