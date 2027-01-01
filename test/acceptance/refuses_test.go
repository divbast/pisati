// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance_test

import (
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/pisati-platform/ci/harness"
)

// plainHTTP is a base URL Pisati refuses: plain http, away from localhost.
const plainHTTP = "http://blog.example.com"

// TestRefusesReadOnlyState starts serve where it cannot write its state:
// on the image's own state directory, on the read-only root, as when no
// volume is mounted, and on a volume mounted read-only. Each time serve
// must exit 1 before it serves, naming the directory on stderr, rather
// than start without anywhere to keep its state.
func TestRefusesReadOnlyState(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	for _, tc := range []struct {
		name   string
		mounts func(t *testing.T) []harness.Mount
	}{
		{"no volume", func(*testing.T) []harness.Mount { return nil }},
		{"a read-only volume", func(t *testing.T) []harness.Mount {
			m := stateMount(t, e)
			m.ReadOnly = true
			return []harness.Mount{m}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			refuses(t, e, &harness.RunSpec{
				Image:   image,
				Network: "none",
				Confine: harness.Contract(tmpfsSize),
				Env:     pisatiEnv(),
				Mounts:  tc.mounts(t),
			}, stateDir)
		})
	}
}

// TestRefusesPlainHTTPBaseURL starts serve with a base URL in plain http
// away from localhost, with a volume it can write to, so that the base
// URL is all it can refuse. serve must exit 1, naming the variable on
// stderr, and never the value, as a URL may hold a password.
func TestRefusesPlainHTTPBaseURL(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	spec := serving(image, stateMount(t, e))
	spec.Network = "none"
	spec.Env = map[string]string{baseURLVar: plainHTTP}
	stderr := refuses(t, e, &spec, baseURLVar)
	harness.Lacks(t, "serve's stderr does not repeat the base URL", "blog.example.com", stderr)
}

// TestRefusesWithoutBaseURL starts serve with no base URL at all, which
// the image sets no default for, since a site's address cannot be
// guessed. serve must exit 1, naming the variable on stderr.
func TestRefusesWithoutBaseURL(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	spec := serving(image, stateMount(t, e))
	spec.Network = "none"
	spec.Env = nil
	refuses(t, e, &spec, baseURLVar)
}

// passwordSignInVar is the variable of auth.password_sign_in.
const passwordSignInVar = "PISATI_AUTH_PASSWORD_SIGN_IN"

// TestRefusesPasswordSignInOffWithoutOIDC starts serve with password
// sign-in turned off and no OIDC provider, at the localhost base URL,
// where passkeys work, so that the refusal is of the provider missing
// and not of an IP address's base URL: only passkeys would be left. serve
// must exit 1 before it serves, saying on stderr which setting is off,
// and what to set instead.
func TestRefusesPasswordSignInOffWithoutOIDC(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	spec := serving(image, stateMount(t, e))
	spec.Network = "none"
	spec.Env = map[string]string{baseURLVar: baseURL, passwordSignInVar: "off"}
	stderr := refuses(t, e, &spec, "auth.password_sign_in ("+passwordSignInVar+")")
	harness.Contains(t, "serve's stderr says only passkeys would be left, and what to set",
		"pisati: auth.password_sign_in ("+passwordSignInVar+") is off, but no OIDC provider is set up, so only "+
			"passkeys would be left. Set oidc.issuer, or set auth.password_sign_in to off-passkeys-only if "+
			"passkeys alone are what you want.", stderr)
	harness.Lacks(t, "serve's stderr does not repeat the base URL", "localhost:8080", stderr)
}

// setupTokenSetting is how serve names the setting of the setup token's
// file.
const setupTokenSetting = "setup.token_file (" + setupTokenVar + ")"

// TestRefusesShortSetupToken starts serve with a setup token of 16 random
// bytes, in a file mounted as an operator gives one: serve must exit 1
// before it serves, saying on stderr that the token in the file the
// setting names is too short, and how to make one, without ever showing
// the token.
func TestRefusesShortSetupToken(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	short := make([]byte, 16)
	if _, err := rand.Read(short); err != nil {
		t.Fatal(err)
	}
	token := base64.StdEncoding.EncodeToString(short)
	spec := withSetupTokenOf(t, e, image, serving(image, stateMount(t, e)), token)
	spec.Network = "none"
	stderr := refuses(t, e, &spec, setupTokenSetting)
	harness.Contains(t, "serve's stderr says the token is too short, and how to make one",
		"pisati: the setup token in the file that "+setupTokenSetting+" names is too short. It must hold at "+
			"least 32 random bytes, written in base64. Make one with: openssl rand -base64 32", stderr)
	// Without its padding, the token is in any text that holds it.
	lacksSecret(harness.NewChecks(t), "serve's stderr does not show the token", strings.TrimRight(token, "="), stderr)
}

// refuses runs spec and checks that serve exits 1, with names on its
// stderr. It returns what serve wrote on stderr.
func refuses(t *testing.T, e harness.Engine, spec *harness.RunSpec, names string) string {
	t.Helper()
	checks := harness.NewChecks(t)
	res, err := runToExit(t.Context(), t, e, spec)
	if err != nil {
		checks.True("serve exits", false, err.Error())
		return ""
	}
	stderr := string(res.Stderr)
	harness.Equal(checks, "serve exits 1", 1, res.Code)
	harness.Contains(t, "serve's stderr names "+names, names, stderr)
	return stderr
}
