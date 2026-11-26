// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import "fmt"

// Actor is who made a change that an account's security log records:
// the account itself, signed in, or the site's operator, with the
// command line. The CLI cannot tell which person runs it, so the log
// records the operator and nothing it cannot check. The zero Actor is
// none, which no event has.
type Actor uint8

// The actors.
const (
	// ActorAccount is the account, signed in, or, as it is made, the
	// visitor making it.
	ActorAccount Actor = iota + 1
	// ActorOperatorCLI is the site's operator, with the command line.
	ActorOperatorCLI
)

// String returns a as the database spells it, as in operator-cli; "" for
// the zero Actor and for any value that is not one of the constants.
func (a Actor) String() string {
	switch a {
	case ActorAccount:
		return "account"
	case ActorOperatorCLI:
		return "operator-cli"
	}
	return ""
}

// parseActor returns the Actor that String spells as s, or an error for
// any other s, which it does not repeat.
func parseActor(s string) (Actor, error) {
	return parseSpelt(s, ActorAccount, "an actor")
}

// spelt is a closed set whose constants are consecutive from the first,
// and whose String spells each of them and nothing else.
type spelt interface {
	~uint8
	String() string
}

// parseSpelt returns the constant of T, counting from first, that String
// spells as s, or an error that names what, and not s: the database holds
// something that this Pisati never writes.
func parseSpelt[T spelt](s string, first T, what string) (T, error) {
	// The constants are consecutive and String spells each, so the first
	// value it does not spell is past the last, however many are added.
	for v := first; v.String() != ""; v++ {
		if v.String() == s {
			return v, nil
		}
	}
	var none T
	return none, fmt.Errorf("the database holds %s that this version of Pisati does not write", what)
}
