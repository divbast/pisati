// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/logtest"
	"github.com/pisati-platform/pisati/internal/testtier"
	"github.com/pisati-platform/pisati/internal/tokenizer"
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
	testtier.Slow(t)
	s := newSite(t)
	s.migrate(t)
	s.servedOnce(t)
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

// TestUserDeleteDepartsItsBlogs: pisati user delete of an account whose
// blog is on the fediverse, with a key and a follower, queues the blog's
// actor's Delete to its follower, and the actor stays, with no blog, for
// its address.
func TestUserDeleteDepartsItsBlogs(t *testing.T) {
	testtier.Slow(t)
	s := httpsSite(t)
	s.servedOnce(t)
	makeAccount(t, s, "olga", account.RoleOwner, account.StateActive)
	alice := makeAccount(t, s, "alice", account.RoleUser, account.StateActive)
	blog := addBlog(t, s, alice, "public")
	addFollower(t, s, blog, "keep.example", "example.keep.")
	s.mustRun(t, "settings", "set", "federation", "on")
	s.mustRun(t, "federation", "rotate-key", "alice")
	execIn(t, s.state, `DELETE FROM outbox`)
	s.mustRun(t, "user", "delete", "alice")
	if n := query(t, s.state, `SELECT count(*) FROM outbox AS o JOIN outbox_inboxes AS i ON i.outbox_id = o.id
		WHERE o.kind = 'actor-delete'`); n != 1 {
		t.Errorf("%d inboxes of an actor's Delete in the outbox, want the follower's", n)
	}
	if n := query(t, s.state, `SELECT count(*) FROM local_actors WHERE blog_id IS NULL AND departed_at IS NOT NULL
		AND public_key IS NOT NULL`); n != 1 {
		t.Errorf("%d departed actors that keep their key, want the blog's", n)
	}
}

// TestUserDeleteWaitsForTheIndex: pisati user delete refuses while the
// database says its words index was made by another tokenizer or under
// other Unicode tables, which only pisati serve rebuilds: deleting the
// account's posts would remove their entries as this tokenizer cuts
// them, leaving the old ones in the index. It says to start pisati serve
// once, and deletes nothing. A database no serve has indexed yet, as one
// pisati migrate just made, holds no document, and deletes as before.
func TestUserDeleteWaitsForTheIndex(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.migrate(t)
	s.servedOnce(t)
	makeAccount(t, s, "olga", account.RoleOwner, account.StateActive)
	makeAccount(t, s, "alice", account.RoleUser, account.StateActive)
	makeAccount(t, s, "bob", account.RoleUser, account.StateActive)
	s.mustRun(t, "user", "delete", "bob")
	execIn(t, s.state, `UPDATE search_state SET tokenizer_version = ?`, tokenizer.Fingerprint()+1)
	wantRefused(t, s.run(t, "user", "delete", "alice"), "pisati: the search index was made by another version of "+
		"Pisati, so no account can be deleted yet. Start pisati serve once, so that it rebuilds the index, then try "+
		"again.")
	if r := s.mustRun(t, "user", "show", "alice"); !strings.Contains(r.stdout, "Username: alice") {
		t.Errorf("alice is gone after the refusal: %q", r.stdout)
	}
	execIn(t, s.state, `UPDATE search_state SET tokenizer_version = ?`, tokenizer.Fingerprint())
	s.mustRun(t, "user", "delete", "alice")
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
