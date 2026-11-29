// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"strings"
	"testing"

	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/logtest"
)

// accountDeleted is the operator's record of an account deleted.
const accountDeleted = "account deleted at once, with everything it held. Its username stays reserved, so that " +
	"no other account can take it"

// TestUserDeleteCommand: pisati user delete deletes the account it names,
// in any case, at once, saying so in one line that names no account,
// and the operator's log gets one record of it, naming it by its public
// ID and the operator, never by its username; the name is then taken for good, as pisati user
// create says. The site's owner is refused, saying how ownership moves
// first, and a name no account has is refused as pisati user show
// refuses it; each refusal deletes nothing.
func TestUserDeleteCommand(t *testing.T) {
	s := newSite(t)
	s.migrate(t)
	makeAccount(t, s, "olga", account.RoleOwner, account.StateActive)
	alice := makeAccount(t, s, "alice", account.RoleUser, account.StateActive)
	makeAccount(t, s, "bob", account.RoleUser, account.StateActive)

	wantRefused(t, s.run(t, "user", "delete", "olga"), "pisati: olga owns the site, so its account cannot be deleted. "+
		"Make another account the owner first, with pisati user transfer-owner, then delete olga.")
	wantRefused(t, s.run(t, "user", "delete", "nobody-here"),
		"pisati: there is no account with the username nobody-here. Run pisati user list to see every account.")
	if r := s.mustRun(t, "user", "show", "olga"); !strings.Contains(r.stdout, "Username: olga") {
		t.Errorf("the owner is gone after its refusal: %q", r.stdout)
	}

	r := s.run(t, "user", "delete", "Alice")
	wantSaidLogging(t, r, "The account is deleted, with everything it held. Its username stays reserved, so no "+
		"account can take it again.\n", logged{level: "INFO", msg: accountDeleted, fields: map[string]string{
		"account": alice.PublicID.String(), "by": "the operator, with pisati user delete",
	}})
	// The record is the one trace the deletion leaves: no output names
	// the account, as typed or as kept.
	if logtest.NameInText(r.stdout, "alice") {
		t.Errorf("the command's output names the deleted account:\n%s", r.stdout)
	}
	if v, found, err := logtest.NameIn(r.stderr, "alice"); err != nil || found {
		t.Errorf("the operator's log names the deleted account, in %q (%v):\n%s", v, err, r.stderr)
	}
	wantRefused(t, s.run(t, "user", "show", "alice"),
		"pisati: there is no account with the username alice. Run pisati user list to see every account.")
	wantRefused(t, s.run(t, "user", "create", "alice"),
		"pisati: the username alice is taken, or was used by an account that was deleted. Choose another.")
	if r := s.mustRun(t, "user", "show", "bob"); !strings.Contains(r.stdout, "Username: bob") {
		t.Errorf("deleting alice took bob: %q", r.stdout)
	}
}

// TestUserDeleteHelp: the command's help says what goes, that it cannot
// be undone, that the username stays reserved, and that the owner cannot
// be deleted.
func TestUserDeleteHelp(t *testing.T) {
	r := newSite(t).run(t, "user", "delete", "--help")
	if r.code != 0 {
		t.Fatalf("pisati user delete --help = %d, want 0", r.code)
	}
	said := strings.Join(strings.Fields(r.stdout), " ")
	for _, want := range []string{
		"Delete an account at once, with everything it holds",
		"This cannot be undone.",
		"Its username stays reserved, so no account can take it again.",
		"The site's owner cannot be deleted",
	} {
		if !strings.Contains(said, want) {
			t.Errorf("the help does not say %q:\n%s", want, r.stdout)
		}
	}
}
