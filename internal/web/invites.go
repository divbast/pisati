// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// The invites page, where an account makes and withdraws invites, and
// the route of the form that withdraws one, by its public ID, which the
// wildcard inviteIDValue names.
const (
	accountInvitesPath  = "/account/invites"
	accountRevokeInvite = accountInvitesPath + "/{" + inviteIDValue + "}/revoke"
	inviteIDValue       = "id"
)

// The fields of the form that makes an invite.
const (
	expiresField = app.FieldExpires
	usesField    = app.FieldUses
)

// InviteURL returns the URL of the invite whose token is t, at the site
// base, as its maker passes it on: base, /invite/, then the token, 43
// characters of base64url.
func InviteURL(base config.BaseURL, t auth.Token) string {
	return inviteURL(base.String(), t)
}

// inviteURL is InviteURL, of the site whose base URL's String is origin.
func inviteURL(origin string, t auth.Token) string {
	return origin + tokenPrefix(invitePattern) + t.Reveal()
}

// withdrawPath returns the path the form that withdraws the invite id posts
// to.
func withdrawPath(id account.PublicID) string {
	return accountInvitesPath + "/" + id.String() + "/revoke"
}

// inviteExpiries returns how long a new invite may work, the shortest
// first, as the invites page offers them.
func inviteExpiries() []app.InviteExpiry {
	return []app.InviteExpiry{app.Expiry1Day, app.Expiry7Days, app.Expiry30Days}
}

// expiryName names e as the invites page offers it.
func expiryName(l msg.Lang, e app.InviteExpiry) string {
	switch e {
	case app.Expiry1Day:
		return msg.Expiry1Day(l)
	case app.Expiry7Days:
		return msg.Expiry7Days(l)
	case app.Expiry30Days:
		return msg.Expiry30Days(l)
	}
	return ""
}

// invitesView is what the invites page shows: problem, what was wrong
// with the form it answers, beyond its uses' field, "" for nothing; link,
// the link of the invite the form just made, "" for none; whether the
// account may make invites, and so the form; the expiry the form has
// chosen; the uses' field as it was typed, and what was wrong with it;
// and the account's invites, as app.Invites.Page gives them.
type invitesView struct {
	problem, link     string
	mayMake           bool
	expiry            app.InviteExpiry
	uses, usesProblem string
	invites           []app.Invite
}

// parseUses returns s, the uses' field as typed, as a count of 1 to as
// many digits as app.MaxInviteUses has, or false for anything else: a
// sign, a space or a digit more included, which no number field sends.
func parseUses(s string) (int, bool) {
	if len(s) < 1 || len(s) > len(strconv.Itoa(app.MaxInviteUses)) {
		return 0, false
	}
	for _, c := range []byte(s) {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(s)
	return n, err == nil
}

// invitesOf returns the invites of the account sess is a session of, as
// app.Invites.Page gives them, at most app.InvitesShown, whether it may
// make more, as the page that lists them shows, and the page's step, as
// app.Invites.Step gives it for the browser's flow cookie, whose cookie
// it sets on w, and whose new invite's link it shows, this once. The
// step is read last, so that a link it gives is never lost to an error
// after it.
func (s *Site) invitesOf(w http.ResponseWriter, r *http.Request, sess app.Session) (invitesView, error) {
	may, err := s.invites.MayMake(r.Context(), sess)
	if err != nil {
		return invitesView{}, err
	}
	shown, err := s.invites.Page(r.Context(), sess)
	if err != nil {
		return invitesView{}, err
	}
	flow, _ := flowToken(r, s.flows)
	step, err := s.invites.Step(r.Context(), sess, flow)
	if err != nil {
		return invitesView{}, err
	}
	if step.Flow.Name != "" {
		http.SetCookie(w, &step.Flow)
	}
	v := invitesView{mayMake: may, uses: strconv.Itoa(app.DefaultInviteUses), invites: shown}
	if tok, made := step.Made(); made {
		v.link = inviteURL(s.origin, tok)
	}
	return v, nil
}

// invitesPage serves the invites page of the signed-in account, with the
// link of the invite its form has just made, the one time it is shown.
func (s *Site) invitesPage(w http.ResponseWriter, r *http.Request) {
	sess, _ := SessionFrom(r.Context())
	v, err := s.invitesOf(w, r, sess)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.showInvites(w, r, http.StatusOK, v)
}

// showInvites answers with status and the invites page that v describes,
// sent with Referrer-Policy: no-referrer, as a page that may hold an
// invite's link is.
func (s *Site) showInvites(w http.ResponseWriter, r *http.Request, status int, v invitesView) {
	l := msg.English
	w.Header().Set("Referrer-Policy", "no-referrer")
	s.render(w, r, status, msg.InvitesTitle(l), invitesContent(l, v))
}

// makeInvite answers the invites page's form: how long the invite works,
// one of the expiries the page offers, and how many accounts it makes, as
// typed, go to app.Invites.MakeOnPage, by the signed-in account, in the
// page's step that the browser's flow cookie names. The invite made, or
// found made by the same form sent before, the answer sends the browser
// to the invites page, which shows its link, this once, to copy: it is
// in no URL, and the page is never stored. Uses not of a count's form, or
// outside 1 to 100, are the page again, saying so beside the field; a
// step that has ended is the page again, with a new step, its form
// keeping what was posted, saying to start again; an account with as many
// invites that still work as it may have gets the page again too, saying
// so; a session that has not
// just stepped up is sent to confirm it is its user, and back to the
// page, as WriteError sends it.
func (s *Site) makeInvite(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, expiresField, usesField)
	if !ok {
		return
	}
	expiry, ok := app.ParseInviteExpiry(form.Get(string(expiresField)))
	if !ok {
		s.WriteError(w, r, &app.InvalidError{Field: expiresField, Reason: app.Malformed})
		return
	}
	typed := form.Get(string(usesField))
	sess, _ := SessionFrom(r.Context())
	l := msg.English
	uses, ok := parseUses(typed)
	if !ok {
		//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
		s.invitesAgain(w, r, sess, expiry, typed, msg.InvalidReason(l, app.Malformed))
		return
	}
	flow, _ := flowToken(r, s.flows)
	err := s.invites.MakeOnPage(r.Context(), sess, flow, app.InviteSpec{Expiry: expiry, Uses: uses})
	if inv, refused := errors.AsType[*app.InvalidError](err); refused && inv.Field == usesField {
		//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
		s.invitesAgain(w, r, sess, expiry, typed, msg.InvalidReason(l, inv.Reason))
		return
	}
	if errors.Is(err, app.ErrFlowGone) {
		//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
		s.invitesAgainWith(w, r, sess, invitesView{problem: msg.StartOverBody(l), expiry: expiry, uses: typed})
		return
	}
	if errors.Is(err, app.ErrInvitesFull) {
		//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
		s.invitesAgainWith(w, r, sess, invitesView{
			problem: msg.InvitesFull(l, app.InvitesPerAccount), expiry: expiry, uses: typed,
		})
		return
	}
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	redirectTo(w, accountInvitesPath)
}

// invitesAgain answers with the invites page of sess's account, its form
// keeping expiry, as it was posted, and its uses' field holding typed,
// with problem beside it.
func (s *Site) invitesAgain(w http.ResponseWriter, r *http.Request, sess app.Session, expiry app.InviteExpiry, typed,
	problem string,
) {
	s.invitesAgainWith(w, r, sess, invitesView{expiry: expiry, uses: typed, usesProblem: problem})
}

// invitesAgainWith answers with the invites page of sess's account, as
// invitesOf gives it, its form and its problems as posted holds them.
func (s *Site) invitesAgainWith(w http.ResponseWriter, r *http.Request, sess app.Session, posted invitesView) {
	v, err := s.invitesOf(w, r, sess)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	v.problem, v.expiry, v.uses, v.usesProblem = posted.problem, posted.expiry, posted.uses, posted.usesProblem
	s.showInvites(w, r, http.StatusOK, v)
}

// revokeInvite answers the form that withdraws one of the signed-in
// account's invites, by its public ID in the path, as app.Invites.Revoke
// does, and sends the browser back to the invites page. An ID of no
// invite of the account's is 404.
func (s *Site) revokeInvite(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.readForm(w, r); !ok {
		return
	}
	id, ok := account.ParsePublicID(r.PathValue(inviteIDValue))
	if !ok {
		s.notFound(w, r)
		return
	}
	sess, _ := SessionFrom(r.Context())
	if err := s.invites.Revoke(r.Context(), &app.MakerSession{Session: sess}, id); err != nil {
		s.WriteError(w, r, err)
		return
	}
	redirectTo(w, accountInvitesPath)
}

// inviteID returns the id of what the invites page says of i, of the
// part part.
func inviteID(i app.Invite, part string) string {
	return "invite-" + i.ID.String() + "-" + part
}
