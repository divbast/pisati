// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package federation_test

import (
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/core/federation"
)

func TestAnswerTable(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		status int
		want   federation.Outcome
	}{
		{200, federation.Delivered},
		{202, federation.Delivered},
		{204, federation.Delivered},
		{299, federation.Delivered},
		{0, federation.Retry},
		{100, federation.Retry},
		{199, federation.Retry},
		{301, federation.Retry},
		{400, federation.Final},
		{401, federation.Retry},
		{403, federation.Final},
		{404, federation.Final},
		{408, federation.Retry},
		{410, federation.Final},
		{429, federation.Retry},
		{499, federation.Final},
		{500, federation.Retry},
		{503, federation.Retry},
		{600, federation.Retry},
	} {
		if got := federation.Answer(tc.status); got != tc.want {
			t.Errorf("Answer(%d) = %v, want %v", tc.status, got, tc.want)
		}
	}
}

func TestFailingDayIsTheUTCDay(t *testing.T) {
	t.Parallel()

	east := time.FixedZone("UTC+10", 10*60*60)
	for _, tc := range []struct {
		name string
		at   time.Time
		want int64
	}{
		{"the epoch", time.Unix(0, 0), 0},
		{"a moment before the epoch's next day", time.Unix(24*60*60, -1), 0},
		{"the next day", time.Unix(24*60*60, 0), 1},
		{"a moment before the epoch", time.Unix(0, -1), -1},
		{"midnight UTC", time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC), 20796},
		{"a moment before it", time.Date(2026, 12, 8, 23, 59, 59, 999_999_999, time.UTC), 20795},
		{"the same moment in another zone", time.Date(2026, 12, 9, 9, 59, 59, 999_999_999, east), 20795},
	} {
		if got := federation.FailingDay(tc.at); got != tc.want {
			t.Errorf("%s: FailingDay = %d, want %d", tc.name, got, tc.want)
		}
	}
}

func TestHostDead(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		days int64
		want bool
	}{
		{0, false}, {1, false}, {6, false}, {7, true}, {30, true},
	} {
		if got := federation.HostDead(tc.days); got != tc.want {
			t.Errorf("HostDead(%d) = %t, want %t", tc.days, got, tc.want)
		}
	}
	if federation.DeadDays != 7 {
		t.Errorf("DeadDays = %d, want 7", federation.DeadDays)
	}
	if federation.MaxFollowers != 50000 || federation.MaxReactions != 100000 {
		t.Errorf("MaxFollowers, MaxReactions = %d, %d, want 50000, 100000", federation.MaxFollowers, federation.MaxReactions)
	}
}
