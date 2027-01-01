// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mail

import "github.com/pisati-platform/pisati/internal/core/account"

// Confirmation is whether an address is confirmed: its holder opened the
// link sent to it. The zero Confirmation is Unconfirmed.
type Confirmation uint8

// The confirmations.
const (
	// Unconfirmed is an address not confirmed yet, or not known to be.
	Unconfirmed Confirmation = iota
	// Confirmed is an address its holder confirmed.
	Confirmed
)

// Receives reports whether a message of kind k goes to an address of an
// account in state s, the address being as c says. It is asked when the message is queued and again when it is
// sent, so that a change between the two stops it.
//
// A pending account receives nothing. A disabled account receives only
// GroupSecurity mail. An active account receives every kind. Every kind
// needs a confirmed address, except those that ask an address to confirm
// itself: KindAddressConfirm, KindSubscribeConfirm and KindReplyToConfirm.
// For a blog's confirmations, s is the state of the blog's owner.
func Receives(k Kind, s account.State, c Confirmation) bool {
	if c != Confirmed && !k.confirms() {
		return false
	}
	switch s {
	case account.StateActive:
		return k.Group() != 0
	case account.StateDisabled:
		return k.Group() == GroupSecurity
	case account.StatePending:
	}
	return false
}
