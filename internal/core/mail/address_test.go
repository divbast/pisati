// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mail_test

import (
	"testing"

	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/mailkit"
)

func address(t *testing.T, s string) mailkit.Address {
	t.Helper()
	a, err := mailkit.ParseAddress(s)
	if err != nil {
		t.Fatalf("ParseAddress(%q) = %v", s, err)
	}
	return a
}

// TestPlanChangeTable: a new address no one holds is confirmed, and the
// old one, if any, told; one another account holds is answered by telling
// its holder; the address in use, in any case, or one the account holds
// already, changes nothing.
func TestPlanChangeTable(t *testing.T) {
	var none mailkit.Address
	current := address(t, "Ana@Example.org")
	rows := []struct {
		name     string
		current  mailkit.Address
		proposed mailkit.Address
		owner    mail.Owner
		want     mail.Plan
	}{
		{"first address", none, address(t, "ana@example.org"), mail.OwnerNone, mail.ConfirmNew{NotifyOld: false}},
		{"a new free address", current, address(t, "ana@example.net"), mail.OwnerNone, mail.ConfirmNew{NotifyOld: true}},
		{"the same address", current, address(t, "Ana@Example.org"), mail.OwnerSelf, mail.Unchanged{}},
		{"the same, folded", current, address(t, "ANA@EXAMPLE.ORG"), mail.OwnerSelf, mail.Unchanged{}},
		{"the same, owner not read", current, address(t, "ana@example.org"), mail.OwnerNone, mail.Unchanged{}},
		{"held by another", current, address(t, "bo@example.org"), mail.OwnerOther, mail.TellTaken{}},
		{"held by another, first address", none, address(t, "bo@example.org"), mail.OwnerOther, mail.TellTaken{}},
		{"held by self", current, address(t, "ana@example.net"), mail.OwnerSelf, mail.Unchanged{}},
		{"no owner given", current, address(t, "ana@example.net"), mail.Owner(0), mail.Unchanged{}},
		{"an owner past the last", current, address(t, "ana@example.net"), mail.Owner(99), mail.Unchanged{}},
		{"no proposed address", current, none, mail.OwnerNone, mail.Unchanged{}},
	}
	for _, r := range rows {
		if got := mail.PlanChange(r.current, r.proposed, r.owner); got != r.want {
			t.Errorf("%s: PlanChange = %#v, want %#v", r.name, got, r.want)
		}
	}
}
