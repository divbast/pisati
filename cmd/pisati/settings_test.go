// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import "testing"

// settingSet returns the record pisati settings set logs, at level, of
// setting set from old to now.
func settingSet(level, setting, old, now string) logged {
	return logged{level: level, msg: "a site setting was set with pisati settings set", fields: map[string]string{
		"setting": setting, "old": old, "new": now,
	}}
}

func TestSettingsShowSet(t *testing.T) {
	s := newSite(t)
	s.mustRun(t, "migrate")
	wantSaid(t, s.run(t, "settings", "show"), "signup-mode: closed\ninvites: admins\n")

	// Each change is logged, with the value before and after: as a warning
	// when it opens the site more, to applications, to everyone, or to
	// everyone's invites.
	wantSaidLogging(t, s.run(t, "settings", "set", "signup-mode", "approval"), "The setting signup-mode is now approval.\n",
		settingSet("WARN", "signup-mode", "closed", "approval"))
	wantSaidLogging(t, s.run(t, "settings", "set", "invites", "everyone"), "The setting invites is now everyone.\n",
		settingSet("WARN", "invites", "admins", "everyone"))
	wantSaid(t, s.run(t, "settings", "show"), "signup-mode: approval\ninvites: everyone\n")

	wantRefused(t, s.run(t, "settings", "set", "signup-mode", "Open"),
		`pisati: "Open" is not a value of signup-mode. Give closed, approval or open.`)
	wantRefused(t, s.run(t, "settings", "set", "invites", ""), `pisati: "" is not a value of invites. Give admins or everyone.`)
	wantRefused(t, s.run(t, "settings", "set", "colour", "blue"),
		`pisati: there is no setting named "colour". The settings are signup-mode and invites.`)
	// Every account proves a second factor: no setting relaxes that.
	for _, value := range []string{"relaxed", "required"} {
		wantRefused(t, s.run(t, "settings", "set", "mfa", value),
			`pisati: there is no setting named "mfa". The settings are signup-mode and invites.`)
	}
	wantSaid(t, s.run(t, "settings", "show"), "signup-mode: approval\ninvites: everyone\n")

	wantSaidLogging(t, s.run(t, "settings", "set", "signup-mode", "open"), "The setting signup-mode is now open.\n",
		settingSet("WARN", "signup-mode", "approval", "open"))
	wantSaid(t, s.run(t, "settings", "show"), "signup-mode: open\ninvites: everyone\n")
	// The same value again changes nothing, which is logged all the same.
	wantSaidLogging(t, s.run(t, "settings", "set", "signup-mode", "open"), "The setting signup-mode is now open.\n",
		settingSet("INFO", "signup-mode", "open", "open"))
	wantSaidLogging(t, s.run(t, "settings", "set", "invites", "admins"), "The setting invites is now admins.\n",
		settingSet("INFO", "invites", "everyone", "admins"))
	// Closing the site more is no warning.
	wantSaidLogging(t, s.run(t, "settings", "set", "signup-mode", "approval"), "The setting signup-mode is now approval.\n",
		settingSet("INFO", "signup-mode", "open", "approval"))
	wantSaidLogging(t, s.run(t, "settings", "set", "signup-mode", "closed"), "The setting signup-mode is now closed.\n",
		settingSet("INFO", "signup-mode", "approval", "closed"))
	if r := s.run(t, "settings", "set", "invites"); r.code != 2 {
		t.Errorf("pisati settings set with no value exited %d, want 2", r.code)
	}
}
