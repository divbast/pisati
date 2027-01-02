// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"crypto/rsa"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/pisati-platform/pisati/internal/activitypub"
	"github.com/pisati-platform/pisati/internal/activitypub/httpsig"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/federation"
	"github.com/pisati-platform/pisati/internal/core/site"
)

// signatureWindow is how far a signature's date may be from Pisati's
// clock: from an hour before it to an hour after it.
const signatureWindow = time.Hour

// ErrUnsigned is a request that carries no signature.
var ErrUnsigned = errors.New("the request is not signed")

// ErrBadSignature is a request whose signature fails: it cannot be read,
// it names a key Pisati does not accept, or it does not verify with the
// key, the body and the clock.
var ErrBadSignature = errors.New("the request's signature fails")

// ErrKeyUnavailable is a signature whose key cannot be fetched for a
// reason that may pass: its server did not answer in time, could not be
// reached, or answered 429 or 5xx.
var ErrKeyUnavailable = errors.New("the key of the request's signature cannot be fetched now")

// ErrKeyGone is a signature whose key's address answered 410 Gone: the
// account is gone. It is not a failed signature.
var ErrKeyGone = errors.New("the key of the request's signature is gone")

// NotAdmittedError is a signature whose key is on a server the site's lists do
// not admit in the site's mode: blocked, not on the allow-list, or not
// named by a well-formed host name. Host is that server's host, in lower
// case, and all it holds; it is empty for a server not named by a
// well-formed host name, whose name is the sender's text and is never
// shown or logged.
type NotAdmittedError struct {
	Host string
}

func (e *NotAdmittedError) Error() string {
	if e.Host == "" {
		return "a server not named by a host name signed a request, and the site's lists do not admit it"
	}
	return "the server " + e.Host + " signed a request, and the site's lists do not admit it"
}

// verifyError is a refusal of the Verifier: msg names the server by its
// host alone, and holds the text of no header, address or key. It wraps
// kind, one of the errors above, and the cause.
type verifyError struct {
	kind  error
	msg   string
	cause error
}

func (e *verifyError) Error() string { return e.msg }

func (e *verifyError) Unwrap() []error { return []error{e.kind, e.cause} }

// VerifierDeps is what NewVerifier builds a Verifier from, each required:
// the Fetcher that finds keys; the site's Federation, whose settings and
// lists decide whose signatures are read; Base, the site's address, which
// the target of every signature is made from; and Clock.
type VerifierDeps struct {
	Fetcher    *Fetcher
	Federation *Federation
	Base       config.BaseURL
	Clock      func() time.Time
}

// Verifier verifies the signatures of requests from other servers, in
// the order the inbox runs: Parse reads the signature and admits its
// key's server by the site's lists, before anything is fetched; Check
// fetches the key, or takes it from the cache, and checks the signature,
// the digest of the body and the date. Its methods are safe for
// concurrent use. The zero Verifier verifies nothing: its methods return
// an error.
type Verifier struct {
	fetcher *Fetcher
	fed     *Federation
	base    string
	clock   func() time.Time
}

// NewVerifier returns the Verifier deps describe, or an error naming each
// dependency that is missing.
func NewVerifier(deps VerifierDeps) (*Verifier, error) {
	var errs []error
	if deps.Fetcher.made() != nil {
		errs = append(errs, errors.New("app.NewVerifier was given no fetcher, "+bug))
	}
	if deps.Federation.Made() != nil {
		errs = append(errs, errors.New("app.NewVerifier was given no federation, "+bug))
	}
	if deps.Base.String() == "" {
		errs = append(errs, errors.New("app.NewVerifier was given no base URL, "+bug))
	}
	if deps.Clock == nil {
		errs = append(errs, errors.New("app.NewVerifier was given no clock, "+bug))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &Verifier{fetcher: deps.Fetcher, fed: deps.Federation, base: deps.Base.String(), clock: deps.Clock}, nil
}

// made returns an error for a Verifier NewVerifier did not make.
func (v *Verifier) made() error {
	if v == nil || v.clock == nil {
		return errors.New("app.Verifier was used without app.NewVerifier, " + bug)
	}
	return nil
}

// Pending is a request whose signature Parse read and whose key's server
// the site's lists admit, not yet verified. The zero Pending is none: its
// Check returns an error.
type Pending struct {
	v   *Verifier
	sig httpsig.Signature
	req httpsig.Request
	key activitypub.IRI
}

// Verified is a request whose signature verified: Actor is the account
// that owns the key, which listed it back, and Scheme the specification
// the signature follows.
//
// A draft-cavage signature is checked against the request's target with
// its query and, failing that, without it, since some servers sign the
// path alone; such a signature verifies whatever query is added to the
// request. So a caller never lets the query decide anything a signature
// decides: what a signed GET is answered with depends on its path alone.
type Verified struct {
	Actor  RemoteActor
	Scheme httpsig.Scheme
}

// Parse reads the signature of r and admits its key's server, and fetches
// nothing. The target the signature is checked against is the site's
// base URL followed by r.URL.RequestURI(): never the Host field, nor one a
// proxy sets, such as X-Forwarded-Host. Parse copies r's header, so a
// later change to r does not change what Check verifies.
//
// A request with no signature is refused with ErrUnsigned; one whose
// signature cannot be read, or names a key at an address that is not an
// https IRI, with an error wrapping ErrBadSignature; one whose key's
// server the site's lists do not admit in the site's mode, with a
// *NotAdmittedError. While federation is off, it returns ErrFederationOff for
// every request, before it reads anything of r.
func (v *Verifier) Parse(ctx context.Context, r *http.Request) (Pending, error) {
	if err := v.made(); err != nil {
		return Pending{}, err
	}
	// Federation off is read first, so that every request, signed or not,
	// is answered as one to a missing route.
	set, err := v.fed.Settings(ctx)
	if err != nil {
		return Pending{}, err
	}
	if set.Federation != site.On {
		return Pending{}, ErrFederationOff
	}
	uri := r.URL.RequestURI()
	if !strings.HasPrefix(uri, "/") {
		return Pending{}, &verifyError{kind: ErrBadSignature, msg: "a signed request names no path", cause: httpsig.ErrMalformed}
	}
	target, err := url.Parse(v.base + uri)
	if err != nil {
		return Pending{}, &verifyError{kind: ErrBadSignature, msg: "a signed request's path cannot be read", cause: err}
	}
	req := httpsig.Request{Method: r.Method, Target: target, Header: r.Header.Clone()}
	sig, err := httpsig.Parse(req)
	if errors.Is(err, httpsig.ErrUnsigned) {
		return Pending{}, ErrUnsigned
	}
	if err != nil {
		// httpsig's errors never repeat a header's text.
		return Pending{}, &verifyError{kind: ErrBadSignature, msg: "a request's signature cannot be read: " + err.Error(), cause: err}
	}
	key, err := activitypub.ParseIRI(sig.KeyID())
	if err != nil {
		return Pending{}, &verifyError{
			kind: ErrBadSignature, msg: "a request's signature names a key whose address is not an https address", cause: err,
		}
	}
	lists, err := v.fed.Lists(ctx)
	if err != nil {
		return Pending{}, err
	}
	switch lists.Admit(key.Host(), set.Mode) {
	case federation.Admitted:
	case federation.Malformed:
		// The host is the sender's text, not a name: it is not kept.
		return Pending{}, &NotAdmittedError{}
	case federation.Blocked, federation.NotListed:
		return Pending{}, &NotAdmittedError{Host: key.Host()}
	default:
		return Pending{}, errors.New("the site's lists gave an admission that is none of federation's, " + bug)
	}
	return Pending{v: v, sig: sig, req: req, key: key}, nil
}

// KeyHost returns the host of the signature's key, in lower case: the
// server the lists admitted, and the only name of the sender a log may
// hold.
func (p Pending) KeyHost() string { return p.key.Host() }

// KeyID returns the address of the signature's key, as the sender wrote
// it. It names an account, so it is never logged.
func (p Pending) KeyID() activitypub.IRI { return p.key }

// Check verifies the signature with body, the body the request carried:
// it fetches the key, or takes it from the cache, and checks the
// signature, the digest of body and the date, which must be from an hour
// before the Verifier's clock to an hour after it. A signature that does
// not verify with a key the cache held fetches the key once more, in case
// it was rotated, and is checked again, once; one that fails with a key
// just fetched, or for a reason no key changes, fetches nothing more. It
// stores the account only once the signature verifies.
//
// A key whose address answers 410 is refused with an error wrapping
// ErrKeyGone; one that cannot be fetched for a reason that may pass, with
// ErrKeyUnavailable; a key Pisati does not accept, such as one its owner
// does not list back, and a signature that does not verify, with
// ErrBadSignature. Each wraps the cause, which a caller may log. Any other
// error is the server's fault.
func (p Pending) Check(ctx context.Context, body []byte) (Verified, error) {
	if p.v == nil {
		return Verified{}, errors.New("app.Pending was used without app.Verifier.Parse, " + bug)
	}
	host := p.key.Host()
	k, err := p.v.fetcher.key(ctx, p.key.String(), KeyHeld)
	if err != nil {
		return Verified{}, keyError(host, err)
	}
	err = p.verify(body, k.pub)
	if errors.Is(err, httpsig.ErrSignature) && k.from == keyFromHeld {
		if k, err = p.v.fetcher.key(ctx, p.key.String(), KeyAgain); err != nil {
			return Verified{}, keyError(host, err)
		}
		err = p.verify(body, k.pub)
	}
	if err != nil {
		// httpsig's errors never repeat a header's text.
		return Verified{}, &verifyError{kind: ErrBadSignature, msg: "a signature from the server " + host + " fails: " + err.Error(), cause: err}
	}
	if k.from == keyFetched {
		if k.actor, err = p.v.fetcher.saveRemote(ctx, k.fetched, p.v.fetcher.clock()); err != nil {
			return Verified{}, keyError(host, err)
		}
	}
	return Verified{Actor: k.actor, Scheme: p.sig.Scheme()}, nil
}

// verify checks the signature with body and key, at the Verifier's clock.
func (p Pending) verify(body []byte, key *rsa.PublicKey) error {
	return p.sig.Verify(p.req, body, key, p.v.clock(), httpsig.Window{Past: signatureWindow, Future: signatureWindow})
}

// keyError returns err, the Fetcher's for the key of a signature from
// host, as the Verifier's refusal of its kind, or as it is when it is no
// refusal.
func keyError(host string, err error) error {
	var kind error
	var what string
	switch {
	case errors.Is(err, ErrRemoteGone):
		kind, what = ErrKeyGone, " is gone"
	case errors.Is(err, ErrRemoteUnavailable):
		kind, what = ErrKeyUnavailable, " cannot be fetched now"
	case errors.Is(err, ErrRemoteInvalid):
		kind, what = ErrBadSignature, " is not accepted"
	default:
		return err
	}
	// The Fetcher's errors name a server by its host alone.
	return &verifyError{kind: kind, msg: "the key of a signature from the server " + host + what + ": " + err.Error(), cause: err}
}
