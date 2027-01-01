// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"net/http"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// postDeletePattern is a post's delete page, whose form deletes it.
const postDeletePattern = "/posts/{post}/delete"

// postDeletePage serves the delete page of the post the path names, the
// account's own: what a deletion does, and the form that deletes it.
func (s *Site) postDeletePage(w http.ResponseWriter, r *http.Request) {
	id, ok := s.postOf(w, r)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	pv, err := s.posts.Get(r.Context(), sess, id)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	l := msg.English
	title := msg.DeletePostTitle(l, titleOf(l, pv))
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.render(w, r, http.StatusOK, title, postDeleteContent(l, title, "/posts/"+id.String()+"/delete",
		pv.Copy.Blog.String()))
}

// deleteOnePost answers a post's delete form: the post goes, with its
// history and its share link, through app.Posts.Delete, and the answer is
// the list of its blog's posts, saying it is deleted.
func (s *Site) deleteOnePost(w http.ResponseWriter, r *http.Request) {
	id, ok := s.postOf(w, r)
	if !ok {
		return
	}
	form, ok := s.readForm(w, r, app.FieldBlog)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	// The blog is read before the post goes, for the list answered.
	pv, err := s.posts.Get(r.Context(), sess, id)
	if _, missing := errors.AsType[*app.NotFoundError](err); missing {
		// The form sent again, as a second click sends it, names the
		// post's blog: a blog of the account's answers as the first did.
		if blog, ok := account.ParsePublicID(form.Get(string(app.FieldBlog))); ok {
			if _, err := s.blogs.Get(r.Context(), sess, blog); err == nil {
				s.showBlogPosts(w, r, blog, msg.PostDeleted(msg.English))
				return
			}
		}
	}
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	if err := s.posts.Delete(r.Context(), sess, id); err != nil {
		s.WriteError(w, r, err)
		return
	}
	s.showBlogPosts(w, r, pv.Copy.Blog, msg.PostDeleted(msg.English))
}
