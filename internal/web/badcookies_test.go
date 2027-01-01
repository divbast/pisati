// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/testtier"
	"github.com/pisati-platform/pisati/internal/web"
)

// The messages the site warns with of bad session cookies and of a
// session's change of browser.
const (
	badCookies   = "requests from one client came with a session cookie that names no session Pisati knows of"
	agentChanged = "a session's request came from another browser or system than the one it signed in from; " +
		"the session was kept"
)

// User-Agents of two browsers on two systems.
const (
	firefoxMacUA  = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10.15; rv:133.0) Gecko/20100101 Firefox/133.0"
	chromeWindows = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 " +
		"Safari/537.36"
)

// warnings returns the records of p's log with the message msg, each with
// its time left out.
func warnings(p *pisati, msg string) []map[string]any {
	var out []map[string]any
	for _, r := range p.records() {
		if r["msg"] == msg {
			delete(r, "time")
			out = append(out, r)
		}
	}
	return out
}

// badCookieRecord is the warning of requests bad session cookies.
func badCookieRecord(requests int) map[string]any {
	return map[string]any{"level": "WARN", "msg": badCookies, "requests": float64(requests), "window": "10m0s"}
}

func TestBadSessionCookiesWarned(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	clock := newTestClock(start)
	p := newPisati(t, options{clock: clock.now})
	// A cookie that parses as an ID, which names no session.
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	id, err := auth.NewToken(b)
	if err != nil {
		t.Fatal(err)
	}
	unknown := id.Reveal()
	from := func(value, remote string) {
		t.Helper()
		w := p.do(request{target: "/", remote: remote, cookies: []*http.Cookie{requestCookie(sessionCookie, value)}})
		if w.Code != http.StatusOK {
			t.Fatalf("GET / with a bad session cookie = %d, want 200", w.Code)
		}
	}
	seen := 0
	want := func(what string, records ...map[string]any) {
		t.Helper()
		got := warnings(p, badCookies)[seen:]
		seen += len(got)
		if len(got) != len(records) {
			t.Errorf("%s: %d warnings, want %d: %v", what, len(got), len(records), got)
			return
		}
		for i := range records {
			if !maps.Equal(got[i], records[i]) {
				t.Errorf("%s: warning %v, want %v", what, got[i], records[i])
			}
		}
	}

	// A client's first bad cookie is warned of at once; the rest within
	// its window are counted.
	from("not-a-session", "203.0.113.9:1234")
	want("a malformed cookie", badCookieRecord(1))
	from(unknown, "203.0.113.9:1234")
	from("also-not-one", "203.0.113.9:4321")
	from(unknown, "203.0.113.9:1234")
	want("three more within the window")

	// Each client has its own count: an IPv6 /64 is one client.
	from(unknown, "198.51.100.7:80")
	want("another client", badCookieRecord(1))
	from(unknown, "[2001:db8:1:2::1]:443")
	from(unknown, "[2001:db8:1:2:ffff::9]:443")
	want("two addresses of one /64", badCookieRecord(1))

	// A cookie that names a live session is none.
	uma := p.account("uma", account.RoleUser)
	from(p.signIn(uma, auth.MethodPasskey, firefoxOnMac).Value, "203.0.113.9:1234")
	want("a live session's cookie")

	// Once the window has passed, the next bad cookie is warned of with the
	// count since the last warning; and it sweeps the others past their
	// window: the /64's count, which sent no more, is told, and the client
	// with nothing to tell forgotten.
	clock.set(start.Add(web.BadCookieWindow))
	from(unknown, "203.0.113.9:1234")
	want("the first client after its window", badCookieRecord(4), badCookieRecord(1))
	if n := p.bad.Len(); n != 2 {
		t.Errorf("%d clients kept, want the 2 just warned of", n)
	}
	if n, err := p.bad.Flush(t.Context()); err != nil || n != 0 {
		t.Errorf("Flush within their windows = %d, %v; want none forgotten", n, err)
	}
	want("a sweep within the windows")

	// The sweep tells a count whose client sends no more, and forgets each
	// client a window after its last warning, with nothing to tell.
	from(unknown, "192.0.2.1:9")
	from(unknown, "192.0.2.1:9")
	want("a third client", badCookieRecord(1))
	clock.set(start.Add(2 * web.BadCookieWindow))
	if n, err := p.bad.Flush(t.Context()); err != nil || n != 2 {
		t.Errorf("Flush a window later = %d, %v; want 2 clients forgotten", n, err)
	}
	want("the sweep a window later", badCookieRecord(1))
	clock.set(start.Add(3 * web.BadCookieWindow))
	if n, err := p.bad.Flush(t.Context()); err != nil || n != 1 {
		t.Errorf("Flush two windows later = %d, %v; want the last client forgotten", n, err)
	}
	want("the sweep two windows later")
	if n := p.bad.Len(); n != 0 {
		t.Errorf("%d clients kept, want none", n)
	}

	// Never the cookie, nor the client's address.
	for _, leak := range []string{"not-a-session", "also-not-one", unknown, "203.0.113", "198.51.100", "2001:db8", "192.0.2"} {
		if strings.Contains(p.logs.String(), leak) {
			t.Errorf("the log holds %q:\n%s", leak, p.logs)
		}
	}
}

// lineCounter counts the lines a JSON handler writes to it, and keeps the
// last.
type lineCounter struct {
	mu    sync.Mutex
	lines int
	last  []byte
}

func (c *lineCounter) Write(b []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lines += bytes.Count(b, []byte("\n"))
	c.last = bytes.Clone(b)
	return len(b), nil
}

func TestBadCookiesBounded(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()

	logs := &lineCounter{}
	clock := newTestClock(time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC))
	b, err := web.NewBadCookies(httpx.NewClientIP(nil), clock.now, slog.New(slog.NewJSONHandler(logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	from := func(i int) {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		r.RemoteAddr = fmt.Sprintf("10.%d.%d.%d:1", i>>16&0xff, i>>8&0xff, i&0xff)
		b.Seen(r)
	}
	// The first client sends two, so one is counted unreported; then a
	// client more than the table holds.
	from(0)
	from(0)
	const most = 1 << 16
	for i := 1; i <= most; i++ {
		from(i)
		if n := b.Len(); n > most {
			t.Fatalf("after %d clients, %d kept, more than %d", i+1, n, most)
		}
	}
	if n := b.Len(); n != most {
		t.Errorf("%d clients kept, want %d", n, most)
	}
	// One warning for each new client, and one more for the first one's
	// count, told as it was given up.
	if logs.lines != most+2 {
		t.Errorf("%d warnings, want %d", logs.lines, most+2)
	}
}

// TestEndedSessionCookiesNotWarned: a cookie of a session that has ended,
// as a browser comes back with after an hour away, a sign-out everywhere
// or a new ID, is cleared and warned of nowhere, and logs no second
// record; one never issued is warned of, and so is one older than a
// cookie lives.
func TestEndedSessionCookiesNotWarned(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	clock := newTestClock(start)
	p := newPisati(t, options{clock: clock.now})
	uma := p.account("uma", account.RoleUser)
	vic := p.account("vic", account.RoleUser)
	idle := p.signIn(uma, auth.MethodPasskey, firefoxOnMac)
	everywhere := p.signIn(vic, auth.MethodPasskey, firefoxOnMac)
	rotated := p.signIn(vic, auth.MethodPasskey, firefoxOnMac)
	get := func(c *http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		return p.do(request{target: "/", header: map[string]string{"User-Agent": firefoxMacUA}, cookies: []*http.Cookie{c}})
	}
	// vic's role changes: his next request gets a new ID, and the old
	// cookie names a session that has a new one.
	if err := p.accounts.SetRole(t.Context(), app.ByOperator{}, vic.Username, account.RoleTrusted); err != nil {
		t.Fatal(err)
	}
	if _, ok := setCookie(t, get(rotated), sessionCookie); !ok {
		t.Fatal("the role change gave the session no new ID")
	}
	get(rotated)
	if _, err := p.accounts.SignOutUser(t.Context(), app.ByOperator{}, vic.Username); err != nil {
		t.Fatal(err)
	}
	get(everywhere)
	clock.set(start.Add(auth.IdleLimit))
	get(idle)
	get(idle)
	if got := warnings(p, badCookies); len(got) != 0 {
		t.Errorf("ended sessions' cookies were warned of: %v", got)
	}
	if got := warnings(p, "session ended"); len(got) != 1+2+0 || got[0]["reason"] != "signed out everywhere" ||
		got[2]["reason"] != "expired" {
		t.Errorf("the ends logged: %v; want vic's two signed out everywhere, then uma's one expiry", got)
	}

	// A forged ID is warned of.
	var b [32]byte
	b[0] = 7
	forged, err := auth.NewToken(b)
	if err != nil {
		t.Fatal(err)
	}
	get(requestCookie(sessionCookie, forged.Reveal()))
	if got := warnings(p, badCookies); len(got) != 1 {
		t.Fatalf("a forged ID: %d warnings, want 1", len(got))
	}
	// Past a cookie's life, an ended session's ID is as unknown as any.
	clock.set(start.Add(auth.AbsoluteLimit + web.BadCookieWindow))
	if _, err := p.sessions.SweepEnded(t.Context()); err != nil {
		t.Fatal(err)
	}
	get(idle)
	if got := warnings(p, badCookies); len(got) != 2 {
		t.Errorf("an ID ended a day ago: %d warnings, want 2", len(got))
	}
}

func TestBadCookiesRefusesMissingDeps(t *testing.T) {
	t.Parallel()

	log := slog.New(slog.DiscardHandler)
	ip := httpx.NewClientIP(nil)
	for name, made := range map[string]func() (*web.BadCookies, error){
		"no ClientIP": func() (*web.BadCookies, error) { return web.NewBadCookies(nil, time.Now, log) },
		"no clock":    func() (*web.BadCookies, error) { return web.NewBadCookies(ip, nil, log) },
		"no logger":   func() (*web.BadCookies, error) { return web.NewBadCookies(ip, time.Now, nil) },
	} {
		if b, err := made(); err == nil || b != nil {
			t.Errorf("NewBadCookies with %s = %v, %v; want nil and an error", name, b, err)
		}
	}
	if _, err := (&web.BadCookies{}).Flush(t.Context()); err == nil {
		t.Error("Flush of the zero BadCookies = nil error, want one")
	}
}

func TestSessionAgentChangeWarned(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.account("uma", account.RoleUser)
	p.passkey(uma)
	c := p.signIn(uma, auth.MethodPasskey, firefoxOnMac)
	sess := func(ua string) *httptest.ResponseRecorder {
		t.Helper()
		return p.do(request{target: "/account", header: map[string]string{"User-Agent": ua}, cookies: []*http.Cookie{c}})
	}
	if w := sess(firefoxMacUA); w.Code != http.StatusOK {
		t.Fatalf("GET /account from the session's browser = %d, want 200", w.Code)
	}
	if got := warnings(p, agentChanged); len(got) != 0 {
		t.Errorf("the session's own browser was warned of: %v", got)
	}

	// The same browser on another system is warned of too.
	if w := sess("Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:133.0) Gecko/20100101 Firefox/133.0"); w.Code != http.StatusOK {
		t.Fatalf("GET /account from Firefox on Windows = %d, want 200", w.Code)
	}
	if got := warnings(p, agentChanged); len(got) != 1 || got[0]["browser"] != "firefox" || got[0]["system"] != "windows" {
		t.Errorf("the change of system alone was warned of as %v, want one warning", got)
	}

	// Another browser on another system: warned of, and the session kept.
	if w := sess(chromeWindows); w.Code != http.StatusOK {
		t.Errorf("GET /account from another browser = %d, want 200: the session is kept", w.Code)
	}
	got := warnings(p, agentChanged)[1:]
	if len(got) != 1 {
		t.Fatalf("%d warnings of the change, want 1: %v", len(got), got)
	}
	want := map[string]any{
		"level": "WARN", "msg": agentChanged, "account": uma.PublicID.String(),
		"signed_in_browser": "firefox", "signed_in_system": "macos", "browser": "chrome", "system": "windows",
	}
	public, ok := got[0]["session"].(string)
	if _, valid := account.ParsePublicID(public); !ok || !valid {
		t.Errorf("the warning's session is %v, want the session's public ID", got[0]["session"])
	}
	delete(got[0], "session")
	if !maps.Equal(got[0], want) {
		t.Errorf("the warning is %v, want %v", got[0], want)
	}
	if strings.Contains(p.logs.String(), c.Value) {
		t.Error("the log holds the session's ID")
	}

	// Once a change: the next requests from Chrome on Windows warn of
	// nothing more, /static/ included; back to the session's own browser
	// warns of nothing, and away again is a change once more.
	sess(chromeWindows)
	sess(chromeWindows)
	p.do(request{
		target: "/static/no-such-file.css", header: map[string]string{"User-Agent": chromeWindows},
		cookies: []*http.Cookie{c},
	})
	sess(firefoxMacUA)
	if got := warnings(p, agentChanged); len(got) != 2 {
		t.Errorf("after the same change again and the way back, %d warnings, want the 2 so far", len(got))
	}
	sess(chromeWindows)
	if got := warnings(p, agentChanged); len(got) != 3 || got[2]["browser"] != "chrome" {
		t.Errorf("away again: %d warnings, want 3, the last of Chrome: %v", len(got), got)
	}
}

// TestAgentChangesBounded: the memory of changes keeps 65,536 sessions at
// most, the one heard from longest ago forgotten first, which then warns
// of its change again.
func TestAgentChangesBounded(t *testing.T) {
	t.Parallel()

	c := web.NewAgentChanges()
	chrome := auth.Agent{Browser: auth.BrowserChrome, System: auth.SystemWindows}
	id := func(i uint32) account.PublicID {
		var b [16]byte
		binary.BigEndian.PutUint32(b[:4], i)
		b[4] = 1
		p, err := account.NewPublicID(b)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	const most = 1 << 16
	if !c.Changed(id(0), chrome) || c.Changed(id(0), chrome) {
		t.Fatal("a session's first change is not told once")
	}
	for i := uint32(1); i <= most; i++ {
		c.Changed(id(i), chrome)
		if n := c.Len(); n > most {
			t.Fatalf("after %d sessions, %d kept, more than %d", i+1, n, most)
		}
	}
	if !c.Changed(id(0), chrome) {
		t.Error("the session heard from longest ago was not forgotten")
	}
	if c.Changed(id(most), chrome) {
		t.Error("the session heard from last was forgotten")
	}
	c.Back(id(most))
	if !c.Changed(id(most), chrome) {
		t.Error("a change after the way back is not told")
	}
}
