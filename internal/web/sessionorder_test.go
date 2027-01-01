// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/core/auth"
)

// sessionIDsShown returns the public IDs of the sessions the security
// page b is shown lists, in the page's order.
func sessionIDsShown(t *testing.T, b *browser) []string {
	t.Helper()
	doc := b.page("/account", http.StatusOK)
	var ids []string
	for _, p := range all(doc, "p") {
		if id, ok := attr(p, "id"); ok && strings.HasPrefix(id, "session-") {
			ids = append(ids, strings.TrimPrefix(id, "session-"))
		}
	}
	return ids
}

// TestSessionsListThisBrowserFirst: the security page lists the session
// of the browser it is shown to first, even while another session was
// used more recently, then the others, the most recently used first; so
// how long passes between the sign-ins and the page, as LastSeen is
// written once a minute, never moves this browser's row.
func TestSessionsListThisBrowserFirst(t *testing.T) {
	t.Parallel()

	p, clock, a, _, _, first := managed(t)
	firstID := first.session().PublicID().String()
	signIn := func(after time.Duration, browser auth.Browser) (*browser, string) {
		clock.set(manageAt.Add(after))
		b := p.newBrowser(t, p.signIn(a, auth.MethodPasswordTOTP, auth.Agent{Browser: browser, System: auth.SystemWindows}))
		return b, b.session().PublicID().String()
	}
	_, secondID := signIn(5*time.Second, auth.BrowserChrome)
	third, thirdID := signIn(10*time.Second, auth.BrowserEdge)
	for _, tt := range []struct {
		at   time.Duration
		b    *browser
		who  string
		want []string
	}{
		// The first browser's own session was used least recently of all.
		{20 * time.Second, first, "the first browser", []string{firstID, thirdID, secondID}},
		{20 * time.Second, third, "the third browser", []string{thirdID, secondID, firstID}},
		// Three minutes on, each page's request has moved its own session on.
		{3 * time.Minute, first, "the first browser", []string{firstID, thirdID, secondID}},
		{3 * time.Minute, third, "the third browser", []string{thirdID, firstID, secondID}},
	} {
		clock.set(manageAt.Add(tt.at))
		if got := sessionIDsShown(t, tt.b); !slices.Equal(got, tt.want) {
			t.Errorf("%v on, %s's page lists %q, want %q", tt.at, tt.who, got, tt.want)
		}
	}
}
