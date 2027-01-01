// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"crypto/rand"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
)

// noticesOn returns the text of each notice the page doc shows, in
// order: the paragraphs whose id names a notice, at the top of its main,
// before its heading.
func noticesOn(t *testing.T, doc *html.Node) []string {
	t.Helper()
	main := one(t, all(doc, "main"), "mains")
	var out []string
	for _, p := range all(main, "p") {
		if id, _ := attr(p, "id"); strings.HasPrefix(id, "notice-") {
			out = append(out, text(p))
		}
	}
	if len(out) > 0 {
		var first *html.Node
		for n := main.FirstChild; n != nil && first == nil; n = n.NextSibling {
			if n.Type == html.ElementNode {
				first = n
			}
		}
		if first == nil || first.Data == "h1" {
			t.Errorf("the page's notices are not at the top of its main")
		}
	}
	return out
}

// notice stores a notice of kind for a, at at, expiring at expires, naming
// browser and system when they are not "", and returns its row's ID.
func (p *pisati) notice(a account.Account, kind string, at, expires time.Time, browser, system string) int64 {
	p.t.Helper()
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		p.t.Fatal(err)
	}
	public, err := account.NewPublicID(b)
	if err != nil {
		p.t.Fatal(err)
	}
	var agentBrowser, agentSystem any
	if browser != "" {
		agentBrowser, agentSystem = browser, system
	}
	var id int64
	if err := p.store.DB().QueryRowContext(p.t.Context(), `INSERT INTO notices (public_id, user_id, kind, agent_browser,
		agent_system, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?) RETURNING id`, public.String(), a.ID, kind,
		agentBrowser, agentSystem, at.UnixMilli(), expires.UnixMilli()).Scan(&id); err != nil {
		p.t.Fatal(err)
	}
	return id
}

func TestNoticesOnTheAccountPage(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	clock := newTestClock(now)
	p := newPisati(t, options{clock: clock.now})
	uma := p.account("uma", account.RoleUser)
	p.passkey(uma)
	this := p.signIn(uma, auth.MethodPasskey, firefoxOnMac)
	other := p.signIn(uma, auth.MethodPasskey, firefoxOnMac)
	day := 24 * time.Hour
	window := 14 * day
	p.notice(uma, "method-changed", now.Add(-3*day), now.Add(-3*day+window), "", "")
	p.notice(uma, "recovery", now.Add(-2*day), now.Add(-2*day+window), "", "")
	p.notice(uma, "second-step-failed", now.Add(-day), now.Add(-day+window), "safari", "ios")
	p.notice(uma, "new-browser", now.Add(-time.Hour), now.Add(-time.Hour+window), "chrome", "windows")
	// Two past their window, one only just, and one this session has
	// dismissed.
	p.notice(uma, "recovery", now.Add(-15*day), now.Add(-day), "", "")
	p.notice(uma, "second-step-failed", now.Add(-window), now, "edge", "windows")
	dismissed := p.notice(uma, "new-browser", now.Add(-time.Minute), now.Add(window), "opera", "android")
	tok, ok := auth.ParseToken(this.Value)
	if !ok {
		t.Fatal("the session cookie holds no token")
	}
	d := tok.Digest()
	p.exec(`INSERT INTO notice_dismissals (notice_id, session_id) SELECT ?, id FROM sessions WHERE id_hash = ?`, dismissed,
		d[:])

	shown := []string{
		"New sign-in on 27 November 2026, 08:00 UTC, using Chrome on Windows. If this wasn't you, sign out everywhere " +
			"and change your password.",
		"Someone gave your password on 26 November 2026, 09:00 UTC, using Safari on iOS, but not the code. If this " +
			"wasn't you, change your password.",
		"Someone signed in to your account with a recovery code on 25 November 2026, 09:00 UTC. If this wasn't you, " +
			"sign out everywhere else, then contact the site's admin.",
		"Your sign-in methods changed on 24 November 2026, 09:00 UTC. If this wasn't you, sign out everywhere else, " +
			"then contact the site's admin.",
	}
	_, doc := p.page("/account", http.StatusOK, this)
	if got := noticesOn(t, doc); !slices.Equal(got, shown) {
		t.Errorf("this session's notices:\n%q\nwant, the newest first:\n%q", got, shown)
	}
	_, doc = p.page("/account", http.StatusOK, other)
	want := append([]string{"New sign-in on 27 November 2026, 08:59 UTC, using Opera on Android. If this wasn't " +
		"you, sign out everywhere and change your password."}, shown...)
	if got := noticesOn(t, doc); !slices.Equal(got, want) {
		t.Errorf("another session's notices:\n%q\nwant the one this session dismissed too:\n%q", got, want)
	}
}

// TestNewBrowserNoticeShown: a sign-in from a browser the account has not
// signed in from before raises a notice, which the account page then
// shows, naming the browser, as the sign-in's User-Agent reads.
func TestNewBrowserNoticeShown(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	clock := newTestClock(now)
	p := newPisati(t, options{clock: clock.now})
	vic, key := p.withCode("vic")
	p.exec(`UPDATE users SET enrolled_at = 1 WHERE id = ?`, vic.ID)
	signIn := func(ua string) *http.Cookie {
		t.Helper()
		w := p.post("/login", fields("vic", phrase, ""))
		flow, ok := setCookie(t, w, flowCookie)
		if !ok {
			t.Fatalf("POST /login = %d, set no flow cookie", w.Code)
		}
		r := p.do(request{
			method: http.MethodPost, target: "/login/code", body: "code=" + p.code(key),
			header: map[string]string{"User-Agent": ua}, cookies: []*http.Cookie{requestCookie(flow.Name, flow.Value)},
		})
		return p.wantSignedIn(r, vic, "/account")
	}
	signIn(firefoxMacUA)
	clock.set(now.Add(time.Minute))
	c := signIn(chromeWindows)
	w := p.do(request{target: "/account", header: map[string]string{"User-Agent": chromeWindows}, cookies: []*http.Cookie{c}})
	if w.Code != http.StatusOK {
		t.Fatalf("GET /account = %d", w.Code)
	}
	want := []string{"New sign-in on 27 November 2026, 09:01 UTC, using Chrome on Windows. If this wasn't you, sign out " +
		"everywhere and change your password."}
	if got := noticesOn(t, parse(t, w)); !slices.Equal(got, want) {
		t.Errorf("notices %q, want %q: the first sign-in raises none, the second, from a new browser, one", got, want)
	}
}
