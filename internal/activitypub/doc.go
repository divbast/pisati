// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package activitypub reads and writes the ActivityPub documents a small
// server exchanges with Mastodon, GoToSocial and their peers: actors,
// activities, notes and articles, and collections that give a count.
//
// Decode reads a document strictly. It refuses a body past a byte limit,
// nesting past a depth limit, an array past an item limit and a member
// name given twice at any level, before it reads a single member; it then
// checks the shape of every member it knows for the document's type, and
// ignores members it does not know. No JSON-LD processing happens: the
// @context of a received document is never read, so a document means what
// its plain JSON says. Encode writes the same types back, in a fixed member
// order, with one fixed @context.
//
// Every address in a document is an IRI, which ParseIRI accepts only as
// https, with a host that is not percent-encoded and does not end in a
// dot, without user information and without a port other than 443.
//
// The package does no I/O, keeps no state, reads no clock and logs nothing:
// its callers pass the limits and the bytes, and receive values or errors.
package activitypub
