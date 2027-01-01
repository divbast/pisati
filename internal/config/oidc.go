// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package config

import (
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/pisati-platform/pisati/internal/explain"
)

// MaxProviderNameChars is how long the name of the OIDC provider, which
// the sign-in button shows, may be: 40 characters.
const MaxProviderNameChars = 40

// OIDC is the OpenID Connect provider visitors may sign in with: none
// while Issuer is unset, as by default. In a Config from Load with an
// Issuer, ClientID, ClientSecret and Name are set too.
type OIDC struct {
	// Issuer is the provider's issuer URL, which its discovery document
	// names exactly.
	Issuer OptionalIssuer
	// ClientID is the client ID the provider gave Pisati.
	ClientID string
	// ClientSecret is where the client secret comes from: a FromFile or a
	// FromCredential with an Issuer, and NoSecret without one, when none
	// is given.
	ClientSecret SecretSource
	// Scopes are the scopes the settings give, openid profile by default.
	// They may leave openid out: app.NewOIDC asks for it whatever they
	// say.
	Scopes []string
	// Name is what the sign-in button and the security page call the
	// provider: 1 to MaxProviderNameChars characters.
	Name string
	// MFAAMR and MFAACR are the amr and acr values Pisati takes as the
	// provider's word that it asked for a second factor: none by default.
	MFAAMR, MFAACR []string
}

// OptionalIssuer is an OIDC provider's issuer URL, or nothing: an https
// URL, or an http URL on localhost, 127.0.0.1 or [::1], as for the base
// URL, with no user information, query or fragment, and a path allowed.
// Its host is in the canonical form a BaseURL's is. The zero
// OptionalIssuer holds nothing.
type OptionalIssuer struct {
	u   url.URL
	set bool
}

// issuerFix says what oidc.issuer takes.
const issuerFix = "Set it to the provider's issuer URL, exactly as the provider's discovery document writes it: an " +
	"https URL, such as https://id.example.org/realms/blog, or, for a provider on this machine alone, an http URL on " +
	"localhost, 127.0.0.1 or [::1]; or set it to nothing, for no provider"

// ParseOptionalIssuer returns s as an OptionalIssuer: an empty s gives one
// that holds nothing. It returns an error wrapping ErrInvalid when s is
// not such a URL, saying why without repeating s.
func ParseOptionalIssuer(s string) (OptionalIssuer, error) {
	if s == "" {
		return OptionalIssuer{}, nil
	}
	u, why := parseWebURL(s)
	if why == "" && u.Scheme == "http" && !loopback(u.Hostname()) {
		why = "is an http URL on a host other than localhost, 127.0.0.1 or [::1], where Pisati takes only https"
	}
	if why != "" {
		return OptionalIssuer{}, &badValueError{hidden: whyURLHidden, why: why, fix: issuerFix}
	}
	return OptionalIssuer{u: u, set: true}, nil
}

// Get returns the URL, and whether there is one.
func (o OptionalIssuer) Get() (url.URL, bool) {
	return o.u, o.set
}

// parseProviderName returns s as the provider's name: 1 to
// MaxProviderNameChars characters of text, none of them a control
// character, such as a tab or a line break.
func parseProviderName(s string) (string, error) {
	const fix = "Set it to the provider's name, as the site's visitors know it, such as Example ID: 1 to 40 characters"
	switch n := utf8.RuneCountInString(s); {
	case !utf8.ValidString(s):
		return "", &badValueError{value: strings.ToValidUTF8(s, "�"), why: "is not text in UTF-8", fix: fix}
	case strings.TrimSpace(s) == "":
		return "", &badValueError{value: s, why: "is empty, or only spaces", fix: fix}
	case n > MaxProviderNameChars:
		return "", &badValueError{value: s, why: "is longer than 40 characters", fix: fix}
	case strings.ContainsFunc(s, unicode.IsControl):
		return "", &badValueError{value: s, why: "has a control character in it, such as a tab or a line break", fix: fix}
	}
	return s, nil
}

// parseClientID returns s as the client ID the provider gave Pisati:
// printable ASCII characters, spaces among them, as RFC 6749 writes a
// client ID.
func parseClientID(s string) (string, error) {
	if !asciiText(s) {
		return "", &badValueError{
			value: strings.ToValidUTF8(s, "�"), why: "is not the client ID the provider gave Pisati: it holds a " +
				"character other than a letter, a digit, a space or a punctuation mark of ASCII",
			fix: "Set it to the client ID exactly as the provider shows it",
		}
	}
	return s, nil
}

// asciiText reports whether s is not empty and every byte of it is
// printable ASCII, the space among them.
func asciiText(s string) bool {
	return s != "" && !strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r > 0x7e })
}

// token reports whether s is one scope token, as RFC 6749 §3.3 writes
// one: printable ASCII but for the space, the double quote and the
// backslash. An amr or acr value Pisati trusts is held to the same rule.
func token(s string) bool {
	return asciiText(s) && !strings.ContainsAny(s, ` "\`)
}

// applyTokens returns an apply that stores items, each a token, in the
// list of the Config that field reaches, with what the setting holds
// named as what.
func applyTokens(what string, field func(*Config) *[]string) func(*Config, []string) []error {
	return func(c *Config, items []string) []error {
		var errs []error
		kept := make([]string, 0, len(items))
		for _, item := range items {
			if !token(item) {
				errs = append(errs, &badValueError{
					value: strings.ToValidUTF8(item, "�"), item: true,
					why: "is not " + what + ": it is empty, or holds a space, a double quote, a backslash or a " +
						"character outside printable ASCII",
					fix: "Write each item as the provider spells it, separated by commas in the variable, or as a " +
						"list in square brackets in a file",
				})
				continue
			}
			kept = append(kept, item)
		}
		*field(c) = kept
		return errs
	}
}

// missingProvider reports oidc.client_id, oidc.client_secret_file and
// oidc.name missing when given names an issuer, as built into o, but a
// setting a file holds in another case, in otherCase, which is reported
// unknown already.
func missingProvider(given oidcLayer, o OIDC, otherCase map[string]bool) []error {
	if given.Issuer == nil || *given.Issuer == "" {
		return nil
	}
	var errs []error
	if given.ClientID == nil && !otherCase["oidc.client_id"] {
		errs = append(errs, explain.New(ErrMissing, "%s is not set, but %s is set, so Pisati needs the client ID the "+
			"provider gave it. Set %s to that client ID", label("oidc.client_id"), label("oidc.issuer"), "oidc.client_id"))
	}
	if _, none := o.ClientSecret.(NoSecret); none && !otherCase["oidc.client_secret_file"] {
		errs = append(errs, explain.New(ErrMissing, "%s is not set, and no credential %s is given, but %s is set, so "+
			"Pisati needs the client secret the provider gave it. Put the client secret in a file of its own, readable "+
			"by the user that runs Pisati alone, and set %s to that file's full path", label("oidc.client_secret_file"),
			oidcSecretCredential, label("oidc.issuer"), "oidc.client_secret_file"))
	}
	if given.Name == nil && !otherCase["oidc.name"] {
		errs = append(errs, explain.New(ErrMissing, "%s is not set, but %s is set, and the sign-in button shows the "+
			"provider's name. Set %s to the provider's name, as the site's visitors know it, of 1 to 40 characters",
			label("oidc.name"), label("oidc.issuer"), "oidc.name"))
	}
	return errs
}
