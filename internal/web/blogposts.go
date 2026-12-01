// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"fmt"
	"net/http"
	"time"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/post"
	"github.com/divbast/pisati/internal/web/msg"
)

// postItem is a post as the list of a blog's posts shows it: its public
// ID, its title, Untitled for none, when it was saved, published or is to
// be, or that its time passed while its account was off, whether it has
// changes its readers do not see, and its links.
type postItem struct {
	id, title, when string
	changed         bool
	edit, preview   string
}

// postGroup is one group of a blog's posts, under its heading.
type postGroup struct {
	id, heading string
	items       []postItem
}

// blogPostsView is what the list of a blog's posts shows: the blog's
// title, what the page answers, "" for nothing, its links, and its posts
// in their groups.
type blogPostsView struct {
	title, status, newPost, settings string
	groups                           []postGroup
}

// blogPostsPage serves the posts of the blog the path names, the
// account's own, grouped as drafts, scheduled, published and pages; a
// scheduled time is shown in the blog's time zone.
func (s *Site) blogPostsPage(w http.ResponseWriter, r *http.Request) {
	id, ok := s.blogOf(w, r)
	if !ok {
		return
	}
	s.showBlogPosts(w, r, id, "")
}

// showBlogPosts answers with the posts of the blog id, the account's own,
// saying status above them, when it is not "": the site's 404 page for a
// blog of another account, and for none.
func (s *Site) showBlogPosts(w http.ResponseWriter, r *http.Request, id account.PublicID, status string) {
	sess, _ := SessionFrom(r.Context())
	b, err := s.blogs.Get(r.Context(), sess, id)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	posts, err := s.posts.ListBlog(r.Context(), sess, id)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	zone, err := time.LoadLocation(b.Blog.Settings.Zone.Name())
	if err != nil {
		s.serverError(w, r, fmt.Errorf("a blog's time zone cannot be loaded: %w", err))
		return
	}
	l := msg.English
	items := func(list []app.PostItem) []postItem {
		out := make([]postItem, 0, len(list))
		for _, p := range list {
			out = append(out, postItemOf(l, p, zone))
		}
		return out
	}
	v := blogPostsView{
		title: b.Blog.Settings.Title.String(), status: status, newPost: newPostHref(id), settings: blogHref(id, "/settings"),
		groups: []postGroup{
			{"drafts", msg.DraftsHeading(l), items(posts.Drafts)},
			{"scheduled", msg.ScheduledHeading(l), items(posts.Scheduled)},
			{"published", msg.PublishedHeading(l), items(posts.Published)},
			{"pages", msg.PagesHeading(l), items(posts.Pages)},
		},
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.render(w, r, http.StatusOK, msg.PageTitle(l, v.title), blogPostsContent(l, v))
}

// postItemOf returns p as the list shows it, a scheduled time in zone,
// its blog's.
func postItemOf(l msg.Lang, p app.PostItem, zone *time.Location) postItem {
	item := postItem{
		id: p.PublicID.String(), title: p.Title, changed: p.Changed,
		edit: padPath(p.PublicID), preview: previewHref(p.PublicID),
	}
	if item.title == "" {
		item.title = msg.Untitled(l)
	}
	switch st := p.State.(type) {
	case post.Scheduled:
		at := msg.DateTimeIn(l, st.At.In(zone))
		item.when = msg.PostScheduledFor(l, at)
		if p.Overdue {
			item.when = msg.PostOverdue(l, at)
		}
	case post.Published:
		item.when = msg.PostPublishedOn(l, msg.DateTime(l, p.Date))
	case post.Draft, nil:
		item.when = msg.PostSavedOn(l, msg.DateTime(l, p.Saved))
	}
	return item
}

// previewHref returns the address of the writer's preview of the post id.
func previewHref(id account.PublicID) string {
	return "/posts/" + id.String() + "/preview"
}
