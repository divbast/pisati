// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package account holds Pisati's rules for accounts, as pure functions
// that take values and return decisions. It reads no clock and does no
// I/O, and of Pisati's packages it imports auth alone.
//
// An account is named by a Username, from ParseUsername, and shown in
// URLs and pages by a PublicID, which NewPublicID makes from random bytes
// and ParsePublicID reads back. Its Role and State, and the site's
// Settings (its SignupMode, its InviteMakers and its MFARule), are closed
// sets that the database holds as their String, and Parse functions read
// back.
//
// An Account says what a session signed in with a given auth.Method may
// do (Scope), whether that sign-in counts as a step-up (StepUpCounts),
// whether a sign-in method may be removed (CanRemove), what a sign-in asks
// for after the password or the OIDC provider (AfterPassword,
// AfterProvider), what a sign-in leads to by the account's state
// (Admission), and what enrolment must still set up (Missing). EntryFor
// says how a new account starts, and CanInvite, CanDelete, CanSetRole and
// CanTakeOwnership who may invite, be deleted, change role and become the
// owner.
package account

import (
	"errors"
	"fmt"
)

// ErrInvalid is a value that one of this package's rules refuses, other
// than a username: a stored role, state or setting that is not one Pisati
// writes, a removal of a method the account does not hold, a value
// outside a closed set's constants, or random bytes that are all zero.
// Every error the package returns for one wraps it and says which rule,
// without repeating the value, in plain words of its own: ErrInvalid's
// text does not show in it.
var ErrInvalid = errors.New("account: invalid")

// refusal is an error the package returns for a value its rules refuse:
// its message is msg alone, and it wraps ErrInvalid. The core imports no
// package outside the standard library but auth, whose refusal type is
// its own, so this package has one too.
type refusal struct {
	msg string
}

func (r *refusal) Error() string { return r.msg }
func (r *refusal) Unwrap() error { return ErrInvalid }

// refuse returns the refusal format and args say.
func refuse(format string, args ...any) error {
	return &refusal{msg: fmt.Sprintf(format, args...)}
}

// closedSet is a closed set of plain values whose constants are
// consecutive from the first, and whose String spells each of them and
// nothing else.
type closedSet interface {
	~uint8
	String() string
}

// parse returns the constant of T, counting from first, that String
// spells as s, or the zero T and unknown's error for what.
func parse[T closedSet](s string, first T, what string) (T, error) {
	// The constants are consecutive and String spells each, so the first
	// value it does not spell is past the last, however many are added.
	for v := first; v.String() != ""; v++ {
		if v.String() == s {
			return v, nil
		}
	}
	var none T
	return none, unknown(first, what)
}

// unknown returns the refusal of a value of what that is not one of T's
// constants, counting from first: it names each of their spellings, and
// never the value.
func unknown[T closedSet](first T, what string) error {
	list := ""
	for v := first; v.String() != ""; v++ {
		switch {
		case list == "":
			list = v.String()
		case (v + 1).String() == "":
			list += " or " + v.String()
		default:
			list += ", " + v.String()
		}
	}
	return refuse("%s must be %s", what, list)
}

// Role is what an account may do on the site. The zero Role is no role;
// String spells each other as the database holds it, and ParseRole reads
// that spelling back.
type Role uint8

// The roles, from the fewest rights to the most.
const (
	// RoleUser is an account with no rights beyond its own.
	RoleUser Role = iota + 1
	// RoleTrusted is a user the site's admins trust. The relaxed MFA rule
	// reaches it as it reaches a user.
	RoleTrusted
	// RoleAdmin is an account that runs the site beside its owner. The
	// relaxed MFA rule never reaches it.
	RoleAdmin
	// RoleOwner is the one account that owns the site. It is given and
	// taken only by moving ownership, never by a role change, and the
	// relaxed MFA rule never reaches it.
	RoleOwner
)

// String returns r as the database spells it, as in trusted; "" for the
// zero Role and for any value that is not one of the constants.
func (r Role) String() string {
	switch r {
	case RoleUser:
		return "user"
	case RoleTrusted:
		return "trusted"
	case RoleAdmin:
		return "admin"
	case RoleOwner:
		return "owner"
	}
	return ""
}

// ParseRole returns the Role that String spells as s, or an error wrapping
// ErrInvalid for any other s, "" included. Its errors never repeat s.
func ParseRole(s string) (Role, error) {
	return parse(s, RoleUser, "a role")
}

// Privileged reports whether r is the owner or an admin: a role that the
// relaxed MFA rule never reaches, and that may always make invites. It is
// false for the zero Role and any value that is not one of the constants.
func (r Role) Privileged() bool {
	switch r {
	case RoleAdmin, RoleOwner:
		return true
	case RoleUser, RoleTrusted:
	}
	return false
}

// State is whether an account may be used. The zero State is no state;
// String spells each other as the database holds it, and ParseState reads
// that spelling back.
type State uint8

// The states.
const (
	// StatePending is an account that applied while sign-up needs
	// approval, and is not approved yet.
	StatePending State = iota + 1
	// StateActive is an account in use.
	StateActive
	// StateDisabled is an account an admin stopped: it cannot sign in,
	// and its sessions are ended.
	StateDisabled
)

// String returns s as the database spells it, as in pending; "" for the
// zero State and for any value that is not one of the constants.
func (s State) String() string {
	switch s {
	case StatePending:
		return "pending"
	case StateActive:
		return "active"
	case StateDisabled:
		return "disabled"
	}
	return ""
}

// ParseState returns the State that String spells as s, or an error
// wrapping ErrInvalid for any other s, "" included. Its errors never
// repeat s.
func ParseState(s string) (State, error) {
	return parse(s, StatePending, "an account's state")
}

// The ways the rules on roles refuse.
var (
	// ErrOwnerCannotDelete is the owner asking to delete their own
	// account, which they may do only once ownership has moved to
	// another account.
	ErrOwnerCannotDelete = errors.New("the owner's account cannot be deleted until ownership moves to another account")
	// ErrOwnerByTransfer is a role change to or from the owner: ownership
	// moves only by a transfer to another account.
	ErrOwnerByTransfer = errors.New("the owner role is not changed by a role change: ownership moves only by a " +
		"transfer to another account")
	// ErrNotActive is an account that is not active, such as one asked to
	// become the owner while pending or disabled.
	ErrNotActive = errors.New("the account is not active")
)

// CanDelete returns nil when a may be deleted, ErrOwnerCannotDelete when
// a is the owner, and an error wrapping ErrInvalid when a's Role is not
// one of the constants.
func CanDelete(a Account) error {
	switch a.Role {
	case RoleOwner:
		return ErrOwnerCannotDelete
	case RoleUser, RoleTrusted, RoleAdmin:
		return nil
	}
	return unknown(RoleUser, "a role")
}

// CanSetRole returns nil when a role change may move an account from the
// role from to the role to, an error wrapping ErrInvalid when either is
// not one of the constants, and otherwise ErrOwnerByTransfer when either
// is RoleOwner. A change to the role an account already has is allowed:
// it changes nothing.
func CanSetRole(from, to Role) error {
	owner := false
	// Both roles are read before either answer, so that a role outside the
	// constants is reported whatever the other is.
	for _, r := range [...]Role{from, to} {
		switch r {
		case RoleOwner:
			owner = true
		case RoleUser, RoleTrusted, RoleAdmin:
		default:
			return unknown(RoleUser, "a role")
		}
	}
	if owner {
		return ErrOwnerByTransfer
	}
	return nil
}

// CanTakeOwnership returns nil when a may become the site's owner, and
// ErrNotActive when a is not active: a pending or a disabled account
// cannot.
func CanTakeOwnership(a Account) error {
	switch a.State {
	case StateActive:
		return nil
	case StatePending, StateDisabled:
	}
	return ErrNotActive
}
