// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"net/http"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/blog"
	"github.com/divbast/pisati/internal/web/msg"
)

// blogDeleteView is what a blog's delete page shows: the blog's public
// ID and name, how many posts and pages go with it, whether it is the
// blog named after the account, which goes only with the account, and so
// has no form, and what was wrong with the form it answers, "" for
// nothing.
type blogDeleteView struct {
	id          account.PublicID
	name        string
	posts       int
	accountBlog bool
	problem     string
	// attempted is whether the page answers an attempt to delete the
	// blog, when the line that says the account's blog stays is an alert.
	attempted bool
}

// blogDeletePage serves the delete page of the blog the path names: what
// a deletion does, the export offered first, then the form that asks for
// the blog's name; for the blog named after the account, why it stays,
// and no form.
func (s *Site) blogDeletePage(w http.ResponseWriter, r *http.Request) {
	s.showBlogDelete(w, r, http.StatusOK, "")
}

// showBlogDelete answers with status and the delete page of the blog the
// path names, saying problem beside its field, when it is not "": the
// site's 404 page for a blog of another account, and for none.
func (s *Site) showBlogDelete(w http.ResponseWriter, r *http.Request, status int, problem string) {
	id, ok := s.blogOf(w, r)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	b, err := s.blogs.Get(r.Context(), sess, id)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	v := blogDeleteView{
		id: id, name: b.Blog.Name.String(), posts: b.Posts, accountBlog: b.AccountBlog, problem: problem,
		attempted: r.Method == http.MethodPost,
	}
	l := msg.English
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.render(w, r, status, msg.PageTitle(l, msg.DeleteBlogTitle(l, v.name)), blogDeleteContent(l, v))
}

// deleteBlog answers a blog's delete form: the name typed goes to
// app.Blogs.Delete with the session, which reads it without case. A name
// that is not the blog's gets the page again, saying so; the blog named
// after the account, the page with 409, saying why it stays. A session
// that is not fresh is sent to confirm it is its user, back to the delete
// page, as WriteError sends it. A blog deleted answers with the page that
// says it is gone.
func (s *Site) deleteBlog(w http.ResponseWriter, r *http.Request) {
	id, ok := s.blogOf(w, r)
	if !ok {
		return
	}
	form, ok := s.readForm(w, r, blogNameField)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	l := msg.English
	// The name is read before the blog goes, for the page that says so.
	b, err := s.blogs.Get(r.Context(), sess, id)
	if _, missing := errors.AsType[*app.NotFound](err); missing {
		// The form sent again, as a second click sends it, names a blog
		// that is gone: it answers as the first did.
		if name, gone, err := s.blogs.Gone(r.Context(), sess, form.Get(string(blogNameField))); err == nil && gone {
			s.render(w, r, http.StatusOK, msg.PageTitle(l, msg.BlogDeletedTitle(l, name.String())),
				blogDeletedContent(l, name.String()))
			return
		}
	}
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	err = s.blogs.Delete(r.Context(), sess, id, form.Get(string(blogNameField)))
	if inv, wrong := errors.AsType[*app.Invalid](err); wrong && inv.Field == blogNameField && inv.Reason == app.Mismatch {
		s.showBlogDelete(w, r, http.StatusOK, msg.DeleteBlogMismatch(l))
		return
	}
	switch {
	case errors.Is(err, blog.ErrAccountBlog):
		s.showBlogDelete(w, r, http.StatusConflict, "")
		return
	case err != nil:
		s.WriteError(w, r, err)
		return
	}
	name := b.Blog.Name.String()
	s.render(w, r, http.StatusOK, msg.PageTitle(l, msg.BlogDeletedTitle(l, name)), blogDeletedContent(l, name))
}
