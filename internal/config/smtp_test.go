// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package config_test

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/pisati-platform/pisati/internal/config"
)

// relayEnv is the environment of a site with a mail relay, every required
// setting given, with more's variables over it.
func relayEnv(more env) env {
	e := env{
		"PISATI_SERVER_BASE_URL":    baseURL,
		"PISATI_SMTP_HOST":          "smtp.example.org",
		"PISATI_SMTP_USERNAME":      "pisati",
		"PISATI_SMTP_PASSWORD_FILE": "/run/secrets/smtp-password",
		"PISATI_SMTP_SENDER":        "noreply@example.org",
	}
	maps.Copy(e, more)
	return e
}

func TestSMTPDefaults(t *testing.T) {
	t.Parallel()

	cfg, err := setup{env: env{"PISATI_SERVER_BASE_URL": baseURL}}.load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	m := cfg.SMTP
	if m.On() {
		t.Error("mail is on with no smtp section")
	}
	if _, ok := m.Password.(config.NoSecret); !ok {
		t.Errorf("the password's source is %s with no section, want none", source(m.Password))
	}
	if m.Security != config.SecurityTLS || m.Rate != 60 || m.CAFile != "" || !m.Sender.IsZero() {
		t.Errorf("security %v, rate %d, CA file %q, sender %q; want tls, 60, none, none", m.Security, m.Rate, m.CAFile, m.Sender)
	}
	// The table's defaults are the ones Load applies.
	for _, r := range config.Table() {
		switch r.Key {
		case "smtp.security":
			if r.Default != "tls" {
				t.Errorf("%s defaults to %q, want tls", r.Key, r.Default)
			}
		case "smtp.rate":
			if r.Default != "60" {
				t.Errorf("%s defaults to %q, want 60", r.Key, r.Default)
			}
		}
	}
}

func TestSMTPSettings(t *testing.T) {
	t.Parallel()

	cfg, err := setup{env: relayEnv(env{
		"PISATI_SMTP_PORT": "2525", "PISATI_SMTP_SECURITY": "starttls", "PISATI_SMTP_RATE": "6000",
		"PISATI_SMTP_CA_FILE": "/etc/ssl/relay-ca.pem", "PISATI_SMTP_HOST": "Mail.Example.ORG",
	})}.load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	m := cfg.SMTP
	if !m.On() || m.Host.String() != "mail.example.org" || m.Port != 2525 || m.Security != config.SecurityStartTLS ||
		m.Username != "pisati" || m.Sender.String() != "noreply@example.org" || m.Rate != 6000 ||
		m.CAFile != "/etc/ssl/relay-ca.pem" || source(m.Password) != "file /run/secrets/smtp-password" {
		t.Errorf("got %+v, want the settings given", m)
	}
}

func TestSMTPEnv(t *testing.T) {
	t.Parallel()

	for _, name := range []string{
		"PISATI_SMTP_HOST", "PISATI_SMTP_PORT", "PISATI_SMTP_SECURITY", "PISATI_SMTP_USERNAME", "PISATI_SMTP_PASSWORD",
		"PISATI_SMTP_PASSWORD_FILE", "PISATI_SMTP_SENDER", "PISATI_SMTP_RATE", "PISATI_SMTP_CA_FILE",
	} {
		if !slices.Contains(knownEnv, name) {
			t.Errorf("%s is not a variable Pisati reads", name)
		}
	}
	// A file gives the same settings, and a variable wins over it.
	files := fstest.MapFS{"pisati.toml": tomlFile(`
[server]
base_url = "https://blog.example.org"
[smtp]
host = "smtp.file.example.org"
username = "from-file"
password_file = "/etc/pisati/smtp-password"
sender = "file@example.org"
rate = "10"
`)}
	cfg, err := setup{files: files, env: env{"PISATI_SMTP_USERNAME": "from-env"}}.load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	m := cfg.SMTP
	if m.Host.String() != "smtp.file.example.org" || m.Username != "from-env" || m.Rate != 10 || m.Port != 465 ||
		source(m.Password) != "file /etc/pisati/smtp-password" {
		t.Errorf("got %+v, want the file's settings with the variable's user name", m)
	}
}

func TestSMTPPortDefaultsBySecurity(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		env  env
		want int
	}{
		{env{}, 465},
		{env{"PISATI_SMTP_SECURITY": "tls"}, 465},
		{env{"PISATI_SMTP_SECURITY": "starttls"}, 587},
		{env{"PISATI_SMTP_SECURITY": "starttls", "PISATI_SMTP_PORT": "25"}, 25},
		{env{"PISATI_SMTP_PORT": "65535"}, 65535},
	} {
		cfg, err := setup{env: relayEnv(tc.env)}.load(t.Context())
		if err != nil || cfg.SMTP.Port != tc.want {
			t.Errorf("%v: port %d, %v; want %d", tc.env, cfg.SMTP.Port, err, tc.want)
		}
	}
}

// TestSMTPTable gives each key values it refuses, and holds the operator
// line each refusal gives.
func TestSMTPTable(t *testing.T) {
	t.Parallel()

	const (
		hostFix = "Set it to the relay's host name or IP address, such as smtp.example.org, with no https:// before it and " +
			"no port after it; or set it to nothing, for no mail"
		hostHidden = ". Pisati does not show the value, because an address pasted as a URL may hold a password"
		senderFix  = "Set it to the address the site's mail comes from, such as noreply@example.org"
		userFix    = "Set it to the user name the relay asks for: 1 to 256 characters, none of them outside printable ASCII"
		portFix    = "Set it to a number from 1 to 65535, such as 465 for tls or 587 for starttls"
		rateFix    = "Set it to a number from 1 to 6000, such as 60"
	)
	tests := []struct {
		name, variable, value, want string
	}{
		{"host with a scheme", "PISATI_SMTP_HOST", "smtp://mail.example.org", `smtp.host (PISATI_SMTP_HOST) is set to a ` +
			`value that starts with a scheme, such as smtp://. ` + hostFix + hostHidden},
		{"host with a port", "PISATI_SMTP_HOST", "mail.example.org:587", `smtp.host (PISATI_SMTP_HOST) is set to a ` +
			`value that has a port or brackets in it. ` + hostFix + hostHidden},
		{"host in brackets", "PISATI_SMTP_HOST", "[::1]", `smtp.host (PISATI_SMTP_HOST) is set to a value ` +
			`that has a port or brackets in it. ` + hostFix + hostHidden},
		{"host with a space", "PISATI_SMTP_HOST", "mail example", `smtp.host (PISATI_SMTP_HOST) is set to a value ` +
			`that is neither a host name nor an IP address. ` + hostFix + hostHidden},
		{"host that is every address", "PISATI_SMTP_HOST", "0.0.0.0", `smtp.host (PISATI_SMTP_HOST) is set to a value that ` +
			`is an address that stands for every address of this machine, not for a relay. ` + hostFix + hostHidden},
		{"host that is every IPv6 address", "PISATI_SMTP_HOST", "::", `smtp.host (PISATI_SMTP_HOST) is set to a value that ` +
			`is an address that stands for every address of this machine, not for a relay. ` + hostFix + hostHidden},
		{"port zero", "PISATI_SMTP_PORT", "0", `smtp.port (PISATI_SMTP_PORT) is set to "0", which is not a port. ` + portFix},
		{"port too big", "PISATI_SMTP_PORT", "65536", `smtp.port (PISATI_SMTP_PORT) is set to "65536", which is not a ` +
			`port. ` + portFix},
		{"port with letters", "PISATI_SMTP_PORT", "smtp", `smtp.port (PISATI_SMTP_PORT) is set to "smtp", which is not a ` +
			`port. ` + portFix},
		{"security", "PISATI_SMTP_SECURITY", "plain", `smtp.security (PISATI_SMTP_SECURITY) is set to "plain", which is ` +
			`not one of the values it takes. Set it to tls or starttls`},
		{"user name empty", "PISATI_SMTP_USERNAME", "", `smtp.username (PISATI_SMTP_USERNAME) is set to a value that ` +
			`is empty, or holds a character that a user name does not hold, such as a tab or a letter with an accent. ` +
			userFix + `. Pisati does not show the value, because a user name may be a secret`},
		{"user name with an accent", "PISATI_SMTP_USERNAME", "café", `smtp.username (PISATI_SMTP_USERNAME) is set to a ` +
			`value that is empty, or holds a character that a user name does not hold, such as a tab or a letter with an ` +
			`accent. ` + userFix + `. Pisati does not show the value, because a user name may be a secret`},
		{"user name ending with a space", "PISATI_SMTP_USERNAME", "pisati ", `smtp.username (PISATI_SMTP_USERNAME) is set to a ` +
			`value that starts or ends with a space. ` + userFix + `. Pisati does not show the value, because a user name ` +
			`may be a secret`},
		{"user name too long", "PISATI_SMTP_USERNAME", strings.Repeat("u", 257), `smtp.username (PISATI_SMTP_USERNAME) is ` +
			`set to a value that is longer than 256 characters. ` + userFix + `. Pisati does not show the value, because a ` +
			`user name may be a secret`},
		{"sender not an address", "PISATI_SMTP_SENDER", "Pisati <a@example.org>", `smtp.sender (PISATI_SMTP_SENDER) is set ` +
			`to a value that is not one email address written as name@domain, with no display name or angle brackets. ` +
			senderFix + `. Pisati does not show the value, because it is an email address`},
		{"sender not ASCII", "PISATI_SMTP_SENDER", "réponse@example.org", `smtp.sender (PISATI_SMTP_SENDER) is set to a ` +
			`value that has a letter outside English before the @, which a relay may refuse to send from. ` + senderFix +
			`, with only English letters, digits and punctuation before the @. Pisati does not show the value, because it ` +
			`is an email address`},
		{"rate zero", "PISATI_SMTP_RATE", "0", `smtp.rate (PISATI_SMTP_RATE) is set to "0", which is not a number of ` +
			`messages a minute that Pisati takes. ` + rateFix},
		{"rate too big", "PISATI_SMTP_RATE", "6001", `smtp.rate (PISATI_SMTP_RATE) is set to "6001", which is not a ` +
			`number of messages a minute that Pisati takes. ` + rateFix},
		{"CA file relative", "PISATI_SMTP_CA_FILE", "ca.pem", `smtp.ca_file (PISATI_SMTP_CA_FILE) is set to a value that ` +
			`is not a full path. Set it to a full path, which starts with "/". Pisati does not show the value, because it ` +
			`may be a secret, such as a key, given in place of a path`},
		{"password file with dots", "PISATI_SMTP_PASSWORD_FILE", "/run/../smtp", `smtp.password_file ` +
			`(PISATI_SMTP_PASSWORD_FILE) is set to a value that has "." or ".." as one of its directory names. Set it to ` +
			`the full path that it names, written with no "." or ".." in it. Pisati does not show the value, because it ` +
			`may be a secret, such as a key, given in place of a path`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			_, err := setup{env: relayEnv(env{tc.variable: tc.value})}.load(t.Context())
			if !errors.Is(err, config.ErrInvalid) {
				t.Fatalf("error %v does not wrap ErrInvalid", err)
			}
			want := tc.want + ". The value comes from the environment variable " + tc.variable
			if parts := errorParts(err); len(parts) != 1 || parts[0].Error() != want {
				t.Errorf("error %q, want %q", err, want)
			}
		})
	}
}

func TestSMTPPasswordRefusedInPlace(t *testing.T) {
	t.Parallel()

	const (
		seed = "hunter2-the-password-itself"
		want = "smtp.password is never taken as a setting, so it can't leak through a file or the environment. Put the " +
			"password in a file of its own, readable only by the user that runs Pisati, and set smtp.password_file to its " +
			"full path."
	)
	for name, s := range map[string]setup{
		"variable": {env: relayEnv(env{"PISATI_SMTP_PASSWORD": seed})},
		"file": {
			files: fstest.MapFS{"pisati.toml": tomlFile("[smtp]\npassword = \"" + seed + "\"\n")},
			env:   relayEnv(nil),
		},
	} {
		_, err := s.load(t.Context())
		if !errors.Is(err, config.ErrInvalid) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error %v, want %q", name, err, want)
		}
		if strings.Contains(err.Error(), seed) {
			t.Errorf("%s: the error shows the password", name)
		}
	}
}

func TestSMTPPasswordNeverShown(t *testing.T) {
	t.Parallel()

	const seed = "the-relay-password-seed"
	for _, e := range []env{
		relayEnv(env{"PISATI_SMTP_PASSWORD": seed}),
		relayEnv(env{"PISATI_SMTP_PASSWORD_FILE": seed}),
		relayEnv(env{"PISATI_SMTP_PASSWORD": seed, "PISATI_SMTP_PORT": "x", "PISATI_SMTP_RATE": "x"}),
	} {
		_, err := setup{env: e}.load(t.Context())
		if err == nil {
			t.Fatal("Load succeeded")
		}
		if strings.Contains(err.Error(), seed) {
			t.Errorf("the error shows the password: %v", err)
		}
	}
	cfg, err := setup{env: relayEnv(nil)}.load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, shown := range []string{fmt.Sprintf("%+v", cfg.SMTP), fmt.Sprintf("%+v", cfg)} {
		if strings.Contains(shown, seed) {
			t.Error("the printed Config shows the password")
		}
	}
}

func TestSMTPMissingWithHost(t *testing.T) {
	t.Parallel()

	_, err := setup{env: env{"PISATI_SERVER_BASE_URL": baseURL, "PISATI_SMTP_HOST": "smtp.example.org"}}.load(t.Context())
	if !errors.Is(err, config.ErrMissing) {
		t.Fatalf("error %v does not wrap ErrMissing", err)
	}
	want := []string{
		"smtp.username (PISATI_SMTP_USERNAME) is not set, but smtp.host is, so Pisati needs it to sign in to the relay. " +
			"Set smtp.username to the user name the relay asks for, of 1 to 256 characters of printable ASCII",
		"smtp.password_file (PISATI_SMTP_PASSWORD_FILE) is not set, but smtp.host is, so Pisati needs it to sign in to " +
			"the relay, and no credential pisati-smtp-password is given. Put the password in a file of its own, readable " +
			"only by the user that runs Pisati, and set smtp.password_file to its full path",
		"smtp.sender (PISATI_SMTP_SENDER) is not set, but smtp.host is, so Pisati needs it to say whom its mail comes " +
			"from. Set smtp.sender to the address the site's mail comes from, such as noreply@example.org",
	}
	var got []string
	for _, p := range errorParts(err) {
		got = append(got, p.Error())
	}
	if !slices.Equal(got, want) {
		t.Errorf("problems %q, want %q", got, want)
	}

	// The credential gives the password.
	_, err = setup{
		env:   env{"PISATI_SERVER_BASE_URL": baseURL, "PISATI_SMTP_HOST": "smtp.example.org"},
		creds: fstest.MapFS{"pisati-smtp-password": {Data: []byte("x")}},
	}.load(t.Context())
	if parts := errorParts(err); len(parts) != 2 || strings.Contains(err.Error(), "smtp.password_file") {
		t.Errorf("with the credential: %v, want the user name and the sender alone", err)
	}
}

func TestSMTPCredential(t *testing.T) {
	t.Parallel()

	e := relayEnv(nil)
	delete(e, "PISATI_SMTP_PASSWORD_FILE")
	cfg, err := setup{env: e, creds: fstest.MapFS{"pisati-smtp-password": {Data: []byte("x")}}}.load(t.Context())
	if err != nil || source(cfg.SMTP.Password) != "credential pisati-smtp-password" {
		t.Errorf("source %s, %v; want the credential", source(cfg.SMTP.Password), err)
	}
}

func TestSMTPWithoutHost(t *testing.T) {
	t.Parallel()

	_, err := setup{env: env{
		"PISATI_SERVER_BASE_URL": baseURL, "PISATI_SMTP_PORT": "587", "PISATI_SMTP_SENDER": "noreply@example.org",
	}}.load(t.Context())
	const want = "smtp.host (PISATI_SMTP_HOST) is not set, but smtp.port, smtp.sender are. Set smtp.host to your relay's " +
		"host name to turn mail on, or remove the other smtp settings"
	if !errors.Is(err, config.ErrMissing) || err.Error() != want {
		t.Errorf("error %q, want %q", err, want)
	}
	_, err = setup{env: env{"PISATI_SERVER_BASE_URL": baseURL, "PISATI_SMTP_RATE": "5"}}.load(t.Context())
	if err == nil || !strings.Contains(err.Error(), "but smtp.rate is. Set smtp.host") {
		t.Errorf("one key set: %v", err)
	}
	// An empty host is no host.
	_, err = setup{env: env{"PISATI_SERVER_BASE_URL": baseURL, "PISATI_SMTP_HOST": ""}}.load(t.Context())
	if err != nil {
		t.Errorf("an empty host alone: %v", err)
	}
}

// TestSMTPHostNeverShowsAURL: a host pasted as a URL with a password in it
// is refused without showing any of it, in each branch of the rule.
func TestSMTPHostNeverShowsAURL(t *testing.T) {
	t.Parallel()

	for name, value := range map[string]string{
		"scheme":       "smtp://user:secret@mail.example.org:587",
		"port":         "user:secret@mail.example.org:587",
		"brackets":     "[user:secret@mail.example.org]",
		"neither":      "secret@mail.example.org",
		"zone":         "fe80::1%secret",
		"unclassified": "se cret.example.org",
	} {
		_, err := setup{env: relayEnv(env{"PISATI_SMTP_HOST": value})}.load(t.Context())
		if !errors.Is(err, config.ErrInvalid) {
			t.Errorf("%s: error %v does not wrap ErrInvalid", name, err)
			continue
		}
		msg := err.Error()
		if strings.Contains(msg, "secret") || strings.Contains(msg, value) || !strings.Contains(msg, "smtp.host (PISATI_SMTP_HOST)") {
			t.Errorf("%s: error %q shows the value, or does not name the key", name, msg)
		}
	}
}
