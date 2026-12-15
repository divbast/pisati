// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package plaintext lays a post's cleaned HTML out as plain text, 70
// columns wide, for readers that show text alone, such as Gopher
// clients, which run in a terminal. It does no I/O and holds no visitor
// text: the caller passes the words for pictures, sound, film and frames.
package plaintext
