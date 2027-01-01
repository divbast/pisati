// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package config_test

import (
	"errors"
	"testing"

	"github.com/pisati-platform/pisati/internal/config"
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

	t.Run("off at an IP address", func(t *testing.T) {
		t.Parallel()

		for _, value := range []string{"off", "off-passkeys-only"} {
			for _, base := range []string{"http://127.0.0.1:8080", "https://192.0.2.10", "https://[2001:db8::1]"} {
				_, err := setup{env: providerEnv(env{
					"PISATI_SERVER_BASE_URL": base, "PISATI_AUTH_PASSWORD_SIGN_IN": value,
				})}.load(t.Context())
				want := "auth.password_sign_in (PISATI_AUTH_PASSWORD_SIGN_IN) is " + value + ", but " +
					"server.base_url (PISATI_SERVER_BASE_URL) uses an IP address. Browsers do not allow passkeys at an " +
					"IP address, so an account that is not linked to the OIDC provider could not sign in, or set up a " +
					"way to sign in. Use a domain name in server.base_url, such as localhost on this machine, or set " +
					"auth.password_sign_in to on"
				if !errors.Is(err, config.ErrInvalid) || err == nil || err.Error() != want {
					t.Errorf("%s at %s: %v; want exactly %q", value, base, err, want)
				}
			}
			cfg, err := setup{env: providerEnv(env{
				"PISATI_SERVER_BASE_URL": "http://localhost:8080", "PISATI_AUTH_PASSWORD_SIGN_IN": value,
			})}.load(t.Context())
			if err != nil || cfg.Auth.PasswordSignIn.Allows() {
				t.Errorf("%s at localhost: %v; want it taken", value, err)
			}
		}
		at := setup{env: providerEnv(env{"PISATI_SERVER_BASE_URL": "http://127.0.0.1:8080"})}
		if _, err := at.load(t.Context()); err != nil {
			t.Errorf("on at an IP address: %v; want it taken", err)
		}
	})

	t.Run("another value", func(t *testing.T) {
		t.Parallel()

		_, err := setup{env: env{"PISATI_SERVER_BASE_URL": baseURL, "PISATI_AUTH_PASSWORD_SIGN_IN": "no"}}.load(t.Context())
		refused(t, err, config.ErrInvalid, "auth.password_sign_in (PISATI_AUTH_PASSWORD_SIGN_IN)", "off-passkeys-only")
	})
}
