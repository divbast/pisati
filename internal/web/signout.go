// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"net/http"
	"strings"
)

// clearSiteData is what signing out asks the browser to clear of the
// site: its cache and its storage, but not its cookies, so that the theme
// and the device cookie stay, and this browser is still known when it
// signs in again.
const clearSiteData = `"cache", "storage"`

// signOut signs the browser out, whatever the request's session: it
// deletes the session, when the request has one, expires the session
// cookie, has the browser clear what clearSiteData names, and sends it to
// the home page with 303 See Other. A visitor whose session has lapsed,
// or who has none, is signed out all the same, rather than sent to sign
// in first. A session the database cannot delete is the server's fault,
// and its 500 page.
func (s *Site) signOut(w http.ResponseWriter, r *http.Request) {
	// The zero Session, for a request with none, deletes nothing.
	sess, _ := SessionFrom(r.Context())
	expired, err := s.sessions.Destroy(r.Context(), sess)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	replaceCookie(w.Header(), &expired)
	w.Header().Set("Clear-Site-Data", clearSiteData)
	redirectTo(w, "/")
}

// replaceCookie sets c on h in place of any cookie of c's name h sets
// already, as the session middleware sets one it clears or gives a new
// ID: the browser gets c alone.
func replaceCookie(h http.Header, c *http.Cookie) {
	var kept []string
	for _, v := range h.Values("Set-Cookie") {
		if !strings.HasPrefix(v, c.Name+"=") {
			kept = append(kept, v)
		}
	}
	h.Del("Set-Cookie")
	for _, v := range kept {
		h.Add("Set-Cookie", v)
	}
	if v := c.String(); v != "" {
		h.Add("Set-Cookie", v)
	}
}
