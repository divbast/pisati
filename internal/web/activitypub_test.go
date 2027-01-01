// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/activitypub/httpsig"
	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/federation"
	"github.com/pisati-platform/pisati/internal/core/post"
	sitecfg "github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/fedtest"
	"github.com/pisati-platform/pisati/internal/web"
)

const (
	// apAccept is the Accept of a server that asks for a document.
	apAccept = "application/activity+json"
	// htmlAccept is a browser's Accept.
	htmlAccept = "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"
	// documentVary is the Vary of every answer at an ActivityPub address.
	documentVary = "Accept, Signature, Signature-Input"
	// remoteHost is the server the tests' remote accounts are on, and
	// blockedHost one the site blocks.
	remoteHost, blockedHost = "social.example", "blocked.example"
)

// fedWorld is a site with federation on, reaching a fake fediverse of
// remoteHost and blockedHost, with a writer, ann, whose public blog has
// one post.
type fedWorld struct {
	*pisati
	verse *fedtest.Fediverse
	ann   blogWriter
	post  account.PublicID
	// alice is an account on remoteHost, and blocked one on blockedHost,
	// which eve makes when a test first asks: a key takes a while to make.
	alice, blocked *fedtest.Account
}

// newFedWorld returns a fedWorld whose site o describes beyond it.
func newFedWorld(t *testing.T, o options) *fedWorld {
	t.Helper()
	w := newEmptyFedWorld(t, o)
	w.ann = w.writer("ann", account.RoleUser)
	w.setBlog(w.ann, "Ann", nil)
	w.post = w.publish(w.ann, "hello", app.Edit{Date: post.NoDate{}, Title: "Hello", Text: "Hello, world."})
	return w
}

// newEmptyFedWorld returns a fedWorld with no writer, and no blog: its
// ann and post are the zero ones.
func newEmptyFedWorld(t *testing.T, o options) *fedWorld {
	t.Helper()
	verse := fedKeys.New(t, remoteHost, blockedHost)
	o.verse = verse
	p := newPisati(t, o)
	w := &fedWorld{pisati: p, verse: verse, alice: verse.Account(remoteHost, "alice")}
	w.federate(sitecfg.On)
	d, err := federation.ParseDomain(blockedHost)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.fed.Block(t.Context(), app.ByOperator{}, d); err != nil {
		t.Fatalf("Block: %v", err)
	}
	return w
}

// eve returns the world's account on blockedHost, which the site blocks.
func (w *fedWorld) eve() *fedtest.Account {
	if w.blocked == nil {
		w.blocked = w.verse.Account(blockedHost, "eve")
	}
	return w.blocked
}

// federate turns federation on or off.
func (p *pisati) federate(s sitecfg.Switch) {
	p.t.Helper()
	if _, err := p.fed.Change(p.t.Context(), func(set *federation.Settings) error {
		set.Federation = s
		return nil
	}); err != nil {
		p.t.Fatalf("turn federation %v: %v", s, err)
	}
}

// actorPath is the path of the actor of the blog b, and the paths of its
// collections and its first post's object follow from it.
func actorPath(b account.PublicID) string { return "/users/" + b.String() }

// objectPath is the path of the object of post in the blog b.
func objectPath(b, post account.PublicID) string {
	return actorPath(b) + "/posts/" + post.String() + "/1"
}

// signedBy returns the headers of a request for target, with method and
// body, signed by a: the Date and Signature the signature needs, and the
// Digest a body does.
func signedBy(t testing.TB, a *fedtest.Account, method, target string, body []byte) map[string]string {
	t.Helper()
	return signedByKey(t, a.Key(), method, target, body)
}

// signedByKey is signedBy, with the key k.
func signedByKey(t testing.TB, k httpsig.Key, method, target string, body []byte) map[string]string {
	t.Helper()
	r, err := http.NewRequestWithContext(t.Context(), method, origin+target, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if err := httpsig.SignCavage(r, body, k, time.Now()); err != nil {
		t.Fatalf("SignCavage: %v", err)
	}
	h := map[string]string{}
	for k := range r.Header {
		h[k] = r.Header.Get(k)
	}
	return h
}

// get asks for target with Accept accept, signed by a when it is not nil.
func (w *fedWorld) get(target, accept string, a *fedtest.Account) *httptest.ResponseRecorder {
	w.t.Helper()
	h := map[string]string{}
	if a != nil {
		h = signedBy(w.t, a, http.MethodGet, target, nil)
	}
	h["Accept"] = accept
	return w.do(request{target: target, header: h})
}

// wantDocumentAnswer fails the test unless r is status with Content-Type
// application/activity+json, kept by no cache, and Vary documentVary.
func wantDocumentAnswer(t *testing.T, what string, r *httptest.ResponseRecorder, status int) {
	t.Helper()
	if r.Code != status {
		t.Errorf("%s = %d, want %d; body:\n%s", what, r.Code, status, r.Body)
	}
	if ct := r.Header().Get("Content-Type"); ct != apAccept {
		t.Errorf("%s: Content-Type %q, want %q", what, ct, apAccept)
	}
	if cc := r.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("%s: Cache-Control %q, want no-store", what, cc)
	}
	if v := r.Header().Get("Vary"); v != documentVary {
		t.Errorf("%s: Vary %q, want %q", what, v, documentVary)
	}
}

// wantNoDocument fails the test unless r is a 404 with the empty JSON
// object that serves no document.
func wantNoDocument(t *testing.T, what string, r *httptest.ResponseRecorder) {
	t.Helper()
	wantDocumentAnswer(t, what, r, http.StatusNotFound)
	if r.Body.String() != "{}" {
		t.Errorf("%s: body %q, want {}", what, r.Body)
	}
}

// wantPage404 fails the test unless r is the site's 404 page.
func wantPage404(t *testing.T, what string, r *httptest.ResponseRecorder) {
	t.Helper()
	if r.Code != http.StatusNotFound || !strings.HasPrefix(r.Header().Get("Content-Type"), "text/html") {
		t.Errorf("%s = %d %q, want the 404 page", what, r.Code, r.Header().Get("Content-Type"))
	}
}

// wantMissingRoute fails the test unless r is the answer to a route that
// is not there: the 404 page, kept as any page, and nothing of the
// federation's routes' own headers.
func wantMissingRoute(t *testing.T, what string, r *httptest.ResponseRecorder) {
	t.Helper()
	wantPage404(t, what, r)
	wantCache(t, r, publicPage, what)
	if v := strings.Join(r.Header().Values("Vary"), ", "); strings.Contains(v, "Signature") {
		t.Errorf("%s: Vary %q, want no signature in it", what, v)
	}
	if got := r.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("%s: Access-Control-Allow-Origin %q, want none", what, got)
	}
}

// docID returns the id a document r carries.
func docID(t *testing.T, r *httptest.ResponseRecorder) string {
	t.Helper()
	var doc struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &doc); err != nil {
		t.Fatalf("the body is not a document: %v\n%s", err, r.Body)
	}
	return doc.ID
}

// TestFederationRoute: the requests the federation's routes take, by
// method and escaped path, and no other, are the federation's: a GET or
// HEAD of a document, WebFinger or NodeInfo, and a POST to an inbox; and
// a POST to an inbox alone is a server's post.
func TestFederationRoute(t *testing.T) {
	t.Parallel()

	id := newPublicID(t).String()
	for _, tc := range []struct {
		path         string
		fed, isInbox bool
	}{
		{"/actor", true, false},
		{"/inbox", true, true},
		{"/users/" + id, true, false},
		{"/users/" + id + "/inbox", true, true},
		{"/users/" + id + "/outbox", true, false},
		{"/users/" + id + "/followers", true, false},
		{"/users/" + id + "/following", true, false},
		{"/users/" + id + "/posts/" + id + "/1", true, false},
		{"/users/anything", true, false},
		{"/.well-known/webfinger", true, false},
		{"/.well-known/nodeinfo", true, false},
		{"/nodeinfo/2.1", true, false},
		{"/", false, false},
		{"/users", false, false},
		{"/users/", false, false},
		{"/users//inbox", false, false},
		{"/users/" + id + "/", false, false},
		{"/users/" + id + "/inbox/", false, false},
		{"/users/" + id + "/likes", false, false},
		{"/users/" + id + "/posts/" + id, false, false},
		{"/users/" + id + "/posts/" + id + "/1/x", false, false},
		{"/inbox/", false, false},
		{"/actor/x", false, false},
		{"/.well-known/host-meta", false, false},
		{"/nodeinfo/2.0", false, false},
		{"/ann/inbox", false, false},
		{"/login", false, false},
		{"/users/a%2Finbox", true, false},
		{"/users/" + id + "/posts/a%2Fb/1", true, false},
	} {
		for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodHead, http.MethodPut, http.MethodDelete} {
			r := httptest.NewRequestWithContext(t.Context(), method, tc.path, nil)
			got, want := web.FederationRoute(r), false
			switch method {
			case http.MethodPost:
				want = tc.isInbox
			case http.MethodGet, http.MethodHead:
				want = tc.fed && !tc.isInbox
			}
			if got != want {
				t.Errorf("FederationRoute(%s %s) = %v, want %v", method, tc.path, got, want)
			}
			if got, want := web.ServerPost(r), tc.isInbox && method == http.MethodPost; got != want {
				t.Errorf("ServerPost(%s %s) = %v, want %v", method, tc.path, got, want)
			}
		}
	}
}

// TestSiteActorIsUnsigned: the site's actor is served to anyone who asks
// for a document, signed or not, and any cache may keep it; a browser
// gets the 404 page, and so does everyone while federation is off.
func TestSiteActorIsUnsigned(t *testing.T) {
	t.Parallel()

	w := newFedWorld(t, options{})
	for _, signer := range []*fedtest.Account{nil, w.alice} {
		r := w.get("/actor", apAccept, signer)
		if r.Code != http.StatusOK || docID(t, r) != origin+"/actor" {
			t.Errorf("the site's actor, signed by %v = %d %s, want it", signer != nil, r.Code, r.Body)
		}
		if ct := r.Header().Get("Content-Type"); ct != apAccept {
			t.Errorf("the site's actor: Content-Type %q", ct)
		}
		wantCache(t, r, publicPage, "the site's actor")
		if v := strings.Join(r.Header().Values("Vary"), ", "); !strings.Contains(v, documentVary) {
			t.Errorf("the site's actor: Vary %q, want %q in it", v, documentVary)
		}
	}
	wantPage404(t, "the site's actor to a browser", w.get("/actor", htmlAccept, nil))
	w.federate(sitecfg.Off)
	wantMissingRoute(t, "the site's actor, federation off", w.get("/actor", apAccept, nil))
}

// TestDocumentsNeedASignature: a blog's actor, collections and objects
// are served only to a request signed by a server the site admits, by
// the path alone, kept by no cache: unsigned, the same 404 as a blog
// that is not there; a signature that fails, 401; a blocked server, 403.
func TestDocumentsNeedASignature(t *testing.T) {
	t.Parallel()

	w := newFedWorld(t, options{})
	blog := w.ann.blog.PublicID
	actor := actorPath(blog)
	for _, target := range []string{
		actor, actor + "/outbox", actor + "/followers", actor + "/following", objectPath(blog, w.post),
	} {
		wantNoDocument(t, "unsigned "+target, w.get(target, apAccept, nil))
		got := w.get(target, apAccept, w.alice)
		wantDocumentAnswer(t, "signed "+target, got, http.StatusOK)
		if id := docID(t, got); id != origin+target {
			t.Errorf("signed %s: the id is %q", target, id)
		}
		// A query changes nothing that is served.
		h := signedBy(t, w.alice, http.MethodGet, target+"?page=2&x=y", nil)
		h["Accept"] = apAccept
		withQuery := w.do(request{target: target + "?page=2&x=y", header: h})
		if withQuery.Code != got.Code || withQuery.Body.String() != got.Body.String() {
			t.Errorf("%s with a query = %d, want the answer without it\n%s\n---\n%s", target, withQuery.Code, withQuery.Body,
				got.Body)
		}
		wantDocumentAnswer(t, "a blocked server's "+target, w.get(target, apAccept, w.eve()), http.StatusForbidden)
		forged := signedBy(t, w.alice, http.MethodGet, actor+"/elsewhere", nil)
		forged["Accept"] = apAccept
		wantDocumentAnswer(t, "a signature of another path, "+target, w.do(request{target: target, header: forged}),
			http.StatusUnauthorized)
	}
}

// TestUnfetchableKeyIs503: a request for a document signed by a key that
// cannot be fetched now is 503, with Retry-After, kept by no cache. It is
// a test apart from TestDocumentsNeedASignature, as each account's key
// takes a while to make.
func TestUnfetchableKeyIs503(t *testing.T) {
	t.Parallel()

	w := newFedWorld(t, options{})
	bob := w.verse.Account(remoteHost, "bob")
	bob.DocumentStatus(http.StatusServiceUnavailable)
	r := w.get(actorPath(w.ann.blog.PublicID), apAccept, bob)
	wantDocumentAnswer(t, "a key that cannot be fetched", r, http.StatusServiceUnavailable)
	if s, err := strconv.Atoi(r.Header().Get("Retry-After")); err != nil || s <= 0 {
		t.Errorf("a key that cannot be fetched: Retry-After %q, want whole seconds", r.Header().Get("Retry-After"))
	}
}

// TestBrowsersAreSentToThePage: a browser at a blog's actor, or at a
// post's object, is sent to its page; at a collection, or at a blog or
// post not served, it gets the 404 page, as a missing one does.
func TestBrowsersAreSentToThePage(t *testing.T) {
	t.Parallel()

	w := newFedWorld(t, options{})
	blog := w.ann.blog.PublicID
	for target, page := range map[string]string{
		actorPath(blog):                   origin + "/ann/",
		objectPath(blog, w.post):          origin + "/ann/hello",
		actorPath(blog) + "?x=1":          origin + "/ann/",
		objectPath(blog, w.post) + "?x=1": origin + "/ann/hello",
	} {
		for _, accept := range []string{htmlAccept, "", "application/json"} {
			r := w.get(target, accept, nil)
			if r.Code != http.StatusSeeOther || r.Header().Get("Location") != page {
				t.Errorf("GET %s, Accept %q = %d to %q, want 303 to %s", target, accept, r.Code, r.Header().Get("Location"), page)
			}
			if v := r.Header().Get("Vary"); v != documentVary {
				t.Errorf("GET %s: Vary %q, want %q", target, v, documentVary)
			}
		}
	}
	missing := newPublicID(t)
	for _, target := range []string{
		actorPath(blog) + "/outbox", actorPath(blog) + "/followers", actorPath(blog) + "/following",
		actorPath(missing), objectPath(blog, missing), objectPath(missing, w.post), actorPath(blog) + "/posts/" + w.post.String() + "/01",
	} {
		wantPage404(t, "a browser at "+target, w.get(target, htmlAccept, nil))
	}
	w.setBlog(w.ann, "Ann", func(f *app.SettingsForm) { f.Visibility = "unlisted" })
	wantPage404(t, "a browser at an unlisted blog's actor", w.get(actorPath(blog), htmlAccept, nil))
	wantPage404(t, "a browser at an unlisted blog's object", w.get(objectPath(blog, w.post), htmlAccept, nil))
}

// TestDepartedIs410: every address of an actor that departed answers 410
// with no body, signed or not, to a browser or a server, while federation
// is on.
func TestDepartedIs410(t *testing.T) {
	t.Parallel()

	w := newFedWorld(t, options{})
	gone := newPublicID(t)
	w.exec(`INSERT INTO local_actors (public_id, made_at, departed_at) VALUES (?, 1, 2)`, gone.String())
	want410 := func(what string, r *httptest.ResponseRecorder) {
		t.Helper()
		if r.Code != http.StatusGone || r.Body.Len() != 0 {
			t.Errorf("%s = %d %q, want 410 with no body", what, r.Code, r.Body)
		}
		if cc := r.Header().Get("Cache-Control"); cc != "no-store" {
			t.Errorf("%s: Cache-Control %q, want no-store", what, cc)
		}
		if v := r.Header().Get("Vary"); v != documentVary {
			t.Errorf("%s: Vary %q, want %q", what, v, documentVary)
		}
	}
	for _, target := range []string{
		actorPath(gone), actorPath(gone) + "/outbox", actorPath(gone) + "/followers", actorPath(gone) + "/following",
		objectPath(gone, w.post),
	} {
		for _, accept := range []string{apAccept, htmlAccept} {
			for _, signer := range []*fedtest.Account{nil, w.alice} {
				want410("GET "+target+", Accept "+accept+", signed "+strconv.FormatBool(signer != nil),
					w.get(target, accept, signer))
			}
		}
	}
	for _, signer := range []*fedtest.Account{nil, w.alice} {
		want410("a follow posted to the departed actor's inbox, signed "+strconv.FormatBool(signer != nil),
			w.postTo(inboxPost{target: actorPath(gone) + "/inbox", body: follow(t, w.alice, gone), signer: signer}))
	}
	w.federate(sitecfg.Off)
	wantMissingRoute(t, "a departed actor, federation off", w.get(actorPath(gone), apAccept, nil))
}

// TestNoSharedCacheKeepsSignedAnswers: every answer at a blog's
// ActivityPub address, served or refused, signed or not, says that no
// cache may keep it, and that it varies by Accept and by the signature.
func TestNoSharedCacheKeepsSignedAnswers(t *testing.T) {
	t.Parallel()

	w := newFedWorld(t, options{})
	actor := actorPath(w.ann.blog.PublicID)
	missing := actorPath(newPublicID(t))
	for what, r := range map[string]*httptest.ResponseRecorder{
		"served":           w.get(actor, apAccept, w.alice),
		"unsigned":         w.get(actor, apAccept, nil),
		"missing, signed":  w.get(missing, apAccept, w.alice),
		"a blocked server": w.get(actor, apAccept, w.eve()),
	} {
		if cc := r.Header().Get("Cache-Control"); cc != "no-store" {
			t.Errorf("%s: Cache-Control %q, want no-store", what, cc)
		}
		if v := r.Header().Get("Vary"); v != documentVary {
			t.Errorf("%s: Vary %q, want %q", what, v, documentVary)
		}
	}
	if cc := w.get(actor, htmlAccept, nil).Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("the redirect to the page: Cache-Control %q, want no-store", cc)
	}
}

// TestWebFingerAndNodeInfoHeaders: WebFinger and NodeInfo are readable
// by any origin and kept by any cache, NodeInfo for longer than a page;
// a lookup of nothing is 400, and of no one 404, each with no body;
// while federation is off, each is the 404 page.
func TestWebFingerAndNodeInfoHeaders(t *testing.T) {
	t.Parallel()

	w := newFedWorld(t, options{})
	finger := "/.well-known/webfinger"
	for _, tc := range []struct {
		what, target, query string
		status              int
		contentType, cc     string
	}{
		{"a blog's handle", finger, "resource=acct:ann@" + host, http.StatusOK, "application/jrd+json", publicPage},
		{
			"a blog's actor", finger, "resource=" + origin + actorPath(w.ann.blog.PublicID), http.StatusOK, "application/jrd+json",
			publicPage,
		},
		{"no one", finger, "resource=acct:nobody@" + host, http.StatusNotFound, "", publicPage},
		{"no resource", finger, "", http.StatusBadRequest, "", ""},
		{"two resources", finger, "resource=acct:ann@" + host + "&resource=acct:ann@" + host, http.StatusBadRequest, "", ""},
		{"a resource that is no address", finger, "resource=ann", http.StatusBadRequest, "", ""},
		{"NodeInfo's link", "/.well-known/nodeinfo", "", http.StatusOK, "application/json", publicPage},
		{
			"NodeInfo", "/nodeinfo/2.1", "", http.StatusOK,
			`application/json; profile="http://nodeinfo.diaspora.software/ns/schema/2.1#"`, "public, max-age=1800",
		},
	} {
		r := w.do(request{target: tc.target, rawQuery: tc.query})
		if r.Code != tc.status {
			t.Errorf("%s = %d, want %d; body:\n%s", tc.what, r.Code, tc.status, r.Body)
		}
		if got := r.Header().Get("Access-Control-Allow-Origin"); got != "*" {
			t.Errorf("%s: Access-Control-Allow-Origin %q, want *", tc.what, got)
		}
		if tc.contentType != "" && r.Header().Get("Content-Type") != tc.contentType {
			t.Errorf("%s: Content-Type %q, want %q", tc.what, r.Header().Get("Content-Type"), tc.contentType)
		}
		if tc.contentType == "" && r.Body.Len() != 0 {
			t.Errorf("%s: body %q, want none", tc.what, r.Body)
		}
		if tc.cc != "" {
			wantCache(t, r, tc.cc, tc.what)
		}
	}
	w.federate(sitecfg.Off)
	for _, target := range []string{finger, "/.well-known/nodeinfo", "/nodeinfo/2.1"} {
		wantMissingRoute(t, target+", federation off", w.do(request{target: target, rawQuery: "resource=acct:ann@" + host}))
	}
}
