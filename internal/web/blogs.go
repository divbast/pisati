// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"net/http"
	"strings"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// The writer's blog pages, each a blog's by its public ID.
const (
	// blogsPath is the list of the account's blogs, whose form makes one.
	blogsPath = "/blogs"
	// blogPattern is a blog's posts.
	blogPattern = "/blogs/{blog}"
	// blogSettingsPattern is a blog's settings, whose form saves them.
	blogSettingsPattern = "/blogs/{blog}/settings"
	// blogCSSPattern is where a blog's custom CSS form posts.
	blogCSSPattern = "/blogs/{blog}/css"
	// blogDeletePattern is a blog's delete page, whose form deletes it.
	blogDeletePattern = "/blogs/{blog}/delete"
	// blogValue is the blog's public ID in each pattern.
	blogValue = "blog"
)

// blogNameField is the field a blog's name is typed in: as a new blog's,
// and to confirm a blog's deletion.
const blogNameField = app.FieldBlogName

// blogHref returns the address of the blog id's page, with rest after it:
// "" for its posts, or one of "/settings", "/css", "/delete" and
// "/followers".
func blogHref(id account.PublicID, rest string) string {
	return blogsPath + "/" + id.String() + rest
}

// newPostHref returns the address of the pad of a new post in the blog id.
func newPostHref(id account.PublicID) string {
	return blogHref(id, "/write")
}

// blogOf returns the public ID the path of r names as its blog, or false
// once it has answered with the 404 page, for a path that names none: as a
// blog of another account, and one no row holds, are answered.
func (s *Site) blogOf(w http.ResponseWriter, r *http.Request) (account.PublicID, bool) {
	id, ok := account.ParsePublicID(r.PathValue(blogValue))
	if !ok {
		s.notFound(w, r)
	}
	return id, ok
}

// blogItem is a blog as the list of the account's blogs shows it.
type blogItem struct {
	id, title, name, count string
	posts, settings        string
	// followers is the text of the link to the blog's followers page and
	// followersHref its address, both "" for a blog that is not on the
	// fediverse and has no followers.
	followers, followersHref string
	// newsletter is the address of the blog's newsletter page, "" when the
	// site sends no mail.
	newsletter string
	// note is what an admin of the site did to the blog, which its writer
	// is told, a line each: none for a blog no admin acted on.
	note []string
}

// blogsView is what the blogs page shows: the account's blogs, and the
// form that makes one, with the name as it was typed and what was wrong
// with it, "" for nothing.
type blogsView struct {
	blogs          []blogItem
	typed, problem string
}

// hinted reports whether the name field shows the username's rules as its
// hint, as it does but when its problem is those rules.
func (v blogsView) hinted(l msg.Lang) bool {
	return v.problem != msg.UsernameHint(l)
}

// describedBy returns what describes the name field: its problem, when it
// has one, then its hints.
func (v blogsView) describedBy(l msg.Lang) string {
	hints := []string{blogNameID + "-fixed"}
	if v.hinted(l) {
		hints = []string{blogNameID + "-hint", blogNameID + "-fixed"}
	}
	return describedBy(blogNameID, v.problem, hints...)
}

// describedBy returns what describes the field id: its error, id-error,
// when it has a problem, first, as SC 3.3.1's markup asks, then the ids of
// its hints.
func describedBy(id, problem string, hints ...string) string {
	ids := make([]string, 0, len(hints)+1)
	if problem != "" {
		ids = append(ids, id+"-error")
	}
	return strings.Join(append(ids, hints...), " ")
}

// blogNameID is the id of a page's blog name field.
const blogNameID = "blog-name"

// blogsPage serves the list of the account's blogs, and the form that
// makes one.
func (s *Site) blogsPage(w http.ResponseWriter, r *http.Request) {
	s.showBlogs(w, r, blogsView{})
}

// showBlogs answers with the blogs page of r's session, with what v says
// of its form, listing the blogs as app.Blogs.List gives them.
func (s *Site) showBlogs(w http.ResponseWriter, r *http.Request, v blogsView) {
	sess, _ := SessionFrom(r.Context())
	list, err := s.blogs.List(r.Context(), sess)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.renderBlogs(w, r, list, v)
}

// renderBlogs answers with the blogs page, list its blogs.
func (s *Site) renderBlogs(w http.ResponseWriter, r *http.Request, list []app.BlogSummary, v blogsView) {
	l := msg.English
	v.blogs = make([]blogItem, 0, len(list))
	for _, b := range list {
		item := blogItem{
			id: b.PublicID.String(), title: b.Title.String(), name: b.Name.String(),
			count: msg.BlogPostCount(l, b.Posts), posts: blogHref(b.PublicID, ""), settings: blogHref(b.PublicID, "/settings"),
		}
		if b.Fediverse == app.FediverseOn || b.Followers > 0 {
			item.followers, item.followersHref = msg.FollowersLink(l, b.Followers), blogHref(b.PublicID, "/followers")
		}
		if s.mail {
			item.newsletter = blogHref(b.PublicID, "/newsletter")
		}
		item.note = standingLines(l, b.Note)
		v.blogs = append(v.blogs, item)
	}
	s.render(w, r, http.StatusOK, msg.BlogsTitle(l), blogsContent(l, v))
}

// standingLines returns what the writer is told of what an admin did to a
// blog, n: that it is hidden or suspended, with the reason when one was
// given, or that it was made normal again, on the day it was, with none.
func standingLines(l msg.Lang, n app.StandingNote) []string {
	var line string
	switch n.Standing {
	case blog.StandingHidden:
		line = msg.BlogHiddenNote(l)
	case blog.StandingSuspended:
		line = msg.BlogSuspendedNote(l)
	case blog.StandingNormal:
		if n.At.IsZero() {
			return nil
		}
		return []string{msg.BlogLiftedNote(l, n.At)}
	default:
		return nil
	}
	lines := []string{line}
	if n.Reason != "" {
		lines = append(lines, msg.StandingReason(l, n.Reason))
	}
	return lines
}

// makeBlog answers the blogs page's form: the name typed goes to
// app.Blogs.Make with the session, and a blog made sends the browser to
// its settings. A name refused, or an account with as many blogs as the
// site allows, gets the page again, saying why beside the field, the name
// kept.
func (s *Site) makeBlog(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, blogNameField)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	typed := form.Get(string(blogNameField))
	made, err := s.blogs.Make(r.Context(), sess, typed)
	if err == nil {
		redirectTo(w, blogHref(made.PublicID, "/settings"))
		return
	}
	l := msg.English
	v := blogsView{typed: typed}
	if inv, ok := errors.AsType[*app.InvalidError](err); ok && inv.Field == blogNameField {
		switch inv.Reason {
		case app.Malformed:
			v.problem = msg.UsernameHint(l)
		case app.NotAllowed:
			v.problem = msg.BlogNameReserved(l)
		case app.Taken:
			v.problem = msg.BlogNameTaken(l)
		case app.Required, app.TooShort, app.TooLong, app.Wrong, app.Expired, app.Mismatch:
		}
	}
	if v.problem != "" {
		s.showBlogs(w, r, v)
		return
	}
	if errors.Is(err, app.ErrBlogsHeld) {
		v.problem = msg.NewBlogRefused(l)
		s.showBlogs(w, r, v)
		return
	}
	if !errors.Is(err, blog.ErrBlogLimit) {
		s.WriteError(w, r, err)
		return
	}
	list, err := s.blogs.List(r.Context(), sess)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	v.problem = msg.BlogLimit(l, len(list))
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.renderBlogs(w, r, list, v)
}
