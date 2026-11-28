// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package config

import (
	"strconv"

	"github.com/divbast/pisati/internal/explain"
)

// Auth is how visitors may sign in.
type Auth struct {
	// PasswordSignIn is whether a password signs in: on by default.
	PasswordSignIn PasswordSignIn
}

// PasswordSignIn is whether a password signs in. Off leaves passkeys and
// the OIDC provider; Load refuses PasswordSignInOff without an OIDC
// provider, as only passkeys would be left, unless the operator says that
// is what is meant, with PasswordSignInOffPasskeysOnly.
type PasswordSignIn uint8

const (
	// PasswordSignInOn lets a password sign in. It is the default, and
	// the zero PasswordSignIn.
	PasswordSignInOn PasswordSignIn = iota
	// PasswordSignInOff turns password sign-in off, beside an OIDC
	// provider.
	PasswordSignInOff
	// PasswordSignInOffPasskeysOnly turns it off, with passkeys alone
	// left, with or without a provider.
	PasswordSignInOffPasskeysOnly
)

// String returns p as the configuration spells it: on, off or
// off-passkeys-only.
func (p PasswordSignIn) String() string {
	switch p {
	case PasswordSignInOn:
		return "on"
	case PasswordSignInOff:
		return "off"
	case PasswordSignInOffPasskeysOnly:
		return "off-passkeys-only"
	}
	return "PasswordSignIn(" + strconv.Itoa(int(p)) + ")"
}

// Allows reports whether a password signs in: only while it is on.
func (p PasswordSignIn) Allows() bool {
	return p == PasswordSignInOn
}

// passwordsWithoutProvider is the problem of password sign-in turned off
// with no OIDC provider, when given, a layer's oidc.issuer, names none:
// only passkeys would be left, which the operator says with
// off-passkeys-only when it is what is meant.
func passwordsWithoutProvider(a Auth, issuer *string) error {
	if a.PasswordSignIn != PasswordSignInOff || (issuer != nil && *issuer != "") {
		return nil
	}
	return explain.New(ErrInvalid, "%s is off, but no OIDC provider is set up, so only passkeys would be left. Set "+
		"oidc.issuer, or set auth.password_sign_in to off-passkeys-only if passkeys alone are what you want",
		label("auth.password_sign_in"))
}
