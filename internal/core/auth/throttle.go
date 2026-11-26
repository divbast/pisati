// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package auth

import (
	"math"
	"time"
)

// ThrottlePolicy says how long a sign-in attempt waits after failed ones,
// so that guessing is slow and nothing ever locks an account for good.
// After Free failures in a row, the next attempt waits First, and each
// further failure doubles the wait, up to Cap. Failures are forgotten
// once Memory has passed since the last one. The wait is answered at once
// ("try again in…"), never slept.
//
// AccountThrottle and DeviceThrottle are the policies Pisati uses. The
// zero ThrottlePolicy forgets every failure at once, so it throttles
// nothing.
type ThrottlePolicy struct {
	Free               int
	First, Cap, Memory time.Duration
}

// AccountThrottle returns the policy for an account's own counter, which
// judges a browser that has not signed in to the account before: 5
// failures free, then 2 s, doubling up to 5 minutes, forgotten 24 hours
// after the last failure.
func AccountThrottle() ThrottlePolicy {
	return ThrottlePolicy{Free: 5, First: 2 * time.Second, Cap: 5 * time.Minute, Memory: 24 * time.Hour}
}

// DeviceThrottle returns the policy for a device cookie's counter, which
// judges a browser that has signed in to the account before: 10 failures
// free, then as AccountThrottle.
func DeviceThrottle() ThrottlePolicy {
	return ThrottlePolicy{Free: 10, First: 2 * time.Second, Cap: 5 * time.Minute, Memory: 24 * time.Hour}
}

// Failures are a counter's failed attempts in a row: how many, and when
// the last was. The zero Failures is none. The caller resets a counter to
// the zero Failures when an attempt it judged succeeds.
type Failures struct {
	Count int
	Last  time.Time
}

// Admit reports whether an attempt at now, after the failures f, may be
// judged; when it may not, retryAfter is what is left of its wait, which
// is never more than Cap. Once that has passed, Admit admits an attempt
// with the same f.
//
// A Last after now, as when the clock has moved back, is not waited for:
// the failures still count, and the next one, which Fail dates now,
// starts its wait, so that no wait lasts longer than Cap.
func (p ThrottlePolicy) Admit(f Failures, now time.Time) (retryAfter time.Duration, admitted bool) {
	wait := p.wait(p.standing(f, now))
	if wait <= 0 || f.Last.After(now) {
		return 0, true
	}
	if left := wait - now.Sub(f.Last); left > 0 {
		return left, false
	}
	return 0, true
}

// Fail returns f with one more failure, at now: an attempt that Admit
// admitted, and that failed. Failures that Memory has forgotten count as
// none, so the new count starts again from 1.
func (p ThrottlePolicy) Fail(f Failures, now time.Time) Failures {
	n := p.standing(f, now)
	// Saturated, as a count that wrapped below zero would be free.
	if n < math.MaxInt {
		n++
	}
	return Failures{Count: n, Last: now}
}

// standing returns how many of f's failures still count at now: none once
// Memory has passed since the last, and never fewer than none, as a
// damaged count might be.
func (p ThrottlePolicy) standing(f Failures, now time.Time) int {
	if since(f.Last, now) >= p.Memory {
		return 0
	}
	return max(f.Count, 0)
}

// wait returns how long the attempt after n failures waits: nothing for
// the first Free, then First, doubled for each failure past Free+1, and
// never more than Cap. It compares First with Cap halved as often as the
// wait would double, so that no count overflows the wait: when First is
// no more than that, First doubled as often is no more than Cap.
func (p ThrottlePolicy) wait(n int) time.Duration {
	if n <= p.Free {
		return 0
	}
	doublings := n - p.Free - 1
	// Below zero only when n-Free overflowed, for a Free far below zero.
	if doublings < 0 || p.First > p.Cap>>doublings {
		return p.Cap
	}
	return p.First << doublings
}
