// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import "net/http"

// clearSiteData is what signing out asks the browser to clear of the
// site: its cache and its storage, but not its cookies, so that the theme
// and the device cookie stay, and this browser is still known when it
// signs in again.
const clearSiteData = `"cache", "storage"`

// signOut signs the browser out: it deletes the request's session,
// expires its cookie, has the browser clear what clearSiteData names, and
// sends it to the home page with 303 See Other. A session the database
// cannot delete is the server's fault, and its 500 page.
func (s *Site) signOut(w http.ResponseWriter, r *http.Request) {
	// Enrolling lets no request without a session reach here; the zero
	// Session would delete nothing, and still expire the cookie.
	sess, _ := SessionFrom(r.Context())
	expired, err := s.sessions.Destroy(r.Context(), sess)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	http.SetCookie(w, &expired)
	w.Header().Set("Clear-Site-Data", clearSiteData)
	w.Header().Set("Location", "/")
	w.WriteHeader(http.StatusSeeOther)
}
