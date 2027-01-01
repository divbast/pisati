// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package apitoken

import (
	"fmt"
	"time"

	"github.com/pisati-platform/pisati/internal/core/closed"
)

// LongestLife is the longest a token may last from when it is made: an
// absolute end, a little longer than the longest Life offered.
const LongestLife = 366 * 24 * time.Hour

// Life is how long a token lasts from when it is made, of the lives the
// token page offers. The zero Life is unspecified, and End panics on it.
type Life uint8

// The lives offered.
const (
	// Life30Days is 30 days.
	Life30Days Life = iota + 1
	// Life90Days is 90 days, the one the token page ticks.
	Life90Days
	// Life1Year is 365 days.
	Life1Year
)

// String spells l as its days, as the token page's form does: "30",
// "90" or "365"; "" for any other value.
func (l Life) String() string {
	switch l {
	case Life30Days:
		return "30"
	case Life90Days:
		return "90"
	case Life1Year:
		return "365"
	}
	return ""
}

// ParseLife returns the Life that String spells as s, and true; or the
// zero Life and false when none does.
func ParseLife(s string) (Life, bool) {
	return closed.Parse(s, Life30Days)
}

// End returns when a token made at from with life l ends: l's days
// later, each of 24 hours. It panics when l is not one of the constants,
// a bug in the caller.
func (l Life) End(from time.Time) time.Time {
	var days time.Duration
	switch l {
	case Life30Days:
		days = 30
	case Life90Days:
		days = 90
	case Life1Year:
		days = 365
	default:
		panic(fmt.Sprintf("apitoken: life %d is not one of the lives", l))
	}
	return from.Add(days * 24 * time.Hour)
}
