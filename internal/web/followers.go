// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// The writer's followers pages, each a blog's by its public ID, each
// follower's and block's by its own.
const (
	// followersPattern is a blog's followers page, which lists the
	// accounts that follow it and the accounts it blocks.
	followersPattern = "/blogs/{blog}/followers"
	// followerRemovePattern is where a follower's Remove form posts.
	followerRemovePattern = "/blogs/{blog}/followers/{follower}/remove"
	// followerBlockPattern is where a follower's Block form posts.
	followerBlockPattern = "/blogs/{blog}/followers/{follower}/block"
	// unblockPattern is where a block's Unblock form posts.
	unblockPattern = "/blogs/{blog}/blocked/{block}/unblock"
	// followerValue and blockValue are the follower's and the block's
	// public ID in each pattern.
	followerValue = "follower"
	blockValue    = "block"
	// followersPageField is the query string's field, and the forms'
	// hidden one, that name the page of followers.
	followersPageField = "page"
)

// noticeCookieStem is the name of the cookie that carries a followers
// page's notice from the form that caused it to the page it sends the
// browser back to.
const noticeCookieStem = "pisati-followers-notice"

// noticeMaxAge is how many seconds the notice's cookie lives: a redirect's
// worth.
const noticeMaxAge = 60

// noticeHandleMax is the longest handle a notice names: no handle of the
// fediverse is longer, so a longer cookie is none of ours.
const noticeHandleMax = 512

// noticeKind is what a followers page's notice says. The zero noticeKind
// is none.
type noticeKind uint8

// The notices of the followers page.
const (
	noticeRemoved noticeKind = iota + 1
	noticeBlocked
	noticeUnblocked
	noticeFull
)

// String returns k as the notice's cookie spells it, "" for the zero
// noticeKind.
func (k noticeKind) String() string {
	switch k {
	case noticeRemoved:
		return "removed"
	case noticeBlocked:
		return "blocked"
	case noticeUnblocked:
		return "unblocked"
	case noticeFull:
		return "full"
	}
	return ""
}

// parseNoticeKind returns the noticeKind spelled s, and false for any
// other.
func parseNoticeKind(s string) (noticeKind, bool) {
	for _, k := range []noticeKind{noticeRemoved, noticeBlocked, noticeUnblocked, noticeFull} {
		if k.String() == s {
			return k, true
		}
	}
	return 0, false
}

// text returns the notice's words, naming handle where they do.
func (k noticeKind) text(l msg.Lang, handle string) string {
	switch k {
	case noticeRemoved:
		return msg.FollowerRemoved(l, handle)
	case noticeBlocked:
		return msg.FollowerBlocked(l, handle)
	case noticeUnblocked:
		return msg.FollowerUnblocked(l, handle)
	case noticeFull:
		return msg.BlocksFull(l)
	}
	return ""
}

// noticeCookieName returns the name of the notice's cookie: __Host- over
// https, and without it over plain http on localhost, where a __Host-
// cookie cannot be set.
func (s *Site) noticeCookieName() string {
	if s.secure {
		return "__Host-" + noticeCookieStem
	}
	return noticeCookieStem
}

// noticeCookie returns the cookie that tells the followers page of the
// blog id of kind, naming handle: its value is the kind, the blog and the
// handle, the handle in base64 so that it holds nothing a cookie may not.
// HttpOnly, SameSite=Lax, Path=/, with no Domain, and for a redirect's
// worth of time.
func (s *Site) noticeCookie(id account.PublicID, k noticeKind, handle string) *http.Cookie {
	value := k.String() + "." + id.String() + "." + base64.RawURLEncoding.EncodeToString([]byte(handle))
	//nolint:gosec // G124: Secure is false only for a plain-http base URL, which config.ParseBaseURL allows on localhost alone, for development, where Safari refuses a Secure cookie.
	return &http.Cookie{
		Name: s.noticeCookieName(), Value: value, Path: "/", MaxAge: noticeMaxAge, Secure: s.secure, HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	}
}

// noticeGone returns the cookie that takes the notice's cookie away, as
// the page that shows the notice sends it.
func (s *Site) noticeGone() *http.Cookie {
	//nolint:gosec // G124: Secure is false only for a plain-http base URL, which config.ParseBaseURL allows on localhost alone, for development, where Safari refuses a Secure cookie.
	return &http.Cookie{
		Name: s.noticeCookieName(), Path: "/", MaxAge: -1, Secure: s.secure, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	}
}

// noticeOf returns the notice r's cookie holds for the blog id, and false
// when it holds none, or one of another blog or that this Pisati did not
// write. The cookie is read as text and shown as text, and only a
// response of this site sets it.
func (s *Site) noticeOf(r *http.Request, id account.PublicID) (noticeKind, string, bool) {
	c, err := r.Cookie(s.noticeCookieName())
	if err != nil {
		return 0, "", false
	}
	parts := strings.SplitN(c.Value, ".", 3)
	if len(parts) != 3 || parts[1] != id.String() {
		return 0, "", false
	}
	k, ok := parseNoticeKind(parts[0])
	if !ok {
		return 0, "", false
	}
	handle, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(handle) > noticeHandleMax {
		return 0, "", false
	}
	return k, string(handle), true
}

// followersHref returns the address of the followers page of the blog id,
// at page, a first page left out.
func followersHref(id account.PublicID, page address.PageNumber) string {
	href := blogHref(id, "/followers")
	if n := page.Number(); n > 1 {
		return href + "?" + followersPageField + "=" + strconv.Itoa(n)
	}
	return href
}

// followerRow is a follower as the followers page shows it: its handle and
// server, the text and the label of each of its two buttons, and where
// each posts.
type followerRow struct {
	handle, host          string
	removeLabel, remove   string
	blockLabel, block     string
	removeHref, blockHref string
}

// blockedRow is a block as the followers page shows it: the account's
// handle, the label of its button, and where it posts.
type blockedRow struct {
	handle, label, href string
}

// followersView is what the followers page shows: its title; the notice of
// what the writer just did, "" for none; why the blog is not on the
// fediverse, "" when it is, and that it keeps its followers, when it has
// any; how many follow it; its page of followers; the accounts it
// blocks; the links to the newer and older pages, "" for none; the page
// the forms send back to; and the links to the blog's posts and settings.
type followersView struct {
	title, notice, off, kept string
	count                    int
	rows                     []followerRow
	blocked                  []blockedRow
	newer, older, page       string
	posts, settings          string
}

// followersViewOf returns the page p as the followers page shows it,
// at page, in l.
func followersViewOf(l msg.Lang, p app.FollowersPage, page address.PageNumber) followersView {
	id := p.Blog.PublicID
	v := followersView{
		title: msg.FollowersTitle(l, p.Blog.Settings.Title.String()), count: p.Count, posts: blogHref(id, ""),
		settings: blogHref(id, "/settings"), page: strconv.Itoa(page.Number()),
	}
	switch p.Fediverse {
	case app.FediverseOffSite:
		v.off = msg.FediverseOffSite(l)
	case app.FediverseOffVisibility:
		v.off = msg.FediverseOffVisibility(l)
	case app.FediverseOffSuspended:
		v.off = msg.BlogSuspended(l)
	case app.FediverseOn:
	}
	if v.off != "" && p.Count > 0 {
		v.kept = msg.FediverseHidden(l)
	}
	for _, f := range p.Followers {
		base := blogHref(id, "/followers/"+f.ID.String())
		v.rows = append(v.rows, followerRow{
			handle: f.Handle, host: f.Host, remove: msg.FollowerRemove(l), removeLabel: msg.FollowerRemoveLabel(l, f.Handle),
			block: msg.FollowerBlock(l), blockLabel: msg.FollowerBlockLabel(l, f.Handle), removeHref: base + "/remove",
			blockHref: base + "/block",
		})
	}
	for _, b := range p.Blocked {
		v.blocked = append(v.blocked, blockedRow{
			handle: b.Handle, label: msg.FollowerUnblockLabel(l, b.Handle),
			href: blogHref(id, "/blocked/"+b.ID.String()+"/unblock"),
		})
	}
	if p.Newer {
		prev, _ := address.PageNumberOf(page.Number() - 1)
		v.newer = followersHref(id, prev)
	}
	if p.Older {
		next, _ := address.PageNumberOf(page.Number() + 1)
		v.older = followersHref(id, next)
	}
	return v
}

// followersPage serves the followers page of the blog the path names, the
// account's own, at the page the query string's page field names, the
// first for none: its followers, 100 to a page, and the accounts it
// blocks. A page the field names that is not a page number is the 404
// page, as is a page past the last, a blog of another account, and none.
// It says, once, what the form that sent the browser here just did, and
// takes that notice's cookie away.
func (s *Site) followersPage(w http.ResponseWriter, r *http.Request) {
	id, ok := s.blogOf(w, r)
	if !ok {
		return
	}
	var page address.PageNumber
	if q := r.URL.Query(); q.Has(followersPageField) {
		if page, ok = address.ParsePageNumber(q.Get(followersPageField)); !ok {
			s.notFound(w, r)
			return
		}
	}
	sess, _ := SessionFrom(r.Context())
	p, err := s.followers.Page(r.Context(), sess, id, page)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	l := msg.English
	v := followersViewOf(l, p, page)
	if k, handle, ok := s.noticeOf(r, id); ok {
		v.notice = k.text(l, handle)
		http.SetCookie(w, s.noticeGone())
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.render(w, r, http.StatusOK, v.title, followersContent(l, v))
}

// backToFollowers sends the browser, with 303 See Other, back to the
// followers page of the blog id, at the page the form that posted held in
// its page field, the first for none or for one that is not a page, or
// the last that still exists when the change left that one empty, so that
// the browser lands on a page and shows the notice; with a notice of kind,
// naming handle.
func (s *Site) backToFollowers(w http.ResponseWriter, r *http.Request, id account.PublicID, page string, k noticeKind, handle string) {
	var n address.PageNumber
	if parsed, ok := address.ParsePageNumber(page); ok {
		n = parsed
	}
	sess, _ := SessionFrom(r.Context())
	n, err := s.followers.ExistingPage(r.Context(), sess, id, n)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	http.SetCookie(w, s.noticeCookie(id, k, handle))
	redirectTo(w, followersHref(id, n))
}

// followerAction answers a form of the followers page that acts on one
// follower or block, named in the path by value: do carries it out with
// the session, and the browser goes back to the followers page, with the
// notice of kind naming the handle do returns. A path that names none, or
// a blog of another account, is the 404 page; a block the blog may not
// make as it holds as many as it may is the notice that says so.
func (s *Site) followerAction(w http.ResponseWriter, r *http.Request, value string, kind noticeKind,
	do func(context.Context, app.Session, account.PublicID, account.PublicID) (string, error),
) {
	form, ok := s.readForm(w, r)
	if !ok {
		return
	}
	blog, ok := s.blogOf(w, r)
	if !ok {
		return
	}
	target, ok := account.ParsePublicID(r.PathValue(value))
	if !ok {
		s.notFound(w, r)
		return
	}
	sess, _ := SessionFrom(r.Context())
	handle, err := do(r.Context(), sess, blog, target)
	switch {
	case errors.Is(err, app.ErrBlocksFull):
		s.backToFollowers(w, r, blog, form.Get(followersPageField), noticeFull, "")
	case err != nil:
		s.WriteError(w, r, err)
	default:
		s.backToFollowers(w, r, blog, form.Get(followersPageField), kind, handle)
	}
}

// removeFollower answers the Remove form of a follower.
func (s *Site) removeFollower(w http.ResponseWriter, r *http.Request) {
	s.followerAction(w, r, followerValue, noticeRemoved, s.followers.Remove)
}

// blockFollower answers the Block form of a follower.
func (s *Site) blockFollower(w http.ResponseWriter, r *http.Request) {
	s.followerAction(w, r, followerValue, noticeBlocked, s.followers.Block)
}

// unblockAccount answers the Unblock form of a block.
func (s *Site) unblockAccount(w http.ResponseWriter, r *http.Request) {
	s.followerAction(w, r, blockValue, noticeUnblocked, s.followers.Unblock)
}
