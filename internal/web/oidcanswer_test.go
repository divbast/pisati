// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/auth"
)

// answered is a callback brought back to the site, as the provider sent
// it, and the site's answer.
type answered struct {
	target string
	w      *httptest.ResponseRecorder
}

// answer brings the provider's answer to the authorize URL to back to the
// site, with the flow cookie and cookies, as callback does, and returns
// the callback's target with the answer.
func (p *pisati) answer(t *testing.T, to string, flow *http.Cookie, cookies ...*http.Cookie) answered {
	t.Helper()
	target := p.fake.follow(t, to)
	return answered{target: target, w: p.do(request{target: target, cookies: append([]*http.Cookie{flow}, cookies...)})}
}

// wantNoAnswer fails t when a's answer, its body or its Location, holds
// the code, the state or the iss its callback came with, as it was sent
// or escaped.
func wantNoAnswer(t *testing.T, a answered) {
	t.Helper()
	u, err := url.Parse(a.target)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	body, loc := a.w.Body.String(), a.w.Header().Get("Location")
	for _, key := range []string{"code", "state", "iss"} {
		v := q.Get(key)
		if v == "" {
			t.Fatalf("the callback %q carries no %s", a.target, key)
		}
		forms := []string{v, url.QueryEscape(v), url.PathEscape(v)}
		if slices.ContainsFunc(forms, func(f string) bool { return strings.Contains(body, f) }) {
			t.Errorf("the answer's body (%d) holds the callback's %s", a.w.Code, key)
		}
		if slices.ContainsFunc(forms, func(f string) bool { return strings.Contains(loc, f) }) {
			t.Errorf("the answer's Location %q holds the callback's %s", loc, key)
		}
	}
	if strings.Contains(body, "/oidc/callback?") || strings.Contains(loc, "/oidc/callback") {
		t.Errorf("the answer (%d) holds the callback's address", a.w.Code)
	}
}

func TestCallbackAnswersHoldNoAnswer(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		run  func(t *testing.T, p *pisati) answered
	}{
		{"a sign-in", func(t *testing.T, p *pisati) answered {
			p.openSignup()
			p.fake.set(map[string]any{"preferred_username": "xena", "amr": []string{"mfa"}})
			to, flow := p.startProvider("/oidc/start", url.Values{"next": {"/account/invites"}})
			return p.answer(t, to, flow)
		}},
		{"a state refused", func(t *testing.T, p *pisati) answered {
			to, flow := p.startProvider("/oidc/start", url.Values{"next": {"/account/invites"}})
			target := strings.Replace(p.fake.follow(t, to), "state=", "state=x", 1)
			return answered{target: target, w: p.do(request{target: target, cookies: []*http.Cookie{flow}})}
		}},
		{"no flow", func(t *testing.T, p *pisati) answered {
			to, _ := p.startProvider("/oidc/start", url.Values{})
			target := p.fake.follow(t, to)
			return answered{target: target, w: p.do(request{target: target})}
		}},
		{"a username to choose", func(t *testing.T, p *pisati) answered {
			p.openSignup()
			p.account("taken", account.RoleUser)
			p.fake.set(map[string]any{"preferred_username": "taken"})
			to, flow := p.startProvider("/oidc/start", url.Values{})
			return p.answer(t, to, flow)
		}},
		{"sign-up closed", func(t *testing.T, p *pisati) answered {
			p.fake.set(map[string]any{"preferred_username": "zed"})
			to, flow := p.startProvider("/oidc/start", url.Values{})
			return p.answer(t, to, flow)
		}},
		{"an application waits", func(t *testing.T, p *pisati) answered {
			p.mode(account.SignupApproval, account.InvitesByAdmins)
			p.fake.set(map[string]any{"sub": "hal-at-provider", "preferred_username": "hal", "amr": []string{"mfa"}})
			to, flow := p.startProvider("/oidc/start", url.Values{})
			choose, ok := setCookie(t, p.callback(to, flow), p.flows.CookieName())
			if !ok {
				t.Fatal("no flow cookie for the username's step")
			}
			if w := p.post("/oidc/username", url.Values{"username": {"hal"}, "note": {"I write."}}, choose); w.Code != http.StatusOK {
				t.Fatalf("the application = %d, want the waiting page", w.Code)
			}
			to, flow = p.startProvider("/oidc/start", url.Values{})
			return p.answer(t, to, flow)
		}},
		{"a second step", func(t *testing.T, p *pisati) answered {
			a, _ := p.linked("fi", "fi-at-provider")
			p.totp(a)
			p.fake.set(map[string]any{"sub": "fi-at-provider"})
			to, flow := p.startProvider("/oidc/start", url.Values{})
			return p.answer(t, to, flow)
		}},
		{"a passkey to prove", func(t *testing.T, p *pisati) answered {
			p.linked("gu", "gu-at-provider")
			p.fake.set(map[string]any{"sub": "gu-at-provider"})
			to, flow := p.startProvider("/oidc/start", url.Values{"next": {"/account/invites"}})
			return p.answer(t, to, flow)
		}},
		{"a link", func(t *testing.T, p *pisati) answered {
			a := p.account("ada", account.RoleUser)
			p.passkey(a)
			sid := p.signIn(a, auth.MethodPasskey, auth.Agent{})
			p.fake.set(map[string]any{"sub": "ada-at-provider"})
			to, flow := p.startProvider("/account/oidc/link", url.Values{}, sid)
			return p.answer(t, to, flow, sid)
		}},
		{"a provider account in use", func(t *testing.T, p *pisati) answered {
			p.linked("di", "shared")
			b := p.account("ed", account.RoleUser)
			p.passkey(b)
			sid := p.signIn(b, auth.MethodPasskey, auth.Agent{})
			p.fake.set(map[string]any{"sub": "shared"})
			to, flow := p.startProvider("/account/oidc/link", url.Values{}, sid)
			return p.answer(t, to, flow, sid)
		}},
		{"a step-up refused", func(t *testing.T, p *pisati) answered {
			_, sid := p.linked("cy", "cy-at-provider")
			p.fake.set(map[string]any{"sub": "cy-at-provider", "amr": []string{"mfa"}})
			to, flow := p.startProvider("/account/confirm/oidc", url.Values{"next": {"/account/invites"}}, sid)
			return p.answer(t, to, flow, sid)
		}},
		{"an unreachable provider", func(t *testing.T, p *pisati) answered {
			to, flow := p.startProvider("/oidc/start", url.Values{"next": {"/account/invites"}})
			target := p.fake.follow(t, to)
			p.fake.srv.Close()
			return answered{target: target, w: p.do(request{target: target, cookies: []*http.Cookie{flow}})}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			p := newPisati(t, options{oidc: true})
			a := tc.run(t, p)
			wantNoAnswer(t, a)
		})
	}
}
