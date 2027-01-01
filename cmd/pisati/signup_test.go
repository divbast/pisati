// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// applicant makes the pending account name, which applied at at with
// note, and has set up how it signs in, so that it is an application
// waiting; and returns its public ID.
func applicant(t *testing.T, s *site, name, note string, at time.Time) string {
	t.Helper()
	a := makeAccount(t, s, name, account.RoleUser, account.StatePending)
	execIn(t, s.state, `UPDATE users SET origin = 'signup', application_note = ?, created_at = ?, enrolled_at = ? WHERE id = ?`,
		note, at.UnixMilli(), at.UnixMilli(), a.ID)
	return a.PublicID.String()
}

func TestSignupCommands(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.migrate(t)
	wantSaidLogging(t, s.run(t, "signup", "list"), "There are no applications waiting.\n")

	at := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	patNote, quinnNote := "I write about birds.\nMostly gulls.", "Hello, \"there\"\t!"
	pat := applicant(t, s, "pat", patNote, at)
	quinn := applicant(t, s, "quinn", quinnNote, at.Add(time.Minute))
	// Still setting up how it signs in: no application yet.
	applicant(t, s, "unready", "Not done yet.", at)
	execIn(t, s.state, `UPDATE users SET enrolled_at = NULL WHERE username = 'unready'`)
	makeAccount(t, s, "active", account.RoleUser, account.StateActive)

	line := func(name, applied, note string) string {
		return fmt.Sprintf("%-30s  %-28s  %s\n", name, applied, note)
	}
	want := line("Username", "Applied", "Note") + line("pat", "28 November 2026, 10:00 UTC", strconv.Quote(patNote)) +
		line("quinn", "28 November 2026, 10:01 UTC", strconv.Quote(quinnNote))
	wantSaidLogging(t, s.run(t, "signup", "list"), want)

	wantSaidLogging(t, s.run(t, "signup", "approve", "pat"),
		"The application of pat is approved. The account is active, and can sign in.\n",
		logged{level: "INFO", msg: "application approved with pisati signup approve", fields: map[string]string{"account": pat}})
	if n := query(t, s.state, `SELECT count(*) FROM users WHERE username = 'pat' AND state = 'active'`); n != 1 {
		t.Error("pat is not active")
	}
	if n := query(t, s.state, `SELECT count(*) FROM security_events AS e JOIN users AS u ON u.id = e.user_id
		WHERE u.username = 'pat' AND e.kind = 'approved' AND e.actor = 'operator-cli'`); n != 1 {
		t.Error("pat's security log does not record its approval by the operator")
	}
	wantSaidLogging(t, s.run(t, "signup", "decline", "Quinn"),
		"The application of quinn is declined. The account is deleted, and its username is free again.\n",
		logged{
			level: "INFO", msg: "application declined with pisati signup decline; its account is deleted",
			fields: map[string]string{"account": quinn},
		})
	if n := query(t, s.state, `SELECT count(*) FROM users WHERE username = 'quinn'`) +
		query(t, s.state, `SELECT count(*) FROM username_tombstones`); n != 0 {
		t.Error("quinn is still there, or left a tombstone")
	}
	wantSaidLogging(t, s.run(t, "signup", "list"), "There are no applications waiting.\n")

	noneWaiting := func(name string) string {
		return "pisati: the account " + name + " has no application waiting for approval: it is not pending, or has " +
			"not finished setting up how it signs in. Run pisati signup list to see the applications."
	}
	for _, cmd := range []string{"approve", "decline"} {
		for name, line := range map[string]string{
			"pat":     noneWaiting("pat"),
			"unready": noneWaiting("unready"),
			"active":  noneWaiting("active"),
			"no-one":  "pisati: there is no account with the username no-one. Run pisati user list to see every account.",
			"Bad_Name": `pisati: "Bad_Name" is not a username, so no account has it: a username holds only the letters a to z, ` +
				`digits and single hyphens, not at the start or end.`,
		} {
			wantRefused(t, s.run(t, "signup", cmd, name), line)
		}
	}
	if n := query(t, s.state, `SELECT count(*) FROM users`); n != 3 {
		t.Errorf("%d accounts after the refusals, want pat, unready and active", n)
	}
}
