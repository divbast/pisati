// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"database/sql"
	"fmt"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/store"
)

// listedPost is a post a test writes straight into the database: n,
// which makes its public ID its own; its kind and state; its title; when
// it was saved; its writer's date and when it is scheduled, each 0 for
// none; and its menu place, 0 for none.
type listedPost struct {
	n                         byte
	kind, state, title        string
	saved, date, sched, place int64
}

// insert writes l into the blog of bw, in s, and returns its public ID.
func (l listedPost) insert(t *testing.T, s *store.Store, bw blogWriter) account.PublicID {
	t.Helper()
	var raw [16]byte
	raw[0], raw[1] = 0xA5, l.n
	id, err := account.NewPublicID(raw)
	if err != nil {
		t.Fatal(err)
	}
	opt := func(v int64) sql.NullInt64 { return sql.NullInt64{Int64: v, Valid: v != 0} }
	first := sql.NullInt64{}
	if l.state == "published" {
		first = sql.NullInt64{Int64: 1, Valid: true}
	}
	exec(t, s, `INSERT INTO posts (public_id, blog_id, kind, state, slug, writer_date, scheduled_at, first_public_at,
		menu_place, title, lang, dir, created_at, updated_at)
		VALUES (?, (SELECT id FROM blogs WHERE public_id = ?), ?, ?, ?, ?, ?, ?, ?, ?, 'en', 'auto', 1, ?)`,
		id.String(), bw.blog.PublicID.String(), l.kind, l.state, fmt.Sprintf("s%d", l.n), opt(l.date), opt(l.sched),
		first, opt(l.place), l.title, l.saved)
	return id
}

// page returns the page number n, failing the test for none.
func page(t *testing.T, n int) address.PageNumber {
	t.Helper()
	p, ok := address.PageNumberOf(n)
	if !ok {
		t.Fatalf("PageNumberOf(%d) is no page", n)
	}
	return p
}

// itemTitles returns the titles of items, in order.
func itemTitles(items []app.PostItem) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.Title
	}
	return out
}

// numbered returns the titles prefix+n for n from from down to to, or up
// when to is greater.
func numbered(prefix string, from, to int) []string {
	var out []string
	step := -1
	if to > from {
		step = 1
	}
	for n := from; ; n += step {
		out = append(out, fmt.Sprintf("%s%d", prefix, n))
		if n == to {
			return out
		}
	}
}

// TestListBlogPagesEachGroup: each group of a blog's list turns its own
// pages, 50 a page, in its own order, saying whether an older page
// follows; a page past the last of a group that has one is *NotFoundError.
func TestListBlogPagesEachGroup(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	var n byte
	add := func(l listedPost) {
		n++
		l.n = n
		l.insert(t, w.s, alice)
	}
	// 120 drafts, the last saved last; 60 published, the latest dated
	// last; 3 scheduled, the soonest last; 55 pages, two to a menu place
	// from the 51st on.
	for i := 1; i <= 120; i++ {
		add(listedPost{kind: "post", state: "draft", title: fmt.Sprintf("d%d", i), saved: int64(i)})
	}
	for i := 1; i <= 60; i++ {
		add(listedPost{kind: "post", state: "published", title: fmt.Sprintf("p%d", i), saved: 1, date: int64(1000 + i)})
	}
	for i := 1; i <= 3; i++ {
		add(listedPost{kind: "post", state: "scheduled", title: fmt.Sprintf("s%d", i), saved: 1, sched: int64(9000 - i)})
	}
	for i := 1; i <= 55; i++ {
		add(listedPost{kind: "page", state: "draft", title: fmt.Sprintf("g%d", i), saved: 1, place: int64((i-1)%50 + 1)})
	}
	sess := w.sess(t, alice)
	list := func(p app.GroupPages) app.BlogPosts {
		t.Helper()
		l, err := w.posts.ListBlog(t.Context(), sess, alice.blog.PublicID, p)
		if err != nil {
			t.Fatalf("ListBlog(%+v): %v", p, err)
		}
		return l
	}
	wantGroup := func(what string, g app.PostGroup, titles []string, older app.More) {
		t.Helper()
		if got := itemTitles(g.Posts); fmt.Sprint(got) != fmt.Sprint(titles) || g.Older != older {
			t.Errorf("%s = %v, older %v; want %v, older %v", what, got, g.Older, titles, older)
		}
	}
	first := list(app.GroupPages{})
	wantGroup("the drafts' first page", first.Drafts, numbered("d", 120, 71), app.HasMore)
	wantGroup("the published' first page", first.Published, numbered("p", 60, 11), app.HasMore)
	wantGroup("the scheduled", first.Scheduled, numbered("s", 3, 1), app.NoMore)
	pages := []string{}
	for place := 1; place <= 50; place++ {
		pages = append(pages, fmt.Sprintf("g%d", place))
		if place <= 5 {
			pages = append(pages, fmt.Sprintf("g%d", place+50))
		}
	}
	wantGroup("the pages' first page", first.Pages, pages[:50], app.HasMore)

	later := list(app.GroupPages{Drafts: page(t, 3), Published: page(t, 2), Pages: page(t, 2)})
	wantGroup("the drafts' third page", later.Drafts, numbered("d", 20, 1), app.NoMore)
	wantGroup("the published' second page", later.Published, numbered("p", 10, 1), app.NoMore)
	wantGroup("the scheduled, beside other groups' pages", later.Scheduled, numbered("s", 3, 1), app.NoMore)
	wantGroup("the pages' second page", later.Pages, []string{"g46", "g47", "g48", "g49", "g50"}, app.NoMore)
	second := list(app.GroupPages{Drafts: page(t, 2)})
	wantGroup("the drafts' second page", second.Drafts, numbered("d", 70, 21), app.HasMore)

	for what, p := range map[string]app.GroupPages{
		"the drafts' fourth page":     {Drafts: page(t, 4)},
		"the scheduled's second page": {Scheduled: page(t, 2)},
		"the published' third page":   {Published: page(t, 3)},
		"the pages' third page":       {Pages: page(t, 3)},
	} {
		_, err := w.posts.ListBlog(t.Context(), sess, alice.blog.PublicID, p)
		wantNotFound(t, what, err)
	}
}
