// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package auth_test

import (
	"errors"
	"testing"

	"github.com/divbast/pisati/internal/core/auth"
)

// The database spellings are written out, so that a change to one fails
// the tests: a stored row holds them.
func TestMethodRoundTrip(t *testing.T) {
	seen := map[auth.Method]bool{}
	for _, c := range []struct {
		m auth.Method
		s string
	}{
		{auth.MethodPasskey, "passkey"},
		{auth.MethodPasswordTOTP, "password+totp"},
		{auth.MethodPassword, "password"},
		{auth.MethodPasswordRecovery, "password+recovery"},
		{auth.MethodRecovered, "recovered"},
		{auth.MethodProviderMFA, "provider+mfa"},
		{auth.MethodProviderTOTP, "provider+totp"},
		{auth.MethodProvider, "provider"},
		{auth.MethodEnrolment, "enrolment"},
	} {
		if c.m == 0 || seen[c.m] {
			t.Errorf("Method %q is %d, which is zero or another method's", c.s, c.m)
		}
		seen[c.m] = true
		if got := c.m.String(); got != c.s {
			t.Errorf("Method %d String() = %q, want %q", c.m, got, c.s)
		}
		if got, err := auth.ParseMethod(c.s); err != nil || got != c.m {
			t.Errorf("ParseMethod(%q) = %d, %v; want %d", c.s, got, err, c.m)
		}
	}
	for _, s := range []string{"", "Passkey", "PASSKEY", " passkey", "passkey ", "totp", "password+", "provider+passkey", "none"} {
		if got, err := auth.ParseMethod(s); !errors.Is(err, auth.ErrInvalid) || got != 0 {
			t.Errorf("ParseMethod(%q) = %d, %v; want no method and ErrInvalid", s, got, err)
		}
	}
	var none auth.Method
	if got := none.String(); got != "" {
		t.Errorf("the zero Method's String() = %q, want \"\": it is no method", got)
	}
	if got := auth.Method(200).String(); got != "" {
		t.Errorf("Method(200).String() = %q, want \"\"", got)
	}
}

func TestFactorRoundTrip(t *testing.T) {
	seen := map[auth.Factor]bool{}
	for _, c := range []struct {
		f auth.Factor
		s string
	}{
		{auth.FactorPasskey, "passkey"},
		{auth.FactorPassword, "password"},
		{auth.FactorTOTP, "totp"},
	} {
		if c.f == 0 || seen[c.f] {
			t.Errorf("Factor %q is %d, which is zero or another factor's", c.s, c.f)
		}
		seen[c.f] = true
		if got := c.f.String(); got != c.s {
			t.Errorf("Factor %d String() = %q, want %q", c.f, got, c.s)
		}
		if got, err := auth.ParseFactor(c.s); err != nil || got != c.f {
			t.Errorf("ParseFactor(%q) = %d, %v; want %d", c.s, got, err, c.f)
		}
	}
	for _, s := range []string{"", "TOTP", "password+totp", "recovery", " totp"} {
		if got, err := auth.ParseFactor(s); !errors.Is(err, auth.ErrInvalid) || got != 0 {
			t.Errorf("ParseFactor(%q) = %d, %v; want no factor and ErrInvalid", s, got, err)
		}
	}
	var none auth.Factor
	if got := none.String(); got != "" {
		t.Errorf("the zero Factor's String() = %q, want \"\": it is no factor", got)
	}
	if got := auth.Factor(200).String(); got != "" {
		t.Errorf("Factor(200).String() = %q, want \"\"", got)
	}
}
