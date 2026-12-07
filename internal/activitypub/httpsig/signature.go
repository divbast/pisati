// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package httpsig

import (
	"crypto/rsa"
	"net/http"
	"net/url"
	"time"
)

// Window is how far a signature's date may be from the verifier's clock:
// at most Past before it, and at most Future after it. The zero Window
// accepts only a date equal to the clock's.
type Window struct {
	Past   time.Duration
	Future time.Duration
}

// Request is what a signature covers. Target is the absolute URL the
// sender used: the caller builds it from its own scheme and host and the
// request's URI, never from fields a proxy or the sender sets, such as
// X-Forwarded-Host. The host a signature covers is Target's.
type Request struct {
	Method string
	Target *url.URL
	Header http.Header
}

// Scheme is the specification a signature follows. The zero Scheme is
// none.
type Scheme int

// The schemes Parse reads.
const (
	// Cavage is draft-cavage-http-signatures-12, as the fediverse uses it.
	Cavage Scheme = iota + 1
	// RFC9421 is HTTP Message Signatures, RFC 9421.
	RFC9421
)

// Signature is a signature Parse read from a request, not yet verified.
// The zero Signature is none, and verifies nothing.
type Signature struct {
	scheme    Scheme
	keyID     string
	algorithm string
	// headers is the parts the signature covers, in its order, lower
	// case; nil when the signature names none.
	headers []string
	created optionalTime
	expires optionalTime
	sig     []byte
	// params is an RFC 9421 signature's parameters as its
	// @signature-params line holds them; empty for draft-cavage.
	params string
}

// optionalTime is a created or expires parameter: Unix seconds, when set
// is true.
type optionalTime struct {
	unix int64
	set  bool
}

// KeyID returns the signature's key ID exactly as the sender wrote it. The
// caller resolves it to a key, and checks that the key belongs to the
// sender.
func (s Signature) KeyID() string { return s.keyID }

// Scheme returns the specification the signature follows.
func (s Signature) Scheme() Scheme { return s.scheme }

// Key is a private key and the ID other servers find its public half at.
type Key struct {
	ID      string
	Private *rsa.PrivateKey
}

// maxField is the longest Signature, Signature-Input or digest field the
// package reads, its lines joined. A signature by a 4,096-bit key, its key
// ID and the parts it covers take well under 2 KiB, and common proxies
// refuse a header line past 8 KiB.
const maxField = 8 << 10

// Parse reads the signature of r: an RFC 9421 signature when r carries a
// Signature-Input field, else a draft-cavage one from its Signature field.
// A request with neither is refused with ErrUnsigned; any other refusal
// wraps ErrMalformed. Parse checks only that the signature is well formed;
// Verify checks the rest.
//
// A draft-cavage Signature field must be one field of at most 8 KiB, a
// comma-separated list of name="value" parameters, each named once, with
// created and expires also allowed as bare integers. It must hold a
// non-empty keyId and a base64 signature, and a headers list naming each
// part once. Unknown parameters are ignored.
//
// RFC 9421 signatures are read by one profile. Signature-Input and
// Signature, each at most 8 KiB, must be structured dictionaries (RFC
// 9651) of exactly one member, under the same label: a request carrying
// two signatures is refused, not searched. The Signature-Input member is
// an inner list of components, each a string without parameters, named
// once: @method, @target-uri, @authority, @scheme, @request-target, @path,
// @query, or a header field by its lower-case name. Its parameters must
// hold keyid, a non-empty string, and created, an integer; expires, when
// given, is an integer and alg a string. Other parameters are kept in the
// signature base and otherwise ignored. The Signature member is a
// non-empty byte sequence.
func Parse(r Request) (Signature, error) {
	if inputs := r.Header.Values("Signature-Input"); len(inputs) > 0 {
		return parseRFC9421(inputs, r.Header.Values("Signature"))
	}
	fields := r.Header.Values("Signature")
	switch len(fields) {
	case 0:
		return Signature{}, ErrUnsigned
	case 1:
		return parseCavage(fields[0])
	default:
		return Signature{}, refuse(ErrMalformed, "more than one Signature field")
	}
}

// Verify checks s against r, the body r carried and key, at the time now.
// A nil key verifies nothing.
//
// Verify trusts key as given. A caller resolves the signature's key ID to
// a key and checks it before calling: in this library, a remote account's
// key reaches Verify only through activitypub.PublicKey.RSA with bounds of
// 2,048 and 4,096 bits, which refuses any other kind or size of key, and
// the caller checks that the key belongs to the sender.
//
// For a draft-cavage signature, it requires:
//
//   - an algorithm parameter that is absent, rsa-sha256 or hs2019, each
//     meaning RSASSA-PKCS1-v1_5 with SHA-256 (ErrAlgorithm);
//   - a headers list covering (request-target), host and date, and digest
//     when r is a POST or body is not empty (ErrCoverage);
//   - one Date field inside w around now, a created parameter, when given,
//     inside w too, and an expires parameter, when given, not before now
//     (ErrDate);
//   - when digest is covered, a Digest field that matches body, as
//     CheckLegacyDigest reads it (ErrDigest);
//   - a signature that verifies with key over the parts it covers, the
//     request target taken with Target's query and, failing that, without
//     it, since some servers sign the path alone (ErrSignature).
//
// The host covered is Target's host, and every other part is read from
// r.Header; a covered part r lacks is refused with ErrCoverage.
//
// For an RFC 9421 signature, it requires:
//
//   - an alg parameter that is absent or rsa-v1_5-sha256, which is
//     RSASSA-PKCS1-v1_5 with SHA-256 (ErrAlgorithm);
//   - @method and @target-uri covered, and content-digest when r is a POST
//     or body is not empty (ErrCoverage);
//   - created inside w around now, and expires, when given, after now
//     (ErrDate);
//   - when content-digest is covered, a Content-Digest field that matches
//     body, as CheckContentDigest reads it (ErrDigest);
//   - a signature that verifies with key over the signature base of RFC
//     9421 Section 2.5 (ErrSignature).
//
// The derived components are read from r.Method and r.Target, the host
// field from Target's host, and every other field from r.Header; a
// covered field r lacks is refused with ErrCoverage.
func (s Signature) Verify(r Request, body []byte, key *rsa.PublicKey, now time.Time, w Window) error {
	switch s.scheme {
	case Cavage:
		return s.verifyCavage(r, body, key, now, w)
	case RFC9421:
		return s.verifyRFC9421(r, body, key, now, w)
	default:
		return refuse(ErrMalformed, "no signature")
	}
}

// within reports whether t is inside w around now.
func within(t, now time.Time, w Window) bool {
	return !t.Before(now.Add(-w.Past)) && !t.After(now.Add(w.Future))
}
