// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package federation

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
)

// The routes the web registers for ActivityPub. {blog} is a blog's public
// ID, {post} a post's, and {n} its object number.
const (
	PatternActor     = "/users/{blog}"
	PatternInbox     = "/users/{blog}/inbox"
	PatternOutbox    = "/users/{blog}/outbox"
	PatternFollowers = "/users/{blog}/followers"
	PatternFollowing = "/users/{blog}/following"
	PatternObject    = "/users/{blog}/posts/{post}/{n}"

	PathSiteActor         = "/actor"
	PathSharedInbox       = "/inbox"
	PathWebFinger         = "/.well-known/webfinger"
	PathNodeInfoWellKnown = "/.well-known/nodeinfo"
	PathNodeInfo          = "/nodeinfo/2.1"
)

const (
	usersPrefix = "/users/"
	postsPart   = "/posts/"
	keyFragment = "#main-key"
)

// ObjectNumber numbers the objects a blog has federated, from 1. The zero
// ObjectNumber is none, which ParseObjectNumber never returns.
type ObjectNumber struct {
	n int64
}

// ParseObjectNumber returns n as an ObjectNumber, or false for n below 1.
func ParseObjectNumber(n int64) (ObjectNumber, bool) {
	if n < 1 {
		return ObjectNumber{}, false
	}
	return ObjectNumber{n: n}, true
}

// Int64 returns the number; 0 for the zero ObjectNumber.
func (o ObjectNumber) Int64() int64 {
	return o.n
}

// Next returns the number after o; the largest number stays as it is,
// which no site reaches.
func (o ObjectNumber) Next() ObjectNumber {
	if o.n == math.MaxInt64 {
		return o
	}
	return ObjectNumber{n: o.n + 1}
}

// ObjectRef is what a post's object address names.
type ObjectRef struct {
	// Blog is the public ID of the blog the object was sent from.
	Blog account.PublicID
	// Post is the post's public ID.
	Post account.PublicID
	// Number is the object's number.
	Number ObjectNumber
}

// ErrOrigin is an origin NewAddresses refuses. Its message never holds
// the origin.
var ErrOrigin = errors.New("the site's address must be https, a name, and nothing after it")

// Addresses gives every ActivityPub address of one site, as the text
// that goes in a document, and reads its own back. The zero Addresses is
// not usable: NewAddresses makes one.
type Addresses struct {
	origin string
}

// NewAddresses returns the Addresses of the site at origin, such as
// https://example.social: https, a host, and no port, user, path, query
// or fragment. It returns ErrOrigin for any other.
func NewAddresses(origin string) (Addresses, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.Port() != "" || u.User != nil ||
		u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" ||
		u.ForceQuery || strings.HasSuffix(origin, "/") || strings.HasSuffix(origin, "?") ||
		strings.HasSuffix(origin, "#") || u.Host != strings.ToLower(u.Host) {
		return Addresses{}, ErrOrigin
	}
	return Addresses{origin: origin}, nil
}

// SiteActor is the site's own actor.
func (a Addresses) SiteActor() string { return a.origin + PathSiteActor }

// SiteKey is the site actor's key.
func (a Addresses) SiteKey() string { return a.SiteActor() + keyFragment }

// SharedInbox is the inbox every actor of the site shares.
func (a Addresses) SharedInbox() string { return a.origin + PathSharedInbox }

// Actor is the actor of the blog with public ID b.
func (a Addresses) Actor(b account.PublicID) string { return a.origin + usersPrefix + b.String() }

// Key is the blog actor's key.
func (a Addresses) Key(b account.PublicID) string { return a.Actor(b) + keyFragment }

// Inbox is the blog actor's inbox.
func (a Addresses) Inbox(b account.PublicID) string { return a.Actor(b) + "/inbox" }

// Outbox is the blog actor's outbox.
func (a Addresses) Outbox(b account.PublicID) string { return a.Actor(b) + "/outbox" }

// Followers is the blog actor's followers collection.
func (a Addresses) Followers(b account.PublicID) string { return a.Actor(b) + "/followers" }

// Following is the blog actor's following collection.
func (a Addresses) Following(b account.PublicID) string { return a.Actor(b) + "/following" }

// Object is the address of the object that post p, sent from blog b,
// has as number n.
func (a Addresses) Object(b, p account.PublicID, n ObjectNumber) string {
	return a.Actor(b) + postsPart + p.String() + "/" + strconv.FormatInt(n.n, 10)
}

// CreateID is the ID of the Create of object. A second delivery carries
// the same ID. Nothing is served at it.
func (Addresses) CreateID(object string) string { return object + "#create" }

// UpdateID is the ID of the Update of object that saved the public
// revision at at, to the millisecond.
func (Addresses) UpdateID(object string, at time.Time) string {
	return object + "#update-" + strconv.FormatInt(at.UnixMilli(), 10)
}

// DeleteID is the ID of the Delete of object.
func (Addresses) DeleteID(object string) string { return object + "#delete" }

// AcceptID is the ID of the Accept that actor answers the follow with.
func (Addresses) AcceptID(actor, follow string) string {
	return actor + "#accept-" + followHash(follow)
}

// RejectID is the ID of the Reject that actor answers the follow with.
func (Addresses) RejectID(actor, follow string) string {
	return actor + "#reject-" + followHash(follow)
}

// ActorUpdateID is the ID of the Update of actor made at at, the blog's
// change or its key's rotation, to the millisecond.
func (Addresses) ActorUpdateID(actor string, at time.Time) string {
	return actor + "#update-" + strconv.FormatInt(at.UnixMilli(), 10)
}

// ActorDeleteID is the ID of the Delete of actor.
func (Addresses) ActorDeleteID(actor string) string { return actor + "#delete" }

// followHash is the first 16 bytes of the SHA-256 of the follow's ID, in
// hex.
func followHash(follow string) string {
	sum := sha256.Sum256([]byte(follow))
	return hex.EncodeToString(sum[:16])
}

// ParseActor returns the blog whose actor address is iri, or false for
// any other text: another origin, a fragment, a query or a trailing slash
// among them.
func (a Addresses) ParseActor(iri string) (account.PublicID, bool) {
	rest, ok := strings.CutPrefix(iri, a.origin+usersPrefix)
	if !ok {
		return account.PublicID{}, false
	}
	return account.ParsePublicID(rest)
}

// IsSiteActor reports whether iri is the site's actor address exactly.
func (a Addresses) IsSiteActor(iri string) bool {
	return iri == a.SiteActor()
}

// ParseObject returns what the object address iri names, or false for
// any other text, number 0 and a number with a sign or a leading zero
// among them.
func (a Addresses) ParseObject(iri string) (ObjectRef, bool) {
	rest, ok := strings.CutPrefix(iri, a.origin+usersPrefix)
	if !ok {
		return ObjectRef{}, false
	}
	blogPart, rest, ok := strings.Cut(rest, postsPart)
	if !ok {
		return ObjectRef{}, false
	}
	postPart, numPart, ok := strings.Cut(rest, "/")
	if !ok {
		return ObjectRef{}, false
	}
	b, ok := account.ParsePublicID(blogPart)
	if !ok {
		return ObjectRef{}, false
	}
	p, ok := account.ParsePublicID(postPart)
	if !ok {
		return ObjectRef{}, false
	}
	n, ok := parseNumber(numPart)
	if !ok {
		return ObjectRef{}, false
	}
	return ObjectRef{Blog: b, Post: p, Number: n}, true
}

// parseNumber reads the decimal spelling FormatInt gives: digits alone,
// no leading zero, from 1.
func parseNumber(s string) (ObjectNumber, bool) {
	if s == "" || s[0] == '0' || s[0] == '+' || s[0] == '-' {
		return ObjectNumber{}, false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return ObjectNumber{}, false
	}
	return ParseObjectNumber(n)
}
