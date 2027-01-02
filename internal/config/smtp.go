// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package config

import (
	"net/netip"
	"strconv"
	"strings"

	"github.com/pisati-platform/pisati/internal/explain"
	"github.com/pisati-platform/pisati/internal/mailkit"
)

// The numbers of the smtp section.
const (
	// DefaultSMTPRate is how many messages a minute Pisati sends by default.
	DefaultSMTPRate = 60
	// MaxSMTPRate is the most messages a minute smtp.rate takes.
	MaxSMTPRate = 6000
	// MaxSMTPUsernameBytes is the most bytes smtp.username holds.
	MaxSMTPUsernameBytes = 256
	// ImplicitTLSPort and StartTLSPort are the ports smtp.port defaults to,
	// by smtp.security (RFC 8314).
	ImplicitTLSPort = 465
	StartTLSPort    = 587
)

// Security is how Pisati secures its connection to the mail relay. The
// zero Security is SecurityTLS, the default.
type Security uint8

const (
	// SecurityTLS is implicit TLS: the connection starts as TLS (RFC 8314).
	// It is the default, and the zero Security.
	SecurityTLS Security = iota
	// SecurityStartTLS starts in plain text and requires STARTTLS before
	// anything else is sent.
	SecurityStartTLS
)

// String returns s as the configuration spells it: tls or starttls.
func (s Security) String() string {
	switch s {
	case SecurityTLS:
		return "tls"
	case SecurityStartTLS:
		return "starttls"
	}
	return "Security(" + strconv.Itoa(int(s)) + ")"
}

// DefaultPort returns the port smtp.port takes when none is given.
func (s Security) DefaultPort() int {
	if s == SecurityStartTLS {
		return StartTLSPort
	}
	return ImplicitTLSPort
}

// SMTP is the mail relay Pisati sends through: none while Host is unset,
// as by default, and then mail is off. In a Config from Load with a Host,
// every other field is set.
type SMTP struct {
	// Host is the relay's host name or IP address.
	Host SMTPHost
	// Port is the relay's port: 1 to 65535, by default that of Security.
	Port int
	// Security is how the connection is secured: SecurityTLS by default.
	Security Security
	// Username is the user name the relay asks for: printable ASCII, 1 to
	// MaxSMTPUsernameBytes bytes.
	Username string
	// Password is where the password comes from: a FromFile or a
	// FromCredential with a Host, and NoSecret without one.
	Password SecretSource
	// Sender is the address mail comes from: ASCII, as the relay's
	// envelope needs no SMTPUTF8 for it.
	Sender mailkit.Address
	// Rate is how many messages a minute Pisati sends at most: 1 to
	// MaxSMTPRate, DefaultSMTPRate by default.
	Rate int
	// CAFile is the path of a file of PEM certificates that the relay's
	// certificate may chain to, besides the system's: "" for none.
	CAFile string
}

// On reports whether mail is on: whether smtp.host is set.
func (s SMTP) On() bool {
	_, set := s.Host.Get()
	return set
}

// SMTPHost is the relay's host name or IP address, or nothing: a host
// name in ASCII, in lower case, or an IP address, with no scheme, brackets
// or port. The zero SMTPHost holds nothing.
type SMTPHost struct {
	name string
}

// Get returns the host, and whether there is one.
func (h SMTPHost) Get() (string, bool) {
	return h.name, h.name != ""
}

// String returns the host, or "" for none.
func (h SMTPHost) String() string {
	return h.name
}

// smtpHostFix says what smtp.host takes.
const smtpHostFix = "Set it to the relay's host name or IP address, such as smtp.example.org, with no https:// before " +
	"it and no port after it; or set it to nothing, for no mail"

// smtpHostHidden is why a refused host is never shown.
const smtpHostHidden = "an address pasted as a URL may hold a password"

// ParseSMTPHost returns s as an SMTPHost: an empty s gives one that holds
// nothing. It returns an error wrapping ErrInvalid when s is neither a host
// name nor an IP address, and for 0.0.0.0 and ::, which name no relay.
func ParseSMTPHost(s string) (SMTPHost, error) {
	name, err := parseHost(s, smtpHostHidden, smtpHostFix, "a relay's address", "smtp://")
	if addr, notIP := netip.ParseAddr(name); notIP == nil && addr.Unmap().IsUnspecified() {
		return SMTPHost{}, &badValueError{
			value: s, hidden: smtpHostHidden,
			why: "is an address that stands for every address of this machine, not for a relay", fix: smtpHostFix,
		}
	}
	return SMTPHost{name: name}, err
}

// parseHost returns s as a host: an IP address in its shortest form, or a
// host name in lower case, or "" for an empty s. An error it returns is
// about the value, which hidden gives the reason for not showing; whose
// says whose address never has a zone, scheme is an example of a scheme,
// and fix says what to do.
func parseHost(s, hidden, fix, whose, scheme string) (string, error) {
	if s == "" {
		return "", nil
	}
	if addr, err := netip.ParseAddr(s); err == nil {
		if addr.Zone() != "" {
			return "", &badValueError{value: s, hidden: hidden, why: "has a zone in it, which " + whose + " never has", fix: fix}
		}
		return addr.String(), nil
	}
	switch {
	case strings.Contains(s, "://"):
		return "", &badValueError{value: s, hidden: hidden, why: "starts with a scheme, such as " + scheme, fix: fix}
	case strings.ContainsAny(s, ":[]"):
		return "", &badValueError{value: s, hidden: hidden, why: "has a port or brackets in it", fix: fix}
	case !hostName(s):
		return "", &badValueError{value: s, hidden: hidden, why: "is neither a host name nor an IP address", fix: fix}
	}
	return strings.ToLower(s), nil
}

// parseSMTPPort returns s as a port from 1 to 65535.
func parseSMTPPort(s string) (int, error) {
	n, err := strconv.ParseUint(s, 10, 16)
	if err != nil || n == 0 {
		return 0, &badValueError{
			value: s, why: "is not a port", fix: "Set it to a number from 1 to 65535, such as 465 for tls or 587 for starttls",
		}
	}
	return int(n), nil
}

// parseSMTPUsername returns s as the relay's user name: 1 to
// MaxSMTPUsernameBytes bytes of printable ASCII, the space among them,
// but not at either end, where it is a mistake made in copying.
func parseSMTPUsername(s string) (string, error) {
	const (
		hidden = "a user name may be a secret"
		fix    = "Set it to the user name the relay asks for: 1 to 256 characters, none of them outside printable ASCII"
	)
	if !asciiText(s) || len(s) > MaxSMTPUsernameBytes {
		why := "is empty, or holds a character that a user name does not hold, such as a tab or a letter with an accent"
		if len(s) > MaxSMTPUsernameBytes {
			why = "is longer than 256 characters"
		}
		return "", &badValueError{hidden: hidden, why: why, fix: fix}
	}
	if strings.TrimSpace(s) != s {
		return "", &badValueError{hidden: hidden, why: "starts or ends with a space", fix: fix}
	}
	return s, nil
}

// parseSMTPRate returns s as a rate from 1 to MaxSMTPRate messages a minute.
func parseSMTPRate(s string) (int, error) {
	n, err := strconv.ParseUint(s, 10, 16)
	if err != nil || n == 0 || n > MaxSMTPRate {
		return 0, &badValueError{
			value: s, why: "is not a number of messages a minute that Pisati takes",
			fix: "Set it to a number from 1 to 6000, such as 60",
		}
	}
	return int(n), nil
}

// parseSMTPSender returns s as the address mail comes from: one that
// mailkit.ParseAddress takes, and whose part before the @ is ASCII.
func parseSMTPSender(s string) (mailkit.Address, error) {
	const (
		hidden = "it is an email address"
		fix    = "Set it to the address the site's mail comes from, such as noreply@example.org"
	)
	a, err := mailkit.ParseAddress(s)
	if err != nil {
		return mailkit.Address{}, &badValueError{
			hidden: hidden, why: "is not one email address written as name@domain, with no display name or angle brackets",
			fix: fix,
		}
	}
	if !a.ASCII() {
		return mailkit.Address{}, &badValueError{
			hidden: hidden, why: "has a letter outside English before the @, which a relay may refuse to send from",
			fix: fix + ", with only English letters, digits and punctuation before the @",
		}
	}
	return a, nil
}

// setSMTPKeys returns the keys of the smtp section that l sets, apart from
// smtp.host and the refused smtp.password.
func setSMTPKeys(l smtpLayer) []string {
	var keys []string
	for _, s := range settings() {
		if !strings.HasPrefix(s.key, "smtp.") || s.key == "smtp.host" {
			continue
		}
		var set bool
		switch k := s.kind.(type) {
		case text:
			set = *k.field(&layer{SMTP: l}) != nil
		case list:
			set = *k.field(&layer{SMTP: l}) != nil
		case refused:
			// smtp.password is refused whatever else is set.
		}
		if set {
			keys = append(keys, s.key)
		}
	}
	return keys
}

// missingRelay reports what the smtp section lacks. With smtp.host given,
// it reports smtp.username, smtp.password_file and smtp.sender missing,
// each when given does not set it; s holds the password's source, as
// Load found it. Without a host, it reports any other key of the section
// given, which is of no use alone. A setting a file holds in another case,
// in otherCase, is reported unknown already.
func missingRelay(given smtpLayer, s SMTP, otherCase map[string]bool) []error {
	if given.Host == nil || *given.Host == "" {
		keys := setSMTPKeys(given)
		if len(keys) == 0 {
			return nil
		}
		verb := "are"
		if len(keys) == 1 {
			verb = "is"
		}
		return []error{explain.New(ErrMissing, "%s is not set, but %s %s. Set smtp.host to your relay's host name to turn "+
			"mail on, or remove the other smtp settings", label("smtp.host"), strings.Join(keys, ", "), verb)}
	}
	var errs []error
	const needs = "is not set, but smtp.host is, so Pisati needs it to "
	if given.Username == nil && !otherCase["smtp.username"] {
		errs = append(errs, explain.New(ErrMissing, "%s "+needs+"sign in to the relay. Set smtp.username to the user name "+
			"the relay asks for, of 1 to 256 characters of printable ASCII", label("smtp.username")))
	}
	if _, none := s.Password.(NoSecret); none && !otherCase["smtp.password_file"] {
		errs = append(errs, explain.New(ErrMissing, "%s "+needs+"sign in to the relay, and no credential %s is given. Put "+
			"the password in a file of its own, readable only by the user that runs Pisati, and set smtp.password_file to "+
			"its full path", label("smtp.password_file"), smtpPasswordCredential))
	}
	if given.Sender == nil && !otherCase["smtp.sender"] {
		errs = append(errs, explain.New(ErrMissing, "%s "+needs+"say whom its mail comes from. Set smtp.sender to the "+
			"address the site's mail comes from, such as noreply@example.org", label("smtp.sender")))
	}
	return errs
}

// withPortDefault gives s the default port of its security when no source
// gave one: given.Port is nil.
func withPortDefault(given smtpLayer, s *SMTP) {
	if given.Port == nil {
		s.Port = s.Security.DefaultPort()
	}
}
