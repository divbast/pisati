// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"testing"

	"golang.org/x/net/html"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
)

// persian is the title of the post written in Persian, right to left, in
// a blog whose language is English.
const persian = "دریا"

// wantTitleLang fails the test unless root holds an element whose own
// text is title, and each such element takes, from itself or the nearest
// element around it that sets them, lang fa and dir rtl, the post's own.
func wantTitleLang(t *testing.T, root *html.Node, where, title string) {
	t.Helper()
	var found []*html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.FirstChild != nil && n.FirstChild == n.LastChild &&
			n.FirstChild.Type == html.TextNode && n.FirstChild.Data == title {
			found = append(found, n)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	if len(found) == 0 {
		t.Errorf("%s: no element holds the title %q", where, title)
		return
	}
	for _, n := range found {
		if lang, dir := inherited(n, "lang"), inherited(n, "dir"); lang != "fa" || dir != "rtl" {
			t.Errorf("%s: the title %q, in a <%s>, takes lang %q and dir %q, want fa and rtl", where, title, n.Data,
				lang, dir)
		}
	}
}

// inherited returns the value of the attribute key on n or on the
// nearest element around it that has it, "" for none.
func inherited(n *html.Node, key string) string {
	for ; n != nil; n = n.Parent {
		if v, ok := attr(n, key); ok {
			return v
		}
	}
	return ""
}

// TestOtherPostsTitlesCarryTheirLanguage: wherever a page shows another
// post's title, in a blog's menu, a novel's links to the posts either
// side, the archive and every search's results, the title carries that
// post's language and direction, not the page's.
func TestOtherPostsTitlesCarryTheirLanguage(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	p.readerOn()
	uma := p.writer("uma", account.RoleUser)
	p.setBlog(uma, "Uma", func(f *app.SettingsForm) { f.Format = "novel" })
	p.publish(uma, "one", app.Edit{Date: post.NoDate{}, Title: "One", Text: "Text."})
	sea := p.publish(uma, "sea", app.Edit{Date: post.NoDate{}, Title: persian, Text: "موج " + persian, Lang: "fa", Dir: render.DirRTL})
	p.publish(uma, "three", app.Edit{Date: post.NoDate{}, Title: "Three", Text: "Text."})
	p.publish(uma, "about", app.Edit{
		Date:  post.NoDate{},
		Title: "درباره", Text: "من", Lang: "fa", Dir: render.DirRTL,
		Kind: post.KindPage, Menu: "1",
	})
	p.indexed(sea)

	_, doc := p.page("/uma/one", http.StatusOK)
	wantTitleLang(t, doc, "the menu", "درباره")
	wantTitleLang(t, doc, "the link to the next post", persian)
	_, doc = p.page("/uma/three", http.StatusOK)
	wantTitleLang(t, doc, "the link to the post before", persian)
	_, doc = p.page("/uma/archive", http.StatusOK)
	wantTitleLang(t, doc, "the archive", persian)
	for _, target := range []string{searchFor("/uma/search", persian), searchFor("/read/search", persian)} {
		_, doc = p.page(target, http.StatusOK)
		for _, r := range resultsOf(t, doc) {
			wantTitleLang(t, r, target, persian)
		}
	}
	_, doc = p.page(searchFor("/blogs/search", persian), http.StatusOK, uma.cookie)
	for _, r := range resultsOf(t, doc) {
		wantTitleLang(t, r, "the writer's search", persian)
	}
}
