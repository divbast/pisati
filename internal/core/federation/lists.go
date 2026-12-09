// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package federation

import "slices"

// MaxListed is the most domains the block list and the allow list hold
// together, which bounds the check every request makes.
const MaxListed = 10000

// Admission is what Lists decides about a host.
type Admission uint8

// The decisions.
const (
	// Admitted: the host may be federated with.
	Admitted Admission = iota
	// Blocked: the host, or a domain above it, is on the block list. A
	// block wins over the allow list.
	Blocked
	// NotListed: in allow-list mode, the host is not on the allow list.
	NotListed
	// Malformed: the host is not a well-formed name, so no list can say
	// anything about it; it is never federated with, in either mode.
	Malformed
)

// String returns a as words; "" for any value that is not one of the
// constants.
func (a Admission) String() string {
	switch a {
	case Admitted:
		return "admitted"
	case Blocked:
		return "blocked"
	case NotListed:
		return "not listed"
	case Malformed:
		return "malformed"
	}
	return ""
}

// Lists are the block list and the allow list. The zero Lists is two
// empty lists. A Lists never changes once made.
type Lists struct {
	blocked []Domain
	allowed []Domain
}

// NewLists returns the Lists of blocked and allowed, which it copies.
// The caller keeps to MaxListed.
func NewLists(blocked, allowed []Domain) Lists {
	return Lists{blocked: slices.Clone(blocked), allowed: slices.Clone(allowed)}
}

// Admit decides whether the site may federate with host in mode m: a host
// that is not a well-formed name is Malformed, in either mode; a host
// covered by a blocked domain is Blocked, in either mode and whatever the
// allow list says; in allow-list mode a host no allowed domain covers is
// NotListed; any other is Admitted.
func (l Lists) Admit(host string, m Mode) Admission {
	if _, ok := normalHost(host); !ok {
		return Malformed
	}
	if covered(l.blocked, host) {
		return Blocked
	}
	if m == ModeAllowList && !covered(l.allowed, host) {
		return NotListed
	}
	return Admitted
}

// covered reports whether any of domains covers host.
func covered(domains []Domain, host string) bool {
	return slices.ContainsFunc(domains, func(d Domain) bool { return d.Covers(host) })
}
