// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import "testing"

func TestSettingsShowSet(t *testing.T) {
	s := newSite(t)
	s.mustRun(t, "migrate")
	wantSaid(t, s.run(t, "settings", "show"), "signup-mode: closed\ninvites: admins\nmfa: required\n")

	wantSaid(t, s.run(t, "settings", "set", "signup-mode", "approval"), "The setting signup-mode is now approval.\n")
	wantSaid(t, s.run(t, "settings", "set", "invites", "everyone"), "The setting invites is now everyone.\n")
	wantSaid(t, s.run(t, "settings", "set", "mfa", "relaxed"), "The setting mfa is now relaxed.\n"+
		"The MFA rule is now relaxed: users and trusted users may sign in with a password alone. The owner and admins "+
		"still need a passkey, or a password and a code. This is a recorded deviation from ASVS.\n")
	wantSaid(t, s.run(t, "settings", "show"), "signup-mode: approval\ninvites: everyone\nmfa: relaxed\n")

	wantRefused(t, s.run(t, "settings", "set", "mfa", "none"), `pisati: "none" is not a value of mfa. Give required or relaxed.`)
	wantRefused(t, s.run(t, "settings", "set", "signup-mode", "Open"),
		`pisati: "Open" is not a value of signup-mode. Give closed, approval or open.`)
	wantRefused(t, s.run(t, "settings", "set", "invites", ""), `pisati: "" is not a value of invites. Give admins or everyone.`)
	wantRefused(t, s.run(t, "settings", "set", "colour", "blue"),
		`pisati: there is no setting named "colour". The settings are signup-mode, invites and mfa.`)
	wantSaid(t, s.run(t, "settings", "show"), "signup-mode: approval\ninvites: everyone\nmfa: relaxed\n")

	wantSaid(t, s.run(t, "settings", "set", "mfa", "required"), "The setting mfa is now required.\n")
	wantSaid(t, s.run(t, "settings", "set", "signup-mode", "open"), "The setting signup-mode is now open.\n")
	wantSaid(t, s.run(t, "settings", "show"), "signup-mode: open\ninvites: everyone\nmfa: required\n")
	if r := s.run(t, "settings", "set", "mfa"); r.code != 2 {
		t.Errorf("pisati settings set with no value exited %d, want 2", r.code)
	}
}
