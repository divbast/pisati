// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/apitoken"
	sitecfg "github.com/divbast/pisati/internal/core/site"
	"github.com/divbast/pisati/internal/indieauth"
	"github.com/divbast/pisati/internal/testtier"
)

const (
	authorizeURL = "/_/indieauth/authorize"
	consentURL   = "/_/indieauth/consent"
	appState     = "a b&c=d%/#é"
)

type appClient struct{}

func (appClient) Do(context.Context, *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"client_id":"https://quill.example/","redirect_uris":["/back","http://quill.example/back"],"client_name":"Quill","client_uri":"https://other.example/"}`))}, nil
}

func authQuery() url.Values {
	return url.Values{"client_id": {"https://quill.example/"}, "redirect_uri": {"https://quill.example/back"}, "state": {appState}, "response_type": {"code"}, "code_challenge": {strings.Repeat("A", 43)}, "code_challenge_method": {"S256"}, "scope": {"create media profile"}}
}

func (p *pisati) switchApps(on sitecfg.Switch) {
	p.t.Helper()
	if _, err := p.settings.ChangeSite(p.t.Context(), sitecfg.ModeMulti, func(s *sitecfg.Settings) error { s.Apps = on; return nil }); err != nil {
		p.t.Fatal(err)
	}
}

func appSite(t *testing.T) (*pisati, blogWriter, *testClock) {
	t.Helper()
	clock := newTestClock(time.Now())
	p := newPisati(t, options{clock: clock.now})
	p.switchApps(sitecfg.On)
	return p, p.writer("notes", account.RoleUser), clock
}

func TestAuthorizeSignedOutKeepsTheRequest(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	p, b, _ := appSite(t)
	target := authorizeURL + "?" + authQuery().Encode()
	w := p.do(request{target: target})
	wantRedirect(t, w, "/login?next="+url.QueryEscape(target), "signed out")
	_, doc := p.page("/login?next="+url.QueryEscape(target), 200)
	next := valueOfAttr(one(t, byAttr(one(t, byAttr(doc, "form", "action", "/login"), "login"), "input", "name", "next"), "login return"), "value")
	_, doc = p.page(next, 200, b.cookie)
	one(t, byAttr(doc, "form", "action", consentURL), "consent")
}

func (p *pisati) consentForm(t *testing.T, b blogWriter, q url.Values) url.Values {
	t.Helper()
	_, doc := p.page(authorizeURL+"?"+q.Encode(), 200, b.cookie)
	f := url.Values{"decision": {"allow"}, "scope": {"create"}, "life": {"30"}}
	for _, name := range []string{"request", "handle", "blog"} {
		f.Set(name, valueOfAttr(one(t, byAttr(doc, "input", "name", name), name), "value"))
	}
	if f.Get("request") != q.Encode() || f.Get("blog") != b.blog.PublicID.String() {
		t.Fatal("wrong request or blog")
	}
	return f
}

func TestAuthorizeStaleGoesToConfirm(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	p, b, c := appSite(t)
	q := authQuery()
	f := p.consentForm(t, b, q)
	c.set(p.clock().Add(11 * time.Minute))
	target := authorizeURL + "?" + q.Encode()
	want := "/account/confirm?next=" + url.QueryEscape(target)
	wantRedirect(t, p.do(request{target: target, cookies: []*http.Cookie{b.cookie}}), want, "stale GET")
	wantRedirect(t, p.postFromPage(authorizeURL, consentURL, f, b.cookie), want, "stale POST")
}

func TestAuthorizeOffIsMissing(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	p := newPisati(t, options{})
	w := p.do(request{target: authorizeURL})
	missing := p.do(request{target: "/.missing"})
	if w.Code != 404 || w.Body.String() != missing.Body.String() {
		t.Error("off differs from missing")
	}
}

func TestBadAddressesShowThePage(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	p, b, _ := appSite(t)
	q := authQuery()
	q.Set("redirect_uri", "https://elsewhere.example/")
	remote := authQuery()
	remote.Set("redirect_uri", "http://quill.example/back")
	good := authQuery().Encode()
	// A parser that silently drops the malformed second address must
	// never be able to redirect even a protocol error.
	bad := good + "&response_type=code"

	for _, raw := range []string{remote.Encode(), remote.Encode() + "&response_type=code", "client_id=x", good + "&redirect_uri=x", good + "&client_id=x", bad + "&redirect_uri=%zz", bad + "&client_id=x;y", q.Encode(), good + "&long=" + strings.Repeat("a", 8192)} {
		w := p.do(request{target: authorizeURL, rawQuery: raw, cookies: []*http.Cookie{b.cookie}})
		if w.Code != 400 || w.Header().Get("Location") != "" || !strings.Contains(text(parse(t, w)), "This app can't be approved") || strings.Contains(w.Body.String(), "<script") {
			t.Errorf("bad query of length %d: status %d", len(raw), w.Code)
		}
	}
}

func consentCallback(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	if w.Code != http.StatusOK || w.Header().Get("Location") != "" || w.Header().Get("Referrer-Policy") != "no-referrer" || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
		t.Fatal("consent did not return a private navigation page")
	}
	doc := parse(t, w)
	refresh := one(t, byAttr(doc, "meta", "http-equiv", "refresh"), "refresh")
	to, ok := strings.CutPrefix(valueOfAttr(refresh, "content"), "0;url=")
	if !ok || len(all(doc, "script")) != 0 || !strings.Contains(w.Body.String(), "&amp;") {
		t.Fatal("invalid refresh or unexpected script")
	}
	link := one(t, byAttr(doc, "a", "href", to), "callback link")
	if text(link) != "Continue" {
		t.Fatal("missing fallback")
	}
	return to
}

func TestStateComesBackUnchanged(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	p, b, _ := appSite(t)
	for _, decision := range []string{"allow", "refuse", "error"} {
		q := authQuery()
		f := p.consentForm(t, b, q)
		f.Set("decision", decision)
		f.Set("request", "redirect_uri=https://other.example/")
		w := p.postFromPage(authorizeURL, consentURL, f, b.cookie)
		if decision == "error" {
			if w.Code != 400 || w.Header().Get("Location") != "" {
				t.Error("unknown decision accepted")
			}
			q.Del("response_type")
			w = p.do(request{target: authorizeURL + "?" + q.Encode(), cookies: []*http.Cookie{b.cookie}})
		}
		to := w.Header().Get("Location")
		if decision != "error" {
			to = consentCallback(t, w)
		} else if w.Code != http.StatusSeeOther {
			t.Fatal("authorization error did not redirect")
		}
		u, err := url.Parse(to)
		if err != nil || u.Scheme != "https" || u.Host != "quill.example" || u.Path != "/back" || u.Query().Get("iss") != origin || u.Query().Get("state") != appState || w.Header().Get("Referrer-Policy") != "no-referrer" || u.Query().Has("code") != (decision == "allow") {
			t.Errorf("wrong response for %s (%d)", decision, w.Code)
		}
		if decision != "error" {
			again := p.postFromPage(authorizeURL, consentURL, f, b.cookie)
			if again.Code != 400 || !strings.Contains(text(parse(t, again)), "This request has ended.") {
				t.Error("replay")
			}
		}
	}
}

func TestConsentPage(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	p, b, _ := appSite(t)
	q := authQuery()
	_, doc := p.page(authorizeURL+"?"+q.Encode(), 200, b.cookie)
	for _, line := range []string{`"Quill" wants to use your blog "notes"`, "After this, it will return you to quill.example/back", "Approve it only if you trust quill.example.", "It also asked for these, which this site doesn't give: media."} {
		if !strings.Contains(text(doc), line) {
			t.Errorf("missing %s", line)
		}
	}
	for _, tag := range []string{"p", "button"} {
		identity := one(t, byAttr(doc, tag, "class", "identity-only"), "sign-in only")
		if _, hidden := attr(identity, "hidden"); !hidden {
			t.Errorf("identity %s visible without CSS", tag)
		}
	}
	scope := one(t, byAttr(doc, "input", "name", "scope"), "known scopes")
	if _, checked := attr(scope, "checked"); !checked || valueOfAttr(scope, "value") != "create" {
		t.Fatal("scope")
	}
	p.allowBlogs("2")
	other := p.makeBlog(b, "words")
	q.Set("me", origin+"/words/")
	q.Set("client_id", "http://localhost/")
	q.Set("redirect_uri", "http://127.0.0.1:8080/back")
	q.Set("scope", "profile")
	_, doc = p.page(authorizeURL+"?"+q.Encode(), 200, b.cookie)
	for _, line := range []string{"The app at localhost wants to use one of your blogs", "This app runs on your own computer.", "This app doesn't publish its name", "It also learns the blog's title and address.", "Let it know this is my blog"} {
		if !strings.Contains(text(doc), line) {
			t.Errorf("missing %s", line)
		}
	}
	hint := one(t, byAttr(doc, "input", "value", other.PublicID.String()), "hint")
	if _, checked := attr(hint, "checked"); !checked {
		t.Error("hint not chosen")
	}
}

func TestConsentNeedsAPost(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	p, b, _ := appSite(t)
	if w := p.do(request{target: consentURL}); w.Code != 405 {
		t.Errorf("GET %d", w.Code)
	}
	w := p.do(request{method: "POST", target: consentURL, header: map[string]string{"Origin": "https://other.example", "Sec-Fetch-Site": ""}, cookies: []*http.Cookie{b.cookie}})
	if w.Code != 403 {
		t.Errorf("foreign origin %d", w.Code)
	}
}

func TestConsentPageWithoutJavaScript(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	p, b, _ := appSite(t)
	w, doc := p.page(authorizeURL+"?"+authQuery().Encode(), 200, b.cookie)
	wantCache(t, w, noStore, "consent")
	if w.Header().Get("Cross-Origin-Embedder-Policy") != "require-corp" || len(all(doc, "script")) != 0 {
		t.Fatal("isolation or script")
	}
	for _, tag := range []string{"a", "form", "link", "img"} {
		for _, n := range all(doc, tag) {
			for _, key := range []string{"src", "href", "action"} {
				if strings.Contains(valueOfAttr(n, key), "//") {
					t.Error("foreign resource")
				}
			}
		}
	}
}

func TestSecurityLogShowsAppEvents(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	p, b, _ := appSite(t)
	f := p.consentForm(t, b, authQuery())
	f.Del("scope")
	p.postFromPage(authorizeURL, consentURL, f, b.cookie)
	_, doc := p.page("/account", 200, b.cookie)
	if !strings.Contains(text(doc), `Let the app "Quill (quill.example)" know that you own a blog`) {
		t.Error("missing sign-in event")
	}
}

func TestConsentLimit(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	p, b, _ := appSite(t)
	f := p.consentForm(t, b, authQuery())
	for range apitoken.MaxLive {
		p.makeToken(b, "script")
	}
	w := p.postFromPage(authorizeURL, consentURL, f, b.cookie)
	if w.Code != 200 || !strings.Contains(text(parse(t, w)), "Revoke one before approving this app.") {
		t.Fatalf("limit: %d", w.Code)
	}
	h := valueOfAttr(one(t, byAttr(parse(t, w), "input", "name", "handle"), "fresh handle"), "value")
	if h == f.Get("handle") {
		t.Fatal("consumed handle")
	}
}

func TestTokenListShowsApps(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	p, b, _ := appSite(t)
	for _, client := range []string{"https://quill.example/", "http://localhost/"} {
		var raw [32]byte
		rand.Read(raw[:])
		verifier := base64.RawURLEncoding.EncodeToString(raw[:])
		digest := sha256.Sum256([]byte(verifier))
		q := authQuery()
		q.Set("client_id", client)
		if client == "http://localhost/" {
			q.Set("redirect_uri", "http://127.0.0.1:8080/back")
		}
		q.Set("code_challenge", base64.RawURLEncoding.EncodeToString(digest[:]))
		f := p.consentForm(t, b, q)
		w := p.postFromPage(authorizeURL, consentURL, f, b.cookie)
		u, err := url.Parse(consentCallback(t, w))
		if err != nil {
			t.Fatal("approval failed")
		}
		_, err = p.deps.Apps.Redeem(t.Context(), indieauth.CodeRequest{
			Code: u.Query().Get("code"), ClientID: client, RedirectURI: q.Get("redirect_uri"), Verifier: verifier,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	p.makeToken(b, "personal")
	for _, on := range []sitecfg.Switch{sitecfg.On, sitecfg.Off} {
		p.switchApps(on)
		_, doc := p.page("/account/tokens", http.StatusOK, b.cookie)
		rows := tokenItems(t, doc)
		if len(rows) != 3 {
			t.Fatalf("got %d token rows", len(rows))
		}
		for _, label := range []string{"Quill (quill.example), an app", "localhost, an app", "personal"} {
			found := false
			for _, row := range rows {
				if !strings.HasPrefix(row, label+" | ") {
					continue
				}
				found = true
				off := strings.Contains(row, "Writing apps are turned off on this site, so this app's token doesn't work now.")
				if off != (on == sitecfg.Off && label != "personal") {
					t.Errorf("wrong availability for %s", label)
				}
			}
			if !found {
				t.Errorf("missing %s", label)
			}
		}
		if len(all(one(t, byAttr(doc, "ul", "class", "tokens"), "token list"), "form")) != 3 {
			t.Error("missing revoke form")
		}
	}
}
