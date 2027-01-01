// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"errors"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// postIDs returns the public IDs of page's posts, in its order.
func postIDs(page app.ListPage[app.PostView]) []account.PublicID {
	ids := make([]account.PublicID, 0, len(page.Items))
	for _, v := range page.Items {
		ids = append(ids, v.Post.PublicID)
	}
	return ids
}

// blogIDs returns the public IDs of page's blogs, in its order.
func blogIDs(page app.ListPage[app.BlogView]) []account.PublicID {
	ids := make([]account.PublicID, 0, len(page.Items))
	for _, v := range page.Items {
		ids = append(ids, v.Blog.PublicID)
	}
	return ids
}

// TestListsPageWhole: 120 posts list as pages of 50, 50 and 20, the
// newest made first, the last with no next page, none repeated and none
// missing, though a post is made between two pages; a blog's list pages
// the same, the oldest first; and each item is what Get gives for it.
func TestListsPageWhole(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newPostWorld(t)
	w.perAccount(t, "3")
	ctx := t.Context()
	alice := w.writer(t, "alice", account.RoleUser)
	s := w.sess(t, alice)
	made := make([]account.PublicID, 0, 120)
	for i := range 120 {
		made = append(made, w.create(t, alice, text("Post "+strconv.Itoa(i)), app.HowSave))
	}
	slices.Reverse(made)
	var got []account.PublicID
	var sizes []int
	cursor := ""
	for page := 0; ; page++ {
		list, err := w.posts.ListFor(ctx, s, alice.blog.PublicID, app.PostFilter{}, cursor, app.ListDefault)
		if err != nil {
			t.Fatalf("page %d: %v", page, err)
		}
		if page == 0 {
			for _, v := range list.Items {
				want, err := w.posts.Get(ctx, s, v.Post.PublicID)
				if err != nil || !reflect.DeepEqual(v, want) {
					t.Errorf("listed as %+v, Get gives %+v, %v", v, want, err)
				}
			}
			w.create(t, alice, text("Made between pages"), app.HowSave)
		}
		got, sizes = append(got, postIDs(list)...), append(sizes, len(list.Items))
		if list.Next == "" || page > 3 {
			break
		}
		cursor = list.Next
	}
	if !slices.Equal(sizes, []int{50, 50, 20}) || !slices.Equal(got, made) {
		t.Errorf("pages of %v, %d posts in all; want 50, 50 and 20, each post once, the newest first", sizes, len(got))
	}

	var blogs []account.PublicID
	second := alice
	for _, name := range []string{"second", "third"} {
		b, err := w.blogs.Make(ctx, s, name)
		if err != nil {
			t.Fatalf("Make(%s): %v", name, err)
		}
		blogs = append(blogs, b.PublicID)
		if name == "second" {
			second.blog = b
		}
	}
	first, err := w.blogs.ListFor(ctx, s, "", 2)
	if err != nil || first.Next == "" {
		t.Fatalf("the first page of blogs: %+v, %v", first, err)
	}
	last, err := w.blogs.ListFor(ctx, s, first.Next, 2)
	if err != nil || last.Next != "" {
		t.Fatalf("the last page of blogs: %+v, %v", last, err)
	}
	if ids := append(blogIDs(first), blogIDs(last)...); !slices.Equal(ids, append([]account.PublicID{alice.blog.PublicID},
		blogs...)) {
		t.Errorf("blogs listed as %v, want the oldest first", ids)
	}
	for _, v := range append(first.Items, last.Items...) {
		want, err := w.blogs.Get(ctx, s, v.Blog.PublicID)
		if err != nil || !reflect.DeepEqual(v, want) {
			t.Errorf("listed as %+v, Get gives %+v, %v", v, want, err)
		}
	}
	wantTextCut(t, w, s, second)
}

// wantTextCut fails the test unless six posts of the longest text, made
// in bw's blog, which had none, list as pages of 5 and 1: four fill a
// page's text exactly, and the fifth takes it past app.ListMaxText, so
// the page stops after it.
func wantTextCut(t *testing.T, w *postWorld, s app.Session, bw blogWriter) {
	t.Helper()
	ctx := t.Context()
	if 4*render.MaxTextBytes != app.ListMaxText {
		t.Fatalf("app.ListMaxText is %d, not four posts of the longest text", app.ListMaxText)
	}
	long := strings.Repeat("a", render.MaxTextBytes)
	for range 6 {
		w.create(t, bw, text(long), app.HowSave)
	}
	full, err := w.posts.ListFor(ctx, s, bw.blog.PublicID, app.PostFilter{}, "", app.ListDefault)
	if err != nil || len(full.Items) != 5 || full.Next == "" {
		t.Fatalf("a page of long posts: %d posts, next %q, %v; want 5 and a next page", len(full.Items), full.Next, err)
	}
	rest, err := w.posts.ListFor(ctx, s, bw.blog.PublicID, app.PostFilter{}, full.Next, app.ListDefault)
	if err != nil || len(rest.Items) != 1 || rest.Next != "" {
		t.Errorf("the page after it: %d posts, next %q, %v; want the last 1 and no next page", len(rest.Items),
			rest.Next, err)
	}
}

// TestListsCutToReach: a token of chosen blogs lists those alone, in
// full pages; it lists another blog's posts, its account's own or
// another account's, as *app.NotFoundError; and a token without the read
// scope is *app.ForbiddenError on both lists.
func TestListsCutToReach(t *testing.T) {
	t.Parallel()
	w := newTokenWorld(t)
	w.perAccount(t, "3")
	ctx := t.Context()
	bob := w.writer(t, "bob", account.RoleUser)
	var chosen []blog.Blog
	for _, name := range []string{"notes", "travel"} {
		b, err := w.blogs.Make(ctx, w.sess(t, w.alice), name)
		if err != nil {
			t.Fatalf("Make(%s): %v", name, err)
		}
		chosen = append(chosen, b)
	}
	w.createIn(t, w.alice, chosen[0], text("A note"))
	secret := func(r app.TokenRequest) string {
		t.Helper()
		r.AllBlogs, r.Blogs = false, []account.PublicID{chosen[0].PublicID, chosen[1].PublicID}
		return w.make(t, w.alice, r).Secret.Reveal()
	}
	caller := func(secret string) app.Caller {
		t.Helper()
		c, err := w.tokens.Caller(ctx, secret)
		if err != nil {
			t.Fatalf("Caller: %v", err)
		}
		return c
	}
	reader := caller(secret(readAll("reader")))

	first, err := w.blogs.ListFor(ctx, reader, "", 1)
	if err != nil {
		t.Fatalf("the first page: %v", err)
	}
	last, err := w.blogs.ListFor(ctx, reader, first.Next, 1)
	if err != nil {
		t.Fatalf("the last page: %v", err)
	}
	if ids := append(blogIDs(first), blogIDs(last)...); last.Next != "" ||
		!slices.Equal(ids, []account.PublicID{chosen[0].PublicID, chosen[1].PublicID}) {
		t.Errorf("the token lists %v, then %q; want its two blogs, one a page, and no page after", ids, last.Next)
	}
	if list, err := w.posts.ListFor(ctx, reader, chosen[0].PublicID, app.PostFilter{}, "", app.ListDefault); err != nil ||
		len(list.Items) != 1 {
		t.Errorf("the token on its blog's posts: %d posts, %v; want 1", len(list.Items), err)
	}
	for name, id := range map[string]account.PublicID{"its account's": w.alice.blog.PublicID, "bob's": bob.blog.PublicID} {
		_, err := w.posts.ListFor(ctx, reader, id, app.PostFilter{}, "", app.ListDefault)
		if !errors.As(err, new(*app.NotFoundError)) {
			t.Errorf("the token on %s blog it does not reach: %v, want *app.NotFoundError", name, err)
		}
	}

	r := readAll("writer")
	r.Scopes = []string{"create", "update", "delete"}
	writer := caller(secret(r))
	if _, err := w.blogs.ListFor(ctx, writer, "", app.ListDefault); !errors.As(err, new(*app.ForbiddenError)) {
		t.Errorf("a token that may not read lists blogs: %v, want *app.ForbiddenError", err)
	}
	_, err = w.posts.ListFor(ctx, writer, chosen[0].PublicID, app.PostFilter{}, "", app.ListDefault)
	if !errors.As(err, new(*app.ForbiddenError)) {
		t.Errorf("a token that may not read lists posts: %v, want *app.ForbiddenError", err)
	}
}

// TestListFilter: a blog's posts filtered by kind, by state or by both
// are those alone, the newest made first.
func TestListFilter(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newPostWorld(t)
	ctx := t.Context()
	alice := w.writer(t, "alice", account.RoleUser)
	page := func(menu string) app.Edit {
		return app.Edit{Date: post.NoDate{}, Title: "Page " + menu, Text: "x", Lang: "en", Kind: post.KindPage, Menu: menu}
	}
	draft := w.create(t, alice, text("A draft"), app.HowSave)
	published := w.create(t, alice, text("Published"), app.HowPublish)
	draftPage := w.create(t, alice, page("1"), app.HowSave)
	publishedPage := w.create(t, alice, page("2"), app.HowPublish)
	for _, tc := range []struct {
		name string
		f    app.PostFilter
		want []account.PublicID
	}{
		{"none", app.PostFilter{}, []account.PublicID{publishedPage, draftPage, published, draft}},
		{"posts", app.PostFilter{Kind: app.OnlyKind(post.KindPost)}, []account.PublicID{published, draft}},
		{"pages", app.PostFilter{Kind: app.OnlyKind(post.KindPage)}, []account.PublicID{publishedPage, draftPage}},
		{"drafts", app.PostFilter{State: post.Draft{}}, []account.PublicID{draftPage, draft}},
		{"published", app.PostFilter{State: post.Published{}}, []account.PublicID{publishedPage, published}},
		{"scheduled", app.PostFilter{State: post.Scheduled{}}, []account.PublicID{}},
		{
			"published pages",
			app.PostFilter{Kind: app.OnlyKind(post.KindPage), State: post.Published{}},
			[]account.PublicID{publishedPage},
		},
	} {
		list, err := w.posts.ListFor(ctx, w.sess(t, alice), alice.blog.PublicID, tc.f, "", app.ListDefault)
		if got := postIDs(list); err != nil || !slices.Equal(got, tc.want) || list.Next != "" {
			t.Errorf("%s: %v, next %q, %v; want %v", tc.name, got, list.Next, err, tc.want)
		}
	}
}

// TestCursorBoundToItsList: a cursor of another blog's posts, of another
// filter, of the other list, of another account's blog, cut short, or of
// 10,000 characters, is an *app.InvalidError of the cursor, as a limit
// outside 1 to ListMax is of the limit; and another account's cursor of
// its blogs lists the caller's own blogs alone.
func TestCursorBoundToItsList(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newPostWorld(t)
	w.perAccount(t, "2")
	ctx := t.Context()
	alice := w.writer(t, "alice", account.RoleUser)
	bob := w.writer(t, "bob", account.RoleUser)
	s := w.sess(t, alice)
	second, err := w.blogs.Make(ctx, s, "second")
	if err != nil {
		t.Fatalf("Make(second): %v", err)
	}
	for range 2 {
		w.create(t, alice, text("First's"), app.HowSave)
		w.createIn(t, alice, second, text("Second's"))
		w.create(t, bob, text("Bob's"), app.HowSave)
	}
	if _, err := w.blogs.Make(ctx, w.sess(t, bob), "bobs-second"); err != nil {
		t.Fatalf("Make(bobs-second): %v", err)
	}
	next := func(page app.ListPage[app.PostView], err error) string {
		t.Helper()
		if err != nil || page.Next == "" {
			t.Fatalf("a page with a next: %+v, %v", page, err)
		}
		return page.Next
	}
	none := app.PostFilter{}
	firsts := next(w.posts.ListFor(ctx, s, alice.blog.PublicID, none, "", 1))
	drafts := next(w.posts.ListFor(ctx, s, alice.blog.PublicID, app.PostFilter{State: post.Draft{}}, "", 1))
	bobs := next(w.posts.ListFor(ctx, w.sess(t, bob), bob.blog.PublicID, none, "", 1))
	bobBlogs, err := w.blogs.ListFor(ctx, w.sess(t, bob), "", 1)
	if err != nil || bobBlogs.Next == "" {
		t.Fatalf("bob's first page of blogs: %+v, %v", bobBlogs, err)
	}
	aliceBlogs, err := w.blogs.ListFor(ctx, s, "", 1)
	if err != nil || aliceBlogs.Next == "" {
		t.Fatalf("alice's first page of blogs: %+v, %v", aliceBlogs, err)
	}

	wantInvalid := func(what string, field app.Field, err error) {
		t.Helper()
		if e, ok := errors.AsType[*app.InvalidError](err); !ok || e.Field != field {
			t.Errorf("%s: %v, want *app.InvalidError of %s", what, err, field)
		}
	}
	posts := func(blogID account.PublicID, f app.PostFilter, cursor string, limit int) error {
		_, err := w.posts.ListFor(ctx, s, blogID, f, cursor, limit)
		return err
	}
	for what, err := range map[string]error{
		"another blog's":             posts(second.PublicID, none, firsts, 1),
		"another filter's":           posts(alice.blog.PublicID, none, drafts, 1),
		"no filter's, with a filter": posts(alice.blog.PublicID, app.PostFilter{State: post.Draft{}}, firsts, 1),
		"the blogs list's":           posts(alice.blog.PublicID, none, aliceBlogs.Next, 1),
		"another account's blog's":   posts(alice.blog.PublicID, none, bobs, 1),
		"10,000 characters":          posts(alice.blog.PublicID, none, strings.Repeat("A", 10_000), 1),
	} {
		wantInvalid(what, app.FieldCursor, err)
	}
	_, err = w.blogs.ListFor(ctx, s, firsts, 1)
	wantInvalid("a posts list's on the blogs list", app.FieldCursor, err)
	for n := 1; n < len(firsts); n++ {
		wantInvalid("cut to "+strconv.Itoa(n), app.FieldCursor, posts(alice.blog.PublicID, none, firsts[:n], 1))
	}
	for _, limit := range []int{0, -1, app.ListMax + 1} {
		wantInvalid("a limit of "+strconv.Itoa(limit), app.FieldLimit, posts(alice.blog.PublicID, none, "", limit))
		_, err := w.blogs.ListFor(ctx, s, "", limit)
		wantInvalid("a blogs list's limit of "+strconv.Itoa(limit), app.FieldLimit, err)
	}
	if err := posts(alice.blog.PublicID, none, "", app.ListMax); err != nil {
		t.Errorf("a limit of ListMax: %v", err)
	}

	list, err := w.blogs.ListFor(ctx, s, bobBlogs.Next, app.ListMax)
	if err != nil {
		t.Fatalf("bob's cursor of blogs, given by alice: %v", err)
	}
	for _, v := range list.Items {
		if v.Blog.PublicID != second.PublicID && v.Blog.PublicID != alice.blog.PublicID {
			t.Errorf("bob's cursor of blogs, given by alice, lists %s, a blog not hers", v.Blog.Name)
		}
	}
}
