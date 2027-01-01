// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"errors"
	"fmt"
	"maps"
	"testing"

	"github.com/riverqueue/river"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/relay/relaytest"
)

// mailTables are the tables stage 5's mail is kept in that an account, a
// blog or a post owns rows of.
var mailTables = []string{
	"subscribers", "blog_reply_to", "mailings", "mailing_recipients", "mail_outbox", "account_addresses",
	"address_changes",
}

// erasureWorld is a site with mail on and two accounts with mail stored:
// alice, whose blogs alice and notes each hold a post, a newsletter for
// it with two recipients, three subscribers (one waiting, one confirmed,
// and bob as a member), a reply-to address and three messages waiting
// (about a subscriber, a blog and a post); and bob, who has an address
// and a message waiting. alice has an address, a change of it and a
// message waiting.
type erasureWorld struct {
	*mailPostWorld
	bob     blogWriter
	notes   blogWriter
	drafts  map[string]account.PublicID
	mails   map[string]int64
	worker  *app.MailingWorker
	chunks  *app.ChunkWorker
	relay   *relaytest.Server
	readers map[string]int64
}

func newErasureWorld(t *testing.T) *erasureWorld {
	t.Helper()
	w := &erasureWorld{mailPostWorld: newMailPostWorld(t, &queuedJobs{}), drafts: map[string]account.PublicID{}, mails: map[string]int64{}, readers: map[string]int64{}}
	w.perAccount(t, "2")
	w.bob = w.writer(t, "bob", account.RoleUser)
	w.mail.address(t, w.bob.acct.ID, "bob@example.org")
	w.mail.id(t, `INSERT INTO mail_outbox (kind, user_id, created_at, cutoff_at, next_at) VALUES ('reset', ?, 1, 2, 1) RETURNING id`,
		w.bob.acct.ID)
	notes, err := w.blogs.Make(t.Context(), w.sess(t, w.alice), "notes")
	if err != nil {
		t.Fatalf("Make: %v", err)
	}
	w.notes = w.alice
	w.notes.blog = notes
	w.mail.change(t, w.alice.acct.ID, "add", "new-alice@example.org", "")
	w.mail.id(t, `INSERT INTO mail_outbox (kind, user_id, created_at, cutoff_at, next_at) VALUES ('reset', ?, 1, 2, 1) RETURNING id`,
		w.alice.acct.ID)
	for name, bw := range map[string]blogWriter{"main": w.alice, "notes": w.notes} {
		w.stock(t, name, bw)
	}
	srv, r := startTestRelay(t, relaytest.Config{}, mailRelaySeed)
	w.relay = srv
	mw := &mailingWorld{mailWorld: w.mail, mailKeys: w.mail.mailKeys(t)}
	w.worker, w.chunks = mw.mailingWorker(t, true), mw.chunkWorker(t, r, nil)
	return w
}

// stock gives bw's blog its mail, under name.
func (w *erasureWorld) stock(t *testing.T, name string, bw blogWriter) {
	t.Helper()
	blog := int64(bw.blog.ID)
	pending := w.mail.subscriber(t, blog, name+"-waiting@example.org")
	confirmed := w.mail.subscriber(t, blog, name+"-reader@example.org")
	w.mail.exec(t, `UPDATE subscribers SET confirmed_at = 1, expires_at = NULL, nonce = randomblob(16) WHERE id = ?`, confirmed)
	member := w.mail.id(t, `INSERT INTO subscribers (public_id, blog_id, user_id, nonce, created_at, confirmed_at)
		VALUES (?, ?, ?, randomblob(16), 1, 1) RETURNING id`, newPublicID(t).String(), blog, w.bob.acct.ID)
	w.readers[name] = confirmed
	w.mail.replyTo(t, blog, name+"-reply@example.org")
	w.drafts[name] = w.create(t, bw, titled("A post of "+name, "Words of "+name), app.HowSave)
	postID := w.row(t, w.drafts[name]).id
	mailing := w.mail.id(t, `INSERT INTO mailings (public_id, kind, post_id, blog_id, due_at, cutoff_at)
		VALUES (?, 'newsletter', ?, ?, 1, 2) RETURNING id`, newPublicID(t).String(), postID, blog)
	w.mails[name] = mailing
	for _, s := range []int64{confirmed, member} {
		w.mail.exec(t, `INSERT INTO mailing_recipients (mailing_id, chunk, subscriber_id) VALUES (?, 0, ?)`, mailing, s)
	}
	for _, o := range []struct {
		kind, column string
		id           int64
	}{{"subscribe-confirm", "subscriber_id", pending}, {"reply-to-confirm", "blog_id", blog}, {"test", "post_id", postID}} {
		w.mail.exec(t, `INSERT INTO mail_outbox (kind, `+o.column+`, created_at, cutoff_at, next_at) VALUES (?, ?, 1, 2, 1)`,
			o.kind, o.id)
	}
}

// held returns how many rows each of mailTables holds.
func (w *erasureWorld) held(t *testing.T) map[string]int {
	t.Helper()
	out := map[string]int{}
	for _, name := range mailTables {
		out[name] = count(t, w.s, `SELECT count(*) FROM `+name)
	}
	return out
}

// wantHeld fails the test unless the tables hold what changes make of
// before: each entry of changes is a table and what it holds now.
func (w *erasureWorld) wantHeld(t *testing.T, when string, before map[string]int, changes map[string]int) {
	t.Helper()
	want := maps.Clone(before)
	maps.Copy(want, changes)
	for name, got := range w.held(t) {
		if got != want[name] {
			t.Errorf("%s: %s holds %d rows, want %d", when, name, got, want[name])
		}
	}
}

// wantNothingSent runs the mailing job and the chunk job of each deleted
// newsletter, as River would when it was queued before the deletion, and
// fails the test unless each ends with nothing sent and nothing queued.
func (w *erasureWorld) wantNothingSent(t *testing.T, deleted ...string) {
	t.Helper()
	for _, name := range deleted {
		id := w.mails[name]
		if err := w.worker.Work(t.Context(), &river.Job[app.MailingArgs]{Args: app.MailingArgs{Mailing: id}}); err != nil {
			t.Errorf("the mailing job of the deleted %s newsletter: %v", name, err)
		}
		if err := runChunk(t.Context(), w.chunks, id, 0); err != nil {
			t.Errorf("the chunk job of the deleted %s newsletter: %v", name, err)
		}
	}
	if n := w.relay.Mails(); n != 0 {
		t.Errorf("the relay took %d messages, want none", n)
	}
	if n := count(t, w.s, `SELECT count(*) FROM mailings WHERE id IN (?, ?)`, w.mails["main"], w.mails["notes"]); n != len(w.mails)-len(deleted) {
		t.Errorf("%d of the two newsletters are left, want %d", n, len(w.mails)-len(deleted))
	}
}

// wantRecipients fails the test unless each newsletter is left with the one
// confirmed address reader of its blog as its only recipient, and with no
// member: so that nothing can be mailed to the deleted member, and the
// readers still get theirs.
func (w *erasureWorld) wantRecipients(t *testing.T) {
	t.Helper()
	for name, mailing := range w.mails {
		rows, err := w.s.DB().QueryContext(t.Context(), `SELECT subscriber_id FROM mailing_recipients WHERE mailing_id = ?`, mailing)
		if err != nil {
			t.Fatal(err)
		}
		var got []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			got = append(got, id)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0] != w.readers[name] {
			t.Errorf("the %s newsletter's recipients are %v, want the reader %d alone", name, got, w.readers[name])
		}
	}
}

// TestDeletingEraseMail: deleting a post, a blog or an account deletes
// every row mail keeps of it, by cascade and in the deletion's own
// transaction, and no other: the newsletter of the post and who it was to
// reach, the blog's subscribers, reply-to address and messages waiting,
// and, for an account, its address, its changes and messages, and its
// member subscriptions on other accounts' blogs. Nothing is mailed, and a
// job queued before the deletion ends with nothing sent.
func TestDeletingEraseMail(t *testing.T) {
	t.Parallel()
	// The world holds, per blog: 3 subscribers, 1 reply-to, 1 newsletter,
	// 2 recipients and 3 messages; and 2 addresses, 1 change, 2 messages
	// of accounts.
	whole := map[string]int{
		"subscribers": 6, "blog_reply_to": 2, "mailings": 2, "mailing_recipients": 4, "mail_outbox": 8,
		"account_addresses": 2, "address_changes": 1,
	}
	t.Run("post", func(t *testing.T) {
		t.Parallel()
		w := newErasureWorld(t)
		if got := w.held(t); fmt.Sprint(got) != fmt.Sprint(whole) {
			t.Fatalf("the world holds %v, want %v, so the test proves nothing", got, whole)
		}
		if err := w.posts.Delete(t.Context(), w.sess(t, w.alice), w.drafts["main"]); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		w.wantHeld(t, "the post deleted", whole, map[string]int{"mailings": 1, "mailing_recipients": 2, "mail_outbox": 7})
		w.wantNothingSent(t, "main")
	})
	t.Run("blog", func(t *testing.T) {
		t.Parallel()
		w := newErasureWorld(t)
		if err := w.blogs.Delete(t.Context(), w.sess(t, w.alice), w.notes.blog.PublicID, "notes"); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		w.wantHeld(t, "the blog deleted", whole, map[string]int{
			"subscribers": 3, "blog_reply_to": 1, "mailings": 1, "mailing_recipients": 2, "mail_outbox": 5,
		})
		w.wantNothingSent(t, "notes")
	})
	t.Run("account", func(t *testing.T) {
		t.Parallel()
		w := newErasureWorld(t)
		if err := w.accounts.Delete(t.Context(), &app.DeleteByOperator{Username: w.alice.acct.Username}); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		w.wantHeld(t, "the account deleted", whole, map[string]int{
			"subscribers": 0, "blog_reply_to": 0, "mailings": 0, "mailing_recipients": 0, "mail_outbox": 1,
			"account_addresses": 1, "address_changes": 0,
		})
		w.wantNothingSent(t, "main", "notes")
	})
	t.Run("member", func(t *testing.T) {
		t.Parallel()
		w := newErasureWorld(t)
		if err := w.accounts.Delete(t.Context(), &app.DeleteByOperator{Username: w.bob.acct.Username}); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		w.wantHeld(t, "the member deleted", whole, map[string]int{
			"subscribers": 4, "mailing_recipients": 2, "mail_outbox": 7, "account_addresses": 1,
		})
		if n := count(t, w.s, `SELECT count(*) FROM subscribers WHERE user_id IS NOT NULL`); n != 0 {
			t.Errorf("%d member subscriptions are left of the deleted account, want none", n)
		}
		w.wantRecipients(t)
		w.wantNothingSent(t)
	})
}
