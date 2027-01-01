// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"net/http"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// The writer's share page of a post, whose form makes a link, and where
// the form that withdraws it posts.
const (
	postSharePattern    = "/posts/{post}/share"
	postWithdrawPattern = "/posts/{post}/share/withdraw"
)

// shareHref returns the address of the share page of the post id, with
// rest after it: "" for the page, or "/withdraw".
func shareHref(id account.PublicID, rest string) string {
	return "/posts/" + id.String() + "/share" + rest
}

// shareView is what a post's share page shows: the post's ID; whether it
// is a draft, which alone may be shared; until when its link works, ""
// for none; and the link just made, "" on every page but the answer to
// the form that made it.
type shareView struct {
	id     account.PublicID
	draft  bool
	active string
	link   string
}

// shareDays is how many days a share link works, as the share page says.
const shareDays = int(post.ShareLifetime / (24 * time.Hour))

// postSharePage serves the share page of the post the path names, the
// account's own: whether a link works, and until when, and the forms that
// make one and withdraw it. It never shows a link.
func (s *Site) postSharePage(w http.ResponseWriter, r *http.Request) {
	s.showShare(w, r, http.StatusOK, "")
}

// showShare answers with status and the share page of the post the path
// names, read afresh, showing link, the link just made, when it is not
// "": the site's 404 page for a post of another account, and for none.
// It is sent with Referrer-Policy: no-referrer, as a page that may hold a
// link is.
func (s *Site) showShare(w http.ResponseWriter, r *http.Request, status int, link string) {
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
	st, err := s.shares.Status(r.Context(), sess, id)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	l := msg.English
	v := shareView{id: id, link: link}
	switch pv.Post.State.(type) {
	case post.Draft, nil:
		v.draft = true
	case post.Scheduled, post.Published:
	}
	if until, active := st.Expires(); active {
		v.active = msg.DateTime(l, until)
	}
	w.Header().Set("Referrer-Policy", "no-referrer")
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.render(w, r, status, msg.ShareTitle(l), shareContent(l, v))
}

// makeShare answers the share page's form: app.Shares.Make makes the
// post a link, in place of any it had, and the answer is the share page
// showing the link, this once: it is in no URL, no redirect and no log,
// and the page is never stored. A post that is not a draft gets the page
// with 409, which says only a draft can be shared.
func (s *Site) makeShare(w http.ResponseWriter, r *http.Request) {
	id, ok := s.postOf(w, r)
	if !ok {
		return
	}
	if _, ok := s.readForm(w, r); !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	issued, err := s.shares.Make(r.Context(), sess, id)
	if _, conflict := errors.AsType[*app.ConflictError](err); conflict && errors.Is(err, post.ErrNotDraft) {
		s.showShare(w, r, http.StatusConflict, "")
		return
	}
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	s.showShare(w, r, http.StatusOK, s.origin+tokenPrefix(sharePattern)+issued.Token.Reveal())
}

// withdrawShare answers the form that withdraws a post's link, through
// app.Shares.Withdraw, with 303 to the share page.
func (s *Site) withdrawShare(w http.ResponseWriter, r *http.Request) {
	id, ok := s.postOf(w, r)
	if !ok {
		return
	}
	if _, ok := s.readForm(w, r); !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	if err := s.shares.Withdraw(r.Context(), sess, id); err != nil {
		s.WriteError(w, r, err)
		return
	}
	redirectTo(w, shareHref(id, ""))
}
