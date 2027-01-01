// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package config

import (
	"strconv"
	"strings"

	"github.com/pisati-platform/pisati/internal/explain"
	"github.com/pisati-platform/pisati/internal/mailkit"
)

// Gopher is where Pisati serves Gopher, and how readers and the server
// name it: off while Listen is unset, as by default. None of the settings
// has a default, so in a Config from Load either all four are set or none.
type Gopher struct {
	// Listen is the address Pisati listens on.
	Listen ListenAddr
	// Host is the host name or IP address readers connect to.
	Host GopherHost
	// Port is the port readers connect to: 1 to 65535.
	Port int
	// Contact is the public address for questions: ASCII, as the standard
	// has no other form.
	Contact mailkit.Address
}

// On reports whether Gopher is on: whether gopher.listen is set.
func (g Gopher) On() bool {
	return g.Listen.Port() != 0
}

// GopherHost is the host name or IP address Gopher readers connect to, or
// nothing: a host name in ASCII, in lower case, or an IP address, with no
// scheme, brackets or port. The zero GopherHost holds nothing.
type GopherHost struct {
	name string
}

// Get returns the host, and whether there is one.
func (h GopherHost) Get() (string, bool) {
	return h.name, h.name != ""
}

// String returns the host, or "" for none.
func (h GopherHost) String() string {
	return h.name
}

// gopherHostFix says what gopher.host takes.
const gopherHostFix = "Set it to the host name readers connect to, such as example.org, or to an IP address, with no " +
	"gopher:// before it and no port after it. Write a name with letters outside English in its xn-- form"

// ParseGopherHost returns s as a GopherHost, or an error wrapping
// ErrInvalid when s is neither an ASCII host name nor an IP address. The
// error shows a refused s, as Gopher shows the host to every reader,
// unless s holds an @, as a URL holding a password does.
func ParseGopherHost(s string) (GopherHost, error) {
	hidden := ""
	if strings.Contains(s, "@") {
		hidden = smtpHostHidden
	}
	name, err := parseHost(s, hidden, gopherHostFix, "a Gopher reader's address", "gopher://")
	return GopherHost{name: name}, err
}

// parseGopherPort returns s as a port from 1 to 65535.
func parseGopherPort(s string) (int, error) {
	n, err := strconv.ParseUint(s, 10, 16)
	if err != nil || n == 0 {
		return 0, &badValueError{value: s, why: "is not a port", fix: "Set it to a number from 1 to 65535, such as 70"}
	}
	return int(n), nil
}

// parseGopherContact returns s as the public contact address: one that
// mailkit.ParseAddress takes, and that is all ASCII.
func parseGopherContact(s string) (mailkit.Address, error) {
	const fix = "Set it to an email address for questions about this server, such as me@example.org, with only " +
		"English letters, digits and punctuation"
	a, err := mailkit.ParseAddress(s)
	if err != nil || !a.ASCII() {
		return mailkit.Address{}, &badValueError{
			value: s, why: "is not one email address written as name@domain in English letters, with no display name or " +
				"angle brackets",
			fix: fix,
		}
	}
	return a, nil
}

// gopherKeys returns the settings of the gopher section, in the table's
// order.
func gopherKeys() []string {
	return []string{"gopher.listen", "gopher.host", "gopher.port", "gopher.contact"}
}

// missingGopher reports each setting of the gopher section that given
// lacks, when it sets some but not all: the four turn Gopher on together.
// A setting a file holds in another case, in otherCase, is reported
// unknown already.
func missingGopher(given gopherLayer, otherCase map[string]bool) []error {
	values := [...]*string{given.Listen, given.Host, given.Port, given.Contact}
	var set, unset []string
	for i, key := range gopherKeys() {
		switch {
		case values[i] != nil && *values[i] != "":
			set = append(set, key)
		case !otherCase[key]:
			unset = append(unset, key)
		}
	}
	if len(set) == 0 {
		return nil
	}
	verb := "are"
	if len(set) == 1 {
		verb = "is"
	}
	var errs []error
	for _, key := range unset {
		errs = append(errs, explain.New(ErrMissing, "%s is not set, but %s %s. Set all four gopher settings to turn Gopher "+
			"on, or remove them all", label(key), strings.Join(set, ", "), verb))
	}
	return errs
}
