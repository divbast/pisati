// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"fmt"
	"net/http"
	"strconv"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// The subscribe routes: the form's, which posts to the blog's public ID,
// and the page every subscription by address is sent to after.
const (
	subscribePattern     = "/_/subscribe/{" + subscribeBlogValue + "}"
	subscribeSentPattern = subscribePattern + "/sent"
	subscribeBlogValue   = "blog"
)

// memberField is the field of the members' form, which subscribes with
// the account's address.
const memberField app.Field = "member"

// The element IDs of the subscribe forms of one page: the footer's, which
// the page an address is refused with uses too, and the one where a post
// marks it.
const (
	subscribeFooterID = "subscribe"
	subscribeInPostID = "subscribe-in-post"
)

// subscribeOffer is which form a page offers of subscriptions. The zero
// subscribeOffer is subscribeNone.
type subscribeOffer uint8

// The offers.
const (
	// subscribeNone offers nothing.
	subscribeNone subscribeOffer = iota
	// subscribeByAddress is the form that takes an address.
	subscribeByAddress
	// subscribeAsMember is a member's form, with one button.
	subscribeAsMember
	// subscribeAddAddress is the link a member with no address follows to
	// add one.
	subscribeAddAddress
)

// subscribeView is what subscribeForm shows: the form, the address it
// posts to, the username of the blog's owner, who sees the addresses
// that subscribe, the prefix of its element IDs, and the address typed
// and its problem when it shows the form again.
type subscribeView struct {
	form           subscribeOffer
	action, owner  string
	id             string
	typed, problem string
}

// subscribeAction returns the address the subscribe form of the blog id
// posts to.
func subscribeAction(id account.PublicID) string {
	return "/_/subscribe/" + id.String()
}

// subscribeViewOf returns what the subscribe form of the blog bp shows,
// its element IDs prefixed with id.
func subscribeViewOf(bp app.BlogPage, id string) subscribeView {
	v := subscribeView{action: subscribeAction(bp.Blog.PublicID), owner: bp.Subscribe.Owner, id: id}
	switch bp.Subscribe.Offer {
	case app.SubscribeNone:
		return subscribeView{}
	case app.SubscribeByAddress:
		v.form = subscribeByAddress
	case app.SubscribeAsMember:
		v.form = subscribeAsMember
	case app.SubscribeAddAddress:
		v.form = subscribeAddAddress
	default:
		return subscribeView{}
	}
	return v
}

// subscribePost answers the subscribe form. An address goes to
// app.Subscriptions.Subscribe, and the members' form to SubscribeMember.
//   - Every address is sent, with 303 See Other, to the page that says a
//     link may be on its way, whatever its state, the blog's or the
//     window's, once the one write transaction has committed; so is a
//     members' form that is no member's, or a blog that takes none.
//   - Text that is no address gets the form again, with its problem said
//     first, 200, for a blog that offers it, and the 404 page for any
//     other.
//   - A member gets the page that says they are subscribed, or the link
//     to add an address.
//
// A blog ID that is none is the 404 page. No cache keeps any answer.
func (s *Site) subscribePost(w http.ResponseWriter, r *http.Request) {
	id, ok := account.ParsePublicID(r.PathValue(subscribeBlogValue))
	if !ok {
		s.notFound(w, r)
		return
	}
	form, ok := s.readForm(w, r, app.FieldEmail, memberField)
	if !ok {
		return
	}
	var answer app.SubscribeAnswer
	var err error
	typed := form.Get(string(app.FieldEmail))
	if form.Has(string(memberField)) {
		sess, _ := SessionFrom(r.Context())
		answer, err = s.subs.SubscribeMember(r.Context(), sess, id)
	} else {
		answer, err = s.subs.Subscribe(r.Context(), id, typed)
	}
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	l := msg.English
	switch a := answer.(type) {
	case *app.SubscribeSent:
		redirectTo(w, subscribeAction(id)+"/sent")
	case *app.SubscribeInvalid:
		s.subscribeAgain(w, r, id, typed, msg.SubscribeInvalid(l))
	case *app.SubscribedMember:
		//nolint:contextcheck // templ's generated components take their context from Render, which renderPage passes; contextcheck reads the closures they are built from as functions that drop it
		s.subscribeMemberAnswer(w, r, a.Blog, subscribeView{}, msg.SubscribedAsMember(l))
	case *app.SubscribeNeedsAddress:
		//nolint:contextcheck // templ's generated components take their context from Render, which renderPage passes; contextcheck reads the closures they are built from as functions that drop it
		s.subscribeMemberAnswer(w, r, a.Blog, subscribeView{form: subscribeAddAddress}, "")
	case *app.SubscribeMemberFull:
		//nolint:contextcheck // templ's generated components take their context from Render, which renderPage passes; contextcheck reads the closures they are built from as functions that drop it
		s.subscribeMemberAnswer(w, r, a.Blog, subscribeView{}, msg.SubscribeMemberFull(l))
	default:
		s.serverError(w, r, fmt.Errorf("app.Subscriptions gave %T, which web does not know, which is a bug in Pisati", a))
	}
}

// subscribeMemberAnswer answers a member's press with 200 and the page
// the other subscribe answers have: under the form's heading, said, or,
// for v's link to add an address, that link; then the way back to b.
func (s *Site) subscribeMemberAnswer(w http.ResponseWriter, r *http.Request, b app.SubscribeBlog, v subscribeView, said string) {
	l := msg.English
	home := address.Path(s.mode, address.BlogHome{Blog: b.Name})
	s.renderPage(w, r, http.StatusOK, s.answerPage(r, msg.SubscribeHeading(l), home),
		subscribeMemberDone(l, v, said, b.Title, home))
}

// answerPage returns readingPage's page for the answer to a subscribe
// form's post, titled from heading, whose theme form comes back to the
// page the form was on, or to home, the blog's page, when the post does
// not say which.
// The answer loads no script, so its theme form reloads that page and
// the answer's words are not shown again: this is accepted.
func (s *Site) answerPage(r *http.Request, heading, home string) page {
	p := s.readingPage(r, heading)
	p.next = s.returnPage(r, localPath{path: home})
	return p
}

// subscribeAgain answers 200 with the form of the blog id again, holding
// typed, its problem said first, while the blog offers it; and the 404
// page while it does not.
func (s *Site) subscribeAgain(w http.ResponseWriter, r *http.Request, id account.PublicID, typed, problem string) {
	b, ok, err := s.subs.Offered(r.Context(), id)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	if !ok {
		s.notFound(w, r)
		return
	}
	l := msg.English
	v := subscribeView{
		form: subscribeByAddress, action: subscribeAction(id), owner: b.Owner, id: subscribeFooterID,
		typed: typed, problem: problem,
	}
	home := address.Path(s.mode, address.BlogHome{Blog: b.Name})
	//nolint:contextcheck // templ's generated components take their context from Render, which renderPage passes; contextcheck reads the closures they are built from as functions that drop it
	s.renderPage(w, r, http.StatusOK, s.answerPage(r, msg.SubscribeHeading(l), home), subscribeAgain(l, v, b.Title, home))
}

// subscribeSentPage serves the page every subscription by address is
// sent to: a link may be on its way, nothing more. It is the same for
// every address, whatever its state; a blog that does not offer
// subscriptions by address, or a blog ID that is none, is the 404 page.
func (s *Site) subscribeSentPage(w http.ResponseWriter, r *http.Request) {
	id, ok := account.ParsePublicID(r.PathValue(subscribeBlogValue))
	if !ok {
		s.notFound(w, r)
		return
	}
	b, ok, err := s.subs.Offered(r.Context(), id)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	if !ok {
		s.notFound(w, r)
		return
	}
	l := msg.English
	home := address.Path(s.mode, address.BlogHome{Blog: b.Name})
	//nolint:contextcheck // templ's generated components take their context from Render, which renderPage passes; contextcheck reads the closures they are built from as functions that drop it
	s.renderPage(w, r, http.StatusOK, s.readingPage(r, msg.SubscribeSentTitle(l)), subscribeSent(l, b.Title, home))
}

// subscriptionPage serves the page of the link that confirms a
// subscription: the blog, the address, and a button that confirms it.
// Showing it changes nothing, so that a mail client's preview, a prefetch
// or a scanner that follows the link leaves it as it was. A link that
// does not work, for whatever reason, or any link while the site sends no
// mail, gets the page that says so, 200.
func (s *Site) subscriptionPage(w http.ResponseWriter, r *http.Request) {
	v, ok, err := s.subs.Check(r.Context(), r.PathValue(tokenValue))
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	if !ok {
		s.linkGone(w, r)
		return
	}
	l := msg.English
	title := msg.SubscriptionConfirmTitle(l, v.Blog)
	s.render(w, r, http.StatusOK, title,
		mailedLinkContent(title, msg.SubscriptionConfirmBody(l, v.Address), msg.SubscriptionConfirmButton(l)))
}

// subscriptionPost answers the confirm page's button: it confirms the
// subscription, as app.Subscriptions.Confirm does, and says so. A link
// that does not work, a second post of it among them, gets the page that
// says so.
func (s *Site) subscriptionPost(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.readForm(w, r); !ok {
		return
	}
	v, ok, err := s.subs.Confirm(r.Context(), r.PathValue(tokenValue))
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	if !ok {
		s.linkGone(w, r)
		return
	}
	l := msg.English
	title := msg.SubscriptionConfirmTitle(l, v.Blog)
	s.render(w, r, http.StatusOK, title, mailedLinkDone(title, msg.SubscriptionConfirmed(l, v.Blog)))
}

// subscribeRefuser refuses the subscribe form's posts for its limiter, as
// the site does, but says, when it holds a reader back, how many seconds
// to wait, as Retry-After does.
type subscribeRefuser struct{ s *Site }

// Refuse answers as Site.Refuse does, but for RefusedTooMany, which says
// how long to wait.
func (f subscribeRefuser) Refuse(w http.ResponseWriter, r *http.Request, why httpx.Refusal) {
	if why != httpx.RefusedTooMany {
		f.s.Refuse(w, r, why)
		return
	}
	l := msg.English
	seconds, err := strconv.Atoi(w.Header().Get("Retry-After"))
	if err != nil || seconds < 1 {
		seconds = 1
	}
	f.s.problem(w, r, why.Status(), msg.TooManyTitle(l), msg.SubscribeTooMany(l, seconds))
}
