// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package throttle

import (
	"math"
	"time"
)

// Policy says how long an attempt waits after failed ones, so that
// guessing is slow and nothing is ever refused for good. After Free
// failures in a row, the next attempt waits First, and each further
// failure doubles the wait, up to Cap. Failures are forgotten once Memory
// has passed since the last one. The wait is answered at once ("try
// again in…"), never slept.
//
// Distrust is for a device's policy alone, and New refuses it in a
// subject's, which must leave it 0: once a device's failures in a row
// reach it, the device is trusted no longer, and is judged as a device
// with no record is, by the subject's counter, until its record goes.
// Those failures are not forgotten for this, as they are for the wait, so
// a device stays distrusted however long ago they were. 0 is never.
//
// SubjectPolicy and DevicePolicy return the package's default policies.
// The zero Policy forgets every failure at once, so it throttles nothing.
type Policy struct {
	Free               int
	First, Cap, Memory time.Duration
	Distrust           int
}

// SubjectPolicy returns the default policy for a subject's own counter,
// which judges an attempt from a device that has not succeeded for the
// subject before: 5 failures free, then 2 s, doubling up to 5 minutes,
// forgotten 24 hours after the last failure.
func SubjectPolicy() Policy {
	return Policy{Free: 5, First: 2 * time.Second, Cap: 5 * time.Minute, Memory: 24 * time.Hour}
}

// DevicePolicy returns the default policy for a device's own counter,
// which judges an attempt from a device that has succeeded for the
// subject before: 10 failures free, then as SubjectPolicy, and distrusted
// at 100 failures, ten times its free ones, as OWASP's device-cookie
// protocol proposes.
func DevicePolicy() Policy {
	p := SubjectPolicy()
	p.Free = 10
	p.Distrust = 100
	return p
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
func (p Policy) Admit(f Failures, now time.Time) (retryAfter time.Duration, admitted bool) {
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
func (p Policy) Fail(f Failures, now time.Time) Failures {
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
func (p Policy) standing(f Failures, now time.Time) int {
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
func (p Policy) wait(n int) time.Duration {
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

// since returns how long before now t was, or 0 when t is after now.
// time.Time.Sub saturates, so the zero time gives the longest Duration.
func since(t, now time.Time) time.Duration {
	return max(now.Sub(t), 0)
}
