// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"crypto/rsa"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/pisati-platform/pisati/internal/activitypub"
	"github.com/pisati-platform/pisati/internal/activitypub/httpsig"
	"github.com/pisati-platform/pisati/internal/activitypub/webfinger"
	"github.com/pisati-platform/pisati/internal/core/federation"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/outbound"
	"github.com/pisati-platform/pisati/internal/store"
)

const (
	// maxFetches is the most fetches from other servers that run at once,
	// documents and WebFinger lookups together.
	maxFetches = 16
	// remoteKeyLifetime is how long a fetched key is used before it is
	// fetched again, when next needed.
	remoteKeyLifetime = 24 * time.Hour
	// The sizes of the RSA keys Pisati accepts from other servers.
	minRemoteKeyBits = 2048
	maxRemoteKeyBits = 4096

	// A fetched document: 10 s, 1 MiB and 3 redirects, on the first
	// address's origin.
	documentTimeout                      = 10 * time.Second
	documentBytes     outbound.ByteLimit = 1 << 20
	documentRedirects                    = 3
	// A WebFinger lookup: 5 s, 64 KiB and 3 redirects.
	webfingerTimeout                      = 5 * time.Second
	webfingerBytes     outbound.ByteLimit = 64 << 10
	webfingerRedirects                    = 3

	// documentAccept is the Accept of every document fetched.
	documentAccept = `application/activity+json, application/ld+json; profile="https://www.w3.org/ns/activitystreams"`
	// webfingerAccept is the Accept of every WebFinger lookup.
	webfingerAccept = webfinger.ContentType + ", application/json"
)

// ErrRemoteGone is a fetch the other server answered 410 Gone: the account
// or key asked for is gone.
var ErrRemoteGone = errors.New("the other server says it is gone")

// ErrRemoteUnavailable is a fetch that failed for a reason that may pass:
// the other server did not answer in time, could not be reached, or
// answered 429 or 5xx.
var ErrRemoteUnavailable = errors.New("the other server is unavailable")

// ErrRemoteInvalid is a fetch that failed for any other reason: the server
// is refused by the site's lists or by the outbound guard, answered with
// another status, or with a document Pisati does not accept.
var ErrRemoteInvalid = errors.New("the other server's answer is refused")

// ErrFederationOff is a fetch asked for while federation is off, when
// nothing is fetched.
var ErrFederationOff = errors.New("federation is off")

// remoteError is an error of a fetch: msg names the server by its host
// alone, through serverName, never an address, a handle, a key or a
// document's text. It wraps kind, one of the errors above, and the cause,
// whose text it never shows.
type remoteError struct {
	kind  error
	msg   string
	cause error
}

func (e *remoteError) Error() string { return e.msg }

func (e *remoteError) Unwrap() []error {
	if e.cause == nil {
		return []error{e.kind}
	}
	return []error{e.kind, e.cause}
}

// invalid is the ErrRemoteInvalid of the server host, which does what
// says.
func invalid(host, what string) error {
	return &remoteError{kind: ErrRemoteInvalid, msg: serverName(host) + " " + what}
}

// serverName names the server host in an error: "the server" and host,
// when host is a well-formed name as the site's lists read one; else a
// fixed text, since such a host is the sender's text, which no error or
// log holds.
func serverName(host string) string {
	if _, ok := federation.HostKey(host); !ok {
		return "a server not named by a host name"
	}
	return "the server " + host
}

// DocumentOptions are the outbound options of the client that fetches
// documents: 10 s, 1 MiB and 3 redirects, each decided by the Fetcher
// before it is sent.
func DocumentOptions() outbound.Options {
	return outbound.Options{
		Timeout: documentTimeout, MaxBody: documentBytes, MaxRedirects: documentRedirects, Redirect: decideRedirect,
	}
}

// WebFingerOptions are the outbound options of the client that looks
// accounts up by WebFinger: 5 s, 64 KiB and 3 redirects, each decided by
// the Fetcher before it is sent.
func WebFingerOptions() outbound.Options {
	return outbound.Options{
		Timeout: webfingerTimeout, MaxBody: webfingerBytes, MaxRedirects: webfingerRedirects, Redirect: decideRedirect,
	}
}

// redirectKey is the context key of a fetch's redirectRule.
type redirectKey struct{}

// redirectRule is how one fetch's redirects are decided: get puts it on
// the context the fetch is sent with, where decideRedirect finds it.
// hops counts the redirects decided; the client calls decideRedirect on
// the goroutine that runs Do, so get reads it once Do returns.
type redirectRule struct {
	kind  getKind
	g     gate
	host  string
	key   httpsig.Key
	clock func() time.Time
	hops  int
}

// decideRedirect is the clients' Options.Redirect: it decides a redirect
// of a fetch before anything is sent to it, after the guard's own checks.
// It drops the fields a redirect carries over that belong to the request
// before it: the signature, its date, and the Referer net/http adds. It
// refuses an address that is not https, and a host the site's lists do
// not admit. A document's redirect must stay on the first address's
// origin, and is signed again for its new address; a WebFinger lookup's
// may change server, and is never signed.
func decideRedirect(req *http.Request, via []*http.Request) error {
	r, ok := req.Context().Value(redirectKey{}).(*redirectRule)
	if !ok {
		return errors.New("a client made for the Fetcher was redirected on a request the Fetcher did not send, " + bug)
	}
	r.hops++
	req.Header.Del("Signature")
	req.Header.Del("Date")
	req.Header.Del("Referer")
	if req.URL.Scheme != "https" {
		return invalid(r.host, "redirected Pisati to an address that is not https")
	}
	if r.kind == getDocument && !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
		return invalid(r.host, "redirected Pisati to another server")
	}
	if err := r.g.admit(req.URL.Hostname()); err != nil {
		return err
	}
	if r.kind == getDocument {
		if err := httpsig.SignCavage(req, nil, r.key, r.clock()); err != nil {
			return fmt.Errorf("a redirect of a fetch from %s cannot be signed: %w", serverName(r.host), err)
		}
	}
	return nil
}

// FetcherDeps is what NewFetcher builds a Fetcher from, each required: Docs,
// the client documents are fetched with, made from DocumentOptions;
// WebFinger, the client accounts are looked up with, made from
// WebFingerOptions; the store remote accounts are kept in; the site's
// Federation, whose settings and lists decide what is fetched and whose
// site key signs each fetch; and Clock. A client made from other options
// would follow redirects the Fetcher has not decided: a fetch that was
// redirected without its decision fails, as a bug.
type FetcherDeps struct {
	Docs       *outbound.Client
	WebFinger  *outbound.Client
	Store      *store.Store
	Federation *Federation
	Clock      func() time.Time
}

// Fetcher fetches documents and keys from other servers, and keeps the
// accounts it fetched in remote_actors, which is its cache. Before
// anything is fetched, federation must be on, and the server's host must
// be a name the site's lists admit. Every document is fetched with a GET
// signed with the site's key; it must be an ActivityPub document whose id
// is the address fetched, after redirects, each of which stays on the
// first address's origin and is decided before it is sent, as
// decideRedirect says. At most maxFetches fetches run at once. Its
// methods are safe for concurrent use. The zero Fetcher fetches nothing:
// its methods return an error.
type Fetcher struct {
	docs      *outbound.Client
	webfinger *outbound.Client
	store     *store.Store
	fed       *Federation
	clock     func() time.Time
	slots     chan struct{}
}

// NewFetcher returns the Fetcher deps describe, or an error naming each
// dependency that is missing.
func NewFetcher(deps FetcherDeps) (*Fetcher, error) {
	var errs []error
	if deps.Docs == nil {
		errs = append(errs, errors.New("app.NewFetcher was given no client for documents, "+bug))
	}
	if deps.WebFinger == nil {
		errs = append(errs, errors.New("app.NewFetcher was given no client for WebFinger lookups, "+bug))
	}
	if deps.Store.DB() == nil {
		errs = append(errs, errors.New("app.NewFetcher was given a store that store.Open did not return, "+bug))
	}
	if deps.Federation.Made() != nil {
		errs = append(errs, errors.New("app.NewFetcher was given no federation, "+bug))
	}
	if deps.Clock == nil {
		errs = append(errs, errors.New("app.NewFetcher was given no clock, "+bug))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &Fetcher{
		docs: deps.Docs, webfinger: deps.WebFinger, store: deps.Store, fed: deps.Federation, clock: deps.Clock,
		slots: make(chan struct{}, maxFetches),
	}, nil
}

// made returns an error for a Fetcher NewFetcher did not make.
func (f *Fetcher) made() error {
	if f == nil || f.slots == nil {
		return errors.New("app.Fetcher was used without app.NewFetcher, " + bug)
	}
	return nil
}

// Actor returns the account whose actor is at iri: as remote_actors holds
// it while its key is fresh, else fetched with a signed GET and stored.
// The actor's document must hold its key, RSA of 2,048 to 4,096 bits,
// owned by the actor and on its origin, and its inboxes on its origin.
// The key is stored only when it is at a fragment of the actor's address;
// a key at an address of its own is left for Key to prove there.
func (f *Fetcher) Actor(ctx context.Context, iri activitypub.IRI) (RemoteActor, error) {
	if err := f.made(); err != nil {
		return RemoteActor{}, err
	}
	g, err := f.open(ctx, iri.Host())
	if err != nil {
		return RemoteActor{}, err
	}
	row, ok, err := remoteByIRI(ctx, f.store.Queries(), iri.String())
	if err != nil {
		return RemoteActor{}, err
	}
	if ok && row.fresh(f.clock()) {
		return row.actor()
	}
	doc, fetched, err := f.fetchActor(ctx, g, iri)
	if err != nil {
		return RemoteActor{}, err
	}
	if doc.ID.String() != fetched {
		return RemoteActor{}, invalid(iri.Host(), "serves an account whose id is not the address it was fetched from")
	}
	a, _, err := ownKey(doc)
	if err != nil {
		return RemoteActor{}, err
	}
	return f.saveRemote(ctx, a, f.clock())
}

// KeyFetch says whether Key may answer with a key remote_actors holds.
type KeyFetch uint8

const (
	// KeyHeld answers with a held key while it is fresh, and fetches it
	// otherwise. It is the zero KeyFetch.
	KeyHeld KeyFetch = iota
	// KeyAgain fetches the key whatever is held, as a signature that fails
	// with a held key asks, in case the key was rotated.
	KeyAgain
)

// Key returns the key whose address is keyID, with the account that owns
// it: as remote_actors holds them while the key is fresh, when use is
// KeyHeld, else fetched and stored. A use that is neither constant is a
// bug, and fetches.
//
// The key's owner must list it back. A key at a fragment of a document,
// as Mastodon's is, is read from that document, which must be an actor
// whose id is its address and whose key is keyID. A key at its own
// address, as GoToSocial's is, may be served as a stub: an actor document
// on the same origin whose key is keyID, but whose id is the actor's.
// The stub is dropped, and the actor is fetched at its id, signed; its id
// must be its address, and its key exactly keyID. Every other document
// whose id is not its address is refused. The key reaches the caller only
// through activitypub.PublicKey.RSA, as RSA of 2,048 to 4,096 bits.
func (f *Fetcher) Key(ctx context.Context, keyID string, use KeyFetch) (RemoteActor, *rsa.PublicKey, error) {
	k, err := f.key(ctx, keyID, use)
	if err != nil {
		return RemoteActor{}, nil, err
	}
	if k.from == keyFetched {
		if k.actor, err = f.saveRemote(ctx, k.fetched, f.clock()); err != nil {
			return RemoteActor{}, nil, err
		}
	}
	return k.actor, k.pub, nil
}

// keyFound is a key that key found: the account that owns it, as held in
// actor or, not stored yet, in fetched, its public half, and how it was
// found.
type keyFound struct {
	actor   RemoteActor
	fetched fetchedActor
	pub     *rsa.PublicKey
	from    keySource
}

// keySource is where Key found a key.
type keySource uint8

const (
	// keyFetched is a key Key fetched from its server.
	keyFetched keySource = iota + 1
	// keyFromHeld is a key remote_actors held, fresh.
	keyFromHeld
)

// heldKey returns the key kid as Pisati holds it, when it holds it fresh
// and it still passes; a held key that no longer passes is fetched again.
func (f *Fetcher) heldKey(ctx context.Context, kid activitypub.IRI) (keyFound, bool, error) {
	row, ok, err := remoteByKeyID(ctx, f.store.Queries(), kid.String())
	if err != nil || !ok || !row.fresh(f.clock()) {
		return keyFound{}, false, err
	}
	pub, err := (activitypub.PublicKey{PEM: row.PublicKey}).RSA(minRemoteKeyBits, maxRemoteKeyBits)
	if err == nil {
		a, err := row.actor()
		if err != nil {
			return keyFound{}, false, err
		}
		return keyFound{actor: a, pub: pub, from: keyFromHeld}, true, nil
	}
	return keyFound{}, false, nil
}

// key is Key, telling also where it found the key, so that a signature
// that fails with a held key can fetch it once more, and one that fails
// with a key just fetched does not fetch it twice. An account it fetched
// is not stored: its caller stores it once it has verified what it asked
// the key for.
func (f *Fetcher) key(ctx context.Context, keyID string, use KeyFetch) (keyFound, error) {
	if err := f.made(); err != nil {
		return keyFound{}, err
	}
	kid, err := activitypub.ParseIRI(keyID)
	if err != nil {
		return keyFound{}, &remoteError{
			kind: ErrRemoteInvalid, msg: "a signature names a key whose address is not an https address", cause: err,
		}
	}
	g, err := f.open(ctx, kid.Host())
	if err != nil {
		return keyFound{}, err
	}
	if use == KeyHeld {
		if found, ok, err := f.heldKey(ctx, kid); err != nil || ok {
			return found, err
		}
	}
	doc, err := f.ownerOf(ctx, g, kid)
	if err != nil {
		return keyFound{}, err
	}
	a, pub, err := ownKey(doc)
	if err != nil {
		return keyFound{}, err
	}
	// ownerOf proved the key, at a fragment of its owner or at its own
	// address.
	a.proven = true
	return keyFound{fetched: a, pub: pub, from: keyFetched}, nil
}

// ownerOf fetches the actor that owns the key kid, as Key says.
func (f *Fetcher) ownerOf(ctx context.Context, g gate, kid activitypub.IRI) (*activitypub.Actor, error) {
	host := kid.Host()
	doc, fetched, err := f.fetchActor(ctx, g, kid.Document())
	if err != nil {
		return nil, err
	}
	switch {
	case doc.ID.String() == fetched:
		if doc.PublicKey.ID.String() != kid.String() {
			return nil, invalid(host, "serves an account that does not list the key a signature names")
		}
		return doc, nil
	case doc.ID.SameOrigin(kid) && doc.PublicKey.ID.String() == fetched:
		// GoToSocial's stub: the actor it names is fetched, and must list
		// the key back.
		owner, ownerAt, err := f.fetchActor(ctx, g, doc.ID)
		if err != nil {
			return nil, err
		}
		if owner.ID.String() != ownerAt {
			return nil, invalid(host, "serves an account whose id is not the address it was fetched from")
		}
		if owner.PublicKey.ID.String() != kid.String() {
			return nil, invalid(host, "serves an account that does not list the key a signature names")
		}
		return owner, nil
	default:
		return nil, invalid(host, "serves a key whose document's id is not the address it was fetched from")
	}
}

// ownKey checks that doc names a key it owns, of a kind and size Pisati
// accepts, and returns the key.
func ownKey(doc *activitypub.Actor) (fetchedActor, *rsa.PublicKey, error) {
	host := doc.ID.Host()
	if doc.PublicKey.ID == (activitypub.IRI{}) {
		return fetchedActor{}, nil, invalid(host, "serves an account with no key")
	}
	if doc.PublicKey.Owner != doc.ID {
		return fetchedActor{}, nil, invalid(host, "serves an account whose key names another owner")
	}
	pub, err := doc.PublicKey.RSA(minRemoteKeyBits, maxRemoteKeyBits)
	if err != nil {
		return fetchedActor{}, nil, &remoteError{
			kind: ErrRemoteInvalid, msg: serverName(host) + " serves a key that is not RSA of 2,048 to 4,096 bits", cause: err,
		}
	}
	return fetchedActor{doc: doc, proven: doc.PublicKey.ID.Document() == doc.ID}, pub, nil
}

// Resolve returns the account of the handle h: looked up by WebFinger,
// whose self link must be an https address, then fetched as Actor does.
// When refused says so of that address, the account is not fetched, and
// the error wraps ErrRemoteInvalid; a nil refused refuses none.
func (f *Fetcher) Resolve(ctx context.Context, h webfinger.Handle, refused func(activitypub.IRI) bool) (RemoteActor, error) {
	jrd, err := f.Lookup(ctx, h)
	if err != nil {
		return RemoteActor{}, err
	}
	self, ok := jrd.Self()
	if !ok {
		return RemoteActor{}, invalid(h.Host(), "names no ActivityPub document for the account")
	}
	iri, err := activitypub.ParseIRI(self)
	if err != nil {
		return RemoteActor{}, &remoteError{
			kind: ErrRemoteInvalid, msg: serverName(h.Host()) + " names the account's document at an address that is not https",
			cause: err,
		}
	}
	if refused != nil && refused(iri) {
		return RemoteActor{}, invalid(h.Host(), "names an account that is not to be fetched")
	}
	return f.Actor(ctx, iri)
}

// Lookup returns the WebFinger descriptor of the handle h, fetched with
// the WebFinger client, unsigned. A redirect may lead to another server,
// which must be https and admitted by the site's lists. A link of the
// descriptor is the server's own text: the caller parses what it uses.
func (f *Fetcher) Lookup(ctx context.Context, h webfinger.Handle) (webfinger.JRD, error) {
	if err := f.made(); err != nil {
		return webfinger.JRD{}, err
	}
	if h.IsZero() {
		return webfinger.JRD{}, &remoteError{kind: ErrRemoteInvalid, msg: "an account was looked up with no handle"}
	}
	g, err := f.open(ctx, h.Host())
	if err != nil {
		return webfinger.JRD{}, err
	}
	body, _, err := f.get(ctx, getWebFinger, g, h.QueryURL(), h.Host())
	if err != nil {
		return webfinger.JRD{}, err
	}
	jrd, err := webfinger.Decode(body)
	if err != nil {
		return webfinger.JRD{}, &remoteError{
			kind: ErrRemoteInvalid, msg: serverName(h.Host()) + " answered with a WebFinger document Pisati cannot read", cause: err,
		}
	}
	return jrd, nil
}

// gate is what decides whether a server may be fetched from: the site's
// lists and its mode, read once for a fetch.
type gate struct {
	lists federation.Lists
	mode  federation.Mode
}

// open reads the settings and the lists, and returns the gate, after
// checking that federation is on and that host may be fetched from.
func (f *Fetcher) open(ctx context.Context, host string) (gate, error) {
	set, err := f.fed.Settings(ctx)
	if err != nil {
		return gate{}, err
	}
	if set.Federation != site.On {
		return gate{}, &remoteError{kind: ErrFederationOff, msg: "nothing is fetched from other servers while federation is off"}
	}
	lists, err := f.fed.Lists(ctx)
	if err != nil {
		return gate{}, err
	}
	g := gate{lists: lists, mode: set.Mode}
	if err := g.admit(host); err != nil {
		return gate{}, err
	}
	return g, nil
}

// admit refuses a host that is not a name, such as an IPv6 literal, which
// no list can name, and one the lists do not admit.
func (g gate) admit(host string) error {
	if _, ok := federation.HostKey(host); !ok {
		return invalid(host, "is not named by a host name, and Pisati fetches only from servers that are")
	}
	if a := g.lists.Admit(host, g.mode); a != federation.Admitted {
		return invalid(host, "is not fetched from, as the site's lists say: "+a.String())
	}
	return nil
}

// getKind is what a GET fetches.
type getKind int

const (
	// getDocument is an ActivityPub document, signed, with the document
	// client, every redirect on the first address's origin.
	getDocument getKind = iota + 1
	// getWebFinger is a WebFinger descriptor, unsigned, with the WebFinger
	// client, every redirect to an https server the lists admit.
	getWebFinger
)

// fetchActor fetches the document at at, which must be an actor, and
// returns it with the address it was fetched from, after redirects.
func (f *Fetcher) fetchActor(ctx context.Context, g gate, at activitypub.IRI) (*activitypub.Actor, string, error) {
	host := at.Host()
	body, fetched, err := f.get(ctx, getDocument, g, at.String(), host)
	if err != nil {
		return nil, "", err
	}
	doc, err := activitypub.Decode(body, activitypub.DefaultLimits())
	if err != nil {
		return nil, "", &remoteError{kind: ErrRemoteInvalid, msg: serverName(host) + " serves a document Pisati cannot read", cause: err}
	}
	a, ok := doc.(*activitypub.Actor)
	if !ok {
		return nil, "", invalid(host, "serves a document that is not an account where one was asked for")
	}
	return a, fetched, nil
}

// get sends a GET of target, on the server host, as kind says, holding one
// of the Fetcher's slots while it runs, and returns the body of a 200
// answer with the address it came from, after redirects.
func (f *Fetcher) get(ctx context.Context, kind getKind, g gate, target, host string) (body []byte, fetched string, err error) {
	client, accept := f.docs, documentAccept
	if kind == getWebFinger {
		client, accept = f.webfinger, webfingerAccept
	}
	select {
	case f.slots <- struct{}{}:
	case <-ctx.Done():
		return nil, "", &remoteError{kind: ErrRemoteUnavailable, msg: "a fetch from " + serverName(host) + " was stopped before it began", cause: ctx.Err()}
	}
	defer func() { <-f.slots }()

	rule := &redirectRule{kind: kind, g: g, host: host, clock: f.clock}
	ctx = context.WithValue(ctx, redirectKey{}, rule)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, "", &remoteError{kind: ErrRemoteInvalid, msg: serverName(host) + " is at an address Pisati cannot ask", cause: err}
	}
	req.Header.Set("Accept", accept)
	if kind == getDocument {
		if err := f.fetchSigned(ctx, req, rule, host); err != nil {
			return nil, "", err
		}
	}
	resp, err := client.Do(ctx, req)
	if err != nil {
		return nil, "", sendError(ctx, host, err)
	}
	defer func() {
		if cerr := resp.Body.Close(); cerr != nil && err == nil {
			body, fetched = nil, ""
			err = &remoteError{kind: ErrRemoteUnavailable, msg: "the answer of " + serverName(host) + " could not be closed", cause: cerr}
		}
	}()
	if redirected := resp.Request != nil && resp.Request.Response != nil; redirected && rule.hops == 0 {
		return nil, "", errors.New("a fetch from " + serverName(host) + " was redirected by a client not made from the Fetcher's options, " + bug)
	}
	if err := fetchStatusRefused(host, resp.StatusCode); err != nil {
		return nil, "", err
	}
	return fetchAnswerBody(ctx, resp, kind, host, target)
}

// fetchAnswerBody reads the body of resp, the 200 answer of the server
// host to a GET of target, as kind says, and returns it with the address
// it came from, after redirects.
func fetchAnswerBody(ctx context.Context, resp *http.Response, kind getKind, host, target string) ([]byte, string, error) {
	if kind == getDocument && !activitypub.IsDocumentType(resp.Header.Get("Content-Type")) {
		return nil, "", invalid(host, "answered with something other than an ActivityPub document")
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", sendError(ctx, host, err)
	}
	fetched := target
	if resp.Request != nil && resp.Request.Response != nil {
		fetched = resp.Request.URL.String()
	}
	return body, fetched, nil
}

// fetchSigned signs req, a fetch of a document from the server host, with
// the site actor's key, which it keeps in rule for the redirects to sign
// with too.
func (f *Fetcher) fetchSigned(ctx context.Context, req *http.Request, rule *redirectRule, host string) error {
	key, err := f.fed.SiteKey(ctx)
	if err != nil {
		return err
	}
	rule.key = key.Signer
	if err := httpsig.SignCavage(req, nil, rule.key, f.clock()); err != nil {
		return fmt.Errorf("a fetch from %s cannot be signed: %w", serverName(host), err)
	}
	return nil
}

// fetchStatusRefused returns nil for a 200 answer of the server host, and
// the remoteError for any other status code.
func fetchStatusRefused(host string, code int) error {
	switch {
	case code == http.StatusOK:
		return nil
	case code == http.StatusGone:
		return &remoteError{kind: ErrRemoteGone, msg: serverName(host) + " answered 410: what was asked for is gone"}
	case code == http.StatusTooManyRequests, code >= 500:
		return &remoteError{kind: ErrRemoteUnavailable, msg: serverName(host) + " answered " + strconv.Itoa(code)}
	default:
		return invalid(host, "answered "+strconv.Itoa(code))
	}
}

// sendError returns err, the client's for a fetch from host that it could
// not send or read, as a remoteError of its kind. Its text, which may hold
// the address asked for, is not shown.
func sendError(ctx context.Context, host string, err error) error {
	// decideRedirect's refusal is already one, with its host.
	if re, ok := errors.AsType[*remoteError](err); ok {
		return re
	}
	var kind error
	var what string
	_, untrusted := errors.AsType[*tls.CertificateVerificationError](err)
	switch {
	case ctx.Err() != nil:
		kind, what, err = ErrRemoteUnavailable, "was stopped", errors.Join(ctx.Err(), err)
	case errors.Is(err, outbound.ErrAddressRefused):
		kind, what = ErrRemoteInvalid, "is at an address Pisati does not connect to, or redirected Pisati to one"
	case errors.Is(err, outbound.ErrTooManyRedirects):
		kind, what = ErrRemoteInvalid, "redirected Pisati too many times"
	case errors.Is(err, outbound.ErrTooLarge):
		kind, what = ErrRemoteInvalid, "answered with more than Pisati reads"
	case errors.Is(err, outbound.ErrInvalid):
		kind, what = ErrRemoteInvalid, "answered in a form Pisati does not read"
	case untrusted:
		kind, what = ErrRemoteInvalid, "has a certificate Pisati does not trust"
	default:
		kind, what = ErrRemoteUnavailable, "could not be reached, or did not answer in time"
	}
	return &remoteError{kind: kind, msg: serverName(host) + " " + what, cause: err}
}
