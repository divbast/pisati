// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// postItem is a post as the list of a blog's posts shows it: its public
// ID, its title, Untitled for none, when it was saved, published or is to
// be, or that its time passed while its account was off, whether it has
// changes its readers do not see, and its links.
type postItem struct {
	id, title, when string
	changed         bool
	edit, preview   string
	// email is the address of the post's email page, "" for a post that
	// has none.
	email string
}

// postGroup is a page of one group of a blog's posts, under its
// heading, with the addresses of the group's newer and older pages, ""
// for none.
type postGroup struct {
	id, heading  string
	items        []postItem
	newer, older string
}

// blogPostsView is what the list of a blog's posts shows: the blog's
// title, what the page answers, "" for nothing, its links, and its posts
// in their groups.
type blogPostsView struct {
	title, status, newPost, settings string
	// importFiles is the address of the blog's import page.
	importFiles string
	groups      []postGroup
}

// The query string's fields of the posts list: the page each group
// shows.
const (
	draftsField    = "drafts"
	scheduledField = "scheduled"
	publishedField = "published"
	pagesField     = "pages"
)

// blogPostsPage serves the posts of the blog the path names, the
// account's own, grouped as drafts, scheduled, published and pages, each
// group at the page its field of the query string names, the first for
// none; a scheduled time is shown in the blog's time zone. A field that
// names no page is the 404 page, as is a page past a group's last.
func (s *Site) blogPostsPage(w http.ResponseWriter, r *http.Request) {
	id, ok := s.blogOf(w, r)
	if !ok {
		return
	}
	pages, ok := groupPagesOf(r.URL.Query())
	if !ok {
		s.notFound(w, r)
		return
	}
	s.showBlogPostsAt(w, r, id, "", pages)
}

// groupPagesOf returns the page of each group of the posts list that v,
// a query string, names, and true; or false when a field names no page.
func groupPagesOf(v url.Values) (app.GroupPages, bool) {
	var g app.GroupPages
	for field, to := range map[string]*address.PageNumber{
		draftsField: &g.Drafts, scheduledField: &g.Scheduled, publishedField: &g.Published, pagesField: &g.Pages,
	} {
		if !v.Has(field) {
			continue
		}
		p, ok := address.ParsePageNumber(v.Get(field))
		if !ok {
			return app.GroupPages{}, false
		}
		*to = p
	}
	return g, true
}

// postsListHref returns the address of the posts list of the blog id,
// each group at its page in g, a first page left out.
func postsListHref(id account.PublicID, g app.GroupPages) string {
	v := url.Values{}
	for field, p := range map[string]address.PageNumber{
		draftsField: g.Drafts, scheduledField: g.Scheduled, publishedField: g.Published, pagesField: g.Pages,
	} {
		if n := p.Number(); n > 1 {
			v.Set(field, strconv.Itoa(n))
		}
	}
	href := blogHref(id, "")
	if len(v) == 0 {
		return href
	}
	return href + "?" + v.Encode()
}

// showBlogPosts answers with the first page of each group of the posts
// of the blog id, as showBlogPostsAt does.
func (s *Site) showBlogPosts(w http.ResponseWriter, r *http.Request, id account.PublicID, status string) {
	s.showBlogPostsAt(w, r, id, status, app.GroupPages{})
}

// showBlogPostsAt answers with the posts of the blog id, the account's
// own, each group at its page in pages, each linking to its newer and
// older pages with the other groups' kept, saying status above them, when
// it is not "": the site's 404 page for a blog of another account, and
// for none.
func (s *Site) showBlogPostsAt(w http.ResponseWriter, r *http.Request, id account.PublicID, status string,
	pages app.GroupPages,
) {
	sess, _ := SessionFrom(r.Context())
	b, err := s.blogs.Get(r.Context(), sess, id)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	posts, err := s.posts.ListBlog(r.Context(), sess, id, pages)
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
	// group returns g, a page of one group of the list, as the list
	// shows it, under heading; at is that group's page in a GroupPages.
	group := func(id, heading string, g app.PostGroup, at func(*app.GroupPages) *address.PageNumber) postGroup {
		out := postGroup{id: id, heading: heading, items: make([]postItem, 0, len(g.Posts))}
		for _, p := range g.Posts {
			out.items = append(out.items, postItemOf(l, p, zone))
		}
		// next returns the address of the list with this group at the
		// page by pages from this one.
		next := func(by int) string {
			moved := pages
			n, _ := address.PageNumberOf(at(&moved).Number() + by)
			*at(&moved) = n
			return postsListHref(b.Blog.PublicID, moved)
		}
		if at(&pages).Number() > 1 {
			out.newer = next(-1)
		}
		if g.Older == app.HasMore {
			out.older = next(1)
		}
		return out
	}
	v := blogPostsView{
		title: b.Blog.Settings.Title.String(), status: status, newPost: newPostHref(id), settings: blogHref(id, "/settings"),
		importFiles: blogHref(id, "/import"),
		groups: []postGroup{
			group(draftsField, msg.DraftsHeading(l), posts.Drafts, func(g *app.GroupPages) *address.PageNumber {
				return &g.Drafts
			}),
			group(scheduledField, msg.ScheduledHeading(l), posts.Scheduled, func(g *app.GroupPages) *address.PageNumber {
				return &g.Scheduled
			}),
			group(publishedField, msg.PublishedHeading(l), posts.Published, func(g *app.GroupPages) *address.PageNumber {
				return &g.Published
			}),
			group(pagesField, msg.PagesHeading(l), posts.Pages, func(g *app.GroupPages) *address.PageNumber {
				return &g.Pages
			}),
		},
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.render(w, r, http.StatusOK, v.title, blogPostsContent(l, v))
}

// postItemOf returns p as the list shows it, a scheduled time in zone,
// its blog's.
func postItemOf(l msg.Lang, p app.PostItem, zone *time.Location) postItem {
	item := postItem{
		id: p.PublicID.String(), title: p.Title, changed: p.Changed,
		edit: padPath(p.PublicID), preview: previewHref(p.PublicID),
	}
	if p.Email {
		item.email = postEmailHref(p.PublicID, "")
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
