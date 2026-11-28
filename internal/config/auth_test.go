// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package config_test

import (
	"errors"
	"testing"

	"github.com/divbast/pisati/internal/config"
)

func TestPasswordSignInSetting(t *testing.T) {
	t.Parallel()

	cfg, err := setup{env: env{"PISATI_SERVER_BASE_URL": baseURL}}.load(t.Context())
	if err != nil || cfg.Auth.PasswordSignIn != config.PasswordSignInOn || !cfg.Auth.PasswordSignIn.Allows() {
		t.Errorf("by default: %v, %v; want on", cfg.Auth.PasswordSignIn, err)
	}
	var zero config.Auth
	if zero.PasswordSignIn != config.PasswordSignInOn {
		t.Error("the zero Auth's password sign-in is not on")
	}
	for value, want := range map[string]config.PasswordSignIn{
		"on": config.PasswordSignInOn, "off": config.PasswordSignInOff, "off-passkeys-only": config.PasswordSignInOffPasskeysOnly,
	} {
		cfg, err := setup{env: providerEnv(env{"PISATI_AUTH_PASSWORD_SIGN_IN": value})}.load(t.Context())
		if err != nil || cfg.Auth.PasswordSignIn != want || cfg.Auth.PasswordSignIn.String() != value {
			t.Errorf("%s with a provider: %v, %v; want %v", value, cfg.Auth.PasswordSignIn, err, want)
		}
		if cfg.Auth.PasswordSignIn.Allows() != (value == "on") {
			t.Errorf("%s: Allows = %t", value, cfg.Auth.PasswordSignIn.Allows())
		}
	}

	t.Run("off with no provider", func(t *testing.T) {
		t.Parallel()

		_, err := setup{env: env{"PISATI_SERVER_BASE_URL": baseURL, "PISATI_AUTH_PASSWORD_SIGN_IN": "off"}}.load(t.Context())
		const want = "auth.password_sign_in (PISATI_AUTH_PASSWORD_SIGN_IN) is off, but no OIDC provider is set up, so " +
			"only passkeys would be left. Set oidc.issuer, or set auth.password_sign_in to off-passkeys-only if " +
			"passkeys alone are what you want"
		if !errors.Is(err, config.ErrInvalid) || err == nil || err.Error() != want {
			t.Errorf("off with no provider: %v; want exactly %q", err, want)
		}
	})

	t.Run("passkeys alone, with no provider", func(t *testing.T) {
		t.Parallel()

		cfg, err := setup{env: env{
			"PISATI_SERVER_BASE_URL": baseURL, "PISATI_AUTH_PASSWORD_SIGN_IN": "off-passkeys-only",
		}}.load(t.Context())
		if err != nil || cfg.Auth.PasswordSignIn != config.PasswordSignInOffPasskeysOnly {
			t.Errorf("off-passkeys-only with no provider: %v, %v; want it taken", cfg.Auth.PasswordSignIn, err)
		}
	})

	t.Run("another value", func(t *testing.T) {
		t.Parallel()

		_, err := setup{env: env{"PISATI_SERVER_BASE_URL": baseURL, "PISATI_AUTH_PASSWORD_SIGN_IN": "no"}}.load(t.Context())
		refused(t, err, config.ErrInvalid, "auth.password_sign_in (PISATI_AUTH_PASSWORD_SIGN_IN)", "off-passkeys-only")
	})
}
