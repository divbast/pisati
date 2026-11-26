// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package account_test

import (
	"errors"
	"testing"

	"github.com/divbast/pisati/internal/core/account"
)

func TestEntryFor(t *testing.T) {
	refused, pending, started := account.EntryRefused, account.EntryPending, account.EntryActive
	for _, c := range []struct {
		mode account.SignupMode
		via  account.Via
		want account.Entry
	}{
		{account.SignupClosed, account.ViaDirect, refused},
		{account.SignupClosed, account.ViaProvider, refused},
		{account.SignupClosed, account.ViaInvite, started},
		{account.SignupApproval, account.ViaDirect, pending},
		{account.SignupApproval, account.ViaProvider, pending},
		{account.SignupApproval, account.ViaInvite, started},
		{account.SignupOpen, account.ViaDirect, started},
		{account.SignupOpen, account.ViaProvider, started},
		{account.SignupOpen, account.ViaInvite, started},
		{account.SignupClosed, 0, 0},
		{account.SignupOpen, 200, 0},
		{200, account.ViaDirect, 0},
		{200, account.ViaInvite, 0},
	} {
		if got := account.EntryFor(c.mode, c.via); got != c.want {
			t.Errorf("EntryFor(%v, %d) = %d, want %d", c.mode, c.via, got, c.want)
		}
	}
}

func TestCanInviteDeleteSetRole(t *testing.T) {
	byAdmins := account.Settings{Invites: account.InvitesByAdmins}
	byEveryone := account.Settings{Invites: account.InvitesByEveryone, Signup: account.SignupOpen, MFA: relaxed}
	for _, c := range []struct {
		r             account.Role
		admins, every bool
	}{
		{user, false, true},
		{trusted, false, true},
		{admin, true, true},
		{owner, true, true},
		{0, false, false},
		{200, false, false},
	} {
		if got := account.CanInvite(c.r, byAdmins); got != c.admins {
			t.Errorf("CanInvite(%q, admins) = %t, want %t", c.r, got, c.admins)
		}
		if got := account.CanInvite(c.r, byEveryone); got != c.every {
			t.Errorf("CanInvite(%q, everyone) = %t, want %t", c.r, got, c.every)
		}
		if account.CanInvite(c.r, account.Settings{Invites: 200}) {
			t.Errorf("CanInvite(%q, InviteMakers(200)) = true, want false", c.r)
		}
	}

	for _, c := range []struct {
		r    account.Role
		want error
	}{
		{owner, account.ErrOwnerCannotDelete},
		{admin, nil},
		{trusted, nil},
		{user, nil},
		{0, account.ErrInvalid},
		{200, account.ErrInvalid},
	} {
		if err := account.CanDelete(active(c.r, passkey)); !sameError(err, c.want) {
			t.Errorf("CanDelete(%q) = %v, want %v", c.r, err, c.want)
		}
	}

	for _, c := range []struct {
		from, to account.Role
		want     error
	}{
		{user, admin, nil},
		{user, trusted, nil},
		{admin, user, nil},
		{trusted, admin, nil},
		{user, user, nil},
		{user, owner, account.ErrOwnerByTransfer},
		{admin, owner, account.ErrOwnerByTransfer},
		{owner, admin, account.ErrOwnerByTransfer},
		{owner, user, account.ErrOwnerByTransfer},
		{owner, owner, account.ErrOwnerByTransfer},
		{user, 0, account.ErrInvalid},
		{0, admin, account.ErrInvalid},
		{200, owner, account.ErrInvalid},
		{owner, 200, account.ErrInvalid},
	} {
		if err := account.CanSetRole(c.from, c.to); !sameError(err, c.want) {
			t.Errorf("CanSetRole(%q, %q) = %v, want %v", c.from, c.to, err, c.want)
		}
	}

	for _, c := range []struct {
		s    account.State
		want error
	}{
		{account.StateActive, nil},
		{account.StatePending, account.ErrNotActive},
		{account.StateDisabled, account.ErrNotActive},
		{0, account.ErrNotActive},
		{200, account.ErrNotActive},
	} {
		if err := account.CanTakeOwnership(inState(c.s, active(admin, passkey))); !sameError(err, c.want) {
			t.Errorf("CanTakeOwnership(%q) = %v, want %v", c.s, err, c.want)
		}
	}
}

// sameError reports whether err is want: nil only when want is nil, and
// otherwise an error that errors.Is finds want in, and none of the
// package's other sentinels.
func sameError(err, want error) bool {
	if want == nil {
		return err == nil
	}
	for _, s := range []error{
		account.ErrLastMethod, account.ErrBelowRule, account.ErrOwnerCannotDelete, account.ErrOwnerByTransfer,
		account.ErrNotActive, account.ErrInvalid,
	} {
		if !errors.Is(s, want) && errors.Is(err, s) {
			return false
		}
	}
	return errors.Is(err, want)
}
