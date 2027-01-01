// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package throttle_test

import (
	"math"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/throttle"
)

// failedAt is when the last failure of each policy case happened.
var failedAt = time.Date(2026, time.November, 26, 12, 0, 0, 0, time.UTC)

func TestDefaultPolicies(t *testing.T) {
	if got, want := throttle.SubjectPolicy(), (throttle.Policy{
		Free: 5, First: 2 * time.Second, Cap: 5 * time.Minute, Memory: 24 * time.Hour,
	}); got != want {
		t.Errorf("SubjectPolicy() = %+v, want %+v", got, want)
	}
	if got, want := throttle.DevicePolicy(), (throttle.Policy{
		Free: 10, First: 2 * time.Second, Cap: 5 * time.Minute, Memory: 24 * time.Hour, Distrust: 100,
	}); got != want {
		t.Errorf("DevicePolicy() = %+v, want %+v", got, want)
	}
}

func TestPolicyAdmit(t *testing.T) {
	subject := throttle.SubjectPolicy()
	later := failedAt.Add
	for _, c := range []struct {
		name string
		p    throttle.Policy
		f    throttle.Failures
		now  time.Time
		wait time.Duration
	}{
		{"no failures", subject, throttle.Failures{}, failedAt, 0},
		{"1 failure", subject, throttle.Failures{Count: 1, Last: failedAt}, failedAt, 0},
		{"5 failures", subject, throttle.Failures{Count: 5, Last: failedAt}, failedAt, 0},
		{"6 failures", subject, throttle.Failures{Count: 6, Last: failedAt}, failedAt, 2 * time.Second},
		{"6 failures, a second later", subject, throttle.Failures{Count: 6, Last: failedAt}, later(time.Second), time.Second},
		{"6 failures, 2 s later", subject, throttle.Failures{Count: 6, Last: failedAt}, later(2 * time.Second), 0},
		{"7 failures", subject, throttle.Failures{Count: 7, Last: failedAt}, failedAt, 4 * time.Second},
		{"8 failures", subject, throttle.Failures{Count: 8, Last: failedAt}, failedAt, 8 * time.Second},
		{"9 failures", subject, throttle.Failures{Count: 9, Last: failedAt}, failedAt, 16 * time.Second},
		{"13 failures", subject, throttle.Failures{Count: 13, Last: failedAt}, failedAt, 256 * time.Second},
		{"14 failures, capped at 5 minutes", subject, throttle.Failures{Count: 14, Last: failedAt}, failedAt, 5 * time.Minute},
		{"14 failures, 4 minutes later", subject, throttle.Failures{Count: 14, Last: failedAt}, later(4 * time.Minute), time.Minute},
		{"14 failures, 5 minutes later", subject, throttle.Failures{Count: 14, Last: failedAt}, later(5 * time.Minute), 0},
		{"1,000 failures", subject, throttle.Failures{Count: 1000, Last: failedAt}, failedAt, 5 * time.Minute},
		{"the most failures an int holds", subject, throttle.Failures{Count: math.MaxInt, Last: failedAt}, failedAt, 5 * time.Minute},
		{"1,000 failures, 24 hours later", subject, throttle.Failures{Count: 1000, Last: failedAt}, later(24 * time.Hour), 0},
		{"a count below zero, as a damaged store might hold", subject, throttle.Failures{Count: -7, Last: failedAt}, failedAt, 0},
		// The clock has moved back: the next failure, which Fail dates
		// now, starts the wait, so that no wait outlasts the cap.
		{"6 failures, the last an hour from now", subject, throttle.Failures{Count: 6, Last: later(time.Hour)}, failedAt, 0},
		{"10 failures on a device", throttle.DevicePolicy(), throttle.Failures{Count: 10, Last: failedAt}, failedAt, 0},
		{"11 failures on a device", throttle.DevicePolicy(), throttle.Failures{Count: 11, Last: failedAt}, failedAt, 2 * time.Second},
		{"12 failures on a device", throttle.DevicePolicy(), throttle.Failures{Count: 12, Last: failedAt}, failedAt, 4 * time.Second},
		{"19 failures on a device", throttle.DevicePolicy(), throttle.Failures{Count: 19, Last: failedAt}, failedAt, 5 * time.Minute},
	} {
		retryAfter, admitted := c.p.Admit(c.f, c.now)
		if retryAfter != c.wait || admitted != (c.wait == 0) {
			t.Errorf("%s: Admit = %v, %v; want %v, %v", c.name, retryAfter, admitted, c.wait, c.wait == 0)
		}
	}
}

func TestPolicyFail(t *testing.T) {
	subject := throttle.SubjectPolicy()
	// Each failure at the same instant counts, and the wait starts after
	// the 6th.
	var f throttle.Failures
	for i, want := range []time.Duration{
		0, 0, 0, 0, 0, 2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 32 * time.Second,
		64 * time.Second, 128 * time.Second, 256 * time.Second, 5 * time.Minute, 5 * time.Minute,
	} {
		f = subject.Fail(f, failedAt)
		if f.Count != i+1 || !f.Last.Equal(failedAt) {
			t.Fatalf("Fail number %d = %+v, want %d failures, the last at %v", i+1, f, i+1, failedAt)
		}
		if retryAfter, admitted := subject.Admit(f, failedAt); retryAfter != want || admitted != (want == 0) {
			t.Errorf("after %d failures, Admit = %v, %v; want %v", i+1, retryAfter, admitted, want)
		}
	}

	for _, c := range []struct {
		name string
		f    throttle.Failures
		now  time.Time
		want int
	}{
		{"the first", throttle.Failures{}, failedAt, 1},
		{"9 before it, just under 24 hours ago", throttle.Failures{Count: 9, Last: failedAt}, failedAt.Add(24*time.Hour - 1), 10},
		{"9 before it, 24 hours ago: they count as 0", throttle.Failures{Count: 9, Last: failedAt}, failedAt.Add(24 * time.Hour), 1},
		{"9 before it, the last an hour from now", throttle.Failures{Count: 9, Last: failedAt.Add(time.Hour)}, failedAt, 10},
		{"a count below zero", throttle.Failures{Count: -7, Last: failedAt}, failedAt, 1},
		{"the most an int holds", throttle.Failures{Count: math.MaxInt, Last: failedAt}, failedAt, math.MaxInt},
	} {
		if got := subject.Fail(c.f, c.now); got.Count != c.want || !got.Last.Equal(c.now) {
			t.Errorf("%s: Fail = %+v, want %d failures, the last at %v", c.name, got, c.want, c.now)
		}
	}
}

// TestPolicyNeverBlocksForGood: no wait is longer than the policy's cap,
// and an attempt made once the wait is over is admitted, whatever the
// count, even for policies no caller builds.
func TestPolicyNeverBlocksForGood(t *testing.T) {
	for _, p := range []throttle.Policy{
		throttle.SubjectPolicy(),
		throttle.DevicePolicy(),
		{Free: 0, First: time.Nanosecond, Cap: time.Hour, Memory: 24 * time.Hour},
		{Free: 0, First: math.MaxInt64, Cap: time.Minute, Memory: 24 * time.Hour},
		{Free: math.MinInt, First: time.Second, Cap: time.Minute, Memory: 24 * time.Hour},
		{Free: 3, First: time.Second, Cap: time.Minute, Memory: math.MaxInt64},
		{},
	} {
		for _, n := range []int{0, 1, 5, 6, 10, 11, 14, 62, 63, 64, 65, 1000, math.MaxInt, -1, math.MinInt} {
			for _, ago := range []time.Duration{0, time.Second, time.Minute, 5 * time.Minute, time.Hour, -time.Hour} {
				f := throttle.Failures{Count: n, Last: failedAt.Add(-ago)}
				retryAfter, admitted := p.Admit(f, failedAt)
				if retryAfter < 0 || retryAfter > p.Cap || admitted != (retryAfter == 0) {
					t.Errorf("%+v: Admit(%d failures, %v ago) = %v, %v; want a wait from 0 to %v, admitted when 0", p, n, ago,
						retryAfter, admitted, p.Cap)
				}
				if _, again := p.Admit(f, failedAt.Add(retryAfter)); !again {
					t.Errorf("%+v: Admit(%d failures, %v ago) refused again %v later, once its wait was over", p, n, ago, retryAfter)
				}
			}
		}
	}
}
