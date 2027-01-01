// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package federation

import (
	"errors"
	"net/netip"
	"net/url"

	"github.com/pisati-platform/pisati/internal/core/closed"
	"github.com/pisati-platform/pisati/internal/core/site"
)

// Mode is whom the site federates with. The zero Mode is ModeOpen.
type Mode uint8

// The federation modes.
const (
	// ModeOpen federates with every server that is not blocked.
	ModeOpen Mode = iota
	// ModeAllowList federates only with the servers on the allow list,
	// less any that are blocked.
	ModeAllowList
)

// String returns m as the setting spells it, open or allow-list; "" for
// any value that is not one of the constants.
func (m Mode) String() string {
	switch m {
	case ModeOpen:
		return "open"
	case ModeAllowList:
		return "allow-list"
	}
	return ""
}

// ParseMode returns the Mode that String spells as s and true, or the
// zero Mode and false for any other s, "" included.
func ParseMode(s string) (Mode, bool) {
	return closed.Parse(s, ModeOpen)
}

// Settings are what an admin sets for federation.
type Settings struct {
	// Federation turns federation on.
	Federation site.Switch
	// Usage turns on the anonymous usage numbers that NodeInfo reports.
	Usage site.Switch
	// Mode says whom the site federates with.
	Mode Mode
}

// DefaultSettings returns the settings a site starts with: federation
// off, open mode, usage numbers off.
func DefaultSettings() Settings {
	return Settings{}
}

// The ways CanTurnOn refuses. Each is returned as it is, so its message
// is fixed and never holds the origin.
var (
	// ErrNeedsHTTPS is an origin that is not https.
	ErrNeedsHTTPS = errors.New("federation needs the site's address to be https")
	// ErrNeedsName is an origin whose host is an IP address, not a name.
	ErrNeedsName = errors.New("federation needs the site's address to be a name, not an IP address")
	// ErrNeedsNoPort is an origin with a port.
	ErrNeedsNoPort = errors.New("federation needs the site's address to have no port")
	// ErrMembersOnly is members-only reading on.
	ErrMembersOnly = errors.New("federation needs members-only reading off")
)

// CanTurnOn returns what stops federation from being turned on for a
// site at origin, such as https://example.social, with settings s, or
// nil. It returns ErrNeedsHTTPS unless the origin is https,
// ErrNeedsName for an IP address, ErrNeedsNoPort for a port, and
// ErrMembersOnly for members-only reading on, joined when several hold.
func CanTurnOn(origin string, s site.Settings) error {
	var errs []error
	u, err := url.Parse(origin)
	if err != nil {
		errs = append(errs, ErrNeedsHTTPS)
	} else {
		if u.Scheme != "https" {
			errs = append(errs, ErrNeedsHTTPS)
		}
		if _, err := netip.ParseAddr(u.Hostname()); err == nil {
			errs = append(errs, ErrNeedsName)
		}
		if u.Port() != "" {
			errs = append(errs, ErrNeedsNoPort)
		}
	}
	if s.MembersOnly == site.On {
		errs = append(errs, ErrMembersOnly)
	}
	return errors.Join(errs...)
}
