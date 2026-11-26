// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"errors"
	"testing"
	"time"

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

func TestSettingsChange(t *testing.T) {
	s, _ := newStore(t)
	ctx := t.Context()
	settings, err := app.NewSettings(s)
	if err != nil {
		t.Fatal(err)
	}
	if err := settings.Set(ctx, account.Settings{Signup: account.SignupApproval}); err != nil {
		t.Fatal(err)
	}
	// Change sees what is saved when it runs, and keeps what it does not
	// change.
	got, err := settings.Change(ctx, func(set *account.Settings) error {
		if set.Signup != account.SignupApproval {
			t.Errorf("Change was given %+v, want sign-up by approval", *set)
		}
		set.MFA = account.MFARelaxed
		return nil
	})
	want := account.Settings{Signup: account.SignupApproval, MFA: account.MFARelaxed}
	if err != nil || got != want {
		t.Errorf("Change = %+v, %v; want %+v", got, err, want)
	}
	if got, err := settings.Get(ctx); err != nil || got != want {
		t.Errorf("Get after Change = %+v, %v; want %+v", got, err, want)
	}

	refused := errors.New("not that value")
	if _, err := settings.Change(ctx, func(set *account.Settings) error {
		set.Signup = account.SignupOpen
		return refused
	}); !errors.Is(err, refused) {
		t.Errorf("Change = %v, want the change's own error", err)
	}
	if _, err := settings.Change(ctx, func(set *account.Settings) error {
		set.Invites = account.InvitesByEveryone + 1
		return nil
	}); err == nil {
		t.Error("Change to an invites setting outside its set succeeded")
	}
	if got, err := settings.Get(ctx); err != nil || got != want {
		t.Errorf("a refused Change changed the settings: %+v, %v", got, err)
	}

	// The read and the write are one transaction: a change made beside a
	// Change waits for it, so neither is lost. The change gives the Set
	// beside it 200 ms, which it finishes in only if Change does not hold
	// the transaction from its read to its write.
	beside := make(chan error, 1)
	finished := false
	if _, err := settings.Change(ctx, func(set *account.Settings) error {
		go func() {
			beside <- settings.Set(ctx, account.Settings{Signup: account.SignupOpen, MFA: account.MFARelaxed})
		}()
		select {
		case err := <-beside:
			finished = true
			t.Errorf("the Set beside the Change finished inside it (%v): the Change holds no transaction", err)
		case <-time.After(200 * time.Millisecond):
		}
		set.Invites = account.InvitesByEveryone
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !finished {
		if err := <-beside; err != nil {
			t.Fatalf("the Set beside the Change: %v", err)
		}
	}
	if got, err := settings.Get(ctx); err != nil || got.Signup != account.SignupOpen || got.Invites != account.InvitesByAdmins {
		t.Errorf("settings %+v, %v; want the Set beside, which ran after the Change, whole", got, err)
	}
	var zero *app.Settings
	if _, err := zero.Change(ctx, func(*account.Settings) error { return nil }); err == nil {
		t.Error("the nil Settings changed")
	}
}
