// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"testing"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/account"
)

func TestSettingsGetSet(t *testing.T) {
	s, _ := newStore(t)
	ctx := t.Context()
	settings, err := app.NewSettings(s)
	if err != nil {
		t.Fatalf("NewSettings: %v", err)
	}
	got, err := settings.Get(ctx)
	if err != nil || got != (account.Settings{}) {
		t.Errorf("Get = %+v, %v; want the defaults: closed, admins, required", got, err)
	}
	for _, want := range []account.Settings{
		{Signup: account.SignupApproval, Invites: account.InvitesByEveryone, MFA: account.MFARelaxed},
		{Signup: account.SignupOpen, Invites: account.InvitesByAdmins, MFA: account.MFARequired},
		{},
	} {
		if err := settings.Set(ctx, want); err != nil {
			t.Fatalf("Set(%+v): %v", want, err)
		}
		if got, err := settings.Get(ctx); err != nil || got != want {
			t.Errorf("Get after Set(%+v) = %+v, %v", want, got, err)
		}
	}
	// Each one read again from the database, never kept: a change made
	// beside it shows at once.
	exec(t, s, `UPDATE site_settings SET signup_mode = 'open'`)
	if got, err := settings.Get(ctx); err != nil || got.Signup != account.SignupOpen {
		t.Errorf("Get after a change beside it = %+v, %v; want sign-up open", got, err)
	}

	for name, bad := range map[string]account.Settings{
		"sign-up": {Signup: account.SignupOpen + 1},
		"invites": {Invites: account.InvitesByEveryone + 1},
		"MFA":     {MFA: account.MFARelaxed + 1},
	} {
		if err := settings.Set(ctx, bad); err == nil {
			t.Errorf("Set with a %s value outside its set succeeded", name)
		}
	}
	if got, err := settings.Get(ctx); err != nil || got.Signup != account.SignupOpen {
		t.Errorf("a refused Set changed the settings: %+v, %v", got, err)
	}

	exec(t, s, `DELETE FROM site_settings`)
	if _, err := settings.Get(ctx); err == nil {
		t.Error("Get with no settings row returned no error")
	}
	if err := settings.Set(ctx, account.Settings{}); err == nil {
		t.Error("Set with no settings row returned no error")
	}
	if _, err := app.NewSettings(nil); err == nil {
		t.Error("NewSettings without a store returned no error")
	}
}
