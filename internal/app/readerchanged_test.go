// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/access"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/post"
)

// TestReaderModifiedNeverMovesBack: when a post or a blog leaves the
// reader, as the newest post is unpublished or deleted, its blog is
// deleted or turns private, or its writer is turned off or deleted, or
// comes back, as its writer is turned on again, the reader's page, the
// reader's feed and the sitemap each say they changed then, never at an
// older time from the posts left.
func TestReaderModifiedNeverMovesBack(t *testing.T) {
	t.Parallel()
	w := newDiscoveryWorld(t)
	w.readerOn(t)
	ann := w.blogOf(t, "ann", "blog")
	ben := w.blogOf(t, "ben", "blog")
	cat := w.blogOf(t, "cat", "blog")
	step := func() time.Time {
		at := w.clock.now().Add(time.Minute).Truncate(time.Millisecond)
		w.clock.set(at)
		return at
	}
	w.publish(t, ann, titled("Ann's post", "Plovers"))
	step()
	w.publish(t, ben, titled("Ben's post", "Terns"))
	step()
	older, _ := w.publish(t, cat, titled("Cat's older post", "Gulls"))
	step()
	newest := titled("Cat's newest post", "Skuas")
	newestID, _ := w.publish(t, cat, newest)
	elsewhere := w.secondBlog(t, cat, "catsnotes", "UTC")
	step()
	other := titled("Cat's other blog's post", "Auks")
	other.Blog = elsewhere.PublicID
	w.create(t, cat, other, app.HowPublish)
	changes := []struct {
		what   string
		change func()
	}{
		{"the newest post's blog deleted", func() {
			if err := w.blogs.Delete(t.Context(), w.sess(t, cat), elsewhere.PublicID, "catsnotes"); err != nil {
				t.Fatalf("Blogs.Delete: %v", err)
			}
		}},
		{"the newest post unpublished", func() {
			// Published by its first save, it is at version 1.
			w.saved(t, cat, newestID, post.Version(1), newest, app.HowUnpublish)
		}},
		{"the newest post deleted", func() {
			if err := w.posts.Delete(t.Context(), w.sess(t, cat), older); err != nil {
				t.Fatalf("Posts.Delete: %v", err)
			}
		}},
		{"ben's blog turned private", func() {
			w.settle(t, ben, func(f *app.SettingsForm) { f.Visibility = "private" })
		}},
		{"ann turned off", func() {
			if err := w.accounts.Disable(t.Context(), app.ByOperator{}, ann.acct.Username); err != nil {
				t.Fatalf("Disable: %v", err)
			}
		}},
		{"ann turned on again", func() {
			if err := w.accounts.Enable(t.Context(), app.ByOperator{}, ann.acct.Username); err != nil {
				t.Fatalf("Enable: %v", err)
			}
		}},
		{"ann deleted", func() {
			if err := w.accounts.Delete(t.Context(), &app.DeleteByOperator{Username: ann.acct.Username}); err != nil {
				t.Fatalf("Delete: %v", err)
			}
		}},
	}
	for _, c := range changes {
		at := step()
		c.change()
		step()
		if got := w.readerPage(t, access.Stranger{}, address.TagKey{}, 1).Modified; got.Before(at) {
			t.Errorf("after %s the reader's page changed at %v, want %v or later", c.what, got, at)
		}
		feed, err := w.feeds.Reader(t.Context(), address.FeedAtom)
		if err != nil {
			t.Fatalf("Feeds.Reader: %v", err)
		}
		if feed.Modified.Before(at) {
			t.Errorf("after %s the reader's feed changed at %v, want %v or later", c.what, feed.Modified, at)
		}
		sm, err := w.sitemaps.Part(t.Context(), sitemapNumber(t, 0))
		if err != nil {
			t.Fatalf("Sitemaps.Part: %v", err)
		}
		if sm.Modified.Before(at) {
			t.Errorf("after %s the sitemap changed at %v, want %v or later", c.what, sm.Modified, at)
		}
	}
}
