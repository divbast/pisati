// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gopherview_test

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"unicode"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/gopher/gophertest"
	"github.com/pisati-platform/pisati/internal/gopherview"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// TestPostText: a post's text has its title, its date in the blog's
// zone, its body with its links numbered and resolved against its web
// address, the blog's signature, and the addresses listed at the end; a
// page has no date and no signature.
func TestPostText(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newWorld(t)
	mia := w.writer("mia", "Mia's Notes", "blog")
	w.settle(mia, mia.blog, func(f *app.SettingsForm) {
		f.Title, f.Zone, f.Signature = "Mia's Notes", "Australia/Sydney", "Yours, [Mia](/mia/about)"
	})
	w.publish(mia, app.Edit{
		Title: "The Lighthouse Keeper", Slug: "keeper", Date: formDate("2026-12-14T23:30"),
		Text: "She wrote to the [harbour](https://harbour.example/) every night.",
	})
	w.publish(mia, app.Edit{Date: post.NoDate{}, Title: "About", Text: "About me.", Slug: "about", Kind: post.KindPage, Menu: "1"})
	got, err := gophertest.ReadText(w.ask("/mia/keeper"))
	if err != nil {
		t.Fatal(err)
	}
	want := "The Lighthouse Keeper\n14 December 2026\n\nShe wrote to the harbour [1] every night.\n\nYours, Mia [2]\n\n" +
		"[1] https://harbour.example/\n[2] https://blog.example/mia/about\n"
	if got != want {
		t.Errorf("the post's text =\n%s\nwant\n%s", got, want)
	}
	if got, err := gophertest.ReadText(w.ask("/mia/about")); err != nil || got != "About\n\nAbout me.\n" {
		t.Errorf("the page's text = %q (%v), want its title and text alone", got, err)
	}
}

// TestMovedPost: a post's old address gets, plain, a text giving its new
// gopher:// address, and as Gopher+ error 3 with the item where it is
// now, for its attributes too; moved into a blog Gopher does not serve,
// it answers as a post that does not exist.
func TestMovedPost(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newWorld(t)
	w.perAccount("2")
	mia := w.writer("mia", "Mia's Notes", "blog")
	id := w.publish(mia, app.Edit{Date: post.NoDate{}, Title: "Keeper", Text: "Text.", Slug: "old"})
	w.save(mia, id, app.Edit{Date: post.NoDate{}, Title: "Keeper", Text: "Text.", Slug: "new"}, app.HowPublish)
	text, err := gophertest.ReadText(w.ask("/mia/old"))
	if want := "This post has moved. Its new address is:\ngopher://gopher.example:7070/0/mia/new\n"; err != nil || text != want {
		t.Errorf("plain old address = %q (%v), want %q", text, err, want)
	}
	for _, ask := range []string{"+", "!", "$"} {
		p, err := gophertest.ReadPlus(w.ask(selector("/mia/old", ask)))
		if err != nil {
			t.Fatalf("%s: %v", ask, err)
		}
		f := p.Failure
		want := gophertest.Line{Type: '0', Display: "2026-12-16  Keeper", Selector: "/mia/new", Host: host, Port: port}
		if !p.Failed || f.Code != 3 || f.MovedTo != want || f.Contact != contact ||
			strings.Join(f.Message, "\n") != "This post has moved." {
			t.Errorf("old address with %s = %+v, want error 3 to %+v", ask, p, want)
		}
	}

	hidden, err := w.blogs.Make(t.Context(), w.session(mia), "mia-two")
	if err != nil {
		t.Fatal(err)
	}
	w.settle(mia, hidden, func(f *app.SettingsForm) { f.Gopher = blog.GopherOff })
	id = w.publish(mia, app.Edit{Date: post.NoDate{}, Title: "Going", Text: "Text.", Slug: "going"})
	w.save(mia, id, app.Edit{Date: post.NoDate{}, Title: "Going", Text: "Text.", Slug: "going", Blog: hidden.PublicID}, app.HowPublish)
	for _, ask := range []string{"", "+", "!"} {
		got, want := w.ask(selector("/mia/going", ask)), w.ask(selector("/mia/nothing", ask))
		if !bytes.Equal(got, want) {
			t.Errorf("moved into a blog Gopher does not serve (%q) = %q, want the missing post's %q", ask, got, want)
		}
	}
}

// TestViews: a post is served for its default view, and for the view its
// +VIEWS lists, named in any case, with or without its language; another
// view is refused.
func TestViews(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newWorld(t)
	mia := w.writer("mia", "Mia's Notes", "blog")
	w.publish(mia, app.Edit{Date: post.NoDate{}, Title: "Keeper", Text: "Text.", Slug: "keeper", Lang: "en-AU"})
	set, err := gophertest.ReadPlus(w.ask("/mia/keeper\t!"))
	if err != nil {
		t.Fatal(err)
	}
	sets, err := set.Attributes()
	if err != nil || len(sets) != 1 {
		t.Fatalf("attributes = %v, %v", sets, err)
	}
	if v, ok := sets[0].Block("+VIEWS"); !ok || len(v.Lines) != 1 || !strings.HasPrefix(v.Lines[0], "Text/plain En_AU:") {
		t.Errorf("+VIEWS = %+v, want Text/plain En_AU alone", v)
	}
	for _, view := range []string{"+", "+Text/plain", "+text/PLAIN en_au", "+Text/plain En_AU"} {
		p, err := gophertest.ReadPlus(w.ask("/mia/keeper\t" + view))
		if err != nil || p.Failed {
			t.Errorf("%s = %+v (%v), want the text", view, p, err)
			continue
		}
		if text, err := p.Text(); err != nil || !strings.HasPrefix(text, "Keeper\n") {
			t.Errorf("%s gives %q (%v), want the post's text", view, text, err)
		}
	}
	for _, view := range []string{"+text/html", "+Text/plain Fr", "+Text/plain En_US"} {
		p, err := gophertest.ReadPlus(w.ask("/mia/keeper\t" + view))
		if err != nil || !p.Failed || p.Failure.Code != 1 ||
			strings.Join(p.Failure.Message, "\n") != "This item is not available in that form." {
			t.Errorf("%s = %+v (%v), want error 1, not available in that form", view, p, err)
		}
	}
}

// viewSize reads the size a +VIEWS line states, in kilobytes.
var viewSize = regexp.MustCompile(`<(\d+)k>$`)

// TestPostSizeMatches: the size a post's attributes state is that of the
// text a Gopher+ request for it gets, in whole kilobytes rounded up.
func TestPostSizeMatches(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newWorld(t)
	mia := w.writer("mia", "Mia's Notes", "blog")
	// Short paragraphs, so that the line breaks sent as CRLF add as much
	// again as half the text.
	w.publish(mia, app.Edit{Date: post.NoDate{}, Title: "Long", Slug: "long", Text: strings.Repeat("x\n\n", 600)})
	p, err := gophertest.ReadPlus(w.ask("/mia/long\t+"))
	if err != nil {
		t.Fatal(err)
	}
	want := (len(p.Data) + 1023) / 1024
	if want < 2 {
		t.Fatalf("the text is %d bytes, too short to tell a size rounded up from one cut", len(p.Data))
	}
	for _, ask := range []string{"!", "$"} {
		a, err := gophertest.ReadPlus(w.ask("/mia/long\t" + ask))
		if err != nil {
			t.Fatal(err)
		}
		sets, err := a.Attributes()
		if err != nil || len(sets) != 1 {
			t.Fatalf("%s: %v, %v", ask, sets, err)
		}
		v, _ := sets[0].Block("+VIEWS")
		m := viewSize.FindStringSubmatch(strings.Join(v.Lines, ""))
		if m == nil || m[1] != strconv.Itoa(want) {
			t.Errorf("%s states %v, want <%dk> for a text of %d bytes", ask, v.Lines, want, len(p.Data))
		}
	}
}

// TestDollarDrawsNoPost: a menu's $ answer lays out no post, and states
// no post's size; a post's own ! lays it out once.
func TestDollarDrawsNoPost(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newWorld(t)
	coast(w)
	var laid atomic.Int64
	gopherview.SetOnLayout(w.h, func() { laid.Add(1) })
	for _, sel := range []string{"/mia/\t$", "/mia/tag/harbour\t$", "/mia/archive\t$", "/mia/search\tkeeper\t$"} {
		b := w.ask(sel)
		if n := laid.Load(); n != 0 {
			t.Errorf("%q laid out %d posts, want none", sel, n)
		}
		if bytes.Contains(b, []byte("k>")) {
			t.Errorf("%q states a size:\n%s", sel, b)
		}
	}
	w.ask("/mia/the-lighthouse-keeper\t!")
	if n := laid.Load(); n != 1 {
		t.Errorf("a post's ! laid it out %d times, want once", n)
	}
}

// TestWebLinkPage: a URL: selector gets the page that leads to its
// address, which holds no control character but its line breaks; one
// whose address holds a raw control character is not found, and the
// answer does not repeat it.
func TestWebLinkPage(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newWorld(t)
	for line, page := range map[string]bool{
		"URL:https://example.org/a?b=%1B%5B31m": true,
		"URL:https://example.org/a\t+":          true,
		"URL:https://example.org/\u009b31m":     false,
	} {
		b := w.ask(line)
		if bytes.ContainsFunc(b, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' }) {
			t.Errorf("%q holds a control character:\n%q", line, b)
		}
		got := bytes.Contains(b, []byte("This link leads to a web page:")) && bytes.Contains(b, []byte("<title>Web link</title>"))
		if got != page || (!page && !bytes.Contains(b, []byte("There is nothing at this address."))) {
			t.Errorf("%q = %q, want the web link page: %v", line, b, page)
		}
	}
}
