// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package apitoken_test

import (
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/core/apitoken"
)

// TestStandingAt: a token is live until its end's own second, and the
// ending that came first decides; an ended token never becomes live
// again.
func TestStandingAt(t *testing.T) {
	end := time.Date(2027, 3, 18, 12, 0, 0, 0, time.UTC)
	before, after := end.Add(-time.Hour), end.Add(time.Hour)
	var none time.Time
	for _, tc := range []struct {
		name    string
		now     time.Time
		endedAt time.Time
		why     apitoken.EndedWhy
		want    apitoken.Standing
	}{
		{"live", before, none, apitoken.NotEnded, apitoken.Live},
		{"a second before the end", end.Add(-time.Second), none, apitoken.NotEnded, apitoken.Live},
		{"at the end's own second", end, none, apitoken.NotEnded, apitoken.Expired},
		{"after the end", after, none, apitoken.NotEnded, apitoken.Expired},
		{"revoked before the end, asked before it", before, before.Add(-time.Minute), apitoken.EndedRevoked, apitoken.Revoked},
		{"revoked before the end, asked after it", after, before, apitoken.EndedRevoked, apitoken.Revoked},
		{"revoked at the end", after, end, apitoken.EndedRevoked, apitoken.Expired},
		{"revoked after the end", after.Add(time.Hour), after, apitoken.EndedRevoked, apitoken.Expired},
		{"reset before the end", before, before.Add(-time.Minute), apitoken.EndedReset, apitoken.EndedByReset},
		{"reset after the end", after.Add(time.Hour), after, apitoken.EndedReset, apitoken.Expired},
		{"ended with a clock that went back", before.Add(-time.Hour), before, apitoken.EndedRevoked, apitoken.Revoked},
	} {
		if got := apitoken.StandingAt(tc.now, end, tc.endedAt, tc.why); got != tc.want {
			t.Errorf("%s: StandingAt = %d, want %d", tc.name, got, tc.want)
		}
	}
}

// TestEndedWhy: each reason a token ended is spelt as the database spells
// it and reads back; not ended has no spelling.
func TestEndedWhy(t *testing.T) {
	for w, why := range map[string]apitoken.EndedWhy{"revoked": apitoken.EndedRevoked, "reset": apitoken.EndedReset} {
		if got := why.String(); got != w {
			t.Errorf("EndedWhy(%d).String() = %q, want %q", why, got, w)
		}
		if got, ok := apitoken.ParseEndedWhy(w); !ok || got != why {
			t.Errorf("ParseEndedWhy(%q) = %d, %t; want %d", w, got, ok, why)
		}
	}
	for _, w := range []string{"", "expired", "Revoked"} {
		if got, ok := apitoken.ParseEndedWhy(w); ok {
			t.Errorf("ParseEndedWhy(%q) = %d, true; want false", w, got)
		}
	}
}

// TestStandingAtPanicsOnBugs: an end time and a reason that disagree, or
// a reason that is none of the constants, is a bug in the caller.
func TestStandingAtPanicsOnBugs(t *testing.T) {
	end := time.Date(2027, 3, 18, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name    string
		endedAt time.Time
		why     apitoken.EndedWhy
	}{
		{"an end time with no reason", end, apitoken.NotEnded},
		{"a reason with no end time", time.Time{}, apitoken.EndedRevoked},
		{"a reason past the last", end, apitoken.EndedReset + 1},
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: StandingAt did not panic", tc.name)
				}
			}()
			apitoken.StandingAt(end, end, tc.endedAt, tc.why)
		}()
	}
}
