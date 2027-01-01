// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// adminInvitesShown is how many invites a page of the panel's list shows.
const adminInvitesShown = 50

// pageQuery is the query's key of the page of a list shown, from 1.
const pageQuery = "page"

// errInvitesFull stops the list of invites once the page holds one more
// than it shows.
var errInvitesFull = errors.New("web: the invites page is full")

// adminInvitesView is what a page of every invite shows: its invites, the
// newest first, and the path of the next page, "" for none.
type adminInvitesView struct {
	invites []app.Invite
	next    string
}

// adminInvitesPage serves a page of every invite, whoever made it, the
// newest first, adminInvitesShown at a time, each with who made it, when
// it stops working or that it no longer works, how many accounts it has
// made, and, while it works, the form that withdraws it. A page that is
// not a whole number from 1 is no page: 404.
func (s *Site) adminInvitesPage(w http.ResponseWriter, r *http.Request) {
	n := 1
	if q := r.URL.Query().Get(pageQuery); q != "" {
		var err error
		if n, err = strconv.Atoi(q); err != nil || n < 1 || n > 1_000_000 {
			s.notFound(w, r)
			return
		}
	}
	o, ok := s.adminOverview(w, r)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	skip := (n - 1) * adminInvitesShown
	var v adminInvitesView
	err := s.invites.List(r.Context(), &app.MakerAdmin{Session: sess}, func(i app.Invite) error {
		switch {
		case skip > 0:
			skip--
		case len(v.invites) == adminInvitesShown:
			v.next = adminInvitesPath + "?" + url.Values{pageQuery: {strconv.Itoa(n + 1)}}.Encode()
			return errInvitesFull
		default:
			v.invites = append(v.invites, i)
		}
		return nil
	})
	if err != nil && !errors.Is(err, errInvitesFull) {
		s.adminFailed(w, r, err)
		return
	}
	l := msg.English
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.renderAdmin(w, r, msg.InvitesTitle(l), adminInvitesPath, o, adminInvitesContent(l, v))
}

// adminWithdraw answers the form that withdraws the invite whose public
// ID the path names, whoever made it, and sends the browser back to the
// invites. An ID of no invite is 404.
func (s *Site) adminWithdraw(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.readForm(w, r); !ok {
		return
	}
	id, ok := account.ParsePublicID(r.PathValue(inviteIDValue))
	if !ok {
		s.notFound(w, r)
		return
	}
	sess, _ := SessionFrom(r.Context())
	if err := s.invites.Revoke(r.Context(), &app.MakerAdmin{Session: sess}, id); err != nil {
		s.adminFailed(w, r, err)
		return
	}
	redirectDone(w, adminInvitesPath, doneWithdrawn)
}

// adminWithdrawPath returns the path of the form that withdraws the
// invite id in the panel.
func adminWithdrawPath(id account.PublicID) string {
	return adminInvitesPath + "/" + url.PathEscape(id.String()) + "/withdraw"
}
