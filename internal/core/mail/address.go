// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mail

import "github.com/pisati-platform/pisati/internal/mailkit"

// Owner is which account holds a proposed address already, as the
// address's keyed hash finds it. The zero Owner is unspecified.
type Owner uint8

// The owners.
const (
	// OwnerNone is an address no account holds.
	OwnerNone Owner = iota + 1
	// OwnerSelf is an address the account asking holds already.
	OwnerSelf
	// OwnerOther is an address another account holds.
	OwnerOther
)

// Plan is what asking to change an account's address to a proposed one
// does. Every Plan gets the same answer on the page, so that it tells
// nothing about who holds the address.
//
//sumtype:decl
type Plan interface {
	plan()
}

// ConfirmNew stores the proposed address as pending and sends it a
// confirmation link; when NotifyOld, the current address is told of the
// change too, with a link to report it.
type ConfirmNew struct {
	NotifyOld bool
}

// TellTaken sends the proposed address's holder a notice that another
// account tried to add it, and changes nothing.
type TellTaken struct{}

// Unchanged changes nothing and sends nothing.
type Unchanged struct{}

func (ConfirmNew) plan() {}
func (TellTaken) plan()  {}
func (Unchanged) plan()  {}

// PlanChange decides what asking to change an account's address from
// current (the zero Address for none) to proposed does, given owner, who
// holds proposed already. A proposed address whose Fold is current's, or
// one the account holds already, is Unchanged; one another account holds
// is TellTaken; one no account holds is ConfirmNew, notifying the old
// address when there is one. A zero proposed address, or an unspecified
// owner, is Unchanged, so that a caller's mistake sends nothing.
func PlanChange(current, proposed mailkit.Address, owner Owner) Plan {
	if proposed.IsZero() || proposed.Fold() == current.Fold() {
		return Unchanged{}
	}
	switch owner {
	case OwnerNone:
		return ConfirmNew{NotifyOld: !current.IsZero()}
	case OwnerOther:
		return TellTaken{}
	case OwnerSelf:
	}
	return Unchanged{}
}
