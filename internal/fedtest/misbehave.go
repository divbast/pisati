// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package fedtest

import (
	"time"

	"github.com/pisati-platform/pisati/internal/activitypub/webfinger"
)

// Each method here switches on one way the account misbehaves, from then
// on. They may be combined.

// WrongID makes the account's actor name an id other than the address it
// is served at: another address on the same server. A GoToSocial stub
// still names the actor's own address; StubNames changes that.
func (a *Account) WrongID() { a.change(func(b *behaviour) { b.wrongID = true }) }

// RedirectTo makes the account's actor, and its key's own address once
// GoToSocialKey is set, answer 302 to addr.
func (a *Account) RedirectTo(addr string) { a.change(func(b *behaviour) { b.redirect = addr }) }

// Slow makes everything the account answers, its WebFinger descriptor and
// its inbox included, wait d first.
func (a *Account) Slow(d time.Duration) { a.change(func(b *behaviour) { b.slow = d }) }

// KeyGone makes the key's address answer 410 Gone: the actor's, or the
// key's own once GoToSocialKey is set.
func (a *Account) KeyGone() { a.change(func(b *behaviour) { b.keyGone = true }) }

// DocumentStatus makes the account's actor, and its key's own address once
// GoToSocialKey is set, answer code with no document.
func (a *Account) DocumentStatus(code int) { a.change(func(b *behaviour) { b.status = code }) }

// InboxStatus makes the account's inbox answer code to a request whose
// signature verifies.
func (a *Account) InboxStatus(code int) { a.change(func(b *behaviour) { b.inboxStatus = code }) }

// InboxAt makes the account's actor name addr as its inbox.
func (a *Account) InboxAt(addr string) { a.change(func(b *behaviour) { b.inboxAt = addr }) }

// KeyElsewhere makes the account's actor list a key on another server.
func (a *Account) KeyElsewhere() { a.change(func(b *behaviour) { b.keyElsewhere = true }) }

// NoKeyBackLink makes the account's actor list another key than the one
// the account signs with, so that the key's owner does not list it back.
// A GoToSocial stub still names the key it is served for.
func (a *Account) NoKeyBackLink() { a.change(func(b *behaviour) { b.noBackLink = true }) }

// GoToSocialKey makes the account's key ID its actor's /main-key, as
// GoToSocial's is, served as a stub: an actor document whose id is the
// actor's, not the key's address, and whose key is the one served for.
func (a *Account) GoToSocialKey() { a.change(func(b *behaviour) { b.stub = true }) }

// ServeAs makes the account's documents carry mediaType as their
// Content-Type, in place of application/activity+json.
func (a *Account) ServeAs(mediaType string) { a.change(func(b *behaviour) { b.mediaType = mediaType }) }

// SelfLink makes the account's WebFinger descriptor name addr as its
// ActivityPub document, in place of its actor.
func (a *Account) SelfLink(addr string) { a.change(func(b *behaviour) { b.selfLink = addr }) }

// StubNames makes the account's GoToSocial stub name addr as its id, in
// place of the actor's address.
func (a *Account) StubNames(addr string) { a.change(func(b *behaviour) { b.stubNames = addr }) }

// AuthorizedFetch makes the account's documents answer 401 to a GET whose
// signature does not verify, as a server that requires signed fetches
// does. Its WebFinger descriptor stays public.
func (a *Account) AuthorizedFetch() { a.change(func(b *behaviour) { b.authorizedFetch = true }) }

// WebFingerRedirectTo makes the account's WebFinger descriptor answer 302
// to addr.
func (a *Account) WebFingerRedirectTo(addr string) {
	a.change(func(b *behaviour) { b.webfingerRedirect = addr })
}

// ListsKey makes the account's actor list keyID as its key, with the
// account's own public key.
func (a *Account) ListsKey(keyID string) { a.change(func(b *behaviour) { b.listsKey = keyID }) }

// FollowLinks makes the account's WebFinger descriptor carry links in
// place of its remote-follow link, after its profile and self links: a
// server that publishes FEP-3b86's Follow intent, or a template that is
// not safe to follow.
func (a *Account) FollowLinks(links ...webfinger.Link) {
	a.change(func(b *behaviour) { b.links = append([]webfinger.Link{}, links...) })
}
