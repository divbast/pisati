// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package httpsig signs HTTP requests and checks the signatures and body
// digests that fediverse servers put on theirs.
//
// It sends draft-cavage-http-signatures-12 signatures with RSA and SHA-256,
// over (request-target), host, date and, on a request with a body, the
// Digest field (RFC 3230), which is the profile Mastodon and GoToSocial
// send and accept. It reads draft-cavage signatures, refusing any that do
// not cover the target, the host and the date, and the digest of a body.
//
// Every refusal wraps one of the package's errors, so a caller can tell an
// unsigned request from a bad one without reading text. No error repeats
// the text of a header or a body: what a request carries is the sender's,
// and a caller may log the error.
//
// The package does no I/O, keeps no state, reads no clock and logs nothing:
// a caller passes the time, the window and the key, and finds the key named
// by a signature itself.
package httpsig
