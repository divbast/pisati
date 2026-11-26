// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/web/msg"
)

func TestSignOut(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.account("uma", account.RoleUser)
	device := requestCookie("__Host-pisati-device", strings.Repeat("Q", 43))
	for _, tc := range []struct {
		name string
		m    auth.Method
	}{
		{"a full session", auth.MethodPasskey},
		{"an enrolment session", auth.MethodEnrolment},
		{"a recovered session not yet set up", auth.MethodPasswordRecovery},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := p.signIn(uma, tc.m, firefoxOnMac)
			other := p.signIn(uma, auth.MethodPasskey, firefoxOnMac)
			w := p.do(request{method: http.MethodPost, target: "/logout", cookies: []*http.Cookie{c, device}})
			if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" {
				t.Fatalf("POST /logout = %d to %q, want 303 to /", w.Code, w.Header().Get("Location"))
			}
			if got := w.Header().Values("Set-Cookie"); len(got) != 1 ||
				got[0] != "__Host-pisati=; Path=/; Max-Age=0; HttpOnly; Secure; SameSite=Lax" {
				t.Errorf("Set-Cookie %q, want the session cookie expired, and the device cookie left alone", got)
			}
			if got := w.Header().Values("Clear-Site-Data"); len(got) != 1 || got[0] != `"cache", "storage"` {
				t.Errorf(`Clear-Site-Data %q, want "cache", "storage", which leaves the cookies`, got)
			}
			if p.loads(c.Value) {
				t.Error("the session still loads after signing out")
			}
			if !p.loads(other.Value) {
				t.Error("signing out ended the account's other session")
			}
			if got := w.Header().Get("Cross-Origin-Embedder-Policy"); got != "require-corp" {
				t.Errorf("Cross-Origin-Embedder-Policy %q, want require-corp", got)
			}
			wantCache(t, w, noStore, "signing out")
		})
	}

	t.Run("GET is the page not found, and signs no one out", func(t *testing.T) {
		c := p.signIn(uma, auth.MethodPasskey, firefoxOnMac)
		w, doc := p.page("/logout", http.StatusNotFound, c)
		if got := text(one(t, all(doc, "h1"), "headings")); got != msg.NotFoundTitle(msg.English) {
			t.Errorf("heading %q, want the 404 page's", got)
		}
		if got := w.Header().Values("Set-Cookie"); len(got) != 0 || !p.loads(c.Value) {
			t.Errorf("GET /logout set %q, or ended the session", got)
		}
	})

	t.Run("another method is the mux's 405", func(t *testing.T) {
		c := p.signIn(uma, auth.MethodPasskey, firefoxOnMac)
		w := p.do(request{method: http.MethodPut, target: "/logout", cookies: []*http.Cookie{c}})
		if w.Code != http.StatusMethodNotAllowed || !p.loads(c.Value) {
			t.Errorf("PUT /logout = %d, the session kept %t; want 405, kept", w.Code, p.loads(c.Value))
		}
	})

	t.Run("a body past the form limit is refused", func(t *testing.T) {
		c := p.signIn(uma, auth.MethodPasskey, firefoxOnMac)
		over := strings.Repeat("a", 64<<10+1)
		w := p.do(request{
			method: http.MethodPost, target: "/logout", body: over, length: int64(len(over)),
			cookies: []*http.Cookie{c},
		})
		if w.Code != http.StatusRequestEntityTooLarge || !p.loads(c.Value) {
			t.Errorf("POST /logout past the limit = %d, the session kept %t; want 413, kept", w.Code, p.loads(c.Value))
		}
	})
}
