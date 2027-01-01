// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// The unlock form's own field, beside passwordField and nextField: the
// name of the blog the password is for.
const blogField app.Field = "blog"

// unlockPath is where the unlock form posts, whatever the blog.
const unlockPath = "/_/unlock"

// unlockView is what the unlock form shows: the name of the blog it asks
// the password of; the next its form carries, "" for none, which is only
// ever a page of that blog; the problem to say first, "" for none; and
// whether it is the password that was wrong, so that its field is marked.
type unlockView struct {
	blog, next, problem string
	wrong               bool
}

// unlockForm serves the unlock form of the blog a names: the form for a
// password blog the reader has not unlocked, whose form carries on the
// next its own query names while that is a page of the blog; 303 to the
// blog's home for a blog the reader may read already; the sign-in page
// on a members-only site for a visitor with no session; and the 404 page
// for a blog that is missing, private, or not a password blog. No cache
// keeps the form or the redirects. The 404 is the ordinary one, on
// purpose: a private blog's answer is then the same as a missing blog's,
// so it does not say the blog is there. Like any 404, a cache may keep
// it, but on a members-only site, where every 404 is private.
func (s *Site) unlockForm(w http.ResponseWriter, r *http.Request, a address.Unlock) {
	name, err := s.read.Unlock(r.Context(), s.asking(r, a.Blog), a.Blog)
	if m, ok := errors.AsType[*app.MovedError](err); ok {
		redirectTo(w, address.Path(s.mode, m.To))
		return
	}
	if err != nil {
		s.readingFailed(w, r, err)
		return
	}
	v := unlockView{blog: name.String()}
	if next, ok := s.nextInBlog(r.URL.Query().Get(string(nextField)), name); ok {
		v.next = next.String()
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which renderPage passes; contextcheck reads the closures they are built from as functions that drop it
	s.showUnlock(w, r, http.StatusOK, v)
}

// showUnlock answers with status and the unlock form v describes, which
// no cache keeps and no search engine indexes.
func (s *Site) showUnlock(w http.ResponseWriter, r *http.Request, status int, v unlockView) {
	l := msg.English
	markPrivate(r)
	s.renderPage(w, r, status, s.readingPage(r, msg.UnlockTitle(l, v.blog)), unlockPage(l, v))
}

// unlockPost answers the unlock form: the blog's name, the password and
// the next page, as they were typed, go to app.Unlocks.Try with who asks.
//   - The right password sets the blog's unlock cookie, which expires with
//     the unlock, and sends the browser on with 303 to the next page when
//     it is one of the blog's, and to the blog's home otherwise.
//   - A wrong one gets the form again, saying so, with 200 as the sign-in
//     answers a wrong password, and the password field empty.
//   - A try the blog's failed tries hold back gets the form again with 429
//     and Retry-After, saying how long to wait.
//   - A blog that is missing, not a password blog, or a name that is none
//     is the 404 page, the same for each.
//   - A visitor with no session on a members-only site is sent to sign in,
//     whatever blog they named.
//
// The typed text is never logged, written to a redirect, or put back in
// the form.
func (s *Site) unlockPost(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, blogField, passwordField, nextField)
	if !ok {
		return
	}
	// A name that is none is tried as the zero name, which no blog has:
	// it is answered after the same work as a blog that is missing.
	named, err := blog.ParseName(form.Get(string(blogField)))
	if err != nil {
		named = blog.Name{}
	}
	res, err := s.unlocks.Try(r.Context(), s.asker(r), named, form.Get(string(passwordField)))
	if errors.Is(err, app.ErrSignInNeeded) {
		s.redirectToSignIn(w, r)
		return
	}
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	l := msg.English
	next, inside := s.nextInBlog(form.Get(string(nextField)), named)
	view := unlockView{blog: named.String()}
	if inside {
		view.next = next.String()
	}
	switch res := res.(type) {
	case *app.Unlocked:
		http.SetCookie(w, s.unlockCookie(named, res))
		if !inside {
			next = localPath{path: address.Path(s.mode, address.BlogHome{Blog: named})}
		}
		redirectTo(w, locationOf(next))
	case *app.WrongPassword:
		view.problem, view.wrong = msg.UnlockWrong(l), true
		//nolint:contextcheck // templ's generated components take their context from Render, which renderPage passes; contextcheck reads the closures they are built from as functions that drop it
		s.showUnlock(w, r, http.StatusOK, view)
	case *app.UnlockWait:
		seconds := max(1, int64((res.RetryAfter+time.Second-1)/time.Second))
		w.Header().Set("Retry-After", strconv.FormatInt(seconds, 10))
		view.problem = msg.UnlockWait(l, int(seconds))
		//nolint:contextcheck // templ's generated components take their context from Render, which renderPage passes; contextcheck reads the closures they are built from as functions that drop it
		s.showUnlock(w, r, http.StatusTooManyRequests, view)
	default:
		s.serverError(w, r, fmt.Errorf("app.Unlocks.Try gave %T, which web does not know, which is a bug in Pisati", res))
	}
}

// unlockCookie returns the cookie that holds the browser's unlock u of
// the blog named b: HttpOnly, SameSite=Lax, Path=/, with no Domain, and
// Secure and __Host- prefixed over https (unlockCookieName), expiring
// with the unlock: its Expires alone, with no Max-Age, so that the two
// cannot say different times.
func (s *Site) unlockCookie(b blog.Name, u *app.Unlocked) *http.Cookie {
	//nolint:gosec // G124: Secure is false only for a plain-http base URL, which config.ParseBaseURL allows on localhost alone, for development, where Safari refuses a Secure cookie.
	return &http.Cookie{
		Name:     s.unlockCookieName(b),
		Value:    u.Token.Reveal(),
		Path:     "/",
		Expires:  u.Expires,
		Secure:   s.secure,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	}
}

// nextInBlog returns raw as the page to send a reader back to once they
// have unlocked the blog named b, and whether it is one: a path
// parseLocalPath takes that is a page, a post, a tag, the archive or the
// search of that blog, a query kept, and no other address of the site,
// as the blog's own unlock form, its feeds, which a feed reader asks for
// and never through the form, another blog or an account page, for which
// the caller goes to the blog's home.
func (s *Site) nextInBlog(raw string, b blog.Name) (localPath, bool) {
	p, ok := parseLocalPath(raw)
	if !ok {
		return localPath{}, false
	}
	path, _, _ := strings.Cut(p.path, "?")
	path, _, _ = strings.Cut(path, "#")
	var own blog.Name
	if s.mode == site.ModeSingle {
		own = b
	}
	a, ok := address.Parse(s.mode, own, path)
	if !ok {
		return localPath{}, false
	}
	var in blog.Name
	switch a := a.(type) {
	case address.BlogHome:
		in = a.Blog
	case address.Post:
		in = a.Blog
	case address.Tag:
		in = a.Blog
	case address.Archive:
		in = a.Blog
	case address.BlogSearch:
		in = a.Blog
	case address.Root, address.Unlock, address.BlogFeed, address.Reader, address.ReaderFeed, address.ReaderSearch, address.Sitemap,
		address.Robots, address.Redirect:
		return localPath{}, false
	}
	return p, in == b
}
