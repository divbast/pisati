// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"testing"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/account"
)

// TestRevocationFailureChangesNothing: turning an account off, a
// demotion and a settings change each withdraw invites in the same
// transaction as the change itself: when the database refuses the
// withdrawal, or a role change cannot read the settings it judges by,
// the change is refused too, and nothing of it is kept.
func TestRevocationFailureChangesNothing(t *testing.T) {
	t.Parallel()
	w := newSignupWorld(t)
	w.mode(t, account.SignupClosed, account.InvitesByEveryone)
	ula, us := w.maker(t, "ula", account.RoleUser)
	ada, as := w.maker(t, "ada", account.RoleAdmin)
	w.make(t, &app.MakerSession{Session: us}, app.InviteSpec{Uses: 1})
	w.make(t, &app.MakerSession{Session: as}, app.InviteSpec{Uses: 1})
	exec(t, w.s, `CREATE TRIGGER refuse_revoke BEFORE UPDATE OF revoked_at ON invites BEGIN SELECT RAISE(ABORT, 'refused'); END`)

	if err := w.accounts.Disable(t.Context(), app.ActorOperatorCLI, ula.Username); err == nil {
		t.Error("Disable with the withdrawal refused: no error")
	}
	if err := w.accounts.SetRole(t.Context(), app.ActorOperatorCLI, ada.Username, account.RoleUser); err != nil {
		t.Errorf("SetRole while everyone may make invites: %v, want it made, as no invite is withdrawn", err)
	}
	if err := w.settings.Set(t.Context(), account.Settings{Signup: account.SignupClosed, Invites: account.InvitesByAdmins}); err == nil {
		t.Error("Settings.Set with the withdrawal refused: no error")
	}
	if err := w.accounts.SetRole(t.Context(), app.ActorOperatorCLI, ada.Username, account.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	exec(t, w.s, `UPDATE site_settings SET invite_makers = 'admins'`)
	if err := w.accounts.SetRole(t.Context(), app.ActorOperatorCLI, ada.Username, account.RoleUser); err == nil {
		t.Error("a demotion with the withdrawal refused: no error")
	}
	if n := count(t, w.s, `SELECT count(*) FROM users WHERE id = ? AND state = 'active'`, ula.ID); n != 1 {
		t.Error("ula was turned off though the withdrawal was refused")
	}
	if n := count(t, w.s, `SELECT count(*) FROM users WHERE id = ? AND role = 'admin'`, ada.ID); n != 1 {
		t.Error("ada was demoted though the withdrawal was refused")
	}
	if n := count(t, w.s, `SELECT count(*) FROM invites WHERE revoked_at IS NOT NULL`); n != 0 {
		t.Errorf("%d invites withdrawn, want none", n)
	}
	// A role change reads the settings to know what to withdraw: with
	// none to read, it changes nothing either.
	exec(t, w.s, `DELETE FROM site_settings`)
	if err := w.accounts.SetRole(t.Context(), app.ActorOperatorCLI, ada.Username, account.RoleTrusted); err == nil {
		t.Error("a role change with no settings to read: no error")
	}
	if n := count(t, w.s, `SELECT count(*) FROM users WHERE id = ? AND role = 'admin'`, ada.ID); n != 1 {
		t.Error("ada's role changed though the settings could not be read")
	}
}
