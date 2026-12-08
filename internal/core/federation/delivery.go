// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package federation

import "time"

// DeadAfter is how long a server's deliveries fail before it loses its
// followers, as Mastodon marks a server unavailable after 7 days.
const DeadAfter = 7 * 24 * time.Hour

// Outcome is what an inbox's answer to a delivery means. The zero Outcome
// is none: Answer never returns it.
type Outcome uint8

// The outcomes.
const (
	// Delivered: the inbox took the activity.
	Delivered Outcome = iota + 1
	// Final: the inbox refused the activity, and would refuse it again.
	Final
	// Retry: the delivery may succeed later.
	Retry
)

// Answer returns what the HTTP status an inbox answered a delivery with
// means: Delivered for a 2xx; Final for a 4xx but 401, 408 and 429;
// Retry for any other, a redirect among them, since a delivery follows
// none.
func Answer(status int) Outcome {
	switch {
	case status >= 200 && status <= 299:
		return Delivered
	// As Mastodon: a 401 may be a key the inbox has not fetched yet, a
	// 408 a timeout and a 429 a limit, each of which passes.
	case status == 401 || status == 408 || status == 429:
		return Retry
	case status >= 400 && status <= 499:
		return Final
	}
	return Retry
}

// HostDead reports whether a server failing since failingSince is dead
// at now. The zero failingSince is a server that is not failing.
func HostDead(failingSince, now time.Time) bool {
	return !failingSince.IsZero() && now.Sub(failingSince) >= DeadAfter
}
