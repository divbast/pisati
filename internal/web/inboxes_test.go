// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/activitypub"
	"github.com/pisati-platform/pisati/internal/activitypub/httpsig"
	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	sitecfg "github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/fedtest"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// activityIDs numbers the activities the tests send, so that no two
// share an id.
var activityIDs atomic.Int64

// follow returns a's Follow of the actor of the blog b, as JSON.
func follow(t testing.TB, a *fedtest.Account, b account.PublicID) []byte {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"@context": "https://www.w3.org/ns/activitystreams",
		"id":       a.ID() + "/activities/" + strconv.FormatInt(activityIDs.Add(1), 10),
		"type":     "Follow", "actor": a.ID(), "object": origin + actorPath(b),
	})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// inboxPost is a post to an inbox, as a server sends one.
type inboxPost struct {
	target string
	body   []byte
	// signer signs the post, when not nil, as from; or forged, when its
	// Private is not nil.
	signer *fedtest.Account
	forged httpsig.Key
	// header holds headers beyond a server's, as request.header does.
	header map[string]string
	remote string
}

// postTo sends ip as a server does: with an ActivityPub Content-Type, and
// neither Sec-Fetch-Site nor Origin.
func (p *pisati) postTo(ip inboxPost) *httptest.ResponseRecorder {
	p.t.Helper()
	h := map[string]string{"Sec-Fetch-Site": "", "Origin": ""}
	switch {
	case ip.signer != nil:
		h = signedBy(p.t, ip.signer, http.MethodPost, ip.target, ip.body)
	case ip.forged.Private != nil:
		h = signedByKey(p.t, ip.forged, http.MethodPost, ip.target, ip.body)
	}
	h["Sec-Fetch-Site"], h["Origin"] = "", ""
	h["Content-Type"] = activitypub.ContentType
	maps.Copy(h, ip.header)
	return p.do(request{method: http.MethodPost, target: ip.target, body: string(ip.body), header: h, remote: ip.remote})
}

// TestInboxStatuses: each inbox, the site's and a blog's, answers a post
// by what the inbox makes of it, each with no body: 202 accepted; 415 a
// type that is not ActivityPub's; 400 a body that is not a document;
// 403 a blocked server; 401 a post with no signature, or one that fails;
// 503 with Retry-After a key that cannot be fetched now; 413 a body past
// 256 KiB, before any of it is read; a post from a browser on another
// site, refused; and, while federation is off, the 404 page.
func TestInboxStatuses(t *testing.T) {
	t.Parallel()

	w := newFedWorld(t, options{})
	blog := w.ann.blog.PublicID
	bob := w.verse.Account(remoteHost, "bob")
	bob.DocumentStatus(http.StatusServiceUnavailable)
	// alice's key id, with bob's key: a signature that fails. One account
	// fewer to make keeps the test fast, as a key takes a while to make.
	forged := httpsig.Key{ID: w.alice.KeyID(), Private: bob.Key().Private}
	big := append(follow(t, w.alice, blog), strings.Repeat(" ", 256<<10)...)
	for _, target := range []string{"/inbox", actorPath(blog) + "/inbox"} {
		for _, tc := range []struct {
			what   string
			post   inboxPost
			status int
		}{
			{"a follow", inboxPost{body: follow(t, w.alice, blog), signer: w.alice}, http.StatusAccepted},
			{"an HTML body", inboxPost{
				body: []byte("<p>hello</p>"), signer: w.alice, header: map[string]string{"Content-Type": "text/html"},
			}, http.StatusUnsupportedMediaType},
			{"a body that is not JSON", inboxPost{body: []byte("this is not JSON"), signer: w.alice}, http.StatusBadRequest},
			{"a blocked server's follow", inboxPost{body: follow(t, w.eve(), blog), signer: w.eve()}, http.StatusForbidden},
			{"an unsigned follow", inboxPost{body: follow(t, w.alice, blog)}, http.StatusUnauthorized},
			{
				"alice's follow with a signature that fails",
				inboxPost{body: follow(t, w.alice, blog), forged: forged},
				http.StatusUnauthorized,
			},
			{"a key that cannot be fetched", inboxPost{body: follow(t, bob, blog), signer: bob}, http.StatusServiceUnavailable},
			{"257 KiB", inboxPost{body: big, signer: w.alice}, http.StatusRequestEntityTooLarge},
		} {
			tc.post.target = target
			r := w.postTo(tc.post)
			if r.Code != tc.status {
				t.Errorf("%s to %s = %d, want %d; body:\n%s", tc.what, target, r.Code, tc.status, r.Body)
			}
			if tc.status != http.StatusRequestEntityTooLarge && r.Body.Len() != 0 {
				t.Errorf("%s to %s: body %q, want none", tc.what, target, r.Body)
			}
			retry := r.Header().Get("Retry-After")
			if s, err := strconv.Atoi(retry); tc.status == http.StatusServiceUnavailable && (err != nil || s <= 0) {
				t.Errorf("%s to %s: Retry-After %q, want whole seconds", tc.what, target, retry)
			}
		}
		for what, h := range map[string]map[string]string{
			"cross-site":      {"Sec-Fetch-Site": "cross-site"},
			"another origin":  {"Origin": "https://elsewhere.example"},
			"another, signed": {"Sec-Fetch-Site": "cross-site", "Origin": "https://elsewhere.example"},
		} {
			r := w.postTo(inboxPost{target: target, body: follow(t, w.alice, blog), signer: w.alice, header: h})
			if r.Code != http.StatusForbidden || !strings.HasPrefix(r.Header().Get("Content-Type"), "text/html") {
				t.Errorf("a post from %s to %s = %d %q, want it refused", what, target, r.Code, r.Header().Get("Content-Type"))
			}
		}
	}
	w.federate(sitecfg.Off)
	for _, target := range []string{"/inbox", actorPath(blog) + "/inbox"} {
		wantPage404(t, "a follow to "+target+", federation off",
			w.postTo(inboxPost{target: target, body: follow(t, w.alice, blog), signer: w.alice}))
	}
}

// TestHiddenAnswersAsMissing: a blog that is unlisted, private, behind a
// password, whose writer is off, or on a members-only site gets the same
// answer at every one of its federation addresses, signed or not, as the
// same addresses on a site that never had it, members-only alike.
func TestHiddenAnswersAsMissing(t *testing.T) {
	t.Parallel()

	visibility := func(v string) func(*fedWorld) {
		return func(w *fedWorld) {
			w.setBlog(w.ann, "Ann", func(f *app.SettingsForm) {
				f.Visibility = v
				f.Password = phraseFor(w.ann)
			})
		}
	}
	membersOnly := func(w *fedWorld) { w.exec(`UPDATE site_settings SET members_only = ?`, int64(sitecfg.On)) }
	for name, tc := range map[string]struct {
		hide func(*fedWorld)
		// site is whether the site hides it, so that the site that never
		// had it hides as well.
		site bool
	}{
		"unlisted": {hide: visibility("unlisted")}, "private": {hide: visibility("private")},
		"password": {hide: visibility("password")},
		"disabled writer": {hide: func(w *fedWorld) {
			w.exec(`UPDATE users SET state = 'disabled' WHERE id = ?`, int64(w.ann.acct.ID))
		}},
		"members-only": {hide: membersOnly, site: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			hidden := newFedWorld(t, options{})
			tc.hide(hidden)
			empty := newEmptyFedWorld(t, options{})
			if tc.site {
				tc.hide(empty)
			}
			wantAnswersAsMissing(t, hidden, empty)
		})
	}
}

// TestSuspendedFediverseNotFound: a suspended blog gets the same answer
// at every one of its federation addresses, its actor, collections and
// posts' objects, signed or not, and to a follow, as the same addresses
// on a site that never had it.
func TestSuspendedFediverseNotFound(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	hidden := newFedWorld(t, options{})
	hidden.exec(`UPDATE blogs SET standing = 'suspended' WHERE id = ?`, int64(hidden.ann.blog.ID))
	wantAnswersAsMissing(t, hidden, newEmptyFedWorld(t, options{}))
}

// wantAnswersAsMissing fails the test unless hidden's blog of ann
// answers at every federation address, signed or not, as the same
// addresses on empty, a site that never had it.
func wantAnswersAsMissing(t *testing.T, hidden, empty *fedWorld) {
	t.Helper()
	blog, post := hidden.ann.blog.PublicID, hidden.post
	for _, target := range []string{
		actorPath(blog), actorPath(blog) + "/outbox", actorPath(blog) + "/followers", actorPath(blog) + "/following",
		objectPath(blog, post),
	} {
		for _, accept := range []string{apAccept, htmlAccept} {
			for _, signed := range []bool{false, true} {
				ask := func(w *fedWorld) *httptest.ResponseRecorder {
					if signed {
						return w.get(target, accept, w.alice)
					}
					return w.get(target, accept, nil)
				}
				what := "GET " + target + " for " + accept + ", signed " + strconv.FormatBool(signed)
				sameAnswer(t, what, ask(hidden), ask(empty))
			}
		}
	}
	for _, resource := range []string{"acct:ann@" + host, origin + actorPath(blog), origin + "/ann/"} {
		ask := func(w *fedWorld) *httptest.ResponseRecorder {
			return w.do(request{target: "/.well-known/webfinger", rawQuery: "resource=" + resource})
		}
		sameAnswer(t, "WebFinger of "+resource, ask(hidden), ask(empty))
	}
	for _, target := range []string{"/inbox", actorPath(blog) + "/inbox"} {
		ask := func(w *fedWorld) *httptest.ResponseRecorder {
			return w.postTo(inboxPost{target: target, body: follow(t, w.alice, blog), signer: w.alice})
		}
		sameAnswer(t, "a follow posted to "+target, ask(hidden), ask(empty))
	}
}

// TestFederationLimitersRefuse: each of the federation's limiters
// refuses a client past it, 429 with Retry-After: the inboxes', by
// address and by the host that signed; the documents'; and WebFinger's
// and NodeInfo's, which share one.
func TestFederationLimitersRefuse(t *testing.T) {
	t.Parallel()

	one := func() *httpx.Limiter {
		l, err := httpx.NewLimiter(httpx.LimiterOptions{Rate: 0.001, Burst: 1, MaxEntries: 16, Idle: time.Hour}, time.Now)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	wantRefused := func(t *testing.T, what string, r *httptest.ResponseRecorder, refused bool) {
		t.Helper()
		if got := r.Code == http.StatusTooManyRequests; got != refused {
			t.Errorf("%s = %d, refused %v, want %v", what, r.Code, got, refused)
		}
		if s, err := strconv.Atoi(r.Header().Get("Retry-After")); refused && (err != nil || s <= 0) {
			t.Errorf("%s: Retry-After %q, want whole seconds", what, r.Header().Get("Retry-After"))
		}
	}
	const here, there, third = "192.0.2.1:1000", "198.51.100.1:1000", "203.0.113.1:1000"

	t.Run("by address", func(t *testing.T) {
		t.Parallel()

		lims := limiters(t, time.Now)
		lims.Inbox, lims.Documents, lims.WebFinger = one(), one(), one()
		w := newFedWorld(t, options{limiters: &lims})
		blog := w.ann.blog.PublicID
		get := func(target, remote string) *httptest.ResponseRecorder {
			return w.do(request{target: target, remote: remote, header: map[string]string{"Accept": apAccept}})
		}
		wantRefused(t, "the first document", get("/actor", here), false)
		wantRefused(t, "the second document", get(actorPath(blog), here), true)
		wantRefused(t, "another address's document", get(objectPath(blog, w.post), there), false)
		wantRefused(t, "the first NodeInfo", get("/.well-known/nodeinfo", here), false)
		wantRefused(t, "then NodeInfo", get("/nodeinfo/2.1", here), true)
		wantRefused(t, "then WebFinger", get("/.well-known/webfinger", here), true)
		wantRefused(t, "another address's WebFinger", get("/.well-known/webfinger", there), false)
		post := func(target, remote string) *httptest.ResponseRecorder {
			return w.postTo(inboxPost{target: target, body: follow(t, w.alice, blog), remote: remote})
		}
		wantRefused(t, "the first post", post("/inbox", here), false)
		wantRefused(t, "the second post", post(actorPath(blog)+"/inbox", here), true)
		wantRefused(t, "another address's post", post("/inbox", there), false)
	})
	t.Run("by signing host", func(t *testing.T) {
		t.Parallel()

		lims := limiters(t, time.Now)
		lims.InboxHost = one()
		w := newFedWorld(t, options{limiters: &lims})
		blog := w.ann.blog.PublicID
		carol := w.verse.Account(remoteHost, "carol")
		post := func(a *fedtest.Account, remote string) *httptest.ResponseRecorder {
			return w.postTo(inboxPost{target: "/inbox", body: follow(t, a, blog), signer: a, remote: remote})
		}
		// Posts whose signatures name alice's key but fail, from one
		// address, cost that address alone, never her server's bucket.
		forged := httpsig.Key{ID: w.alice.KeyID(), Private: carol.Key().Private}
		for i := range 3 {
			r := w.postTo(inboxPost{target: "/inbox", body: follow(t, w.alice, blog), forged: forged, remote: third})
			if r.Code != http.StatusUnauthorized {
				t.Errorf("forged post %d = %d, want 401", i+1, r.Code)
			}
		}
		wantRefused(t, "alice's post", post(w.alice, here), false)
		wantRefused(t, "carol's post, from her server, from another address", post(carol, there), true)
		wantRefused(t, "alice's next post", post(w.alice, here), true)
		wantRefused(t, "a post from another server", post(w.eve(), there), false)
		wantRefused(t, "an unsigned post", w.postTo(inboxPost{target: "/inbox", body: follow(t, carol, blog), remote: third}),
			false)
	})
}
