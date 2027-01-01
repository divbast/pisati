// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package apdoc

import (
	"fmt"
	"html"
	"net/url"
	"time"

	"github.com/pisati-platform/pisati/internal/activitypub"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/federation"
)

// VerificationField is the name of the profile field that holds a blog's
// verification link.
const VerificationField = "Website"

// BlogActorInput is what a blog's actor is built from.
type BlogActorInput struct {
	// Addresses are the site's.
	Addresses federation.Addresses
	// Blog is the blog's public ID, which its addresses carry.
	Blog account.PublicID
	// Name is the blog's name: its preferredUsername, and the user part
	// of its handle.
	Name string
	// Title is the blog's title, shown as the account's name.
	Title string
	// DescriptionHTML is the blog's description, as HTML; "" for none.
	DescriptionHTML string
	// Home is the blog's home page.
	Home string
	// Verification is the blog's verification link, an https address;
	// "" for none.
	Verification string
	// Host is the site's host, the part of the handle after the @.
	Host string
	// KeyPEM is the actor's public key, in PEM.
	KeyPEM string
	// Published is when the blog was made.
	Published time.Time
}

// BlogActor returns the actor of a blog: a Person at the blog's actor
// address, found by its handle name@host, discoverable and indexable,
// that approves followers without asking, lets its own host attribute
// pages to it, and shows its verification link as a profile field linked
// with rel="me". It returns ErrInput when the blog, its name, the host or
// the key is empty, and ErrAddress for an address that is not an IRI.
func BlogActor(in BlogActorInput) (activitypub.Actor, error) {
	if in.Blog == (account.PublicID{}) || in.Name == "" || in.Host == "" || in.KeyPEM == "" {
		return activitypub.Actor{}, missing("a blog's actor needs the blog, its name, the host and a key")
	}
	a := in.Addresses
	var p iris
	id := p.parse("the actor", a.Actor(in.Blog))
	actor := activitypub.Actor{
		ID:                        id,
		Type:                      activitypub.Person,
		PreferredUsername:         in.Name,
		Webfinger:                 in.Name + "@" + in.Host,
		Name:                      in.Title,
		Summary:                   in.DescriptionHTML,
		URL:                       p.parse("the home page", in.Home),
		Inbox:                     p.parse("the inbox", a.Inbox(in.Blog)),
		Outbox:                    p.parse("the outbox", a.Outbox(in.Blog)),
		Followers:                 p.parse("the followers", a.Followers(in.Blog)),
		Following:                 p.parse("the following", a.Following(in.Blog)),
		SharedInbox:               p.parse("the shared inbox", a.SharedInbox()),
		PublicKey:                 activitypub.PublicKey{ID: p.parse("the key", a.Key(in.Blog)), Owner: id, PEM: in.KeyPEM},
		Published:                 in.Published,
		Discoverable:              activitypub.True,
		Indexable:                 activitypub.True,
		ManuallyApprovesFollowers: activitypub.False,
		AttributionDomains:        []string{in.Host},
	}
	if p.err != nil {
		return activitypub.Actor{}, p.err
	}
	if in.Verification != "" {
		u, err := url.Parse(in.Verification)
		if err != nil || u.Scheme != "https" || u.Host == "" {
			return activitypub.Actor{}, fmt.Errorf("%w: the verification link is not an https address", ErrAddress)
		}
		link := html.EscapeString(in.Verification)
		actor.Attachment = []activitypub.PropertyValue{{
			Name:  VerificationField,
			Value: `<a href="` + link + `" rel="me">` + link + `</a>`,
		}}
	}
	return actor, nil
}

// SiteActor returns the site's own actor: an Application at the site's
// actor address, named by the site's host, whose inbox is the shared
// inbox. It signs the site's fetches. It returns ErrInput when the host
// or the key is empty, and ErrAddress for addresses that are not IRIs.
func SiteActor(a federation.Addresses, host, keyPEM string) (activitypub.Actor, error) {
	if host == "" || keyPEM == "" {
		return activitypub.Actor{}, missing("the site's actor needs the host and a key")
	}
	var p iris
	id := p.parse("the site's actor", a.SiteActor())
	inbox := p.parse("the shared inbox", a.SharedInbox())
	actor := activitypub.Actor{
		ID:                id,
		Type:              activitypub.Application,
		PreferredUsername: host,
		Inbox:             inbox,
		SharedInbox:       inbox,
		PublicKey:         activitypub.PublicKey{ID: p.parse("the site's key", a.SiteKey()), Owner: id, PEM: keyPEM},
	}
	if p.err != nil {
		return activitypub.Actor{}, p.err
	}
	return actor, nil
}
