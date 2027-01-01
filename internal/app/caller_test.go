// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/apitoken"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// tokenOf returns a TokenCaller of bw's account that may do scopes on
// reach.
func (w *postWorld) tokenOf(t *testing.T, bw blogWriter, reach apitoken.Reach, scopes ...apitoken.Scope,
) app.TokenCaller {
	t.Helper()
	set, err := apitoken.NewScopes(scopes...)
	if err != nil {
		t.Fatal(err)
	}
	name, err := apitoken.NewName("a script")
	if err != nil {
		t.Fatal(err)
	}
	return app.NewTokenCaller(w.sess(t, bw).Account(), apitoken.Grant{Scopes: set, Reach: reach}, 1,
		newPublicID(t), name)
}

// allBut returns every scope but sc.
func allBut(sc apitoken.Scope) []apitoken.Scope {
	var out []apitoken.Scope
	for _, s := range []apitoken.Scope{
		apitoken.ScopeRead, apitoken.ScopeCreate, apitoken.ScopeUpdate, apitoken.ScopeDelete,
	} {
		if s != sc {
			out = append(out, s)
		}
	}
	return out
}

// TestTokenChecks: for each use case a token shares with the website, a
// token with its scope on its own blog is allowed; one without the scope
// is *app.ForbiddenError, on its own blog and on another account's alike;
// and one with the scope is the same *app.NotFoundError on another
// account's blog and on a blog of its own it does not reach.
func TestTokenChecks(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	w.perAccount(t, "2")
	alice := w.writer(t, "alice", account.RoleUser)
	bob := w.writer(t, "bob", account.RoleUser)
	second, err := w.blogs.Make(t.Context(), w.sess(t, alice), "second")
	if err != nil {
		t.Fatalf("Make(second): %v", err)
	}
	bobs := w.create(t, bob, text("Bob's"), app.HowSave)
	unreached := w.createIn(t, alice, second, text("Elsewhere"))
	type useCase struct {
		name  string
		scope apitoken.Scope
		// own, foreign and unreached are what the use case is given:
		// a blog or a post of alice's first blog, of bob's, and of
		// alice's second.
		own, foreign, unreached func() account.PublicID
		do                      func(c app.Caller, id account.PublicID) error
	}
	blogOf := func(b blog.Blog) func() account.PublicID { return func() account.PublicID { return b.PublicID } }
	fixed := func(id account.PublicID) func() account.PublicID { return func() account.PublicID { return id } }
	fresh := func() account.PublicID { return w.create(t, alice, text("Mine"), app.HowSave) }
	cases := []useCase{
		{
			"Blogs.Get", apitoken.ScopeRead, blogOf(alice.blog), blogOf(bob.blog), blogOf(second),
			func(c app.Caller, id account.PublicID) error {
				_, err := w.blogs.Get(t.Context(), c, id)
				return err
			},
		},
		{
			"Posts.Get", apitoken.ScopeRead, fresh, fixed(bobs), fixed(unreached),
			func(c app.Caller, id account.PublicID) error {
				_, err := w.posts.Get(t.Context(), c, id)
				return err
			},
		},
		{
			"Posts.Create", apitoken.ScopeCreate, blogOf(alice.blog), blogOf(bob.blog), blogOf(second),
			func(c app.Caller, id account.PublicID) error {
				_, err := w.posts.Create(t.Context(), c, id, newKey(t), text("By a token"), app.HowSave)
				return err
			},
		},
		{
			"Posts.Save", apitoken.ScopeUpdate, fresh, fixed(bobs), fixed(unreached),
			func(c app.Caller, id account.PublicID) error {
				_, err := w.posts.Save(t.Context(), c, id, 1, text("Changed by a token"), app.HowSave)
				return err
			},
		},
		{
			"Posts.Delete", apitoken.ScopeDelete, fresh, fixed(bobs), fixed(unreached),
			func(c app.Caller, id account.PublicID) error {
				return w.posts.Delete(t.Context(), c, id)
			},
		},
	}
	reach := apitoken.OnlyBlogs(int64(alice.blog.ID))
	for _, uc := range cases {
		without := w.tokenOf(t, alice, apitoken.AllBlogs(), allBut(uc.scope)...)
		for what, id := range map[string]account.PublicID{"its own": uc.own(), "another account's": uc.foreign()} {
			if err := uc.do(without, id); !isForbidden(err) {
				t.Errorf("%s without its scope on %s blog: %v, want *app.ForbiddenError", uc.name, what, err)
			}
		}
		with := w.tokenOf(t, alice, reach, uc.scope)
		foreign, unreachedErr := uc.do(with, uc.foreign()), uc.do(with, uc.unreached())
		if _, ok := errors.AsType[*app.NotFoundError](foreign); !ok {
			t.Errorf("%s on another account's blog: %v, want *app.NotFoundError", uc.name, foreign)
		}
		if foreign == nil || unreachedErr == nil || foreign.Error() != unreachedErr.Error() {
			t.Errorf("%s on a blog of its own it does not reach: %v, want the same error as on another account's, %v",
				uc.name, unreachedErr, foreign)
		}
		if err := uc.do(with, uc.own()); err != nil {
			t.Errorf("%s with its scope on its own blog: %v", uc.name, err)
		}
	}
	if w.row(t, bobs).body != "Bob's" || w.row(t, unreached).body != "Elsewhere" {
		t.Error("a refused token changed a post")
	}
}

// createIn makes a post in bw's blog b from e, saved, and returns its
// public ID.
func (w *postWorld) createIn(t *testing.T, bw blogWriter, b blog.Blog, e app.Edit) account.PublicID {
	t.Helper()
	c, err := w.posts.Create(t.Context(), w.sess(t, bw), b.PublicID, newKey(t), e, app.HowSave)
	if err != nil {
		t.Fatalf("Create in %s: %v", b.Name, err)
	}
	return c.ID
}

// TestTokenCannotMove: a token that names a blog for a post, in a create
// or a save, is *app.ForbiddenError, and the post stays where it is.
func TestTokenCannotMove(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	w.perAccount(t, "2")
	alice := w.writer(t, "alice", account.RoleUser)
	second, err := w.blogs.Make(t.Context(), w.sess(t, alice), "second")
	if err != nil {
		t.Fatalf("Make(second): %v", err)
	}
	id := w.create(t, alice, text("Here"), app.HowSave)
	tok := w.tokenOf(t, alice, apitoken.AllBlogs(), apitoken.ScopeCreate, apitoken.ScopeUpdate)
	moved := text("Moved")
	moved.Blog = second.PublicID
	if _, err := w.posts.Create(t.Context(), tok, alice.blog.PublicID, newKey(t), moved, app.HowSave); !isForbidden(err) {
		t.Errorf("a token's Create into another blog: %v, want *app.ForbiddenError", err)
	}
	if _, err := w.posts.Save(t.Context(), tok, id, 1, moved, app.HowSave); !isForbidden(err) {
		t.Errorf("a token's Save into another blog: %v, want *app.ForbiddenError", err)
	}
	if r := w.row(t, id); r.blog != int64(alice.blog.ID) || r.body != "Here" {
		t.Errorf("the post is in blog %d with %q, want where it was, as it was", r.blog, r.body)
	}
	if n := w.count(t, `SELECT count(*) FROM posts`); n != 1 {
		t.Errorf("%d posts, want 1", n)
	}
}

// TestTokenCannotAutosave: a token's autosave, in a create or a save, is
// *app.ForbiddenError, and writes nothing.
func TestTokenCannotAutosave(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, text("Here"), app.HowSave)
	tok := w.tokenOf(t, alice, apitoken.AllBlogs(), apitoken.ScopeCreate, apitoken.ScopeUpdate)
	if _, err := w.posts.Create(t.Context(), tok, alice.blog.PublicID, newKey(t), text("Typed"),
		app.HowAutosave); !isForbidden(err) {
		t.Errorf("a token's autosave of a new post: %v, want *app.ForbiddenError", err)
	}
	if _, err := w.posts.Save(t.Context(), tok, id, 1, text("Typed"), app.HowAutosave); !isForbidden(err) {
		t.Errorf("a token's autosave of a post: %v, want *app.ForbiddenError", err)
	}
	if r := w.row(t, id); r.version != 1 || r.body != "Here" {
		t.Errorf("the post is at %d with %q, want as it was", r.version, r.body)
	}
	if n := w.count(t, `SELECT count(*) FROM posts`); n != 1 {
		t.Errorf("%d posts, want 1", n)
	}
}

// TestCreateAgain: a create under a key made with CreateKeyOf answers
// Again false; the same again answers Again true for the same post; and
// another text under the key answers Again true too, leaving the post as
// it was. Each makes one post.
func TestCreateAgain(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	tok := w.tokenOf(t, alice, apitoken.AllBlogs(), apitoken.ScopeCreate)
	id := newPublicID(t)
	key := app.CreateKeyOf(id, "sync-1")
	if key == (app.CreateKey{}) || key == app.CreateKeyOf(id, "sync-2") {
		t.Fatalf("CreateKeyOf gives %x, want a key of its own for each text", key)
	}
	var made []app.Created
	for _, e := range []app.Edit{text("First"), text("First"), text("Other")} {
		c, err := w.posts.Create(t.Context(), tok, alice.blog.PublicID, key, e, app.HowSave)
		if err != nil {
			t.Fatalf("Create(%q): %v", e.Text, err)
		}
		made = append(made, c)
	}
	if got := []bool{made[0].Again, made[1].Again, made[2].Again}; !slices.Equal(got, []bool{false, true, true}) {
		t.Errorf("Again is %v, want false, true, true", got)
	}
	if made[1].ID != made[0].ID || made[2].ID != made[0].ID {
		t.Errorf("the creates answered %s, %s and %s, want one post", made[0].ID, made[1].ID, made[2].ID)
	}
	if n := w.count(t, `SELECT count(*) FROM posts`); n != 1 {
		t.Errorf("%d posts, want 1", n)
	}
	if r := w.row(t, made[0].ID); r.body != "First" || r.version != 1 {
		t.Errorf("the post holds %q at %d, want the first text at 1", r.body, r.version)
	}
}

// TestIDAt covers both generations of a slug and the caller rules on each lookup.
func TestIDAt(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newPostWorld(t)
	w.perAccount(t, "2")
	alice := w.writer(t, "alice", account.RoleUser)
	bob := w.writer(t, "bob", account.RoleUser)
	other, err := w.blogs.Make(t.Context(), w.sess(t, alice), "other")
	if err != nil {
		t.Fatal(err)
	}
	edit := titled("Original", "Body")
	id := w.create(t, alice, edit, app.HowPublish)
	edit.Slug = "renamed"
	w.saved(t, alice, id, 1, edit, app.HowPublish)
	w.create(t, bob, edit, app.HowPublish)
	w.createIn(t, alice, other, edit)
	reach := apitoken.OnlyBlogs(int64(alice.blog.ID))
	caller := w.tokenOf(t, alice, reach, apitoken.ScopeUpdate)
	at := func(c app.Caller, b blog.Blog, s string) (account.PublicID, error) {
		slug, err := post.ParseSlug(s)
		if err != nil {
			t.Fatal(err)
		}
		return w.posts.IDAt(t.Context(), c, apitoken.ActUpdate, b.Name, slug)
	}
	for _, s := range []string{"original", "renamed"} {
		got, err := at(caller, alice.blog, s)
		if got != id || err != nil {
			t.Errorf("IDAt(%s) = %v, %v; want %v", s, got, err, id)
		}
	}
	for _, c := range []struct {
		blog blog.Blog
		slug string
	}{{bob.blog, "renamed"}, {other, "renamed"}, {alice.blog, "absent"}} {
		got, err := at(caller, c.blog, c.slug)
		if _, ok := errors.AsType[*app.NotFoundError](err); !ok || err.Error() != (&app.NotFoundError{}).Error() || got != (account.PublicID{}) {
			t.Errorf("IDAt(%v, %s) = %v, %v; want not found", c.blog.Name, c.slug, got, err)
		}
	}
	moved := w.create(t, alice, titled("Moved", "Body"), app.HowPublish)
	w.saved(t, alice, moved, 1, e2(titled("Moved", "Body"), other.PublicID), app.HowPublish)
	onlyDestination := w.tokenOf(t, alice, apitoken.OnlyBlogs(int64(other.ID)), apitoken.ScopeUpdate)
	for _, token := range []app.TokenCaller{caller, onlyDestination} {
		if _, err := at(token, alice.blog, "moved"); err == nil {
			t.Error("resolved moved post with access to just one blog")
		} else if _, ok := errors.AsType[*app.NotFoundError](err); !ok {
			t.Errorf("moved post: %v; want not found", err)
		}
	}
	if got, err := at(w.sess(t, alice), alice.blog, "moved"); got != moved || err != nil {
		t.Errorf("moved post by its old address: %v, %v", got, err)
	}
	if _, err := at(w.tokenOf(t, alice, reach, apitoken.ScopeRead), bob.blog, "absent"); !isForbidden(err) {
		t.Errorf("IDAt without update scope: %v", err)
	}
}
