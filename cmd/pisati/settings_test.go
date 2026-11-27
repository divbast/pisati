// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import "testing"

func TestSettingsShowSet(t *testing.T) {
	s := newSite(t)
	s.mustRun(t, "migrate")
	wantSaid(t, s.run(t, "settings", "show"), "signup-mode: closed\ninvites: admins\n")

	wantSaid(t, s.run(t, "settings", "set", "signup-mode", "approval"), "The setting signup-mode is now approval.\n")
	wantSaid(t, s.run(t, "settings", "set", "invites", "everyone"), "The setting invites is now everyone.\n")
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

	wantSaid(t, s.run(t, "settings", "set", "signup-mode", "open"), "The setting signup-mode is now open.\n")
	wantSaid(t, s.run(t, "settings", "show"), "signup-mode: open\ninvites: everyone\n")
	if r := s.run(t, "settings", "set", "invites"); r.code != 2 {
		t.Errorf("pisati settings set with no value exited %d, want 2", r.code)
	}
}
