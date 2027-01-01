// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package fedtest

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/pisati-platform/pisati/internal/activitypub"
	"github.com/pisati-platform/pisati/internal/activitypub/httpsig"
	"github.com/pisati-platform/pisati/internal/activitypub/webfinger"
)

// documentType is the media type the accounts serve their documents as.
const documentType = "application/activity+json"

// Account is one account on a server of the fediverse, with an RSA key of
// 2,048 bits, which no other account of an open Fediverse has: it may be
// one an account of a Fediverse that has closed had. It serves, as Mastodon does:
//
//   - its actor at https://host/users/user, with its key at the fragment
//     #main-key, its inbox at /users/user/inbox and the server's shared
//     inbox at https://host/inbox;
//   - its WebFinger descriptor, with its actor as the self link and a
//     follow template.
//
// Its inbox answers 202 to a request whose signature verifies, and 401 to
// any other. Its methods are safe for concurrent use.
type Account struct {
	f          *Fediverse
	host, user string
	key        *rsa.PrivateKey
	pem        string

	mu sync.Mutex
	b  behaviour
}

// behaviour is how an account misbehaves: the zero behaviour is none.
type behaviour struct {
	wrongID           bool
	redirect          string
	slow              time.Duration
	keyGone           bool
	status            int
	inboxStatus       int
	inboxAt           string
	keyElsewhere      bool
	noBackLink        bool
	stub              bool
	mediaType         string
	selfLink          string
	links             []webfinger.Link
	stubNames         string
	authorizedFetch   bool
	webfingerRedirect string
	listsKey          string
}

// Account returns a new account user of host, which must be one of the
// fediverse's hosts; user is ASCII letters, digits and underscores. It
// fails the test for any other, and for an account made already.
func (f *Fediverse) Account(host, user string) *Account {
	f.t.Helper()
	host = strings.ToLower(host)
	if _, ok := f.hosts[host]; !ok {
		f.t.Fatalf("fedtest: %q is not a host of the fediverse", host)
	}
	if !validUser(user) {
		f.t.Fatalf("fedtest: %q is not a user name of ASCII letters, digits and underscores", user)
	}
	key, err := f.keySource.take()
	if err != nil {
		f.t.Fatalf("fedtest: make a key: %v", err)
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		f.t.Fatalf("fedtest: write a key: %v", err)
	}
	a := &Account{f: f, host: host, user: user, key: key, pem: string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.heldKeys = append(f.heldKeys, key)
	if _, ok := f.accounts[host+"/"+user]; ok {
		f.t.Fatalf("fedtest: the account %s@%s exists already", user, host)
	}
	f.accounts[host+"/"+user] = a
	return a
}

// validUser reports whether s is a non-empty run of ASCII letters, digits
// and underscores.
func validUser(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '_' {
			return false
		}
	}
	return true
}

// behaviour returns how the account misbehaves now.
func (a *Account) behaviour() behaviour {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.b
}

// change changes how the account misbehaves.
func (a *Account) change(f func(*behaviour)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	f(&a.b)
}

// ID returns the address of the account's actor.
func (a *Account) ID() string { return "https://" + a.host + "/users/" + a.user }

// KeyID returns the address of the account's key, which it signs with: the
// actor's #main-key, or its /main-key once GoToSocialKey is set.
func (a *Account) KeyID() string {
	if a.behaviour().stub {
		return a.ID() + "/main-key"
	}
	return a.ID() + "#main-key"
}

// Inbox returns the address of the account's inbox, as its actor names it.
func (a *Account) Inbox() string {
	if at := a.behaviour().inboxAt; at != "" {
		return at
	}
	return a.ID() + "/inbox"
}

// SharedInbox returns the address of the server's shared inbox.
func (a *Account) SharedInbox() string { return "https://" + a.host + "/inbox" }

// Handle returns the account's handle, user@host.
func (a *Account) Handle() string { return a.user + "@" + a.host }

// PublicKey returns the public half of the account's key.
func (a *Account) PublicKey() *rsa.PublicKey { return &a.key.PublicKey }

// Key returns the account's key, its ID as KeyID gives it and its private
// half, so that a test can sign a request as the account would, or sign
// one the account would not send, such as one whose signature leaves a
// part of the request out.
func (a *Account) Key() httpsig.Key { return httpsig.Key{ID: a.KeyID(), Private: a.key} }

// Requests returns the requests the fediverse received for the account's
// actor, key and inbox, in order.
func (a *Account) Requests() []Request {
	all := a.f.Requests()
	out := all[:0]
	for _, r := range all {
		if r.URL == a.ID() || strings.HasPrefix(r.URL, a.ID()+"/") || strings.HasPrefix(r.URL, a.ID()+"?") {
			out = append(out, r)
		}
	}
	return out
}

// Send posts act, written as Encode writes it, to inbox, signed with the
// account's key in the scheme s, and returns the answer, whose body the
// caller closes. A redirect is not followed.
func (a *Account) Send(ctx context.Context, inbox string, act activitypub.Activity, s httpsig.Scheme) (*http.Response, error) {
	body, err := activitypub.Encode(&act)
	if err != nil {
		return nil, fmt.Errorf("fedtest: encode the activity: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, inbox, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("fedtest: %w", err)
	}
	req.Header.Set("Content-Type", documentType)
	if err := a.sign(req, body, s); err != nil {
		return nil, err
	}
	return a.f.client.Do(req)
}

// Fetch sends a GET of url, asking for an ActivityPub document, signed
// with the account's key as a draft-cavage signature, and returns the
// answer, whose body the caller closes. A redirect is not followed.
func (a *Account) Fetch(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("fedtest: %w", err)
	}
	req.Header.Set("Accept", documentType)
	if err := a.sign(req, nil, httpsig.Cavage); err != nil {
		return nil, err
	}
	return a.f.client.Do(req)
}

// sign signs req, which carries body, in the scheme s.
func (a *Account) sign(req *http.Request, body []byte, s httpsig.Scheme) error {
	k := a.Key()
	var err error
	switch s {
	case httpsig.Cavage:
		err = httpsig.SignCavage(req, body, k, a.f.now())
	case httpsig.RFC9421:
		err = httpsig.SignRFC9421(req, body, k, a.f.now())
	default:
		err = errors.New("no such scheme")
	}
	if err != nil {
		return fmt.Errorf("fedtest: sign: %w", err)
	}
	return nil
}

// serve answers r, a request for the account's address /users/user/rest,
// whose record is rec.
func (a *Account) serve(w http.ResponseWriter, r *http.Request, rest string, rec Request) {
	b := a.behaviour()
	if b.slow > 0 {
		select {
		case <-time.After(b.slow):
		case <-r.Context().Done():
			return
		}
	}
	switch {
	case b.authorizedFetch && r.Method == http.MethodGet && !rec.Verified:
		w.WriteHeader(http.StatusUnauthorized)
	case rest == "" && r.Method == http.MethodGet:
		a.document(w, b, !b.stub, a.actor(b))
	case rest == "main-key" && b.stub && r.Method == http.MethodGet:
		a.document(w, b, true, a.stub(b))
	case rest == "inbox" && r.Method == http.MethodPost:
		answerInbox(w, rec, b.inboxStatus)
	default:
		http.NotFound(w, r)
	}
}

// document answers with doc, unless the account redirects or answers a
// status for its documents; isKey says whether doc is at the key's
// address, which KeyGone answers 410.
func (a *Account) document(w http.ResponseWriter, b behaviour, isKey bool, doc *activitypub.Actor) {
	switch {
	case b.redirect != "":
		w.Header().Set("Location", b.redirect)
		w.WriteHeader(http.StatusFound)
		return
	case b.status != 0:
		w.WriteHeader(b.status)
		return
	case b.keyGone && isKey:
		w.WriteHeader(http.StatusGone)
		return
	}
	out, err := activitypub.Encode(doc)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	mediaType := documentType
	if b.mediaType != "" {
		mediaType = b.mediaType
	}
	w.Header().Set("Content-Type", mediaType)
	//nolint:errcheck // a failed write means the client has gone, and nothing is left to answer it
	w.Write(out)
}

// iri parses s, which the account made.
func iri(s string) activitypub.IRI {
	i, err := activitypub.ParseIRI(s)
	if err != nil {
		panic("fedtest: an address it made is not an IRI: " + err.Error())
	}
	return i
}

// actor returns the account's actor document, as b changes it.
func (a *Account) actor(b behaviour) *activitypub.Actor {
	id := a.ID()
	if b.wrongID {
		id += "_wrong"
	}
	keyID := a.KeyID()
	switch {
	case b.listsKey != "":
		keyID = b.listsKey
	case b.keyElsewhere:
		keyID = "https://keys.elsewhere.example/users/" + a.user + "#main-key"
	case b.noBackLink && b.stub:
		keyID = a.ID() + "/other-key"
	case b.noBackLink:
		keyID = a.ID() + "#other-key"
	}
	return &activitypub.Actor{
		ID: iri(id), Type: activitypub.Person, PreferredUsername: a.user,
		Inbox: iri(a.Inbox()), Outbox: iri(a.ID() + "/outbox"), SharedInbox: iri(a.SharedInbox()),
		PublicKey: activitypub.PublicKey{ID: iri(keyID), Owner: iri(id), PEM: a.pem},
	}
}

// stub returns what GoToSocial serves at a key's own address: an actor
// that holds its id, its user name and its key alone, the id naming the
// actor, not the address it is served at.
func (a *Account) stub(b behaviour) *activitypub.Actor {
	id := cmp.Or(b.stubNames, a.ID())
	return &activitypub.Actor{
		ID: iri(id), Type: activitypub.Person, PreferredUsername: a.user,
		PublicKey: activitypub.PublicKey{ID: iri(a.KeyID()), Owner: iri(id), PEM: a.pem},
	}
}

// webfinger answers a WebFinger query on host.
func (f *Fediverse) webfinger(w http.ResponseWriter, r *http.Request, host string) {
	h, err := webfinger.ParseHandle(strings.TrimPrefix(r.URL.Query().Get("resource"), "acct:"))
	if err != nil || h.Host() != host {
		http.NotFound(w, r)
		return
	}
	a, ok := f.account(host, h.User())
	if !ok {
		http.NotFound(w, r)
		return
	}
	b := a.behaviour()
	if d := b.slow; d > 0 {
		select {
		case <-time.After(d):
		case <-r.Context().Done():
			return
		}
	}
	if b.webfingerRedirect != "" {
		w.Header().Set("Location", b.webfingerRedirect)
		w.WriteHeader(http.StatusFound)
		return
	}
	links := []webfinger.Link{
		{Rel: webfinger.RelProfile, Type: "text/html", Href: "https://" + host + "/@" + a.user},
		{Rel: webfinger.RelSelf, Type: documentType, Href: cmp.Or(b.selfLink, a.ID())},
		{Rel: webfinger.RelSubscribe, Template: "https://" + host + "/authorize_interaction?uri={uri}"},
	}
	if b.links != nil {
		links = append(links[:2:2], b.links...)
	}
	out, err := webfinger.Encode(webfinger.JRD{Subject: "acct:" + a.Handle(), Aliases: []string{a.ID()}, Links: links})
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", webfinger.ContentType)
	//nolint:errcheck // a failed write means the client has gone, and nothing is left to answer it
	w.Write(out)
}
