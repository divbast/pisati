// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package federation_test

import (
	"testing"
	"time"

	"github.com/divbast/pisati/internal/core/federation"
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

func TestHostDead(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name  string
		since time.Time
		want  bool
	}{
		{"never failing", time.Time{}, false},
		{"failing since now", now, false},
		{"failing a moment short of 7 days", now.Add(-7*24*time.Hour + time.Millisecond), false},
		{"failing 7 days", now.Add(-7 * 24 * time.Hour), true},
		{"failing 30 days", now.Add(-30 * 24 * time.Hour), true},
		{"failing from the future", now.Add(time.Hour), false},
	} {
		if got := federation.HostDead(tc.since, now); got != tc.want {
			t.Errorf("%s: HostDead = %t, want %t", tc.name, got, tc.want)
		}
	}
	if federation.DeadAfter != 7*24*time.Hour {
		t.Errorf("DeadAfter = %v, want 7 days", federation.DeadAfter)
	}
	if federation.MaxFollowers != 50000 || federation.MaxReactions != 100000 {
		t.Errorf("MaxFollowers, MaxReactions = %d, %d, want 50000, 100000", federation.MaxFollowers, federation.MaxReactions)
	}
}
