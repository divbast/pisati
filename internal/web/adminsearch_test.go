// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/logtest"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// TestSearchNeverInAddress: the search form posts; its results come in the
// answer to the post, kept by no cache, with no link, form or redirect
// that holds the words, and a query string sent to the page is not a
// search; the access log's line holds no search text.
func TestSearchNeverInAddress(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	h := httpx.Chain(p.h, httpx.RequestID(), httpx.Recover(p.log, httpx.PathMask{}), httpx.AccessLog(p.log, time.Now, httpx.PathMask{}))
	olive := p.signIn(p.account("olive", account.RoleOwner), auth.MethodPasskey, firefoxOnMac)
	wanda := p.writer("wanda", account.RoleUser)
	p.setBlog(wanda, "Zygomorphic notes", nil)
	id := p.publish(wanda, "flowers", app.Edit{Date: post.NoDate{}, Title: "Flowers", Text: "A quixotic flower."})
	p.indexed(id)

	w, doc := p.page("/admin/search", http.StatusOK, olive)
	wantCache(t, w, noStore, "the search page")
	form := one(t, byAttr(doc, "form", "action", "/admin/search"), "the search form")
	if m, _ := attr(form, "method"); m != "post" {
		t.Errorf("the search form's method is %q, want post", m)
	}
	// Words in the query string are not a search.
	_, doc = p.page("/admin/search?q=zygomorphic&kind=blogs", http.StatusOK, olive)
	if strings.Contains(text(doc), "wanda") || strings.Contains(text(doc), "Nothing matches.") {
		t.Errorf("a query string was searched:\n%s", text(doc))
	}

	for _, c := range []struct{ kind, q, want string }{
		{"blogs", "zygomorphic", "wanda"}, {"posts", "quixotic", "Flowers"}, {"accounts", "anda", "wanda"},
	} {
		w := p.adminPost("/admin/search", "/admin/search", url.Values{"kind": {c.kind}, "q": {c.q}}, olive)
		if w.Code != http.StatusOK {
			t.Fatalf("searching %s = %d, want 200", c.kind, w.Code)
		}
		wantCache(t, w, noStore, "results of "+c.kind)
		if loc := w.Header().Get("Location"); loc != "" {
			t.Errorf("%s: redirected to %q", c.kind, loc)
		}
		doc := parse(t, w)
		if !strings.Contains(text(doc), c.want) {
			t.Errorf("%s: the results do not show %q:\n%s", c.kind, c.want, text(doc))
		}
		for _, tag := range []string{"a", "form"} {
			for _, e := range all(doc, tag) {
				for _, key := range []string{"href", "action"} {
					if v, _ := attr(e, key); strings.ContainsAny(v, "?=") || (c.kind != "accounts" && strings.Contains(strings.ToLower(v), c.q)) {
						t.Errorf("%s: a %s holds a query or the search text: %q", c.kind, tag, v)
					}
				}
			}
		}
	}

	// Blank text is no search: the form alone, with no answer to it.
	w = p.adminPost("/admin/search", "/admin/search", url.Values{"kind": {"blogs"}, "q": {"  "}}, olive)
	if w.Code != http.StatusOK || strings.Contains(text(parse(t, w)), "Nothing matches.") {
		t.Errorf("blank text = %d, want the form alone", w.Code)
	}

	// A site that sends no mail has no address to find: a whole address
	// finds nothing, and is no error.
	w = p.adminPost("/admin/search", "/admin/search", url.Values{"kind": {"accounts"}, "q": {"wanda@example.test"}}, olive)
	if !strings.Contains(text(parse(t, w)), "Nothing matches.") {
		t.Errorf("an address on a site with no mail = %d, want nothing found", w.Code)
	}

	send := func(method, target, body string) {
		r := httptest.NewRequestWithContext(t.Context(), method, target, strings.NewReader(body))
		r.Host = host
		r.AddCookie(olive)
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		h.ServeHTTP(httptest.NewRecorder(), r)
	}
	send(http.MethodPost, "/admin/search", url.Values{"kind": {"posts"}, "q": {"quixotic"}}.Encode())
	send(http.MethodGet, "/admin/search?q=quixotic", "")
	if !strings.Contains(p.logs.String(), "/admin/search") {
		t.Fatal("the access log recorded no search, so this test proves nothing")
	}
	if v, found, err := logtest.NameIn(p.logs.String(), "quixotic"); err != nil || found {
		t.Errorf("a record holds the search text: %q, %v", v, err)
	}
}

// TestSearchSaysWhenCut: a search of accounts that finds as many as it
// shows says that only those are shown; one that finds fewer does not.
func TestSearchSaysWhenCut(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()

	p := newPisati(t, options{})
	olive := p.signIn(p.account("olive", account.RoleOwner), auth.MethodPasskey, firefoxOnMac)
	const cut = "Only the first 50 are shown. Type more of the name to narrow the search."
	says := func() bool {
		t.Helper()
		w := p.adminPost("/admin/search", "/admin/search", url.Values{"kind": {"accounts"}, "q": {"zeb"}}, olive)
		if w.Code != http.StatusOK {
			t.Fatalf("a search of accounts = %d, want 200", w.Code)
		}
		return strings.Contains(text(parse(t, w)), cut)
	}
	for i := range app.AccountsFound - 1 {
		p.account(fmt.Sprintf("zeb%02d", i), account.RoleUser)
	}
	if says() {
		t.Errorf("%d accounts found say they were cut", app.AccountsFound-1)
	}
	p.account("zebra", account.RoleUser)
	if !says() {
		t.Errorf("%d accounts found do not say they were cut", app.AccountsFound)
	}
}
