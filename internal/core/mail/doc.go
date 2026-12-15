// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package mail holds Pisati's rules for mail, as pure functions that take
// values and return decisions as data: what a blog's newsletter settings
// may hold ([Settings]); whether a blog offers subscriptions, and why one
// is paused ([Offers], [Paused]); when a newsletter is queued and whether
// it goes when its hold ends ([QueueAt], [AtHoldEnd]); what a relay's
// reply means for a recipient, and when refusals remove a subscriber
// ([Judge], [Refusals]); which accounts receive which kind of message
// ([Receives]); what changing an account's address does
// ([PlanChange]); who a message goes from and to, and the header fields
// its kind carries ([AccountEnvelope], [BlogEnvelope], [CleanSubject]);
// a post's HTML made fit for mail, and its excerpt ([Content],
// [Excerpt]); a message's HTML made ready for a converter to plain text
// ([TextFormOf]); the colours of an HTML message ([PaletteFor]); and a cell
// of an exported CSV file ([CSVCell]). It does no I/O, reads no clock and
// logs nothing.
package mail
