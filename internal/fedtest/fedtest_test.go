// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package fedtest_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pisati-platform/pisati/internal/activitypub"
	"github.com/pisati-platform/pisati/internal/activitypub/httpsig"
	"github.com/pisati-platform/pisati/internal/activitypub/webfinger"
	"github.com/pisati-platform/pisati/internal/fedtest"
	"github.com/pisati-platform/pisati/internal/outbound"
)

// client returns an outbound client that reaches f, its idle connections
// closed when the test ends.
func client(t *testing.T, f *fedtest.Fediverse) *outbound.Client {
	t.Helper()
	c, err := outbound.New(f.Options(outbound.DefaultOptions()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.CloseIdleConnections)
	return c
}

// get sends GET url through c, and returns the status and the body.
func get(t *testing.T, c *outbound.Client, url string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.Do(t.Context(), req)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	return resp.StatusCode, readClose(t, resp)
}

// readClose reads resp's body and closes it.
func readClose(t *testing.T, resp *http.Response) []byte {
	t.Helper()
	body, err := io.ReadAll(resp.Body)
	if err := errors.Join(err, resp.Body.Close()); err != nil {
		t.Fatal(err)
	}
	return body
}

// actorAt fetches and decodes the actor at url through c.
func actorAt(t *testing.T, c *outbound.Client, url string) *activitypub.Actor {
	t.Helper()
	status, body := get(t, c, url)
	if status != http.StatusOK {
		t.Fatalf("GET %s: %d, want 200", url, status)
	}
	doc, err := activitypub.Decode(body, activitypub.DefaultLimits())
	if err != nil {
		t.Fatalf("decode %s: %v", url, err)
	}
	a, ok := doc.(*activitypub.Actor)
	if !ok {
		t.Fatalf("%s is a %T, want an actor", url, doc)
	}
	return a
}

// handleOf parses s, failing the test if it is not a handle.
func handleOf(t *testing.T, s string) webfinger.Handle {
	t.Helper()
	h, err := webfinger.ParseHandle(s)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// follow returns a Follow of object by actor.
func follow(t *testing.T, actor, object string) activitypub.Activity {
	t.Helper()
	parse := func(s string) activitypub.IRI {
		i, err := activitypub.ParseIRI(s)
		if err != nil {
			t.Fatal(err)
		}
		return i
	}
	return activitypub.Activity{
		ID: parse(actor + "#follow-1"), Type: activitypub.Follow, Actor: parse(actor),
		Object: activitypub.Link{IRI: parse(object)},
	}
}

func TestAccountServesItsDocuments(t *testing.T) {
	t.Parallel()

	f := fedtest.New(t, "social.example")
	alice := f.Account("social.example", "alice")
	c := client(t, f)

	a := actorAt(t, c, alice.ID())
	if a.ID.String() != "https://social.example/users/alice" || a.ID.String() != alice.ID() {
		t.Errorf("the actor's id is %q, want %q", a.ID, alice.ID())
	}
	if a.PreferredUsername != "alice" || a.Inbox.String() != alice.Inbox() || a.SharedInbox.String() != alice.SharedInbox() {
		t.Errorf("the actor is %+v, want alice with her inboxes", a)
	}
	if a.PublicKey.ID.String() != alice.KeyID() || a.PublicKey.Owner != a.ID || alice.KeyID() != alice.ID()+"#main-key" {
		t.Errorf("the actor's key is %q owned by %q, want %q owned by the actor", a.PublicKey.ID, a.PublicKey.Owner, alice.KeyID())
	}
	pub, err := a.PublicKey.RSA(2048, 4096)
	if err != nil || !pub.Equal(alice.PublicKey()) {
		t.Errorf("the actor's key is %v (%v), want alice's own", pub, err)
	}

	h, err := webfinger.ParseHandle(alice.Handle())
	if err != nil {
		t.Fatal(err)
	}
	status, body := get(t, c, h.QueryURL())
	if status != http.StatusOK {
		t.Fatalf("WebFinger: %d, want 200", status)
	}
	jrd, err := webfinger.Decode(body)
	if err != nil {
		t.Fatal(err)
	}
	if self, ok := jrd.Self(); !ok || self != alice.ID() || jrd.Subject != "acct:alice@social.example" {
		t.Errorf("WebFinger names %q (%v) for %q, want %q", self, ok, jrd.Subject, alice.ID())
	}
	if tmpl, ok := jrd.FollowTemplate(); !ok || !strings.Contains(tmpl, "{uri}") {
		t.Errorf("WebFinger's follow template is %q (%v), want one with {uri}", tmpl, ok)
	}
	if status, _ := get(t, c, "https://social.example/.well-known/webfinger?resource=acct%3Anobody%40social.example"); status != http.StatusNotFound {
		t.Errorf("WebFinger of no account: %d, want 404", status)
	}
	if status, _ := get(t, c, "https://social.example/users/nobody"); status != http.StatusNotFound {
		t.Errorf("an actor that is not there: %d, want 404", status)
	}
}

func TestInboxChecksSignatures(t *testing.T) {
	t.Parallel()

	f := fedtest.New(t, "social.example", "other.example")
	alice := f.Account("social.example", "alice")
	bob := f.Account("other.example", "bob")

	for _, s := range []httpsig.Scheme{httpsig.Cavage, httpsig.RFC9421} {
		resp, err := alice.Send(t.Context(), bob.Inbox(), follow(t, alice.ID(), bob.ID()), s)
		if err != nil {
			t.Fatalf("send in scheme %d: %v", s, err)
		}
		readClose(t, resp)
		if resp.StatusCode != http.StatusAccepted {
			t.Errorf("scheme %d: %d, want 202", s, resp.StatusCode)
		}
	}
	got := bob.Requests()
	if len(got) != 2 {
		t.Fatalf("bob holds %d requests, want 2: %+v", len(got), got)
	}
	for i, s := range []httpsig.Scheme{httpsig.Cavage, httpsig.RFC9421} {
		r := got[i]
		if r.Method != http.MethodPost || r.URL != bob.Inbox() || r.Scheme != s || r.KeyID != alice.KeyID() || !r.Verified {
			t.Errorf("request %d is %+v, want a verified POST to bob's inbox in scheme %d by alice's key", i, r, s)
		}
		if !bytes.Contains(r.Body, []byte(`"Follow"`)) {
			t.Errorf("request %d's body is %s, want the Follow", i, r.Body)
		}
	}

	// An unsigned POST, and a key the fediverse does not know, are refused.
	c := client(t, f)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, bob.Inbox(), strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.Do(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	readClose(t, resp)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("an unsigned POST: %d, want 401", resp.StatusCode)
	}
	if got := bob.Requests(); len(got) != 3 || got[2].Verified || got[2].Scheme != 0 {
		t.Errorf("bob holds %+v, want the unsigned POST recorded as not verified", got)
	}

	// Fetch is a signed GET, which the fediverse verifies.
	resp, err = alice.Fetch(t.Context(), bob.ID())
	if err != nil {
		t.Fatal(err)
	}
	readClose(t, resp)
	got = bob.Requests()
	if last := got[len(got)-1]; resp.StatusCode != http.StatusOK || last.Method != http.MethodGet || last.Scheme != httpsig.Cavage || !last.Verified {
		t.Errorf("a signed GET: %d, recorded as %+v, want 200 and a verified draft-cavage GET", resp.StatusCode, last)
	}
}

func TestKnownKeysVerify(t *testing.T) {
	t.Parallel()

	f := fedtest.New(t, "social.example")
	alice := f.Account("social.example", "alice")
	c := client(t, f)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	// A key of a server outside the fediverse, such as Pisati's, verifies
	// once the test tells the fediverse of it, and not before.
	const keyID = "https://pisati.example/actor#main-key"
	signedGet := func() {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, alice.ID(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := httpsig.SignCavage(req, nil, httpsig.Key{ID: keyID, Private: key}, time.Now()); err != nil {
			t.Fatal(err)
		}
		resp, err := c.Do(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		readClose(t, resp)
	}
	signedGet()
	f.Know(keyID, &key.PublicKey)
	signedGet()
	r := alice.Requests()
	if len(r) != 2 || r[0].Verified || r[0].KeyID != keyID || !r[1].Verified || r[1].KeyID != keyID {
		t.Errorf("alice holds %+v, want an unverified GET, then a verified one", r)
	}
}

func TestMisbehaviours(t *testing.T) {
	t.Parallel()

	f := fedtest.New(t, "social.example", "other.example")
	m := misbehaving{f: f, c: client(t, f), bob: f.Account("other.example", "bob")}
	// The cases run at once, as each makes an account, and a key.

	t.Run("WrongID", m.misbehavesWrongID)
	t.Run("RedirectTo", m.misbehavesRedirectTo)
	t.Run("AuthorizedFetch", m.misbehavesAuthorizedFetch)
	t.Run("WebFingerRedirectTo", m.misbehavesWebFingerRedirectTo)
	t.Run("ListsKey", m.misbehavesListsKey)
	t.Run("KeyGone", m.misbehavesKeyGone)
	t.Run("DocumentStatus", m.misbehavesDocumentStatus)
	t.Run("InboxStatus", m.misbehavesInboxStatus)
	t.Run("InboxAt", m.misbehavesInboxAt)
	t.Run("KeyElsewhere", m.misbehavesKeyElsewhere)
	t.Run("NoKeyBackLink", m.misbehavesNoKeyBackLink)
	t.Run("ServeAs", m.misbehavesServeAs)
	t.Run("SelfLink", m.misbehavesSelfLink)
	t.Run("GoToSocialKey", m.misbehavesGoToSocialKey)
	t.Run("GoToSocialKey with WrongID and StubNames", m.misbehavesGoToSocialKeyWithWrongIDAndStubNames)
	t.Run("GoToSocialKey with NoKeyBackLink", m.misbehavesGoToSocialKeyWithNoKeyBackLink)
}

// misbehaving is what each case of TestMisbehaviours runs against: the
// fediverse, a client of it, and bob, an account of another server.
type misbehaving struct {
	f   *fedtest.Fediverse
	c   *outbound.Client
	bob *fedtest.Account
}

// misbehavesWrongID checks that WrongID serves the actor with another id on
// its own server, beside the key it lists.
func (m misbehaving) misbehavesWrongID(t *testing.T) {
	t.Parallel()
	a := m.f.Account("social.example", "wrongid")
	a.WrongID()
	if got := actorAt(t, m.c, a.ID()); got.ID.String() == a.ID() || !got.ID.SameOrigin(got.PublicKey.ID) {
		t.Errorf("the actor's id is %q, want another address on its server than %q", got.ID, a.ID())
	}
}

// misbehavesRedirectTo checks that RedirectTo sends a fetch of the actor on
// to bob's actor.
func (m misbehaving) misbehavesRedirectTo(t *testing.T) {
	t.Parallel()
	a := m.f.Account("social.example", "redirect")
	a.RedirectTo(m.bob.ID())
	if got := actorAt(t, m.c, a.ID()); got.ID.String() != m.bob.ID() {
		t.Errorf("the actor redirected to %q, want bob's", got.ID)
	}
}

// misbehavesAuthorizedFetch checks that AuthorizedFetch refuses an unsigned
// GET of the actor with 401, serves a signed one, and still answers an
// unsigned WebFinger query.
func (m misbehaving) misbehavesAuthorizedFetch(t *testing.T) {
	t.Parallel()
	a := m.f.Account("social.example", "authorized")
	a.AuthorizedFetch()
	if status, _ := get(t, m.c, a.ID()); status != http.StatusUnauthorized {
		t.Errorf("an unsigned GET of the actor: %d, want 401", status)
	}
	resp, err := m.bob.Fetch(t.Context(), a.ID())
	if err != nil {
		t.Fatal(err)
	}
	readClose(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("a signed GET of the actor: %d, want 200", resp.StatusCode)
	}
	if status, _ := get(t, m.c, handleOf(t, a.Handle()).QueryURL()); status != http.StatusOK {
		t.Errorf("an unsigned WebFinger query: %d, want 200", status)
	}
}

// misbehavesWebFingerRedirectTo checks that WebFingerRedirectTo sends the
// account's WebFinger query on to bob's, where the lookup ends.
func (m misbehaving) misbehavesWebFingerRedirectTo(t *testing.T) {
	t.Parallel()
	a := m.f.Account("social.example", "wfredirect")
	a.WebFingerRedirectTo(handleOf(t, m.bob.Handle()).QueryURL())
	status, body := get(t, m.c, handleOf(t, a.Handle()).QueryURL())
	jrd, err := webfinger.Decode(body)
	if err != nil || status != http.StatusOK {
		t.Fatalf("WebFinger: %d, %v", status, err)
	}
	if jrd.Subject != "acct:"+m.bob.Handle() {
		t.Errorf("the lookup ended at %q, want bob's", jrd.Subject)
	}
}

// misbehavesListsKey checks that ListsKey has the actor list bob's key ID
// as a key it owns.
func (m misbehaving) misbehavesListsKey(t *testing.T) {
	t.Parallel()
	a := m.f.Account("social.example", "listskey")
	a.ListsKey(m.bob.KeyID())
	if got := actorAt(t, m.c, a.ID()); got.PublicKey.ID.String() != m.bob.KeyID() || got.PublicKey.Owner.String() != a.ID() {
		t.Errorf("the actor lists the key %q owned by %q, want bob's key ID owned by itself", got.PublicKey.ID, got.PublicKey.Owner)
	}
}

// misbehavesKeyGone checks that KeyGone answers the key's address with 410.
func (m misbehaving) misbehavesKeyGone(t *testing.T) {
	t.Parallel()
	a := m.f.Account("social.example", "keygone")
	a.KeyGone()
	if status, _ := get(t, m.c, a.KeyID()); status != http.StatusGone {
		t.Errorf("the key's address: %d, want 410", status)
	}
}

// misbehavesDocumentStatus checks that DocumentStatus answers a fetch of
// the actor with the status set.
func (m misbehaving) misbehavesDocumentStatus(t *testing.T) {
	t.Parallel()
	a := m.f.Account("social.example", "status")
	a.DocumentStatus(http.StatusServiceUnavailable)
	if status, _ := get(t, m.c, a.ID()); status != http.StatusServiceUnavailable {
		t.Errorf("the actor: %d, want 503", status)
	}
}

// misbehavesInboxStatus checks that InboxStatus answers an activity sent to
// the inbox with the status set.
func (m misbehaving) misbehavesInboxStatus(t *testing.T) {
	t.Parallel()
	a := m.f.Account("social.example", "inbox")
	a.InboxStatus(http.StatusInternalServerError)
	resp, err := m.bob.Send(t.Context(), a.Inbox(), follow(t, m.bob.ID(), a.ID()), httpsig.Cavage)
	if err != nil {
		t.Fatal(err)
	}
	readClose(t, resp)
	if resp.StatusCode != http.StatusInternalServerError {
		t.Errorf("the inbox: %d, want 500", resp.StatusCode)
	}
}

// misbehavesInboxAt checks that InboxAt has the actor name the inbox
// address set.
func (m misbehaving) misbehavesInboxAt(t *testing.T) {
	t.Parallel()
	a := m.f.Account("social.example", "inboxat")
	a.InboxAt("https://127.0.0.1/inbox")
	if got := actorAt(t, m.c, a.ID()); got.Inbox.String() != "https://127.0.0.1/inbox" || got.Inbox.String() != a.Inbox() {
		t.Errorf("the actor's inbox is %q, want https://127.0.0.1/inbox", got.Inbox)
	}
}

// misbehavesKeyElsewhere checks that KeyElsewhere has the actor list a key
// on another server.
func (m misbehaving) misbehavesKeyElsewhere(t *testing.T) {
	t.Parallel()
	a := m.f.Account("social.example", "elsewhere")
	a.KeyElsewhere()
	if got := actorAt(t, m.c, a.ID()); got.PublicKey.ID.SameOrigin(got.ID) {
		t.Errorf("the actor's key is %q, want one on another server", got.PublicKey.ID)
	}
}

// misbehavesNoKeyBackLink checks that NoKeyBackLink has the actor list
// another key than its own, under its own id.
func (m misbehaving) misbehavesNoKeyBackLink(t *testing.T) {
	t.Parallel()
	a := m.f.Account("social.example", "nobacklink")
	a.NoKeyBackLink()
	if got := actorAt(t, m.c, a.ID()); got.PublicKey.ID.String() == a.KeyID() || got.ID.String() != a.ID() {
		t.Errorf("the actor lists the key %q, want another than %q", got.PublicKey.ID, a.KeyID())
	}
}

// misbehavesServeAs checks that ServeAs serves the actor with the media
// type set.
func (m misbehaving) misbehavesServeAs(t *testing.T) {
	t.Parallel()
	a := m.f.Account("social.example", "serveas")
	a.ServeAs("application/json")
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, a.ID(), nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := m.c.Do(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	readClose(t, resp)
	if got := resp.Header.Get("Content-Type"); got != "application/json" {
		t.Errorf("the actor's media type is %q, want application/json", got)
	}
}

// misbehavesSelfLink checks that SelfLink puts the address set in the
// WebFinger answer's self link.
func (m misbehaving) misbehavesSelfLink(t *testing.T) {
	t.Parallel()
	a := m.f.Account("social.example", "selflink")
	a.SelfLink("http://social.example/users/selflink")
	status, body := get(t, m.c, handleOf(t, a.Handle()).QueryURL())
	jrd, err := webfinger.Decode(body)
	if err != nil || status != http.StatusOK {
		t.Fatalf("WebFinger: %d, %v", status, err)
	}
	if self, ok := jrd.Self(); !ok || self != "http://social.example/users/selflink" {
		t.Errorf("the self link is %q (%v), want the one set", self, ok)
	}
}

// misbehavesGoToSocialKey checks that GoToSocialKey puts the key at the
// actor's /main-key, serves a stub there naming the actor and the key, and
// has the actor list it.
func (m misbehaving) misbehavesGoToSocialKey(t *testing.T) {
	t.Parallel()
	a := m.f.Account("social.example", "gts")
	a.GoToSocialKey()
	if a.KeyID() != a.ID()+"/main-key" {
		t.Fatalf("the key ID is %q, want the actor's /main-key", a.KeyID())
	}
	stub := actorAt(t, m.c, a.KeyID())
	if stub.ID.String() != a.ID() || stub.PublicKey.ID.String() != a.KeyID() || stub.Inbox.String() != "" {
		t.Errorf("the key's address serves %+v, want a stub naming the actor and the key", stub)
	}
	if got := actorAt(t, m.c, a.ID()); got.PublicKey.ID.String() != a.KeyID() {
		t.Errorf("the actor lists %q, want %q", got.PublicKey.ID, a.KeyID())
	}
}

// misbehavesGoToSocialKeyWithWrongIDAndStubNames checks that WrongID,
// beside GoToSocialKey, changes the actor's id and not the stub's, and that
// StubNames has the stub name bob's address with its own key.
func (m misbehaving) misbehavesGoToSocialKeyWithWrongIDAndStubNames(t *testing.T) {
	t.Parallel()
	a := m.f.Account("social.example", "gtswrong")
	a.GoToSocialKey()
	a.WrongID()
	if stub := actorAt(t, m.c, a.KeyID()); stub.ID.String() != a.ID() {
		t.Errorf("WrongID changed the stub's id to %q, want the actor's", stub.ID)
	}
	if got := actorAt(t, m.c, a.ID()); got.ID.String() == a.ID() {
		t.Errorf("WrongID left the actor's id %q", got.ID)
	}
	a.StubNames(m.bob.ID())
	if stub := actorAt(t, m.c, a.KeyID()); stub.ID.String() != m.bob.ID() || stub.PublicKey.ID.String() != a.KeyID() {
		t.Errorf("the stub names %q with the key %q, want bob's address and its own key", stub.ID, stub.PublicKey.ID)
	}
}

// misbehavesGoToSocialKeyWithNoKeyBackLink checks that NoKeyBackLink,
// beside GoToSocialKey, has the actor list another key while the stub still
// lists its own address.
func (m misbehaving) misbehavesGoToSocialKeyWithNoKeyBackLink(t *testing.T) {
	t.Parallel()
	a := m.f.Account("social.example", "gtsnoback")
	a.GoToSocialKey()
	a.NoKeyBackLink()
	if stub := actorAt(t, m.c, a.KeyID()); stub.PublicKey.ID.String() != a.KeyID() {
		t.Errorf("the stub lists %q, want its own address", stub.PublicKey.ID)
	}
	if got := actorAt(t, m.c, a.ID()); got.PublicKey.ID.String() == a.KeyID() {
		t.Errorf("the actor lists %q, want another key", got.PublicKey.ID)
	}
}

func TestSlowWaits(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		f := fedtest.New(t, "social.example")
		a := f.Account("social.example", "slow")
		a.Slow(3 * time.Second)
		c := client(t, f)
		start := time.Now()
		if status, _ := get(t, c, a.ID()); status != http.StatusOK {
			t.Errorf("the actor: %d, want 200", status)
		}
		if took := time.Since(start); took != 3*time.Second {
			t.Errorf("the answer took %v, want 3s", took)
		}
	})
}

// TestMostAtOnce: the fediverse counts the most requests it held at once,
// however long after they were served it is asked.
func TestMostAtOnce(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		f := fedtest.New(t, "social.example")
		if n := f.MostAtOnce(); n != 0 {
			t.Errorf("MostAtOnce before any request = %d, want 0", n)
		}
		a := f.Account("social.example", "slow")
		a.Slow(3 * time.Second)
		c := client(t, f)
		done := make(chan struct{})
		for range 3 {
			go func() {
				defer func() { done <- struct{}{} }()
				get(t, c, a.ID())
			}()
		}
		for range 3 {
			<-done
		}
		// One more, alone, held as long: the most stays 3.
		get(t, c, a.ID())
		if n := f.MostAtOnce(); n != 3 {
			t.Errorf("MostAtOnce = %d, want 3", n)
		}
		if n := len(f.Requests()); n != 4 {
			t.Errorf("%d requests, want 4", n)
		}
	})
}

func TestOptionsReachOnlyTheFediverse(t *testing.T) {
	t.Parallel()

	f := fedtest.New(t, "social.example", "other.example")
	o := f.Options(outbound.Options{})
	a1, err := o.Lookup(t.Context(), "social.example")
	if err != nil || len(a1) != 1 || !netip.MustParsePrefix("11.42.0.0/24").Contains(a1[0]) {
		t.Errorf("social.example looks up as %v (%v), want one address in 11.42.0.0/24", a1, err)
	}
	a2, err := o.Lookup(t.Context(), "other.example")
	if err != nil || len(a2) != 1 || a2[0] == a1[0] {
		t.Errorf("other.example looks up as %v (%v), want an address of its own", a2, err)
	}
	if _, err := o.Lookup(t.Context(), "missing.example"); err == nil {
		t.Errorf("a host outside the fediverse looked up")
	}
	if o.RootCAs == nil {
		t.Errorf("Options set no RootCAs")
	}
	for _, to := range []netip.AddrPort{netip.MustParseAddrPort("127.0.0.1:443"), netip.AddrPortFrom(a1[0], 80)} {
		if conn, err := o.Connect(t.Context(), "tcp", to); err == nil {
			if err := conn.Close(); err != nil {
				t.Error(err)
			}
			t.Errorf("Connect reached %v, which the fediverse does not serve", to)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := o.Connect(ctx, "tcp", netip.AddrPortFrom(a1[0], 443)); !errors.Is(err, context.Canceled) && !errors.Is(err, net.ErrClosed) {
		t.Errorf("Connect with a cancelled context: %v, want it cancelled", err)
	}
}

// TestKeysHeldByOneOpenFediverse: a Keys gives no key to two accounts of
// open Fediverses, and gives a closed Fediverse's keys to the accounts
// made after it closed.
func TestKeysHeldByOneOpenFediverse(t *testing.T) {
	t.Parallel()

	var k fedtest.Keys
	open := k.New(t, "open.example")
	held := []*rsa.PublicKey{open.Account("open.example", "one").PublicKey(), open.Account("open.example", "two").PublicKey()}
	var closed []*rsa.PublicKey
	t.Run("a fediverse that closes", func(t *testing.T) {
		f := k.New(t, "closed.example")
		closed = []*rsa.PublicKey{f.Account("closed.example", "one").PublicKey(), f.Account("closed.example", "two").PublicKey()}
	})
	later := k.New(t, "later.example")
	again := []*rsa.PublicKey{later.Account("later.example", "one").PublicKey(), later.Account("later.example", "two").PublicKey()}

	count := func(ks []*rsa.PublicKey, key *rsa.PublicKey) int {
		n := 0
		for _, other := range ks {
			if other.Equal(key) {
				n++
			}
		}
		return n
	}
	all := append(append(append([]*rsa.PublicKey{}, held...), closed...), again[0], again[1])
	for i, key := range append(append([]*rsa.PublicKey{}, held...), closed...) {
		if n := count(all[:4], key); n != 1 {
			t.Errorf("key %d of the first two fediverses is held by %d of their accounts, want 1", i, n)
		}
	}
	for i, key := range again {
		if count(held, key) != 0 {
			t.Errorf("key %d of the fediverse made later is one an open fediverse's account holds", i)
		}
		if count(closed, key) != 1 {
			t.Errorf("key %d of the fediverse made later is not one the closed fediverse gave back", i)
		}
	}
	if again[0].Equal(again[1]) {
		t.Error("two accounts of one fediverse share a key")
	}
}
