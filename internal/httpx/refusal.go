// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package httpx

import "net/http"

// Refusal is why a middleware of this package refuses a request before
// any handler runs, which a Refuser answers. The zero Refusal is none.
type Refusal uint8

// The refusals.
const (
	// RefusedCrossOrigin is a request from another origin, as CrossOrigin
	// refuses it: 403.
	RefusedCrossOrigin Refusal = iota + 1
	// RefusedTooLarge is a body past its route's limit, as BodyLimit and
	// RefuseTooLarge refuse it: 413.
	RefusedTooLarge
	// RefusedTooMany is a client past one of a Limiter's budgets: 429.
	RefusedTooMany
)

// Status returns the HTTP status that answers why: 0 for the zero
// Refusal and any value that is none of the refusals.
func (why Refusal) Status() int {
	switch why {
	case RefusedCrossOrigin:
		return http.StatusForbidden
	case RefusedTooLarge:
		return http.StatusRequestEntityTooLarge
	case RefusedTooMany:
		return http.StatusTooManyRequests
	}
	return 0
}

// Refuser answers a request that a middleware of this package refuses,
// once the middleware has set the headers its refusal carries: the
// limiter's Retry-After, and Cache-Control: no-store where the refusal
// answers that request or client alone. It writes the status why.Status
// gives, with a body of its own, as the site writes its page for that
// status, so that a person refused sees the site's own words.
type Refuser interface {
	Refuse(w http.ResponseWriter, r *http.Request, why Refusal)
}
