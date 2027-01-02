// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/apitoken"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// tokenFields is the form that makes a token, as a browser posts it, with
// a key of its own.
func tokenFields(name, reach, life string, scopes []string, blogs ...string) url.Values {
	var key [16]byte
	rand.Read(key[:])
	return url.Values{
		"key": {hex.EncodeToString(key[:])}, "token-name": {name}, "scopes": scopes, "reach": {reach}, "life": {life},
		"blogs": blogs,
	}
}

// postFromPage posts form to target as the page from sends it, with cookie.
func (p *pisati) postFromPage(from, target string, form url.Values, cookie *http.Cookie) *httptest.ResponseRecorder {
	p.t.Helper()
	return p.do(request{
		method: http.MethodPost, target: target, body: form.Encode(), header: map[string]string{"Referer": origin + from},
		cookies: []*http.Cookie{cookie}, remote: newAddress(),
	})
}

// makeToken makes a token of the account bw's cookie signs in, through
// the use case, named name, reaching all its blogs, and returns its
// public ID, as the list's revoke form names it, and its secret.
func (p *pisati) makeToken(bw blogWriter, name string) (string, apitoken.Secret) {
	p.t.Helper()
	made, err := p.tokens.Make(p.t.Context(), p.session(bw.cookie), app.TokenRequest{
		Name: name, Scopes: []string{"read"}, AllBlogs: true, Life: "30",
	})
	if err != nil {
		p.t.Fatalf("Make(%s): %v", name, err)
	}
	list, err := p.tokens.List(p.t.Context(), p.session(bw.cookie))
	if err != nil {
		p.t.Fatal(err)
	}
	for _, info := range list.Tokens {
		if info.Name.String() == name {
			return info.PublicID.String(), made.Secret
		}
	}
	p.t.Fatalf("the token %s is not listed", name)
	return "", apitoken.Secret{}
}

// tokenItems returns each token the list doc shows, as the texts of its
// paragraphs joined by " | ", in order.
func tokenItems(t *testing.T, doc *html.Node) []string {
	t.Helper()
	var out []string
	for _, ul := range byAttr(doc, "ul", "class", "tokens") {
		for _, li := range all(ul, "li") {
			var parts []string
			for _, p := range all(li, "p") {
				parts = append(parts, trimmedText(p))
			}
			out = append(out, strings.Join(parts, " | "))
		}
	}
	return out
}

// TestTokenShownOnce: the form's answer is the page that shows the new
// token, once, with 200 and no redirect, kept by no cache and sent with
// no Referer; the token works, and is in no log, no cookie, and no later
// page of the list.
func TestTokenShownOnce(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	clock := newTestClock(at)
	p := newPisati(t, options{clock: clock.now})
	uma := p.writer("uma", account.RoleUser)
	_, doc := p.page("/account/tokens/new", http.StatusOK, uma.cookie)
	one(t, byAttr(doc, "form", "action", "/account/tokens"), "forms that make a token")

	w := p.postFromPage("/account/tokens/new", "/account/tokens",
		tokenFields("laptop script", "all", "90", []string{"read", "create"}), uma.cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("the form = %d, want 200; body:\n%s", w.Code, w.Body.String())
	}
	if loc := w.Header().Get("Location"); loc != "" {
		t.Errorf("the answer sends the browser to %q", loc)
	}
	wantCache(t, w, noStore, "the shown token")
	if got := w.Header().Get("Referrer-Policy"); got != "no-referrer" {
		t.Errorf("Referrer-Policy %q, want no-referrer", got)
	}
	doc = parse(t, w)
	shown := valueOfAttr(one(t, byAttr(doc, "input", "id", "new-token"), "token fields"), "value")
	if _, ok := apitoken.ParseSecret(shown); !ok {
		t.Fatalf("the field holds %d characters that are no token", len(shown))
	}
	if n := strings.Count(w.Body.String(), shown); n != 1 {
		t.Errorf("the page holds the token %d times, want once", n)
	}
	for _, c := range w.Result().Cookies() {
		if strings.Contains(c.Value, shown) {
			t.Errorf("the cookie %s holds the token", c.Name)
		}
	}
	if !strings.Contains(text(doc), msg.TokenEndsOn(msg.English, at.Add(90*24*time.Hour))) {
		t.Errorf("the page does not say %q", msg.TokenEndsOn(msg.English, at.Add(90*24*time.Hour)))
	}
	if _, err := p.tokens.Caller(t.Context(), shown); err != nil {
		t.Errorf("the token shown does not work: %v", err)
	}

	w, doc = p.page("/account/tokens", http.StatusOK, uma.cookie)
	if strings.Contains(w.Body.String(), shown) {
		t.Error("the list holds the token")
	}
	want := []string{"laptop script | read, create | all blogs | made 18 Dec | never used | ends 18 Mar 2027"}
	if got := tokenItems(t, doc); !slices.Equal(got, want) {
		t.Errorf("the list: %q, want %q", got, want)
	}
	// Used, then read two hours later, by the site's clock.
	c, err := p.tokens.Caller(t.Context(), shown)
	if err != nil {
		t.Fatal(err)
	}
	p.tokens.Used(t.Context(), c)
	clock.set(at.Add(2*time.Hour + time.Minute))
	_, doc = p.page("/account/tokens", http.StatusOK, p.signIn(uma.acct, auth.MethodPasskey, firefoxOnMac))
	want = []string{"laptop script | read, create | all blogs | made 18 Dec | last used 2 hours ago | ends 18 Mar 2027"}
	if got := tokenItems(t, doc); !slices.Equal(got, want) {
		t.Errorf("the list once used: %q, want %q", got, want)
	}
	if strings.Contains(p.logs.String(), shown) {
		t.Error("the log holds the token")
	}
}

// TestTokenPagesNeedFreshSignIn: ten minutes after the sign-in, the form's
// page and both forms send the browser to confirm it is its user, and
// back to the page it was on; nothing is made or revoked. The list needs
// no step-up.
func TestTokenPagesNeedFreshSignIn(t *testing.T) {
	t.Parallel()

	clock := newTestClock(time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC))
	p := newPisati(t, options{clock: clock.now})
	uma := p.writer("uma", account.RoleUser)
	id, _ := p.makeToken(uma, "phone")
	clock.set(clock.now().Add(auth.StepUpWindow + time.Second))

	p.page("/account/tokens", http.StatusOK, uma.cookie)
	wantRedirect(t, p.do(request{target: "/account/tokens/new", cookies: []*http.Cookie{uma.cookie}}),
		"/account/confirm?next=%2Faccount%2Ftokens%2Fnew", "the form's page")
	wantRedirect(t, p.postFromPage("/account/tokens/new", "/account/tokens",
		tokenFields("laptop", "all", "90", []string{"read"}), uma.cookie),
		"/account/confirm?next=%2Faccount%2Ftokens%2Fnew", "the form")
	wantRedirect(t, p.postFromPage("/account/tokens", "/account/tokens/"+id+"/revoke", url.Values{}, uma.cookie),
		"/account/confirm?next=%2Faccount%2Ftokens", "the revoke form")
	if n := p.count(`SELECT count(*) FROM api_tokens WHERE ended_at IS NULL`); n != 1 {
		t.Errorf("%d live tokens, want the one made before", n)
	}
}

// TestTokenFormRefusals: each field refused is the form again, saying why
// beside it, the form keeping what was typed, and no token made; an
// account with as many tokens as it may have is told so above the form;
// a life the form does not offer is 400.
func TestTokenFormRefusals(t *testing.T) {
	t.Parallel()
	l := msg.English

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	other := p.writer("ola", account.RoleUser)
	mine := uma.blog.PublicID.String()
	for _, tc := range []struct {
		name    string
		form    url.Values
		errorID string
		problem string
	}{
		{"no scope", tokenFields("laptop", "all", "30", nil), "token-scopes-error", msg.TokenNoScope(l)},
		{"only, none ticked", tokenFields("laptop", "only", "365", []string{"read"}), "token-blogs-error", msg.TokenNoBlog(l)},
		{
			"another's blog", tokenFields("laptop", "only", "90", []string{"delete"}, mine, other.blog.PublicID.String()),
			"token-blogs-error", msg.TokenNoBlog(l),
		},
		{"no blog ID", tokenFields("laptop", "only", "90", []string{"read"}, "x"), "token-blogs-error", msg.TokenNoBlog(l)},
		{"no name", tokenFields(" ", "all", "90", []string{"update"}), "token-name-error", msg.TokenBadName(l, 60)},
		{"a long name", tokenFields(strings.Repeat("n", 61), "all", "90", []string{"read"}), "token-name-error", msg.TokenBadName(l, 60)},
	} {
		w := p.postFromPage("/account/tokens/new", "/account/tokens", tc.form, uma.cookie)
		if w.Code != http.StatusOK {
			t.Errorf("%s = %d, want 200", tc.name, w.Code)
			continue
		}
		doc := parse(t, w)
		if got := trimmedText(one(t, byAttr(doc, "p", "id", tc.errorID), tc.name+": problems")); got != tc.problem {
			t.Errorf("%s: says %q, want %q", tc.name, got, tc.problem)
		}
		wantTokenForm(t, doc, tc.form, tc.name)
	}
	if n := p.count(`SELECT count(*) FROM api_tokens`); n != 0 {
		t.Errorf("%d tokens made by refused forms", n)
	}
	if w := p.postFromPage("/account/tokens/new", "/account/tokens", tokenFields("x", "all", "7", []string{"read"}),
		uma.cookie); w.Code != http.StatusBadRequest {
		t.Errorf("a life of 7 days = %d, want 400", w.Code)
	}

	for i := range apitoken.MaxLive {
		p.makeToken(uma, "token "+strconv.Itoa(i))
	}
	form := tokenFields("one more", "only", "30", []string{"read", "update"}, mine)
	w := p.postFromPage("/account/tokens/new", "/account/tokens", form, uma.cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("the 26th token = %d, want 200", w.Code)
	}
	doc := parse(t, w)
	if got := trimmedText(one(t, byAttr(doc, "p", "role", "alert"), "problems")); got != msg.TokenTooMany(l, 25) {
		t.Errorf("the 26th token: says %q, want %q", got, msg.TokenTooMany(l, 25))
	}
	wantTokenForm(t, doc, form, "the 26th token")
}

// wantTokenForm fails the test unless doc's form holds what form posted.
func wantTokenForm(t *testing.T, doc *html.Node, form url.Values, when string) {
	t.Helper()
	if got := valueOfAttr(one(t, byAttr(doc, "input", "id", "token-name"), when+": name fields"), "value"); got != form.Get("token-name") {
		t.Errorf("%s: the name field holds %q, want %q", when, got, form.Get("token-name"))
	}
	for _, field := range []string{"scopes", "reach", "life", "blogs"} {
		var ticked []string
		for _, in := range byAttr(doc, "input", "name", field) {
			if _, on := attr(in, "checked"); on {
				ticked = append(ticked, valueOfAttr(in, "value"))
			}
		}
		want := form[field]
		if field == "blogs" {
			want = slices.DeleteFunc(slices.Clone(want), func(id string) bool {
				return len(byAttr(doc, "input", "value", id)) == 0
			})
		}
		if !slices.Equal(ticked, want) {
			t.Errorf("%s: %s ticked %q, want %q", when, field, ticked, want)
		}
	}
}

// TestRevokeFromTheList: the list's Revoke button ends its token and comes
// back to the list, which shows the token ended, under the live ones even
// when it is newer, with no button; a token of another account is 404.
func TestRevokeFromTheList(t *testing.T) {
	t.Parallel()

	clock := newTestClock(time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC))
	p := newPisati(t, options{clock: clock.now})
	uma := p.writer("uma", account.RoleUser)
	ola := p.writer("ola", account.RoleUser)
	p.makeToken(uma, "laptop")
	theirs, _ := p.makeToken(ola, "theirs")
	clock.set(clock.now().Add(time.Minute))
	id, secret := p.makeToken(uma, "phone")
	clock.set(clock.now().Add(time.Minute))

	_, doc := p.page("/account/tokens", http.StatusOK, uma.cookie)
	form := one(t, byAttr(doc, "form", "action", "/account/tokens/"+id+"/revoke"), "revoke forms")
	if valueOfAttr(one(t, all(form, "button"), "buttons"), "aria-describedby") != "token-"+id {
		t.Error("the Revoke button is not described by its token's name")
	}
	wantRedirect(t, p.postFromPage("/account/tokens", "/account/tokens/"+id+"/revoke", url.Values{}, uma.cookie),
		"/account/tokens", "the revoke")
	if _, err := p.tokens.Caller(t.Context(), secret.Reveal()); err == nil {
		t.Error("the revoked token still works")
	}
	if w := p.postFromPage("/account/tokens", "/account/tokens/"+theirs+"/revoke", url.Values{}, uma.cookie); w.Code != http.StatusNotFound {
		t.Errorf("revoking another account's token = %d, want 404", w.Code)
	}

	_, doc = p.page("/account/tokens", http.StatusOK, uma.cookie)
	want := []string{
		"laptop | read | all blogs | made 18 Dec | never used | ends 17 Jan 2027",
		"phone | read | all blogs | made 18 Dec | never used | revoked 18 Dec",
	}
	if got := tokenItems(t, doc); !slices.Equal(got, want) {
		t.Errorf("the list: %q, want %q", got, want)
	}
	if forms := byAttr(doc, "form", "action", "/account/tokens/"+id+"/revoke"); len(forms) != 0 {
		t.Error("the revoked token is offered to revoke again")
	}
}

// TestTokensOffKeepsRevoke: with the site's API and writing apps off, the
// list says so in place of the link to the form, and still revokes; the
// form's page and the form show that list, and make nothing. With apps on,
// a token can be made again.
func TestTokensOffKeepsRevoke(t *testing.T) {
	t.Parallel()
	l := msg.English

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	id, _ := p.makeToken(uma, "phone")
	p.exec(`UPDATE site_settings SET api = 0`)

	for what, w := range map[string]*httptest.ResponseRecorder{
		"the list":        p.do(request{target: "/account/tokens", cookies: []*http.Cookie{uma.cookie}}),
		"the form's page": p.do(request{target: "/account/tokens/new", cookies: []*http.Cookie{uma.cookie}}),
		"the form": p.postFromPage("/account/tokens/new", "/account/tokens",
			tokenFields("laptop", "all", "90", []string{"read"}), uma.cookie),
	} {
		if w.Code != http.StatusOK {
			t.Errorf("%s = %d, want 200", what, w.Code)
			continue
		}
		doc := parse(t, w)
		if !strings.Contains(text(doc), msg.TokensOff(l)) {
			t.Errorf("%s does not say that no token can be made", what)
		}
		if len(byAttr(doc, "a", "href", "/account/tokens/new")) != 0 || len(byAttr(doc, "form", "action", "/account/tokens")) != 0 {
			t.Errorf("%s offers to make a token", what)
		}
		one(t, byAttr(doc, "form", "action", "/account/tokens/"+id+"/revoke"), what+": revoke forms")
	}
	if n := p.count(`SELECT count(*) FROM api_tokens`); n != 1 {
		t.Errorf("%d tokens, want the one made before", n)
	}
	wantRedirect(t, p.postFromPage("/account/tokens", "/account/tokens/"+id+"/revoke", url.Values{}, uma.cookie),
		"/account/tokens", "the revoke with tokens off")
	if n := p.count(`SELECT count(*) FROM api_tokens WHERE ended_why = 'revoked'`); n != 1 {
		t.Errorf("%d tokens revoked, want the one", n)
	}

	// A token of one blog works with writing apps alone.
	p.exec(`UPDATE site_settings SET apps = 1`)
	p.makeToken(uma, "pen")
}

// TestTokenPagesWithoutJavaScript: the token pages load no script of
// their own, only the site's that every page loads, as the account's
// other pages of plain forms do, and none in their bodies: each form
// works as a plain post.
func TestTokenPagesWithoutJavaScript(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	p.makeToken(uma, "phone")
	scripts := func(doc *html.Node) []string {
		var srcs []string
		for _, s := range all(doc, "script") {
			srcs = append(srcs, valueOfAttr(s, "src"))
		}
		return srcs
	}
	// The export page is an account page of plain forms alone.
	_, plain := p.page("/account/export", http.StatusOK, uma.cookie)
	sitewide := scripts(plain)
	for what, w := range map[string]*httptest.ResponseRecorder{
		"the list":        p.do(request{target: "/account/tokens", cookies: []*http.Cookie{uma.cookie}}),
		"the form's page": p.do(request{target: "/account/tokens/new", cookies: []*http.Cookie{uma.cookie}}),
		"the shown token": p.postFromPage("/account/tokens/new", "/account/tokens",
			tokenFields("laptop", "all", "90", []string{"read"}), uma.cookie),
		"a refused form": p.postFromPage("/account/tokens/new", "/account/tokens",
			tokenFields("laptop", "all", "90", nil), uma.cookie),
	} {
		if w.Code != http.StatusOK {
			t.Errorf("%s = %d, want 200", what, w.Code)
			continue
		}
		doc := parse(t, w)
		if got := scripts(doc); !slices.Equal(got, sitewide) {
			t.Errorf("%s loads the scripts %q, want the plain pages' own, %q", what, got, sitewide)
		}
		if n := len(all(one(t, all(doc, "body"), "bodies"), "script")); n != 0 {
			t.Errorf("%s has %d scripts in its body", what, n)
		}
		for _, f := range all(doc, "form") {
			if valueOfAttr(f, "method") != "post" {
				t.Errorf("%s has a form to %q that is no post", what, valueOfAttr(f, "action"))
			}
		}
	}
}

// TestTokenFormSentAgain: the form sent again, as a reload of the page
// that shows the new token sends it, makes no second token: the list
// says so, without the token. A form without its key is refused.
func TestTokenFormSentAgain(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	_, doc := p.page("/account/tokens/new", http.StatusOK, uma.cookie)
	form := tokenFields("laptop", "all", "90", []string{"read"})
	form.Set("key", valueOfAttr(one(t, byAttr(doc, "input", "name", "key"), "key fields"), "value"))
	w := p.postFromPage("/account/tokens/new", "/account/tokens", form, uma.cookie)
	shown := valueOfAttr(one(t, byAttr(parse(t, w), "input", "id", "new-token"), "token fields"), "value")

	w = p.postFromPage("/account/tokens/new", "/account/tokens", form, uma.cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("the form sent again = %d, want 200", w.Code)
	}
	doc = parse(t, w)
	if got := text(one(t, byAttr(doc, "p", "role", "status"), "notes")); got != msg.TokenMadeAlready(msg.English) {
		t.Errorf("the page says %q, want %q", got, msg.TokenMadeAlready(msg.English))
	}
	if len(byAttr(doc, "input", "id", "new-token")) != 0 || strings.Contains(w.Body.String(), shown) {
		t.Error("the form sent again shows a token")
	}

	form.Del("key")
	if w := p.postFromPage("/account/tokens/new", "/account/tokens", form, uma.cookie); w.Code != http.StatusBadRequest {
		t.Errorf("a form with no key = %d, want 400", w.Code)
	}
	if n := p.count(`SELECT count(*) FROM api_tokens`); n != 1 {
		t.Errorf("the forms made %d tokens, want 1", n)
	}
}

// TestSecurityLogShowsTokenEvents: a token made and revoked on the token
// pages, then used, is three entries of the account's security log; the
// use after it ended names no browser and no one, as it was most likely
// not the account's own.
func TestSecurityLogShowsTokenEvents(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	clock := newTestClock(at)
	p := newPisati(t, options{clock: clock.now})
	uma := p.writer("uma", account.RoleUser)
	clock.set(at.Add(time.Minute))
	w := p.postFromPage("/account/tokens/new", "/account/tokens",
		tokenFields("laptop", "all", "90", []string{"read"}), uma.cookie)
	shown := valueOfAttr(one(t, byAttr(parse(t, w), "input", "id", "new-token"), "token fields"), "value")
	clock.set(at.Add(2 * time.Minute))
	_, doc := p.page("/account/tokens", http.StatusOK, uma.cookie)
	revoke := valueOfAttr(one(t, all(one(t, byAttr(doc, "ul", "class", "tokens"), "lists"), "form"), "forms"), "action")
	wantRedirect(t, p.postFromPage("/account/tokens", revoke, url.Values{}, uma.cookie), "/account/tokens", "the revoke")
	clock.set(at.Add(3 * time.Minute))
	if _, err := p.tokens.Caller(t.Context(), shown); err == nil {
		t.Fatal("the revoked token works")
	}

	_, doc = p.page("/account", http.StatusOK, uma.cookie)
	want := []string{
		`The token "laptop" was used after it ended | 18 December 2026, 09:03 UTC`,
		`Revoked the token "laptop" | 18 December 2026, 09:02 UTC | Firefox on macOS | by you`,
		`Made the token "laptop" | 18 December 2026, 09:01 UTC | Firefox on macOS | by you`,
	}
	if got := logLines(t, doc); len(got) < len(want) || !slices.Equal(got[:len(want)], want) {
		t.Errorf("the log:\n%q\nwant it to start, the newest first:\n%q", got, want)
	}
}

func TestTokenFormHasDraft(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	_, doc := p.page("/account/tokens/new", http.StatusOK, uma.cookie)
	box := one(t, byAttr(doc, "input", "id", "token-scope-draft"), "draft boxes")
	hint := one(t, byAttr(doc, "p", "id", "token-scope-draft-hint"), "draft hints")
	if valueOfAttr(box, "type") != "checkbox" || valueOfAttr(box, "value") != "draft" ||
		valueOfAttr(box, "name") != "scopes" || trimmedText(hint) != "make new posts and pages as drafts only" {
		t.Error("wrong draft checkbox or hint")
	}
	w := p.postFromPage("/account/tokens/new", "/account/tokens",
		tokenFields("notes", "all", "90", []string{"draft"}), uma.cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("make draft token: %d", w.Code)
	}
	list, err := p.tokens.List(t.Context(), p.session(uma.cookie))
	if err != nil || len(list.Tokens) != 1 || !slices.Equal(list.Tokens[0].Scopes.List(), []apitoken.Scope{apitoken.ScopeDraft}) {
		t.Fatalf("want one token with draft alone: %v", err)
	}
}
