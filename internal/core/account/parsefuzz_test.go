// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package account_test

import (
	"testing"

	"github.com/pisati-platform/pisati/internal/core/account"
)

// spelt is a value of a closed set, as its String spells it.
type spelt interface {
	comparable
	String() string
}

// fuzzSpelt checks that parse takes each spelling String gives, as that
// value, and refuses anything else, with the zero value.
func fuzzSpelt[T spelt](f *testing.F, parse func(string) (T, error), seeds ...string) {
	for _, s := range append(seeds, "", " ", "\xff", "Owner", "user ") {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		v, err := parse(s)
		var zero T
		switch {
		case err != nil && v != zero:
			t.Fatalf("parse(%q) refused it with %v, but gave %v", s, err, v)
		case err == nil && v.String() != s:
			t.Fatalf("parse(%q) = %v, whose String is %q", s, v, v.String())
		}
	})
}

func FuzzParseRole(f *testing.F) {
	fuzzSpelt(f, account.ParseRole, "owner", "admin", "trusted", "user")
}

func FuzzParseState(f *testing.F) {
	fuzzSpelt(f, account.ParseState, "pending", "active", "disabled")
}

func FuzzParseSignupMode(f *testing.F) {
	fuzzSpelt(f, account.ParseSignupMode, "closed", "approval", "open")
}

func FuzzParseInviteMakers(f *testing.F) {
	fuzzSpelt(f, account.ParseInviteMakers, "admins", "everyone")
}
