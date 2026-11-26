// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"net/http"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/auth"
)

// deviceToken returns the token that r's device cookie holds, parsed with
// auth.ParseToken, once, here at the edge, or false when r has no device
// cookie, or its value is not a token. It reads only the cookie of
// throttle.CookieName: over https, a pisati-device cookie, which another
// host could have set, is never read. It reads no database: the token
// names a browser only where the throttle finds a row of it. The zero
// Throttle names no cookie, so it finds none.
func deviceToken(r *http.Request, throttle *app.Throttle) (auth.Token, bool) {
	return cookieToken(r, throttle.CookieName())
}

// cookieToken returns the token that r's cookie named name holds, parsed
// with auth.ParseToken, or false when name is "", r has no such cookie,
// or its value is not a token.
func cookieToken(r *http.Request, name string) (auth.Token, bool) {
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
