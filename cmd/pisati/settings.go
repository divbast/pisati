// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"context"
	"fmt"
	"io"

	"github.com/divbast/pisati/internal/core/account"
)

// settingsCmd is pisati settings.
type settingsCmd struct {
	Show settingsShowCmd `cmd:"" help:"Show the site's settings."`
	Set  settingsSetCmd  `cmd:"" help:"Change one of the site's settings: signup-mode (closed, approval or open), invites (admins or everyone) or mfa (required or relaxed). The change applies at once, also to a pisati serve that runs."`
}

// settingsShowCmd is pisati settings show.
type settingsShowCmd struct{}

// settingsSetCmd is pisati settings set.
type settingsSetCmd struct {
	Name  string `arg:"" help:"The setting: signup-mode, invites or mfa."`
	Value string `arg:"" help:"Its new value: for signup-mode, closed, approval or open; for invites, admins or everyone; for mfa, required or relaxed."`
}

// relaxedLine is what pisati settings set mfa relaxed prints after the
// change.
const relaxedLine = "The MFA rule is now relaxed: users and trusted users may sign in with a password alone. The " +
	"owner and admins still need a passkey, or a password and a code. This is a recorded deviation from ASVS."

// siteSetting is one of the settings pisati settings shows and sets:
// its name on the command line, what it may be, and how it is read from
// and written to account.Settings.
type siteSetting struct {
	name   string
	values string
	get    func(account.Settings) string
	set    func(*account.Settings, string) error
}

// siteSettings returns the settings, in the order pisati settings show
// writes them.
func siteSettings() []siteSetting {
	return []siteSetting{
		{
			name: "signup-mode", values: "closed, approval or open",
			get: func(s account.Settings) string { return s.Signup.String() },
			set: func(s *account.Settings, v string) (err error) {
				s.Signup, err = account.ParseSignupMode(v)
				return err
			},
		},
		{
			name: "invites", values: "admins or everyone",
			get: func(s account.Settings) string { return s.Invites.String() },
			set: func(s *account.Settings, v string) (err error) {
				s.Invites, err = account.ParseInviteMakers(v)
				return err
			},
		},
		{
			name: "mfa", values: "required or relaxed",
			get: func(s account.Settings) string { return s.MFA.String() },
			set: func(s *account.Settings, v string) (err error) {
				s.MFA, err = account.ParseMFARule(v)
				return err
			},
		},
	}
}

// Run writes each setting, one a line, as name: value.
func (settingsShowCmd) Run(ctx context.Context, h Host) error {
	return withAccounts(ctx, h, func(st *accountsState) error {
		s, err := st.settings.Get(ctx)
		if err != nil {
			return err
		}
		for _, setting := range siteSettings() {
			if _, err := fmt.Fprintf(h.Stdout, "%s: %s\n", setting.name, setting.get(s)); err != nil {
				return err
			}
		}
		return nil
	})
}

// Run changes the setting c names to the value c gives, reading and
// saving the settings in one transaction, and says so; for mfa relaxed, it
// also says what the relaxed rule allows.
func (c settingsSetCmd) Run(ctx context.Context, h Host) error {
	return withAccounts(ctx, h, func(st *accountsState) error {
		setting, ok := settingNamed(c.Name)
		if !ok {
			return fmt.Errorf("there is no setting named %q. The settings are signup-mode, invites and mfa", c.Name)
		}
		s, err := st.settings.Change(ctx, func(s *account.Settings) error {
			if err := setting.set(s, c.Value); err != nil {
				return fmt.Errorf("%q is not a value of %s. Give %s", c.Value, setting.name, setting.values)
			}
			return nil
		})
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(h.Stdout, "The setting %s is now %s.\n", setting.name, setting.get(s)); err != nil {
			return err
		}
		if setting.name == "mfa" && s.MFA == account.MFARelaxed {
			_, err := io.WriteString(h.Stdout, relaxedLine+"\n")
			return err
		}
		return nil
	})
}

// settingNamed returns the setting named name, or false when there is
// none.
func settingNamed(name string) (siteSetting, bool) {
	for _, s := range siteSettings() {
		if s.name == name {
			return s, true
		}
	}
	return siteSetting{}, false
}
