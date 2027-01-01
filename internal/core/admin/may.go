// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package admin

import (
	"fmt"

	"github.com/pisati-platform/pisati/internal/core/account"
)

// Act is something done in the admin panel. The first five are done On
// the Site; the rest On an Account. The zero Act is unspecified, and May
// panics on it.
type Act uint8

// The acts.
const (
	// ActRead is reading the panel, searching, and seeing the history.
	ActRead Act = iota + 1
	// ActSettings is changing the site's settings, embed hosts,
	// federation lists, and About and Privacy pages.
	ActSettings
	// ActSignups is approving or declining sign-ups.
	ActSignups
	// ActInvites is withdrawing an invite, whoever made it.
	ActInvites
	// ActMessage is sending a message to every account or to one.
	ActMessage
	// ActReport is closing or reopening a fediverse report, on the
	// account whose blog the report is about.
	ActReport
	// ActTrust is making a trusted account a user, or a user trusted.
	ActTrust
	// ActAccount is turning an account off or on, signing it out,
	// deleting it, or allowing it new blogs again.
	ActAccount
	// ActStanding is hiding or suspending an account's blog, or making
	// it normal again.
	ActStanding
	// ActAdmins is making an account an admin, or an admin trusted or a
	// user.
	ActAdmins
	// ActOwnership is moving the site's ownership, on the account that
	// becomes the owner.
	ActOwnership
)

// On is what an Act is done on: the Site, or an Account.
//
//sumtype:decl
type On interface {
	on()
}

// Site is the site as a whole, which the site-wide acts are done on.
type Site struct{}

// Account is an account an act is done on, by its role, and whether it
// is the asker's own.
type Account struct {
	// Role is the account's role.
	Role account.Role
	// Self is true when the account is the asker's own.
	Self bool
}

func (Site) on()    {}
func (Account) on() {}

// May reports whether an account of role by may do act on on in the
// admin panel. Only the owner and admins may do anything there. Nobody
// may act on the owner's account or on their own, except the owner
// closing a report about their own blog. ActTrust holds only on a
// trusted or user account; ActAccount and ActStanding on an admin's
// account, and ActAdmins and ActOwnership on any, are the owner's alone.
//
// It panics, whoever asks, when act is not one of the constants, when a
// site-wide act is not given the Site or an act on an account is not
// given an Account, and when the Account's Role is not one of the
// constants: each is a bug in the caller.
func May(by account.Role, act Act, on On) bool {
	switch o := on.(type) {
	case Site:
		if !act.siteWide() {
			panic(fmt.Sprintf("admin: act %d is done on an account, not the site", act))
		}
		return by.Privileged()
	case Account:
		if act.siteWide() {
			panic(fmt.Sprintf("admin: act %d is done on the site, not an account", act))
		}
		// The Account is checked whoever asks, so a bug shows at once.
		ok := mayOnAccount(by, act, o)
		return by.Privileged() && ok
	}
	panic(fmt.Sprintf("admin: May on %T", on))
}

// siteWide reports whether a is done on the Site, and panics when a is
// not one of the constants.
func (a Act) siteWide() bool {
	switch a {
	case ActRead, ActSettings, ActSignups, ActInvites, ActMessage:
		return true
	case ActReport, ActTrust, ActAccount, ActStanding, ActAdmins, ActOwnership:
		return false
	}
	panic(fmt.Sprintf("admin: act %d is not one of the acts", a))
}

// mayOnAccount reports whether the owner or an admin, by, may do act,
// which is done on an account, on o. It panics when o's Role is not one
// of the constants.
func mayOnAccount(by account.Role, act Act, o Account) bool {
	switch o.Role {
	case account.RoleOwner:
		// Nobody else acts on the owner, so the owner alone may close a
		// report about their own blog.
		return o.Self && by == account.RoleOwner && act == ActReport
	case account.RoleAdmin, account.RoleTrusted, account.RoleUser:
	default:
		panic(fmt.Sprintf("admin: role %d is not one of the roles", o.Role))
	}
	if o.Self {
		return false
	}
	admin := o.Role == account.RoleAdmin
	switch act {
	case ActReport:
		return true
	case ActTrust:
		return !admin
	case ActAccount, ActStanding:
		return !admin || by == account.RoleOwner
	case ActAdmins, ActOwnership:
		return by == account.RoleOwner
	case ActRead, ActSettings, ActSignups, ActInvites, ActMessage:
	}
	panic(fmt.Sprintf("admin: act %d is done on the site, not an account", act))
}
