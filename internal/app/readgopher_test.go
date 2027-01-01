// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"errors"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/access"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/site"
)

// overGopher is how the Gopher server asks: with no asker and no unlock.
func overGopher() app.Asking { return app.Asking{Via: app.SurfaceGopher} }

// TestNewBlogHasGopherOn: an account's first blog, and every blog it
// makes after, starts with its Gopher switch on.
func TestNewBlogHasGopherOn(t *testing.T) {
	t.Parallel()
	w := newReadingWorld(t)
	w.perAccount(t, "2")
	bw := w.writer(t, "alice", account.RoleUser)
	second, err := w.blogs.Make(t.Context(), w.sess(t, bw), "alice-two")
	if err != nil {
		t.Fatalf("Make: %v", err)
	}
	for _, id := range []account.PublicID{bw.blog.PublicID, second.PublicID} {
		v, err := w.blogs.Get(t.Context(), w.sess(t, bw), id)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if v.Blog.Settings.Gopher != blog.GopherOn {
			t.Errorf("%s starts with its Gopher switch %q, want on", v.Blog.Name, v.Blog.Settings.Gopher)
		}
	}
}

// TestSwitchOffHidesFromGopherOnly: with its switch off, every page of a
// public blog is over Gopher the same *NotFoundError as a blog that does not
// exist, and the web still serves it; turned on again, Gopher serves it.
func TestSwitchOffHidesFromGopherOnly(t *testing.T) {
	t.Parallel()
	w := newReadingWorld(t)
	bw := w.blogOf(t, "alice", "blog")
	_, slug := w.publish(t, bw, titled("Open", "Text #alpha"))
	tag := tagKey(t, "alpha")
	missing := blogName(t, "no-such-blog")

	for page, err := range w.everyPage(t, overGopher(), bw.blog.Name, slug, tag) {
		if err != nil {
			t.Errorf("Gopher's %s with the switch on = %v, want it served", page, err)
		}
	}
	w.settle(t, bw, func(f *app.SettingsForm) { f.Gopher = blog.GopherOff })
	none := w.everyPage(t, overGopher(), missing, slug, tag)
	for page, err := range w.everyPage(t, overGopher(), bw.blog.Name, slug, tag) {
		wantNotFound(t, "Gopher's "+page+" with the switch off", err)
		if err == nil || none[page] == nil || err.Error() != none[page].Error() {
			t.Errorf("Gopher's %s: switched off %v, missing %v; want the same", page, err, none[page])
		}
	}
	for page, err := range w.everyPage(t, stranger(), bw.blog.Name, slug, tag) {
		if err != nil {
			t.Errorf("the web's %s with the switch off = %v, want it served", page, err)
		}
	}
	w.settle(t, bw, func(f *app.SettingsForm) { f.Gopher = blog.GopherOn })
	if _, err := w.reading.Home(t.Context(), overGopher(), bw.blog.Name, pageNumber(t, 1)); err != nil {
		t.Errorf("Gopher's home with the switch on again = %v, want it served", err)
	}
}

// TestGopherIgnoresUnlockAndOwner: over Gopher the asker and the unlock
// are not read: a password blog is *NotFoundError with its unlock held, never
// *LockedError; a private blog is *NotFoundError to its own writer; and on a
// members-only site a member is asked to sign in, as a stranger is.
func TestGopherIgnoresUnlockAndOwner(t *testing.T) {
	t.Parallel()
	w := newReadingWorld(t)
	locked, slug := w.passwordBlog(t, "alice")
	unlocked, ok := w.try(t, locked.blog.Name).(*app.Unlocked)
	if !ok {
		t.Fatal("alice's blog did not unlock")
	}
	tag := tagKey(t, "alpha")
	held := app.Asking{Who: access.Stranger{}, Unlock: unlocked.Token, Via: app.SurfaceGopher}
	for name, a := range map[string]app.Asking{"with no unlock": overGopher(), "with its unlock": held} {
		for page, err := range w.everyPage(t, a, locked.blog.Name, slug, tag) {
			wantNotFound(t, "Gopher's "+page+" of a password blog "+name, err)
		}
	}

	private := w.blogOf(t, "bob", "blog")
	_, hidden := w.publish(t, private, titled("Hidden", "Text #alpha"))
	w.settle(t, private, func(f *app.SettingsForm) { f.Visibility = "private" })
	owner := asMember(private)
	owner.Via = app.SurfaceGopher
	for page, err := range w.everyPage(t, owner, private.blog.Name, hidden, tag) {
		wantNotFound(t, "Gopher's "+page+" of a private blog, asked as its writer", err)
	}

	open := w.blogOf(t, "carol", "blog")
	_, slug = w.publish(t, open, titled("Open", "Text #alpha"))
	if _, err := w.settings.ChangeSite(t.Context(), site.ModeMulti, func(s *site.Settings) error {
		s.MembersOnly = site.On
		return nil
	}); err != nil {
		t.Fatalf("ChangeSite: %v", err)
	}
	member := asMember(private)
	member.Via = app.SurfaceGopher
	for _, b := range []blog.Name{open.blog.Name, blogName(t, "no-such-blog")} {
		for page, err := range w.everyPage(t, member, b, slug, tag) {
			if !errors.Is(err, app.ErrSignInNeeded) {
				t.Errorf("a member's %s of %s over Gopher on a members-only site = %v, want ErrSignInNeeded", page, b, err)
			}
		}
	}
}

// TestMovedIntoHiddenBlogIsNotFound: over Gopher a post's old address is
// *MovedError only when Gopher serves the blog the post moved to: into a blog
// whose switch is off it is *NotFoundError, though the web still sends a
// stranger on.
func TestMovedIntoHiddenBlogIsNotFound(t *testing.T) {
	t.Parallel()
	w := newReadingWorld(t)
	w.perAccount(t, "3")
	bw := w.blogOf(t, "alice", "blog")
	move := func(t *testing.T, name string, gopher blog.GopherSwitch) post.Slug {
		t.Helper()
		id, old := w.publish(t, bw, titled("Moving to "+name, "Text"))
		b, err := w.blogs.Make(t.Context(), w.sess(t, bw), name)
		if err != nil {
			t.Fatal(err)
		}
		f := validForm()
		f.Gopher = gopher
		if err := w.blogs.SaveSettings(t.Context(), w.sess(t, bw), b.PublicID, f); err != nil {
			t.Fatal(err)
		}
		e := titled("Moving to "+name, "Text")
		e.Blog = b.PublicID
		w.saved(t, bw, id, 1, e, app.HowPublish)
		return old
	}
	ctx := t.Context()
	off := move(t, "gopher-off", blog.GopherOff)
	on := move(t, "gopher-on", blog.GopherOn)
	_, err := w.reading.Post(ctx, overGopher(), bw.blog.Name, off)
	wantNotFound(t, "Gopher's old address into a blog with its switch off", err)
	if _, err := w.reading.Post(ctx, stranger(), bw.blog.Name, off); !isMoved(err) {
		t.Errorf("the web's old address into a blog with its Gopher switch off = %v, want *MovedError", err)
	}
	if _, err := w.reading.Post(ctx, overGopher(), bw.blog.Name, on); !isMoved(err) {
		t.Errorf("Gopher's old address into a blog it serves = %v, want *MovedError", err)
	}
}
