// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package account_test

import (
	"slices"
	"testing"

	"github.com/divbast/pisati/internal/core/account"
)

func TestRolesListsEveryRole(t *testing.T) {
	want := []account.Role{user, trusted, admin, owner}
	got := account.Roles()
	if !slices.Equal(got, want) {
		t.Fatalf("Roles() = %v, want %v", got, want)
	}
	for _, r := range got {
		back, err := account.ParseRole(r.String())
		if err != nil || back != r {
			t.Errorf("ParseRole(%q) = %v, %v, want %v, nil", r.String(), back, err, r)
		}
	}
	got[0] = owner
	if again := account.Roles(); !slices.Equal(again, want) {
		t.Errorf("Roles() after the caller changed its slice = %v, want %v", again, want)
	}
}
