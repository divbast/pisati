// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package account

// Via is how someone without an account asks for one. The zero Via is
// none.
type Via uint8

// The ways to ask for an account.
const (
	// ViaDirect is the sign-up form, or the application form.
	ViaDirect Via = iota + 1
	// ViaInvite is an invite, whether the new account then signs in with
	// the form or with the OIDC provider.
	ViaInvite
	// ViaProvider is a first sign-in with the OIDC provider, without an
	// invite.
	ViaProvider
)

// Entry is how a new account starts, or that it is refused. The zero
// Entry is none.
type Entry uint8

// How a new account starts.
const (
	// EntryActive is an active account.
	EntryActive Entry = iota + 1
	// EntryPending is an application: a pending account, which an admin
	// approves or declines.
	EntryPending
	// EntryRefused is no account.
	EntryRefused
)

// EntryFor returns how an account that is asked for via via starts under
// mode: an invite makes an active account in every mode; otherwise
// SignupOpen makes an active account, SignupApproval a pending one, and
// SignupClosed refuses. It returns the zero Entry for a mode or a via that
// is not one of the constants.
func EntryFor(mode SignupMode, via Via) Entry {
	switch via {
	case ViaInvite:
		switch mode {
		case SignupClosed, SignupApproval, SignupOpen:
			return EntryActive
		}
	case ViaDirect, ViaProvider:
		switch mode {
		case SignupClosed:
			return EntryRefused
		case SignupApproval:
			return EntryPending
		case SignupOpen:
			return EntryActive
		}
	}
	return 0
}

// CanInvite reports whether an account of role r may make invites under
// s: the owner and admins always, users and trusted users only under
// InvitesByEveryone. It is false for a Role or an InviteMakers that is not
// one of the constants. The caller checks that the account is active, and
// its session full and fresh.
func CanInvite(r Role, s Settings) bool {
	switch s.Invites {
	case InvitesByAdmins:
		return r.Privileged()
	case InvitesByEveryone:
		switch r {
		case RoleUser, RoleTrusted, RoleAdmin, RoleOwner:
			return true
		}
	}
	return false
}
