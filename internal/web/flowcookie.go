// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"net/http"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/auth"
)

// flowToken returns the token that r's flow cookie holds, parsed with
// auth.ParseToken, once, here at the edge, or false when r has no flow
// cookie, or its value is not a token. It reads only the cookie of
// flows.CookieName: over https, a pisati-flow cookie, which another host
// could have set, is never read. It reads no database: the token names a
// flow only once flows.Load finds one, of the kind the page expects. The
// zero Flows names no cookie, so it finds none.
func flowToken(r *http.Request, flows *app.Flows) (auth.Token, bool) {
	name := flows.CookieName()
	if name == "" {
		return auth.Token{}, false
	}
	// r.Cookie fails only with http.ErrNoCookie.
	c, err := r.Cookie(name)
	if err != nil {
		return auth.Token{}, false
	}
	return auth.ParseToken(c.Value)
}
