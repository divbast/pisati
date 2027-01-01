// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/web"
)

// TestInvalidsOf: every refusal an error from app holds is found, joined
// and wrapped however app joins them, each one wrapped with its cause
// counted once; an error that holds anything but refusals, a database's
// beside them among them, holds none, so the page answers it as an error
// and never swallows it.
func TestInvalidsOf(t *testing.T) {
	t.Parallel()
	title := &app.InvalidError{Field: app.FieldTitle, Reason: app.Required}
	zone := &app.InvalidError{Field: app.FieldZone, Reason: app.Malformed}
	cause := errors.New("the core's reason")
	disk := errors.New("the database cannot be read")
	for _, tc := range []struct {
		name string
		err  error
		want int
	}{
		{"one refusal", title, 1},
		{"a refusal with its cause", fmt.Errorf("%w: %w", title, cause), 1},
		{"refusals joined", errors.Join(fmt.Errorf("%w: %w", title, cause), zone), 2},
		{"refusals joined, then wrapped", fmt.Errorf("saving: %w", errors.Join(title, zone)), 2},
		{"a refusal beside another error", errors.Join(title, disk), 0},
		{"another error alone", disk, 0},
	} {
		if got := web.InvalidsOf(tc.err); len(got) != tc.want {
			t.Errorf("%s: %d refusals, want %d", tc.name, len(got), tc.want)
		}
	}
}
