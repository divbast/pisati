// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// tokenValue is the name of the wildcard a token path's last segment is,
// as http.Request.PathValue reads it.
const tokenValue = "token"

// LinkURL returns the URL of the one-time link whose token is t, at the
// site base, as the operator passes it on: base, /link/, then the token,
// 43 characters of base64url.
func LinkURL(base config.BaseURL, t auth.Token) string {
	return base.String() + tokenPrefix(linkPattern) + t.Reveal()
}

// linkToken returns the token r's path carries, or false when it carries
// none of a token's form.
func linkToken(r *http.Request) (auth.Token, bool) {
	return auth.ParseToken(r.PathValue(tokenValue))
}

// linkPage serves the page of a one-time link: its heading, which names
// the account it sets up, or says it resets a password, a sentence, and
// a form with one button that spends it. Showing it spends nothing, so
// that a chat's preview of the link leaves it working. A link that does
// not work gets the page that says so, 404.
func (s *Site) linkPage(w http.ResponseWriter, r *http.Request) {
	tok, ok := linkToken(r)
	if !ok {
		s.deadLink(w, r)
		return
	}
	v, err := s.links.Check(r.Context(), tok)
	if _, dead := errors.AsType[*app.NotFoundError](err); dead {
		s.deadLink(w, r)
		return
	}
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	l := msg.English
	var title string
	switch v.Purpose {
	case app.LinkPassword:
		title = msg.LinkResetTitle(l)
	case app.LinkEnrol, app.LinkMethods:
		title = msg.LinkTitle(l, v.Username)
	default:
		s.serverError(w, r, fmt.Errorf("app.Links.Check gave the purpose %d, which web does not know, which is a bug in "+
			"Pisati", v.Purpose))
		return
	}
	s.render(w, r, http.StatusOK, title, linkContent(l, title))
}

// linkPost answers the link page's form: it spends the link, as
// app.Links.Use does, from this browser, with its session, if any, and
// its device cookie, and sends the browser, with its new session's cookie
// in place of any it had and its new device cookie, to set up how the
// account signs in. A link that does not work gets the page that says
// so, 404, as a second post of the same link does from any browser but
// the one the first post's session went to, which goes on setting up the
// account, as app.Links.Use says.
func (s *Site) linkPost(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.readForm(w, r); !ok {
		return
	}
	tok, ok := linkToken(r)
	if !ok {
		s.deadLink(w, r)
		return
	}
	prev, _ := SessionFrom(r.Context())
	used, err := s.links.Use(r.Context(), tok, prev, auth.ReadAgent(r.UserAgent()), deviceCookie(r, s.throttle))
	if _, dead := errors.AsType[*app.NotFoundError](err); dead {
		s.deadLink(w, r)
		return
	}
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	replaceCookie(w.Header(), &used.Session)
	if used.Device.Name != "" {
		http.SetCookie(w, &used.Device)
	}
	if used.SignIn {
		redirectTo(w, signInPath)
		return
	}
	redirectTo(w, enrolPath)
}

// deadLink answers with 404 and the page that says a link does not work,
// and to ask the site's admin for a new one.
func (s *Site) deadLink(w http.ResponseWriter, r *http.Request) {
	l := msg.English
	s.problem(w, r, http.StatusNotFound, msg.DeadLinkTitle(l), msg.LinkDead(l))
}
