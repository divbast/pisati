// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gopherview_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/gopher/gophertest"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// missingBlog is a blog name no world has.
const missingBlog = "nobody"

// phraseFor returns the password of the read rule's password blog
// named name.
func phraseFor(name string) string {
	return "the long phrase of the blog " + name
}

// way is one way into a blog over Gopher: the request line, with %s for
// the blog's name.
type way struct {
	name, line string
}

// blogWays are every way into one blog, each plain and as Gopher+.
var blogWays = []way{
	{"menu", "/%s/"},
	{"menu+", "/%s/\t+"},
	{"post", "/%s/secret"},
	{"post+", "/%s/secret\t+"},
	{"page", "/%s/about"},
	{"page+", "/%s/about\t+"},
	{"tag", "/%s/tag/kestrel"},
	{"tag+", "/%s/tag/kestrel\t+"},
	{"tags", "/%s/tags"},
	{"tags+", "/%s/tags\t+"},
	{"archive", "/%s/archive"},
	{"archive+", "/%s/archive\t+"},
	{"search", "/%s/search\tkestrel"},
	{"search+", "/%s/search\tkestrel\t+"},
	{"search item !", "/%s/search\t!"},
	{"post !", "/%s/secret\t!"},
	{"post $", "/%s/secret\t$"},
	{"menu !", "/%s/\t!"},
	{"menu $", "/%s/\t$"},
	{"old address", "/%s/old"},
	{"old address+", "/%s/old\t+"},
}

// listWays are the ways that list blogs: the top menu and site search,
// each plain and as Gopher+.
var listWays = []string{"", "\t+", "\t$", "/read/search\tkestrel", "/read/search\tkestrel\t+", "/read/search\tkestrel\t$"}

// readRuleBlog makes the account name with its blog, titled "Blog
// name", set as change says, holding a post, secret, a page, about, both
// tagged and holding kestrel, and a post whose slug was old and is new.
func readRuleBlog(w *world, name string, change func(*app.SettingsForm)) {
	w.t.Helper()
	wr := w.writer(name, "Blog "+name, "blog")
	w.publish(wr, app.Edit{Date: post.NoDate{}, Title: "Secret of " + name, Text: "A #kestrel overhead.", Slug: "secret"})
	w.publish(wr, app.Edit{Date: post.NoDate{}, Title: "About " + name, Text: "A kestrel page.", Slug: "about", Kind: post.KindPage, Menu: "1"})
	moved := w.publish(wr, app.Edit{Date: post.NoDate{}, Title: "Moved", Text: "A kestrel moved.", Slug: "old"})
	w.save(wr, moved, app.Edit{Date: post.NoDate{}, Title: "Moved", Text: "A kestrel moved.", Slug: "new"}, app.HowPublish)
	w.settle(wr, wr.blog, func(f *app.SettingsForm) {
		f.Title = "Blog " + name
		change(f)
	})
}

// readRuleWorld is a world in mode m whose reader is on, with a blog for
// each row of the design's table: pub, public; unl, unlisted; pas, with
// a password; pri, private; and off, its Gopher switch off.
func readRuleWorld(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.readerOn()
	readRuleBlog(w, "pub", func(*app.SettingsForm) {})
	readRuleBlog(w, "unl", func(f *app.SettingsForm) { f.Visibility = "unlisted" })
	readRuleBlog(w, "pas", func(f *app.SettingsForm) {
		f.Visibility = "password"
		f.Password = phraseFor("pas")
	})
	readRuleBlog(w, "pri", func(f *app.SettingsForm) { f.Visibility = "private" })
	readRuleBlog(w, "off", func(f *app.SettingsForm) { f.Gopher = blog.GopherOff })
	return w
}

// line returns the request line of wy for the blog name.
func (wy way) in(name string) string { return strings.ReplaceAll(wy.line, "%s", name) }

// plusLine reports whether the request line is a Gopher+ request: its
// last field, after a tab, starts with +, ! or $.
func plusLine(line string) bool {
	i := strings.LastIndexByte(line, '\t')
	return i >= 0 && i+1 < len(line) && strings.ContainsRune("+!$", rune(line[i+1]))
}

// TestReadRuleEveryWay: every row of the design's table, through every
// way in, plain and as Gopher+. A public and an unlisted blog are served
// every way, and only the public one is listed; a password blog, a
// private one and one whose Gopher switch is off answer every way byte
// for byte as a blog that does not exist, and are listed nowhere.
func TestReadRuleEveryWay(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := readRuleWorld(t)
	for _, wy := range blogWays {
		missing := w.ask(wy.in(missingBlog))
		if !failed(missing) || !bytes.Contains(missing, []byte("There is nothing at this address.")) {
			t.Errorf("%s of a missing blog = %q, want the not-found error", wy.name, missing)
		}
		for _, name := range []string{"pub", "unl"} {
			if got := w.ask(wy.in(name)); bytes.Equal(got, missing) {
				t.Errorf("%s of %s answers as a missing blog, want it served", wy.name, name)
			}
		}
		for _, name := range []string{"pas", "pri", "off"} {
			if got := w.ask(wy.in(name)); !bytes.Equal(got, missing) {
				t.Errorf("%s of %s = %q, want the missing blog's answer, byte for byte, %q", wy.name, name, got, missing)
			}
		}
	}
	for _, line := range listWays {
		got := w.ask(line)
		if !bytes.Contains(got, []byte("Blog pub")) || !bytes.Contains(got, []byte("/pub/")) {
			t.Errorf("%q does not list the public blog:\n%s", line, got)
		}
		for _, name := range []string{"unl", "pas", "pri", "off"} {
			if bytes.Contains(got, []byte("Blog "+name)) || bytes.Contains(got, []byte("/"+name+"/")) {
				t.Errorf("%q lists %s:\n%s", line, name, got)
			}
		}
	}
}

// failed reports whether b is an error answer: a plain menu of one error
// line, or a Gopher+ error that is not error 3, item moved.
func failed(b []byte) bool {
	if p, err := gophertest.ReadPlus(b); err == nil {
		return p.Failed && p.Failure.Code != 3
	}
	l, err := gophertest.ReadMenu(b)
	return err == nil && len(l) == 1 && l[0].Type == '3'
}

// TestMembersOnlyOneAnswer: on a site for members only, every request
// but caps.txt and a URL: selector gets one answer, the same in every
// byte whatever it asks for, existing or not; caps.txt then names
// neither the site nor its description, and a URL: selector still
// answers with its page.
func TestMembersOnlyOneAnswer(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newWorld(t)
	desc, err := site.ParseDescription("A place for friends")
	if err != nil {
		t.Fatal(err)
	}
	w.changeSite(func(s *site.Settings) { s.Description, s.Reader = desc, site.On })
	readRuleBlog(w, "pub", func(*app.SettingsForm) {})
	if caps := string(w.ask("caps.txt")); !strings.Contains(caps, "ServerDescription=A place for friends") {
		t.Errorf("caps.txt of an open site = %q, want its description", caps)
	}
	w.changeSite(func(s *site.Settings) { s.MembersOnly = site.On })
	plain := w.ask("")
	if l, err := gophertest.ReadMenu(plain); err != nil || len(l) != 1 ||
		l[0].Display != "This site is for members only. It is not available over Gopher." {
		t.Fatalf("the top menu of a members-only site = %q (%v), want the members-only error", plain, err)
	}
	plus := w.ask("\t+")
	for _, wy := range blogWays {
		for _, name := range []string{"pub", missingBlog} {
			want := plain
			if plusLine(wy.line) {
				want = plus
			}
			if got := w.ask(wy.in(name)); !bytes.Equal(got, want) {
				t.Errorf("%s of %s on a members-only site = %q, want %q", wy.name, name, got, want)
			}
		}
	}
	for _, line := range []string{"/", "/read/search\tkestrel", "/blogs/page/2", "/no/such/thing/at/all/here", "%%%"} {
		if got := w.ask(line); !bytes.Equal(got, plain) {
			t.Errorf("%q on a members-only site = %q, want %q", line, got, plain)
		}
	}
	caps, err := gophertest.ReadText(w.ask("caps.txt"))
	if err != nil {
		t.Fatalf("caps.txt: %v", err)
	}
	if !strings.HasPrefix(caps, "CAPS\n") || strings.Contains(caps, "ServerName") || strings.Contains(caps, "ServerDescription") {
		t.Errorf("caps.txt of a members-only site = %q, want it to name neither the site nor its description", caps)
	}
	if page := w.ask("URL:https://example.org/"); !bytes.Contains(page, []byte(`href="https://example.org/"`)) {
		t.Errorf("a URL: selector on a members-only site = %q, want its page", page)
	}
}

// TestSwitchedOffBetweenRequests: a writer turns Gopher off while a
// reader has the blog's menu open: the next request for a post, its
// attributes, a tag or a search answers as a blog that does not exist.
func TestSwitchedOffBetweenRequests(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newWorld(t)
	wr := w.writer("pub", "Blog pub", "blog")
	w.publish(wr, app.Edit{Date: post.NoDate{}, Title: "Secret", Text: "A #kestrel overhead.", Slug: "secret"})
	asks := []string{"/%s/secret", "/%s/secret\t!", "/%s/tag/kestrel", "/%s/search\tkestrel", "/%s/search\tkestrel\t$"}
	for _, a := range asks {
		if got := w.ask(strings.ReplaceAll(a, "%s", "pub")); failed(got) {
			t.Fatalf("%q before the switch = %q, want it served", a, got)
		}
	}
	w.settle(wr, wr.blog, func(f *app.SettingsForm) { f.Title, f.Gopher = "Blog pub", blog.GopherOff })
	for _, a := range asks {
		got, want := w.ask(strings.ReplaceAll(a, "%s", "pub")), w.ask(strings.ReplaceAll(a, "%s", missingBlog))
		if !bytes.Equal(got, want) {
			t.Errorf("%q after the switch = %q, want the missing blog's %q", a, got, want)
		}
	}
}

// TestDraftAndScheduledNotFound: a draft and a scheduled post answer as a
// post that does not exist, plain, as Gopher+ and for their attributes.
func TestDraftAndScheduledNotFound(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newWorld(t)
	wr := w.writer("pub", "Blog pub", "blog")
	draft := w.publish(wr, app.Edit{Date: post.NoDate{}, Title: "Unready", Text: "Not yet.", Slug: "unready"})
	w.save(wr, draft, app.Edit{Date: post.NoDate{}, Title: "Unready", Text: "Not yet.", Slug: "unready"}, app.HowUnpublish)
	w.publish(wr, app.Edit{Title: "Later", Text: "Soon.", Slug: "later", Date: formDate("2027-06-01T09:00")})
	for _, ask := range []string{"", "+", "!", "$"} {
		want := w.ask(selector("/pub/nothing", ask))
		for _, slug := range []string{"unready", "later"} {
			if got := w.ask(selector("/pub/"+slug, ask)); !bytes.Equal(got, want) {
				t.Errorf("%s (%q) = %q, want the missing post's %q", slug, ask, got, want)
			}
		}
	}
}
