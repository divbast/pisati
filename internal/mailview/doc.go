// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package mailview writes the words and looks of every message Pisati
// sends: account mail as plain text, in the words of the catalogue
// internal/web/msg ([Account], [Admin]); a blog's confirmations, in its
// newsletter's format ([Blog]); and newsletters ([Newsletter]), once for
// every subscriber, then each subscriber's own copy ([Snapshot.For]).
//
// HTML mail is one column on the system's fonts, in the blog's colours
// for the light scheme and the dark one, with every style inlined into
// the element it styles, by douceur's inliner, but the block a mail client
// reads when it asks for the dark scheme, which stays in the head. Its
// text part is made from the HTML by k3a/html2text, each link kept as
// its text and its address. Every text part is laid out as format=flowed
// (mailkit.EncodeFlowed).
//
// Nothing here sends a message or reads the database.
package mailview
