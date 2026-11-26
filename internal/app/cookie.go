// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"net/http"

	"github.com/divbast/pisati/internal/config"
)

// cookieStem is a cookie's name without the __Host- prefix, as in
// pisati-flow: the name it has over plain http on localhost.
type cookieStem string

// The stems of the cookies Pisati sets.
const (
	// sessionStem names the session cookie.
	sessionStem cookieStem = "pisati"
	// flowStem names the cookie of the browser's flow.
	flowStem cookieStem = "pisati-flow"
	// deviceStem names the browser's device cookie.
	deviceStem cookieStem = "pisati-device"
)

// hostPrefix is the prefix a browser takes a cookie with only when it is
// Secure, has Path=/ and no Domain: so it is sent only over https, only to
// this host, and no other host can set one in its place.
const hostPrefix = "__Host-"

// cookieSpec is how one of Pisati's cookies is named and set, as every
// one of them is: HttpOnly, SameSite=Lax, Path=/ and no Domain. Served
// over https, its name is its stem with the __Host- prefix, and it is
// Secure. Over plain http on localhost, which serves development alone,
// its name is the stem alone and it is not Secure: a __Host- cookie must
// be Secure, and Safari refuses a Secure cookie from http://localhost.
// The zero cookieSpec names no cookie.
type cookieSpec struct {
	name   string
	secure bool
}

// newCookieSpec returns the cookie stem names, served from base.
func newCookieSpec(base config.BaseURL, stem cookieStem) cookieSpec {
	if base.IsHTTPS() {
		return cookieSpec{name: hostPrefix + string(stem), secure: true}
	}
	return cookieSpec{name: string(stem)}
}

// cookie returns the cookie holding value, with maxAge in seconds, as
// net/http reads http.Cookie's MaxAge: below 0 expires the cookie at once
// (net/http sends Max-Age=0), and 0 sends no Max-Age, which makes a
// cookie that lasts until the browser closes, which no caller asks for.
func (c cookieSpec) cookie(value string, maxAge int) http.Cookie {
	//nolint:gosec // G124: Secure is false only for a plain-http base URL, which config.ParseBaseURL allows on localhost alone, for development, where Safari refuses a Secure cookie.
	return http.Cookie{
		Name:     c.name,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		Secure:   c.secure,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	}
}
