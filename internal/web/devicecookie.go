// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"net/http"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/auth"
)

// deviceCookie returns what r's device cookie holds, parsed with
// app.ParseDeviceCookie, once, here at the edge, or the zero DeviceCookie
// when r has no device cookie, or its value is not one. It reads only the
// cookie of throttle.CookieName: over https, a device cookie, which
// another host could have set, is never read. It reads no database: a
// token names a browser only where the throttle finds a row of it. The
// zero Throttle names no cookie, so it finds none.
func deviceCookie(r *http.Request, throttle *app.Throttle) app.DeviceCookie {
	v, ok := cookieValue(r, throttle.CookieName())
	if !ok {
		return app.DeviceCookie{}
	}
	d, _ := app.ParseDeviceCookie(v)
	return d
}

// cookieToken returns the token that r's cookie named name holds, parsed
// with auth.ParseToken, or false when name is "", r has no such cookie,
// or its value is not a token.
func cookieToken(r *http.Request, name string) (auth.Token, bool) {
	v, ok := cookieValue(r, name)
	if !ok {
		return auth.Token{}, false
	}
	return auth.ParseToken(v)
}

// cookieValue returns the value of r's cookie named name, or false when
// name is "" or r has no such cookie.
func cookieValue(r *http.Request, name string) (string, bool) {
	if name == "" {
		return "", false
	}
	// r.Cookie fails only with http.ErrNoCookie.
	c, err := r.Cookie(name)
	if err != nil {
		return "", false
	}
	return c.Value, true
}
