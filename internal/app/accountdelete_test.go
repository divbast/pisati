// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// accountDeleted is the message of the operator's record of an account
// deleted.
const accountDeleted = "account deleted at once, with everything it held. Its username stays reserved, so that " +
	"no other account can take it"

// The values of the record's by, who asked for the deletion.
const (
	byItsUser    = "the account's own user, on its delete page"
	byOperator   = "the operator, with pisati user delete"
	deleteRecord = "INFO"
)

// wantDeletedRecord fails the test unless logs holds exactly one record,
// the one of a deleted account: at info, with the account's public ID
// and who asked, and nothing else that names the account, its username
// least of all.
func wantDeletedRecord(t *testing.T, logs *logBuffer, a account.Account, by string) {
	t.Helper()
	got := logs.butHistory()
	lines := strings.Split(strings.TrimSpace(got), "\n")
	if len(lines) != 1 {
		t.Fatalf("logged %d records, want the one of the deletion:\n%s", len(lines), got)
	}
	var r map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &r); err != nil {
		t.Fatalf("a record that is not JSON: %q", lines[0])
	}
	want := map[string]any{
		"level": deleteRecord, "msg": accountDeleted, "account": a.PublicID.String(), "by": by,
	}
	for k, v := range want {
		if r[k] != v {
			t.Errorf("the record's %s is %v, want %v", k, r[k], v)
		}
	}
	if len(r) != len(want)+1 {
		t.Errorf("the record holds %v, want time, level, msg, account and by alone", r)
	}
	wantNoName(t, logs.String(), a.Username.String())
}

// wantGone fails the test unless the account a is deleted, its username a
// tombstone.
func (w *world) wantGone(t *testing.T, a account.Account) {
	t.Helper()
	if n := count(t, w.store, `SELECT count(*) FROM users WHERE id = ?`, a.ID); n != 0 {
		t.Error("the deleted account's row is left")
	}
	if n := count(t, w.store, `SELECT count(*) FROM username_tombstones WHERE username = ?`, a.Username.String()); n != 1 {
		t.Errorf("%d tombstones of %s, want 1", n, a.Username)
	}
}

// wantKept fails the test unless the account a is still there, and no
// tombstone keeps its username.
func (w *world) wantKept(t *testing.T, a account.Account, when string) {
	t.Helper()
	if n := count(t, w.store, `SELECT count(*) FROM users WHERE id = ?`, a.ID); n != 1 {
		t.Errorf("%s: the account is gone", when)
	}
	if n := count(t, w.store, `SELECT count(*) FROM username_tombstones`); n != 0 {
		t.Errorf("%s: %d tombstones, want none", when, n)
	}
}

// TestDeleteBySession: the account's own fresh session deletes it when the
// username typed is its own, in any case: the account and its sessions
// go, its old cookie is a session that ended, its username is kept as a
// tombstone, and the operator's log holds one record, which names it by
// its public ID alone. A stale session, one that may only enrol, and a
// name that is not the account's, in a letter outside ASCII among them,
// delete nothing.
func TestDeleteBySession(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	a := w.create(t, "alice", account.RoleUser, app.OriginCLI)
	bob := w.create(t, "bob", account.RoleUser, app.OriginCLI)
	stale := renew(t, w.sessions, a.ID).Value
	enrolling := renewWith(t, w.sessions, a.ID, auth.MethodEnrolment, firefoxOnMac).Value
	w.clock.set(start.Add(auth.StepUpWindow))
	ctx := t.Context()
	err := w.accounts.Delete(ctx, &app.DeleteBySession{Session: loaded(t, w.sessions, stale, "stale"), Typed: "alice"})
	if _, ok := errors.AsType[*app.StepUpRequiredError](err); !ok {
		t.Errorf("a stale session: %v, want *app.StepUpRequiredError", err)
	}
	err = w.accounts.Delete(ctx, &app.DeleteBySession{Session: loaded(t, w.sessions, enrolling, "enrolling"), Typed: "alice"})
	if _, ok := errors.AsType[*app.ForbiddenError](err); !ok {
		t.Errorf("an enrolling session: %v, want *app.ForbiddenError", err)
	}
	err = w.accounts.Delete(ctx, &app.DeleteBySession{Typed: "alice"})
	if _, ok := errors.AsType[*app.UnauthenticatedError](err); !ok {
		t.Errorf("no session: %v, want *app.UnauthenticatedError", err)
	}
	fresh := renew(t, w.sessions, a.ID).Value
	for _, typed := range []string{"bob", "", "alic", "alice-", "ALİCE", "al ice"} {
		err := w.accounts.Delete(ctx, &app.DeleteBySession{Session: loaded(t, w.sessions, fresh, "fresh"), Typed: typed})
		wantInvalid(t, err, app.FieldUsername, app.Mismatch)
	}
	w.wantKept(t, a, "after the refusals")
	if got := w.accountLogs.butHistory(); got != "" {
		t.Errorf("the refusals logged:\n%s", got)
	}

	sess := loaded(t, w.sessions, fresh, "fresh")
	if err := w.accounts.Delete(ctx, &app.DeleteBySession{Session: sess, Typed: "Alice"}); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	w.wantGone(t, a)
	for _, value := range []string{stale, enrolling, fresh} {
		wantNoSession(t, w.sessions, value, "a session of the deleted account")
		if ended, err := w.sessions.Ended(ctx, token(t, value)); err != nil || !ended {
			t.Errorf("Ended = %t, %v; want the cookie of the deleted account's session to be one that ended", ended, err)
		}
	}
	wantDeletedRecord(t, w.accountLogs, a, byItsUser)
	if _, ok, err := w.accounts.Find(ctx, bob.Username); err != nil || !ok {
		t.Error("deleting alice took bob")
	}
	err = w.accounts.Delete(ctx, &app.DeleteBySession{Session: sess, Typed: "alice"})
	if _, ok := errors.AsType[*app.UnauthenticatedError](err); !ok {
		t.Errorf("the deleted account's session again: %v, want *app.UnauthenticatedError", err)
	}
}

// TestOwnerCannotDeleteItself: the owner's fresh session is refused, a
// *ConflictError wrapping account.ErrOwnerCannotDelete, whatever name it
// typed, its own or another, and the account stays.
func TestOwnerCannotDeleteItself(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	o := w.create(t, "olga", account.RoleOwner, app.OriginCLI)
	value := renew(t, w.sessions, o.ID).Value
	for _, typed := range []string{"olga", "bob", ""} {
		err := w.accounts.Delete(t.Context(), &app.DeleteBySession{
			Session: loaded(t, w.sessions, value, "the owner"), Typed: typed,
		})
		// The owner is refused as the owner whatever is typed, so its page
		// always says why.
		wantRefused(t, "the owner typing "+typed, err, account.ErrOwnerCannotDelete)
	}
	w.wantKept(t, o, "the owner")
	if got := w.accountLogs.butHistory(); got != "" {
		t.Errorf("the refusal logged:\n%s", got)
	}
}

// TestDeleteByOperator: the operator deletes an account by its name, with
// one record by the operator; the owner is refused, and a name no account
// has is *app.NotFoundError.
func TestDeleteByOperator(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	o := w.create(t, "olga", account.RoleOwner, app.OriginCLI)
	a := w.create(t, "alice", account.RoleAdmin, app.OriginCLI)
	ctx := t.Context()
	if err := w.accounts.Delete(ctx, &app.DeleteByOperator{Username: username(t, "nobody-here")}); !isNotFound(err) {
		t.Errorf("no such account: %v, want *app.NotFoundError", err)
	}
	wantRefused(t, "the owner", w.accounts.Delete(ctx, &app.DeleteByOperator{Username: o.Username}),
		account.ErrOwnerCannotDelete)
	w.wantKept(t, o, "the owner")
	value := renew(t, w.sessions, a.ID).Value
	if err := w.accounts.Delete(ctx, &app.DeleteByOperator{Username: a.Username}); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	w.wantGone(t, a)
	wantNoSession(t, w.sessions, value, "the deleted account's session")
	wantDeletedRecord(t, w.accountLogs, a, byOperator)
	if err := w.accounts.Delete(ctx, &app.DeleteByOperator{Username: a.Username}); !isNotFound(err) {
		t.Errorf("deleted again: %v, want *app.NotFoundError", err)
	}
	for name, r := range map[string]app.DeleteRequest{
		"nil":                     nil,
		"a nil *DeleteBySession":  (*app.DeleteBySession)(nil),
		"a nil *DeleteByOperator": (*app.DeleteByOperator)(nil),
		"the zero Username":       &app.DeleteByOperator{},
	} {
		if err := w.accounts.Delete(ctx, r); err == nil || isNotFound(err) {
			t.Errorf("%s: %v, want an error that is a bug's", name, err)
		}
	}
}

// TestDeletedNameNeverReissued: once an account is deleted, its name is
// taken for good: the CLI's create, in any case, the sign-up form, and
// a first sign-in with the provider, whose preferred_username it is, each
// refuse it, the last by asking for another name, and then refusing it
// as taken when it is chosen.
func TestDeletedNameNeverReissued(t *testing.T) {
	t.Parallel()
	w := newOIDCWorld(t, nil)
	w.mode(t, account.SignupOpen)
	a := w.account(t, "alice", account.RoleUser, account.StateActive)
	if err := w.accounts.Delete(t.Context(), &app.DeleteByOperator{Username: a.Username}); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	for _, name := range []string{"alice", "Alice"} {
		_, err := w.accounts.Create(t.Context(), app.ActorOperatorCLI, app.NewAccount{
			Username: username(t, name), Role: account.RoleUser, State: account.StateActive, Origin: app.OriginCLI,
		})
		wantInvalid(t, err, app.FieldUsername, app.Taken)
	}
	signups, err := app.NewSignups(app.SignupDeps{
		Store: w.s, Accounts: w.accounts, Sessions: w.sessions, Logger: slog.New(slog.DiscardHandler), Clock: w.now,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = signups.Begin(t.Context(), form("alice", "", auth.Token{}))
	wantInvalid(t, err, app.FieldUsername, app.Taken)
	r := w.providerSignIn(t, map[string]any{"sub": "alice-at-the-provider", "preferred_username": "alice"})
	choose, ok := r.(*app.ChooseUsername)
	if !ok {
		t.Fatalf("a first sign-in whose preferred_username is the deleted name came to %T, want *ChooseUsername", r)
	}
	_, err = w.oidc.ChooseUsername(t.Context(), app.ProviderUsername{
		Flow: token(t, choose.Flow.Value), Username: "alice", Agent: firefoxOnMac,
	})
	wantInvalid(t, err, app.FieldUsername, app.Taken)
	if n := count(t, w.s, `SELECT count(*) FROM users WHERE username = 'alice'`); n != 0 {
		t.Errorf("%d accounts named alice, want none", n)
	}
}

// TestDeleteFailsWhole: a deletion that fails part way, as when the
// tombstone cannot be kept or a row of the account, here its session,
// cannot be deleted,
// is an error, and leaves the account, its sessions and every name as
// they were, and the operator's log without a record of a deletion that
// did not happen.
func TestDeleteFailsWhole(t *testing.T) {
	t.Parallel()
	for name, break_ := range map[string]string{
		"the tombstone cannot be kept": `ALTER TABLE username_tombstones RENAME TO username_tombstones_gone`,
		"a row of the account cannot be deleted": `CREATE TRIGGER sessions_held BEFORE DELETE ON sessions BEGIN
			SELECT RAISE(ABORT, 'the session is held');
		END`,
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			a := w.create(t, "alice", account.RoleUser, app.OriginCLI)
			value := renew(t, w.sessions, a.ID).Value
			exec(t, w.store, break_)
			sess := loaded(t, w.sessions, value, "alice's session")
			if err := w.accounts.Delete(t.Context(), &app.DeleteBySession{Session: sess, Typed: "alice"}); err == nil {
				t.Fatal("Delete succeeded")
			}
			if n := count(t, w.store, `SELECT count(*) FROM users WHERE id = ?`, a.ID); n != 1 {
				t.Error("the failed deletion took the account")
			}
			wantUser(t, w.sessions, value, a.ID, "the session after the failed deletion")
			if got := w.accountLogs.butHistory(); got != "" {
				t.Errorf("the failed deletion logged:\n%s", got)
			}
		})
	}
}

// TestDeleteAccountTombstonesBlogNames: deleting an account keeps every
// one of its blogs' names as a tombstone, in the transaction that deletes
// it, beside its username, which its own blog shares: each name once,
// with no clash; an account with no blog leaves its username alone. No
// other account then takes any of the names.
func TestDeleteAccountTombstonesBlogNames(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	for _, c := range []struct {
		name  string
		first bool
		more  []string
	}{
		{"no blog", false, nil},
		{"its own blog alone", true, nil},
		{"its own blog and two more", true, []string{"notes", "diary"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newBlogWorld(t)
			w.perAccount(t, "10")
			alice := w.account(t, "alice", account.RoleUser, account.StateActive)
			w.password(t, alice.ID, alicePhrase)
			w.totp(t, alice.ID)
			bw := blogWriter{acct: alice, value: renewWith(t, w.sessions, alice.ID, auth.MethodPasswordTOTP, firefoxOnMac).Value}
			names := []string{"alice"}
			if c.first {
				if _, err := w.blogs.Make(t.Context(), w.sess(t, bw), "alice"); err != nil {
					t.Fatalf("Make(alice): %v", err)
				}
			}
			for _, n := range c.more {
				if _, err := w.blogs.Make(t.Context(), w.sess(t, bw), n); err != nil {
					t.Fatalf("Make(%s): %v", n, err)
				}
				names = append(names, n)
			}
			before := count(t, w.s, `SELECT count(*) FROM username_tombstones`)

			if err := w.accounts.Delete(t.Context(), &app.DeleteByOperator{Username: alice.Username}); err != nil {
				t.Fatalf("Delete: %v", err)
			}
			if n := count(t, w.s, `SELECT count(*) FROM username_tombstones`); n != before+len(names) {
				t.Errorf("%d tombstones after the deletion, want the %d before and %d more", n, before, len(names))
			}
			for _, n := range names {
				if got := count(t, w.s, `SELECT count(*) FROM username_tombstones WHERE username = ?`, n); got != 1 {
					t.Errorf("%d tombstones of %s, want 1", got, n)
				}
			}
			if n := count(t, w.s, `SELECT count(*) FROM blogs`); n != 0 {
				t.Errorf("%d blogs left after the deletion", n)
			}
			bob := w.writer(t, "bob", account.RoleUser)
			for _, n := range names {
				_, err := w.blogs.Make(t.Context(), w.sess(t, bob), n)
				wantInvalid(t, err, app.FieldBlogName, app.Taken)
			}
		})
	}
}

// TestAccountDeleteLeavesNoStage3Rows: deleting an account takes what
// stage 3 keeps of it: its blogs' unlocks, its posts' search documents,
// and what each full-text index holds of them, in every table FTS5 keeps
// it in, while another account's are left whole.
func TestAccountDeleteLeavesNoStage3Rows(t *testing.T) {
	t.Parallel()
	w := newSearchWorld(t)
	const aliceWord, bobWord = "quillfeatherwren", "marblelanternfinch"
	alice := w.blogOf(t, "alice", "blog")
	bob := w.blogOf(t, "bob", "blog")
	for _, bw := range []struct {
		writer blogWriter
		word   string
	}{{alice, aliceWord}, {bob, bobWord}} {
		id, _ := w.publish(t, bw.writer, titled("A post", "Notes on "+bw.word))
		w.indexed(t, id)
		exec(t, w.s, `INSERT INTO blog_unlocks (token_hash, blog_id, created_at, expires_at)
			VALUES (randomblob(32), ?, 1, 2)`, bw.writer.blog.ID)
	}
	// holding counts the rows of the indexes' own tables, their segments and
	// keys, that hold word.
	holding := func(word string) int {
		n := 0
		for _, index := range []string{"search_words", "search_trigram"} {
			n += count(t, w.s, `SELECT count(*) FROM `+index+`_data WHERE instr(block, ?)`, word) +
				count(t, w.s, `SELECT count(*) FROM `+index+`_idx WHERE instr(term, ?)`, word)
		}
		return n
	}
	for _, c := range []struct {
		what  string
		query string
		want  int
	}{
		{"documents", `SELECT count(*) FROM search_docs`, 4},
		{"unlocks", `SELECT count(*) FROM blog_unlocks`, 2},
		{"words index rows", `SELECT count(*) FROM search_words_docsize`, 4},
		{"trigram index rows", `SELECT count(*) FROM search_trigram_docsize`, 4},
	} {
		if got := count(t, w.s, c.query); got != c.want {
			t.Fatalf("%s before the deletion: %d, want %d, so the test proves nothing", c.what, got, c.want)
		}
	}
	if holding(aliceWord) == 0 {
		t.Fatal("alice's word is in no index table before the deletion, so the test proves nothing")
	}

	if err := w.accounts.Delete(t.Context(), &app.DeleteByOperator{Username: alice.acct.Username}); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	for _, c := range []struct {
		what  string
		query string
		want  int
	}{
		{"documents", `SELECT count(*) FROM search_docs`, 2},
		{"documents of alice's blog", `SELECT count(*) FROM search_docs WHERE blog_id = ` + fmt.Sprint(alice.blog.ID), 0},
		{"unlocks", `SELECT count(*) FROM blog_unlocks`, 1},
		{"unlocks of alice's blog", `SELECT count(*) FROM blog_unlocks WHERE blog_id = ` + fmt.Sprint(alice.blog.ID), 0},
		{"words index rows", `SELECT count(*) FROM search_words_docsize`, 2},
		{"trigram index rows", `SELECT count(*) FROM search_trigram_docsize`, 2},
		{"words found of alice's", `SELECT count(*) FROM search_words WHERE search_words MATCH '` + aliceWord + `'`, 0},
		{"trigrams found of alice's", `SELECT count(*) FROM search_trigram WHERE search_trigram MATCH '` + aliceWord + `'`, 0},
		{"words found of bob's", `SELECT count(*) FROM search_words WHERE search_words MATCH '` + bobWord + `'`, 2},
		{"trigrams found of bob's", `SELECT count(*) FROM search_trigram WHERE search_trigram MATCH '` + bobWord + `'`, 2},
	} {
		if got := count(t, w.s, c.query); got != c.want {
			t.Errorf("%s after the deletion: %d, want %d", c.what, got, c.want)
		}
	}
	if n := holding(aliceWord); n != 0 {
		t.Errorf("%d rows of the indexes' tables still hold alice's word", n)
	}
	for _, index := range []string{"search_words", "search_trigram"} {
		exec(t, w.s, `INSERT INTO `+index+` (`+index+`, rank) VALUES ('integrity-check', 1)`)
	}
}
