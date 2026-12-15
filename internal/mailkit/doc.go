// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package mailkit holds the parts of sending mail that are pure functions
// of their input: they do no I/O, keep no state, read no clock and log
// nothing.
//
// [ParseAddress] reads one mail address as a person types it into a form,
// refuses what a sender should not use, and gives it in the one spelling
// that is sent ([Address.String]) and the one that compares equal for
// every way of writing it ([Address.Fold]).
//
// [EncodeFlowed] and [DecodeFlowed] lay plain text out as RFC 3676
// format=flowed and read it back. [ParseReply] reads an SMTP reply and
// its enhanced status code, and [Reply.Class] says whether it accepts,
// refuses for now or refuses for good. [ListID], [ListUnsubscribe],
// [OneClickPost], [IsOneClick] and [MessageID] write the headers of a
// mailing list's message and read its one-click unsubscribe form.
//
// The package imports only the standard library and two packages of the
// Go project's x/ modules: x/net's IDNA and x/text's Unicode
// normalisation.
package mailkit
