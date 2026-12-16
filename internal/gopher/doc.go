// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package gopher reads Gopher requests and writes Gopher answers, as RFC
// 1436 and Gopher+ (University of Minnesota, 30 July 1993) define them,
// with one departure: all text is UTF-8, where the two documents name
// ASCII and ISO Latin-1.
//
// ParseRequest turns one request line into a Request: a selector, search
// words and what the client asks for, an Ask. Encode writes an Answer to
// that ask: a plain request gets RFC 1436 framing, with lines ended by
// CRLF, leading dots doubled and a final line holding a dot; a Gopher+
// request gets a header stating the answer's length in bytes, or "--1"
// and a period-ended error.
//
// The package does no I/O and keeps no state: bytes in, values out, and
// values in, bytes out. Every menu line it writes is marked as a Gopher+
// item. No answer it writes, but a Document, holds a control character
// other than the line breaks it writes itself and the tabs that separate
// an item's fields or stand in text, so nothing a writer types can reach
// a reader's terminal as a command. A Document's bytes are written as
// they are, so keeping them safe is the caller's task. It imports the
// standard library alone, so that it can be used by any program.
package gopher
