// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"net/http"
	"net/url"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// signupsShown is how many sign-ups the panel's page shows at most, the
// oldest first: 200, past which it says so.
const signupsShown = 200

// errSignupsFull stops the list of sign-ups once the page holds one more
// than it shows.
var errSignupsFull = errors.New("web: the sign-ups page is full")

// signupsView is what the sign-ups page shows: the applications waiting,
// the oldest first, at most signupsShown of them, and whether more wait.
type signupsView struct {
	apps []app.Application
	more bool
}

// adminSignupsPage serves the sign-ups waiting, each with its username,
// when it applied, its note, and the forms that approve and decline it.
func (s *Site) adminSignupsPage(w http.ResponseWriter, r *http.Request) {
	o, ok := s.adminOverview(w, r)
	if !ok {
		return
	}
	var v signupsView
	err := s.signups.List(r.Context(), func(a app.Application) error {
		if len(v.apps) == signupsShown {
			v.more = true
			return errSignupsFull
		}
		v.apps = append(v.apps, a)
		return nil
	})
	if err != nil && !errors.Is(err, errSignupsFull) {
		s.adminFailed(w, r, err)
		return
	}
	l := msg.English
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.renderAdmin(w, r, msg.AdminSignups(l), adminSignupsPath, o, signupsContent(l, v))
}

// signupFormPath returns the path of the form that gives the application
// of u the verdict verdict: approve or decline.
func signupFormPath(u account.Username, verdict string) string {
	return adminSignupsPath + "/" + url.PathEscape(u.String()) + "/" + verdict
}
