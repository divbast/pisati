// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package webfinger reads and writes the WebFinger (RFC 7033) documents a
// small federated server exchanges: the handle of an account, the resource
// a lookup names, and the JSON resource descriptor that answers it.
//
// A Handle is parsed as the mention parser of a post reads it, so the same
// text is a handle in both places. A resource is either an account (acct:)
// or the https address of a page. Decode reads a descriptor strictly: it
// refuses a body past 64 KiB, nesting past 32 levels, an array past 1,000
// entries and a member name given twice, before it reads a single member.
//
// Every error is a bare sentinel or one of the activitypub package's
// limit errors, and none repeats text from the input, so a caller may log
// it. The package does no I/O, keeps no state, reads no clock and logs
// nothing.
package webfinger
