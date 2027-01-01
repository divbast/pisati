// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package apitoken

import (
	"fmt"
	"time"

	"github.com/pisati-platform/pisati/internal/core/closed"
)

// The limits on an account's tokens and their records.
const (
	// MaxLive is the most live tokens an account may hold.
	MaxLive = 25
	// LastUseEvery is how stale a token's stored last use may grow
	// before a use writes it again, so that a read is not a write on
	// every call.
	LastUseEvery = 10 * time.Minute
	// KeptAfterEnd is how long a token's record is kept after it ended
	// or expired, so that a late use of it can be logged.
	KeptAfterEnd = 30 * 24 * time.Hour
	// RefusedLogEvery is how often, at most, a refused use of one ended
	// token is written to its account's security log.
	RefusedLogEvery = 24 * time.Hour
)

// EndedWhy is why a token was ended before its end date. The zero
// EndedWhy, NotEnded, is a token nobody ended.
type EndedWhy uint8

// The reasons a token is ended.
const (
	// NotEnded is a token nobody ended: it lasts until its end date.
	NotEnded EndedWhy = iota
	// EndedRevoked is a token its writer revoked.
	EndedRevoked
	// EndedReset is a token ended, with all its account's others, by a
	// recovery or reset of the account.
	EndedReset
)

// String spells why as the database does: "revoked" or "reset"; "" for
// NotEnded and any other value.
func (why EndedWhy) String() string {
	switch why {
	case EndedRevoked:
		return "revoked"
	case EndedReset:
		return "reset"
	case NotEnded:
	}
	return ""
}

// ParseEndedWhy returns the EndedWhy that String spells as s, and true;
// or NotEnded and false when none does.
func ParseEndedWhy(s string) (EndedWhy, bool) {
	return closed.Parse(s, EndedRevoked)
}

// Standing is whether a token works at a time, or how it ended. The zero
// Standing is unspecified; StandingAt never returns it.
type Standing uint8

// The standings.
const (
	// Live is a token that works.
	Live Standing = iota + 1
	// Expired is a token past its end date.
	Expired
	// Revoked is a token its writer revoked.
	Revoked
	// EndedByReset is a token a recovery or reset of its account ended.
	EndedByReset
)

// StandingAt returns a token's standing at now: one that expires at
// expires, and that was ended at endedAt for why, or never ended when
// endedAt is the zero time and why is NotEnded. The ending that came
// first decides: a token ended before its end date is Revoked or
// EndedByReset, and one that reached its end date first, at its own
// second, is Expired. An ended token is never Live again, whatever now
// is.
//
// It panics when endedAt and why disagree, one saying the token ended
// and the other not, and when why is not one of the constants: each is
// a bug in the caller.
func StandingAt(now, expires, endedAt time.Time, why EndedWhy) Standing {
	var ended Standing
	switch why {
	case NotEnded:
		if !endedAt.IsZero() {
			panic("apitoken: a token ended at a time, but for no reason")
		}
		if now.Before(expires) {
			return Live
		}
		return Expired
	case EndedRevoked:
		ended = Revoked
	case EndedReset:
		ended = EndedByReset
	default:
		panic(fmt.Sprintf("apitoken: %d is not one of the reasons a token ends", why))
	}
	if endedAt.IsZero() {
		panic("apitoken: a token ended for a reason, but at no time")
	}
	if endedAt.Before(expires) {
		return ended
	}
	return Expired
}
