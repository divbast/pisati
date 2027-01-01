// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package apdoc builds the ActivityPub documents Pisati sends to other
// servers: each blog's actor and the site's actor, a post as an Article
// or a Note, the activities that carry them, a collection's count, and
// a post's HTML made fit for other servers. Every address comes from
// federation.Addresses, so a document names what the site serves.
//
// It reads no clock and does no I/O: the caller passes the times, the
// addresses and the keys. Each builder returns a document or an error,
// never both; no error repeats the text it was given.
package apdoc

import (
	"errors"
	"fmt"

	"github.com/pisati-platform/pisati/internal/activitypub"
)

// The errors the builders return. An error wrapping ErrAddress also
// wraps activitypub.ErrIRI.
var (
	ErrInput   = errors.New("apdoc: an input the document needs is empty or of the wrong kind")
	ErrAddress = errors.New("apdoc: an address the document cannot hold")
	ErrTooDeep = errors.New("apdoc: HTML nested deeper than the parser allows")
)

// missing is the error for an input the document needs, named by what.
func missing(what string) error {
	return fmt.Errorf("%w: %s", ErrInput, what)
}

// iris turns the addresses of one document into IRIs, keeping the first
// error, so a builder checks once after reading them all.
type iris struct {
	err error
}

// parse returns s as an IRI; after the first refusal it returns the zero
// IRI and keeps that refusal, which names what without repeating s.
func (p *iris) parse(what, s string) activitypub.IRI {
	if p.err != nil {
		return activitypub.IRI{}
	}
	i, err := activitypub.ParseIRI(s)
	if err != nil {
		p.err = fmt.Errorf("%w: %s: %w", ErrAddress, what, err)
	}
	return i
}

// public is the IRI of the public collection.
func (p *iris) public() activitypub.IRI {
	return p.parse("the public collection", activitypub.Public)
}
