// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"fmt"

	"github.com/pisati-platform/pisati/internal/core/closed"
)

// Actor is who made a change that an account's security log records:
// the account itself, signed in; the site's operator, with the command
// line; or an admin of the site, in the admin panel. The CLI cannot tell
// which person runs it, so the log records the operator and nothing it
// cannot check; nor does the log name which admin, which the panel's
// history does. The zero Actor is none, which no event has.
type Actor uint8

// The actors.
const (
	// ActorAccount is the account, signed in, or, as it is made, the
	// visitor making it.
	ActorAccount Actor = iota + 1
	// ActorOperatorCLI is the site's operator, with the command line.
	ActorOperatorCLI
	// ActorAdmin is an admin of the site, or its owner, in the admin
	// panel.
	ActorAdmin
)

// String returns a as the database spells it, as in operator-cli; "" for
// the zero Actor and for any value that is not one of the constants.
func (a Actor) String() string {
	switch a {
	case ActorAccount:
		return "account"
	case ActorOperatorCLI:
		return "operator-cli"
	case ActorAdmin:
		return "admin"
	}
	return ""
}

// parseActor returns the Actor that String spells as s, or an error for
// any other s, which it does not repeat.
func parseActor(s string) (Actor, error) {
	return parseSpelt(s, ActorAccount, "an actor")
}

// spelt is a closed set, as closed.Set describes.
type spelt = closed.Set

// parseSpelt returns the constant of T, counting from first, that String
// spells as s, or an error that names what, and not s: the database holds
// something that this Pisati never writes.
func parseSpelt[T spelt](s string, first T, what string) (T, error) {
	if v, ok := closed.Parse(s, first); ok {
		return v, nil
	}
	var none T
	return none, fmt.Errorf("the database holds %s that this version of Pisati does not write", what)
}
