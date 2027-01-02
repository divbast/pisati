// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// followPath is where the Follow form posts, whatever the blog.
const followPath = "/_/follow"

// handleField is the Follow form's field for the reader's own address.
const handleField app.Field = "handle"

// followPost answers the Follow form: the blog's name and the reader's
// address go to app.FollowForm.Destination.
//   - A server that says where to follow from gets a page with one link
//     to that address, which is https and made from the server's template
//     alone. No redirect is sent: the page's policy lets a form post only
//     to the site, and browsers check a redirect against it.
//   - A server that does not gets the page that tells the reader to search
//     for the blog's handle in their app.
//   - Text that is no address, a server that cannot be found, or a reader
//     held back gets the blog's home again with the form's problem said
//     first: 200 for the first two, 429 with Retry-After for the third.
//   - A blog that is not on the fediverse, missing, or a site that does
//     not federate is the 404 page, the same for each.
//
// No cache keeps any answer.
func (s *Site) followPost(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, blogField, handleField)
	if !ok {
		return
	}
	named, typed := form.Get(string(blogField)), form.Get(string(handleField))
	answer, err := s.followForm.Destination(r.Context(), named, typed)
	if errors.Is(err, app.ErrNotOnFediverse) {
		s.notFound(w, r)
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	n, err := blog.ParseName(named)
	if err != nil {
		s.notFound(w, r)
		return
	}
	l := msg.English
	again := followView{typed: typed}
	status := http.StatusOK
	switch a := answer.(type) {
	case app.FollowGoTo:
		s.showFollowContinue(w, r, n, a.URL)
		return
	case app.FollowManual:
		s.showFollowManual(w, r, n, a.Handle)
		return
	case app.FollowInvalid:
		again.problem, again.invalid = msg.FollowInvalid(l), true
	case app.FollowNotFound:
		again.problem, again.invalid = msg.FollowNotFound(l), true
	case app.FollowWait:
		w.Header().Set("Retry-After", strconv.Itoa(a.Seconds))
		again.problem, status = msg.FollowTooMany(l, a.Seconds), http.StatusTooManyRequests
	default:
		s.serverError(w, r, fmt.Errorf("app.FollowForm.Destination gave %T, which web does not know, which is a bug in Pisati", answer))
		return
	}
	s.serveHome(w, r, address.BlogHome{Blog: n}, again, status)
}

// showFollowManual answers 200 with the page, in the frame of the blog n,
// that tells the reader to search for the blog's handle in their app.
func (s *Site) showFollowManual(w http.ResponseWriter, r *http.Request, n blog.Name, handle string) {
	pg, err := s.read.Home(r.Context(), s.asking(r, n), n, address.PageNumber{})
	if err != nil {
		s.readingFailed(w, r, err)
		return
	}
	l := msg.English
	f := s.frameViewOf(r, pg.Blog, framePlain)
	//nolint:contextcheck // templ's generated components take their context from Render, which renderReading passes; contextcheck reads the closures they are built from as functions that drop it
	content := followManual(l, f, handle)
	s.serveBlogPage(w, r, blogPageOf{
		frame: pg.Frame, address: address.BlogHome{Blog: n}, title: msg.FollowManualTitle(l, f.title), status: http.StatusOK,
	}, content)
}

// showFollowContinue answers 200 with the page, in the frame of the blog
// n, whose one link of its own, "Continue to your server", goes to to, the
// destination app.FollowForm gave.
func (s *Site) showFollowContinue(w http.ResponseWriter, r *http.Request, n blog.Name, to string) {
	pg, err := s.read.Home(r.Context(), s.asking(r, n), n, address.PageNumber{})
	if err != nil {
		s.readingFailed(w, r, err)
		return
	}
	f := s.frameViewOf(r, pg.Blog, frameHeading)
	//nolint:contextcheck // templ's generated components take their context from Render, which renderReading passes; contextcheck reads the closures they are built from as functions that drop it
	content := followContinue(msg.English, f, to)
	s.serveBlogPage(w, r, blogPageOf{
		frame: pg.Frame, address: address.BlogHome{Blog: n}, title: f.title, status: http.StatusOK,
	}, content)
}
