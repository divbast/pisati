// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package config_test

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"unicode/utf8"

	"github.com/pisati-platform/pisati/internal/config"
)

// providerEnv is the environment of a site with an OIDC provider, every
// required setting given, with more's variables over it.
func providerEnv(more env) env {
	e := env{
		"PISATI_SERVER_BASE_URL":         baseURL,
		"PISATI_OIDC_ISSUER":             "https://id.example.org/realms/blog",
		"PISATI_OIDC_CLIENT_ID":          "pisati",
		"PISATI_OIDC_CLIENT_SECRET_FILE": "/run/secrets/oidc-client-secret",
		"PISATI_OIDC_NAME":               "Example ID",
	}
	maps.Copy(e, more)
	return e
}

func TestOIDCSettings(t *testing.T) {
	t.Parallel()

	t.Run("none by default", testOIDCNoneByDefault)

	t.Run("every setting", testOIDCEverySetting)

	t.Run("every problem at once", testOIDCEveryProblem)

	t.Run("a name of 1 to 40 characters", testOIDCName)

	t.Run("a client ID of printable ASCII", testOIDCClientID)

	t.Run("the issuer", testOIDCIssuer)

	t.Run("the client secret is never a setting's value", testOIDCSecretNeverValue)

	t.Run("the client secret's credential", testOIDCSecretCredential)

	t.Run("a scope or a trusted value of no form", testOIDCBadLists)
}

// testOIDCNoneByDefault reads no provider when none is set.
func testOIDCNoneByDefault(t *testing.T) {
	t.Parallel()

	cfg, err := setup{env: env{"PISATI_SERVER_BASE_URL": baseURL}}.load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cfg.OIDC.Issuer.Get(); ok {
		t.Error("an issuer is set by default")
	}
	if _, ok := cfg.OIDC.ClientSecret.(config.NoSecret); !ok {
		t.Errorf("the client secret's source is %s by default, want none", source(cfg.OIDC.ClientSecret))
	}
	if !slices.Equal(cfg.OIDC.Scopes, []string{"openid", "profile"}) {
		t.Errorf("the scopes are %q by default, want openid profile", cfg.OIDC.Scopes)
	}
}

// testOIDCEverySetting reads every OIDC setting when all are given.
func testOIDCEverySetting(t *testing.T) {
	t.Parallel()

	cfg, err := setup{env: providerEnv(env{
		"PISATI_OIDC_SCOPES": "openid,profile,email", "PISATI_OIDC_MFA_AMR": "mfa,hwk",
		"PISATI_OIDC_MFA_ACR": "urn:example:loa:2",
	})}.load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	o := cfg.OIDC
	u, ok := o.Issuer.Get()
	if !ok || u.String() != "https://id.example.org/realms/blog" {
		t.Errorf("issuer %v, %v; want the one given, with its path", u.String(), ok)
	}
	if o.ClientID != "pisati" || o.Name != "Example ID" || source(o.ClientSecret) != "file /run/secrets/oidc-client-secret" {
		t.Errorf("client ID %q, name %q, secret %s; want the ones given", o.ClientID, o.Name, source(o.ClientSecret))
	}
	if !slices.Equal(o.Scopes, []string{"openid", "profile", "email"}) || !slices.Equal(o.MFAAMR, []string{"mfa", "hwk"}) ||
		!slices.Equal(o.MFAACR, []string{"urn:example:loa:2"}) {
		t.Errorf("scopes %q, amr %q, acr %q; want the ones given", o.Scopes, o.MFAAMR, o.MFAACR)
	}
}

// testOIDCEveryProblem reports every problem at once.
func testOIDCEveryProblem(t *testing.T) {
	t.Parallel()

	e := providerEnv(env{"PISATI_OIDC_ISSUER": "http://id.example.org", "PISATI_OIDC_NAME": strings.Repeat("n", 41)})
	delete(e, "PISATI_OIDC_CLIENT_ID")
	delete(e, "PISATI_OIDC_CLIENT_SECRET_FILE")
	_, err := setup{env: e}.load(t.Context())
	if !errors.Is(err, config.ErrInvalid) || !errors.Is(err, config.ErrMissing) {
		t.Errorf("error %v does not wrap both ErrInvalid and ErrMissing", err)
	}
	parts := errorParts(err)
	for _, want := range []string{
		"oidc.issuer (PISATI_OIDC_ISSUER)", "oidc.client_id (PISATI_OIDC_CLIENT_ID)",
		"oidc.client_secret_file (PISATI_OIDC_CLIENT_SECRET_FILE)", "oidc.name (PISATI_OIDC_NAME)",
	} {
		if !slices.ContainsFunc(parts, func(e error) bool { return strings.Contains(e.Error(), want) }) {
			t.Errorf("no problem names %s, in %v", want, err)
		}
	}
	if len(parts) != 4 {
		t.Errorf("%d problems, want 4: %v", len(parts), err)
	}
}

// testOIDCName takes a name of 1 to 40 characters and refuses the rest.
func testOIDCName(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"X", strings.Repeat("é", 40), "Example ID"} {
		cfg, err := setup{env: providerEnv(env{"PISATI_OIDC_NAME": name})}.load(t.Context())
		if err != nil || cfg.OIDC.Name != name {
			t.Errorf("the name %q (%d characters): %q, %v; want it taken", name, utf8.RuneCountInString(name),
				cfg.OIDC.Name, err)
		}
	}
	for _, name := range []string{strings.Repeat("é", 41), "Example\tID", "Example\nID", "\x7f", "   ", "\xff"} {
		_, err := setup{env: providerEnv(env{"PISATI_OIDC_NAME": name})}.load(t.Context())
		refused(t, err, config.ErrInvalid, "oidc.name (PISATI_OIDC_NAME)")
	}
}

// testOIDCClientID takes a client ID of printable ASCII and refuses the rest.
func testOIDCClientID(t *testing.T) {
	t.Parallel()

	for _, id := range []string{"pisati", "my client", "a-b_c.d~e"} {
		cfg, err := setup{env: providerEnv(env{"PISATI_OIDC_CLIENT_ID": id})}.load(t.Context())
		if err != nil || cfg.OIDC.ClientID != id {
			t.Errorf("the client ID %q: %q, %v; want it taken", id, cfg.OIDC.ClientID, err)
		}
	}
	for _, id := range []string{"tab\there", "caf\u00e9", "\x00"} {
		_, err := setup{env: providerEnv(env{"PISATI_OIDC_CLIENT_ID": id})}.load(t.Context())
		refused(t, err, config.ErrInvalid, "oidc.client_id (PISATI_OIDC_CLIENT_ID)")
	}
}

// testOIDCIssuer takes an https issuer, or http on localhost, and refuses the rest.
func testOIDCIssuer(t *testing.T) {
	t.Parallel()

	for _, issuer := range []string{
		"https://id.example.org", "https://id.example.org/", "https://id.example.org:8443/tenant/x",
		"http://localhost:9000/realms/blog", "http://127.0.0.1:9000", "http://[::1]:9000",
	} {
		cfg, err := setup{env: providerEnv(env{"PISATI_OIDC_ISSUER": issuer})}.load(t.Context())
		if u, ok := cfg.OIDC.Issuer.Get(); err != nil || !ok || u.String() != issuer {
			t.Errorf("the issuer %q: %q, %v; want it taken as it is", issuer, u.String(), err)
		}
	}
	for _, issuer := range []string{
		"http://id.example.org", "ftp://id.example.org", "https://id.example.org?tenant=x",
		"https://id.example.org/#x", "https://user:password@id.example.org", "id.example.org",
	} {
		_, err := setup{env: providerEnv(env{"PISATI_OIDC_ISSUER": issuer})}.load(t.Context())
		refused(t, err, config.ErrInvalid, "oidc.issuer (PISATI_OIDC_ISSUER)")
		// A URL may hold a password: no part of one is shown.
		if err != nil && (strings.Contains(err.Error(), "user:password") || strings.Contains(err.Error(), "tenant=x")) {
			t.Errorf("error %q repeats the issuer", err)
		}
	}
}

// testOIDCSecretNeverValue refuses the client secret as a setting's value and never repeats it.
func testOIDCSecretNeverValue(t *testing.T) {
	t.Parallel()

	const secret = "correct-horse-battery-staple-client"
	for name, s := range map[string]setup{
		"in a file": {
			files: fstest.MapFS{"pisati.toml": tomlFile("[oidc]\nclient_secret = \"" + secret + "\"\n")},
			env:   providerEnv(nil),
		},
		"in its variable": {env: providerEnv(env{"PISATI_OIDC_CLIENT_SECRET": secret})},
	} {
		_, err := s.load(t.Context())
		refused(t, err, config.ErrInvalid, "oidc.client_secret ", "oidc.client_secret_file (PISATI_OIDC_CLIENT_SECRET_FILE)")
		if err != nil && strings.Contains(err.Error(), secret) {
			t.Errorf("%s: error %q holds the secret", name, err)
		}
	}
}

// testOIDCSecretCredential prefers the client secret's file to its credential.
func testOIDCSecretCredential(t *testing.T) {
	t.Parallel()

	e := providerEnv(nil)
	delete(e, "PISATI_OIDC_CLIENT_SECRET_FILE")
	creds := fstest.MapFS{"pisati-oidc-client-secret": &fstest.MapFile{Data: []byte("s3cret\n"), Mode: 0o400}}
	cfg, err := setup{env: e, creds: creds}.load(t.Context())
	if err != nil || source(cfg.OIDC.ClientSecret) != "credential pisati-oidc-client-secret" {
		t.Errorf("with the credential alone: %s, %v; want the credential", source(cfg.OIDC.ClientSecret), err)
	}
	cfg, err = setup{env: providerEnv(nil), creds: creds}.load(t.Context())
	if err != nil || source(cfg.OIDC.ClientSecret) != "file /run/secrets/oidc-client-secret" {
		t.Errorf("with the file and the credential: %s, %v; want the file", source(cfg.OIDC.ClientSecret), err)
	}
}

// testOIDCBadLists refuses a scope or a trusted value of no form.
func testOIDCBadLists(t *testing.T) {
	t.Parallel()

	for key, value := range map[string]string{
		"PISATI_OIDC_SCOPES":  `openid,"profile"`,
		"PISATI_OIDC_MFA_AMR": "mfa,",
		"PISATI_OIDC_MFA_ACR": "loa 2",
	} {
		_, err := setup{env: providerEnv(env{key: value})}.load(t.Context())
		refused(t, err, config.ErrInvalid, strings.ToLower(strings.TrimPrefix(key, "PISATI_OIDC_")))
	}
}

func TestParseOptionalIssuer(t *testing.T) {
	t.Parallel()

	o, err := config.ParseOptionalIssuer("")
	if _, set := o.Get(); err != nil || set {
		t.Errorf("ParseOptionalIssuer(\"\") = set %v, %v; want unset and no error", set, err)
	}
	if _, set := (config.OptionalIssuer{}).Get(); set {
		t.Error("the zero OptionalIssuer is set")
	}
}

func FuzzParseOptionalIssuer(f *testing.F) {
	for _, s := range []string{
		"", "https://id.example.org", "http://localhost:9000/x", "http://id.example.org", "https://u:p@id.example.org",
		"https://id.example.org?x", "https://[::1]/", "https://ID.Example.org:443/a/b/", "https://%zz",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		o, err := config.ParseOptionalIssuer(s)
		u, set := o.Get()
		switch {
		case err != nil:
			if set {
				t.Fatalf("ParseOptionalIssuer(%q) refused it and set it", s)
			}
			if !errors.Is(err, config.ErrInvalid) {
				t.Fatalf("ParseOptionalIssuer(%q): %v does not wrap ErrInvalid", s, err)
			}
		case s == "":
			if set {
				t.Fatal("the empty issuer is set")
			}
		default:
			plain := u.Scheme == "http" && localhost(u.Hostname())
			if !set || (u.Scheme != "https" && !plain) || u.User != nil ||
				u.RawQuery != "" || u.Fragment != "" || u.Host == "" {
				t.Fatalf("ParseOptionalIssuer(%q) took %q, which breaks its rule", s, u.String())
			}
			again, err := config.ParseOptionalIssuer(u.String())
			if v, ok := again.Get(); err != nil || !ok || v.String() != u.String() {
				t.Fatalf("%q, from %q, does not parse back to itself: %q, %v", u.String(), s, v.String(), err)
			}
		}
	})
}
