// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"context"
	"fmt"
	"log/slog"
	"slices"

	"github.com/divbast/pisati/internal/core/account"
)

// settingsCmd is pisati settings.
type settingsCmd struct {
	Show settingsShowCmd `cmd:"" help:"Show the site's settings."`
	Set  settingsSetCmd  `cmd:"" help:"Change one of the site's settings: signup-mode (closed, approval or open) or invites (admins or everyone). The change applies at once, also to a pisati serve that runs."`
}

// settingsShowCmd is pisati settings show.
type settingsShowCmd struct{}

// settingsSetCmd is pisati settings set.
type settingsSetCmd struct {
	Name  string `arg:"" help:"The setting: signup-mode or invites."`
	Value string `arg:"" help:"Its new value: for signup-mode, closed, approval or open; for invites, admins or everyone."`
}

// settingChanged is the message every pisati settings set logs, with the
// setting, and its value before and after.
const settingChanged = "a site setting was set with pisati settings set"

// siteSetting is one of the settings pisati settings shows and sets:
// its name on the command line, what it may be, how it is read from and
// written to account.Settings, and opening, its values from the one that
// opens the site least to the one that opens it most: a change to a value
// later in it is logged as a warning.
type siteSetting struct {
	name    string
	values  string
	get     func(account.Settings) string
	set     func(*account.Settings, string) error
	opening []string
}

// opens reports whether a change of s from old to now opens the site
// more: lets more people apply, join or invite.
func (s siteSetting) opens(old, now string) bool {
	return slices.Index(s.opening, now) > slices.Index(s.opening, old)
}

// siteSettings returns the settings, in the order pisati settings show
// writes them.
func siteSettings() []siteSetting {
	return []siteSetting{
		{
			name: "signup-mode", values: "closed, approval or open",
			opening: []string{account.SignupClosed.String(), account.SignupApproval.String(), account.SignupOpen.String()},
			get:     func(s account.Settings) string { return s.Signup.String() },
			set: func(s *account.Settings, v string) (err error) {
				s.Signup, err = account.ParseSignupMode(v)
				return err
			},
		},
		{
			name: "invites", values: "admins or everyone",
			opening: []string{account.InvitesByAdmins.String(), account.InvitesByEveryone.String()},
			get:     func(s account.Settings) string { return s.Invites.String() },
			set: func(s *account.Settings, v string) (err error) {
				s.Invites, err = account.ParseInviteMakers(v)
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
// saving the settings in one transaction, and says so. It logs the
// change to the operator's log, with the setting and its value before
// and after, whatever they are: as a warning when it opens the site more,
// sign-up from closed to approval or open, or from approval to open, or
// invites from admins to everyone; and at info level otherwise.
// The command line acts as no account, so no account's security log
// records it.
func (c settingsSetCmd) Run(ctx context.Context, h Host) error {
	return withAccounts(ctx, h, func(st *accountsState) error {
		setting, ok := settingNamed(c.Name)
		if !ok {
			return fmt.Errorf("there is no setting named %q. The settings are signup-mode and invites", c.Name)
		}
		var old string
		s, err := st.settings.Change(ctx, func(s *account.Settings) error {
			old = setting.get(*s)
			if err := setting.set(s, c.Value); err != nil {
				return fmt.Errorf("%q is not a value of %s. Give %s", c.Value, setting.name, setting.values)
			}
			return nil
		})
		if err != nil {
			return err
		}
		now := setting.get(s)
		level := slog.LevelInfo
		if setting.opens(old, now) {
			level = slog.LevelWarn
		}
		st.log.Log(ctx, level, settingChanged, "setting", setting.name, "old", old, "new", now)
		_, err = fmt.Fprintf(h.Stdout, "The setting %s is now %s.\n", setting.name, now)
		return err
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
