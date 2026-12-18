// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/web/msg"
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

// adminSignupVerdict returns the handler of the form that approves or
// declines, as verdict does, the application of the account the path
// names, which sends the browser back to the sign-ups, saying done.
func (s *Site) adminSignupVerdict(verdict func(context.Context, app.Changer, account.Username) error,
	done adminDone,
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := s.readForm(w, r); !ok {
			return
		}
		u, ok := usernameIn(r)
		if !ok {
			s.notFound(w, r)
			return
		}
		sess, _ := SessionFrom(r.Context())
		if err := verdict(r.Context(), app.ByAdmin{Session: sess}, u); err != nil {
			s.adminFailed(w, r, err)
			return
		}
		redirectDone(w, adminSignupsPath, done)
	}
}

// signupFormPath returns the path of the form that gives the application
// of u the verdict verdict: approve or decline.
func signupFormPath(u account.Username, verdict string) string {
	return adminSignupsPath + "/" + url.PathEscape(u.String()) + "/" + verdict
}
