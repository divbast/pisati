// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package webfinger

import (
	"encoding/json/v2"
	"errors"

	"github.com/pisati-platform/pisati/internal/activitypub"
)

const (
	// ContentType is the media type of a JSON resource descriptor.
	ContentType = "application/jrd+json"

	// RelSelf is the link relation of the account's ActivityPub document.
	RelSelf = "self"
	// RelProfile is the link relation of the account's profile page.
	RelProfile = "http://webfinger.net/rel/profile-page"
	// RelSubscribe is the link relation of a remote-follow template, in
	// which "{uri}" stands for the address to follow.
	RelSubscribe = "http://ostatus.org/schema/1.0/subscribe"
	// RelFollowIntent is the link relation of an activity-intent template
	// for a Follow (FEP-3b86).
	RelFollowIntent = "https://w3id.org/fep/3b86/Follow"
)

// ErrJRD is returned by Decode for a descriptor whose members have the
// wrong shape, and by Encode for one that cannot be written (text that is
// not valid UTF-8).
var ErrJRD = errors.New("webfinger: bad resource descriptor")

// descriptorLimits bound a descriptor read from a server: 64 KiB, the
// size of a WebFinger answer, with the depth and items of a fetched
// document.
func descriptorLimits() activitypub.Limits {
	l := activitypub.DefaultLimits()
	l.MaxBytes = 64 << 10
	return l
}

// JRD is a JSON resource descriptor (RFC 7033): what a server knows about
// a resource. The zero JRD is an empty descriptor.
type JRD struct {
	Subject string
	Aliases []string
	Links   []Link
}

// Link is one link of a descriptor. An empty member is absent.
type Link struct {
	Rel      string
	Type     string
	Href     string
	Template string
}

type jrdWire struct {
	Subject string     `json:"subject,omitempty"`
	Aliases []string   `json:"aliases,omitempty"`
	Links   []linkWire `json:"links,omitempty"`
}

type linkWire struct {
	Rel      string `json:"rel,omitempty"`
	Type     string `json:"type,omitempty"`
	Href     string `json:"href,omitempty"`
	Template string `json:"template,omitempty"`
}

// Encode writes d as JSON, members in a fixed order, empty members left
// out. It returns ErrJRD when d holds text that is not valid UTF-8.
func Encode(d JRD) ([]byte, error) {
	w := jrdWire{Subject: d.Subject, Aliases: d.Aliases}
	for _, l := range d.Links {
		w.Links = append(w.Links, linkWire(l))
	}
	b, err := json.Marshal(w, json.Deterministic(true))
	if err != nil {
		return nil, ErrJRD
	}
	return b, nil
}

// Decode reads a descriptor strictly. It first checks data with
// activitypub.CheckJSON under limits of 64 KiB, 32 levels and 1,000
// entries to an array, and returns that function's error for a body that
// fails it. It then reads the members it knows: a member of the wrong
// shape returns ErrJRD, and members it does not know are ignored. An error
// never repeats text from data.
func Decode(data []byte) (JRD, error) {
	if err := activitypub.CheckJSON(data, descriptorLimits()); err != nil {
		return JRD{}, err
	}
	var w jrdWire
	if err := json.Unmarshal(data, &w); err != nil {
		return JRD{}, ErrJRD
	}
	d := JRD{Subject: w.Subject, Aliases: w.Aliases}
	if len(d.Aliases) == 0 {
		d.Aliases = nil
	}
	for _, l := range w.Links {
		d.Links = append(d.Links, Link(l))
	}
	return d, nil
}

// Self returns the address of the account's ActivityPub document: the
// href of the first link of rel "self" with an ActivityPub media type.
func (d JRD) Self() (string, bool) {
	for _, l := range d.Links {
		if l.Rel == RelSelf && l.Href != "" && activitypub.IsDocumentType(l.Type) {
			return l.Href, true
		}
	}
	return "", false
}

// FollowTemplate returns the template a remote follow goes to: that of the
// first link of rel RelFollowIntent, else that of the first of rel
// RelSubscribe.
func (d JRD) FollowTemplate() (string, bool) {
	for _, rel := range [...]string{RelFollowIntent, RelSubscribe} {
		for _, l := range d.Links {
			if l.Rel == rel && l.Template != "" {
				return l.Template, true
			}
		}
	}
	return "", false
}
