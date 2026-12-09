// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package activitypub

// Limits bound the work Decode does on one document. The zero value admits
// nothing: every document is refused.
type Limits struct {
	// MaxBytes is the most bytes a document may hold.
	MaxBytes int
	// MaxDepth is the most levels of objects and arrays nested in one
	// another; the document's own object is the first level.
	MaxDepth int
	// MaxItems is the most entries one JSON array may hold.
	MaxItems int
}

const (
	fetchedBytes = 1 << 20   // a fetched document, as Mastodon's 1 MB
	inboxBytes   = 256 << 10 // a received activity, a few KiB in practice
	maxDepth     = 32        // an activity nests 3 or 4 levels
	maxItems     = 1000      // to, cc and tag hold a few entries
)

// DefaultLimits are the limits for a fetched document, such as an actor:
// 1 MiB, 32 levels and 1,000 items in an array.
func DefaultLimits() Limits {
	return Limits{MaxBytes: fetchedBytes, MaxDepth: maxDepth, MaxItems: maxItems}
}

// InboxLimits are the limits for an activity a server posts to an inbox:
// 256 KiB, and the depth and items of DefaultLimits.
func InboxLimits() Limits {
	return Limits{MaxBytes: inboxBytes, MaxDepth: maxDepth, MaxItems: maxItems}
}
