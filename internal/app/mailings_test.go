// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"html"
	"log/slog"
	netmail "net/mail"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/riverqueue/river"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/mailkit"
	"github.com/pisati-platform/pisati/internal/mailview"
	"github.com/pisati-platform/pisati/internal/relay"
	"github.com/pisati-platform/pisati/internal/relay/relaytest"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// mailingWorld is a site with mail on and a public blog of ana's whose
// newsletter is on, with what snapshots and sends its mailings.
type mailingWorld struct {
	*mailWorld
	mailKeys app.MailKeys
	owner    auth.UserID
	blog     int64
	posts    int
}

// newMailingWorld returns a mailingWorld on s, whose fields keys open, reading
// the time with clock.
func newMailingWorld(t *testing.T, s *store.Store, keys *crypto.Keyring, clock func() time.Time) *mailingWorld {
	t.Helper()
	w := newMailWorld(t, s, keys, clock)
	mk, err := app.LoadMailKeys(t.Context(), s, keys, rand.Reader)
	if err != nil {
		t.Fatalf("LoadMailKeys: %v", err)
	}
	owner := w.user(t, "ana", account.RoleUser, account.StateActive, "ana@example.org")
	return &mailingWorld{mailWorld: w, mailKeys: mk, owner: owner, blog: w.blog(t, owner, mail.FormatHTML)}
}

// newMailingWorldAt returns a mailingWorld on a new store, at mailNow, and the
// clock to move it with.
func newMailingWorldAt(t *testing.T) (*mailingWorld, *fakeClock) {
	t.Helper()
	s, _ := newStore(t)
	keys, _ := newKeyring(t, s)
	clock := newFakeClock(mailNow)
	return newMailingWorld(t, s, keys, clock.now), clock
}

// post stores a published post of w's blog, titled title, whose public
// revision's HTML is html, and returns its ID.
func (w *mailingWorld) post(t *testing.T, title, html string) int64 {
	t.Helper()
	w.posts++
	now := w.clock().UnixMilli()
	id := w.id(t, `INSERT INTO posts (public_id, blog_id, kind, state, slug, first_public_at, title, body, lang, dir,
		created_at, updated_at) VALUES (?, ?, 'post', 'published', ?, ?, ?, '', 'en', 'auto', ?, ?) RETURNING id`,
		newPublicID(t).String(), w.blog, fmt.Sprintf("post-%d", w.posts), now, title, now, now)
	w.exec(t, `INSERT INTO revisions (post_id, number, role, title, body, font, lang, dir, saved_at, html, summary,
		display_title, tags, needs_maths, needs_code, needs_styles, signature_hidden, maths_failed, renderer_version,
		renderer_fingerprint, rendered_role, render_stamp)
		VALUES (?, 1, 'public', ?, '', 'serif', 'en', 'auto', ?, ?, '', ?, '[]', 0, 0, 0, 0, 0, 0, '', 'user', '')`,
		id, title, now, html, title)
	return id
}

// mailing stores the newsletter of post, due now and cut off a day later,
// waiting, and returns its ID.
func (w *mailingWorld) mailing(t *testing.T, post int64) int64 {
	t.Helper()
	now := w.clock()
	return w.id(t, `INSERT INTO mailings (public_id, kind, post_id, blog_id, due_at, cutoff_at)
		VALUES (?, 'newsletter', ?, ?, ?, ?) RETURNING id`, newPublicID(t).String(), post, w.blog, now.UnixMilli(),
		now.Add(app.NewsletterLife).UnixMilli())
}

// news stores a post and its newsletter, and returns the newsletter's ID.
func (w *mailingWorld) news(t *testing.T) int64 {
	t.Helper()
	return w.mailing(t, w.post(t, "Hello", "<p>A new post.</p>"))
}

// reader stores address as a confirmed subscriber of w's blog, and
// returns its ID.
func (w *mailingWorld) reader(t *testing.T, address string) int64 {
	t.Helper()
	id := w.subscriber(t, w.blog, address)
	w.exec(t, `UPDATE subscribers SET confirmed_at = ?, expires_at = NULL, nonce = ? WHERE id = ?`,
		w.clock().UnixMilli(), lookup(t)[:16], id)
	return id
}

// readers stores n confirmed subscribers, reader-0@example.org onwards,
// and returns their addresses in the order they were stored.
func (w *mailingWorld) readers(t *testing.T, n int) []string {
	t.Helper()
	out := make([]string, n)
	for i := range n {
		out[i] = fmt.Sprintf("reader-%d@example.org", i)
		w.reader(t, out[i])
	}
	return out
}

// member stores the account user as a member subscriber of w's blog, and
// returns its ID.
func (w *mailingWorld) member(t *testing.T, user auth.UserID) int64 {
	t.Helper()
	now := w.clock().UnixMilli()
	return w.id(t, `INSERT INTO subscribers (public_id, blog_id, user_id, created_at, confirmed_at, nonce)
		VALUES (?, ?, ?, ?, ?, ?) RETURNING id`, newPublicID(t).String(), w.blog, user, now, now, lookup(t)[:16])
}

// token returns the unsubscribe token of the subscriber id.
func (w *mailingWorld) token(t *testing.T, id int64) string {
	t.Helper()
	var public string
	var nonce []byte
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT public_id, nonce FROM subscribers WHERE id = ?`, id).
		Scan(&public, &nonce); err != nil {
		t.Fatal(err)
	}
	p, ok := account.ParsePublicID(public)
	if !ok {
		t.Fatalf("the public ID %q is not one", public)
	}
	return w.mailKeys.UnsubscribeToken(p, nonce)
}

// mailingWorker returns the worker that snapshots w's mailings, with mail
// on or off.
func (w *mailingWorld) mailingWorker(t *testing.T, on bool) *app.MailingWorker {
	t.Helper()
	opts := w.mailOptions(t, "relay.example", 465)
	opts.On = on
	wk, err := app.NewMailingWorker(app.MailingDeps{
		Store: w.s, Text: mailview.Texts{}, Mail: opts, Mode: site.ModeMulti, Jobs: w.jobs, Clock: w.clock,
		Rand: rand.Reader, Log: w.log,
	})
	if err != nil {
		t.Fatalf("NewMailingWorker: %v", err)
	}
	return wk
}

// chunkWorker returns the worker that sends w's chunks through r, pacing
// with pacer, or with a pacer of 6,000 a minute when nil.
func (w *mailingWorld) chunkWorker(t *testing.T, r app.Relay, pacer *app.Pacer) *app.ChunkWorker {
	t.Helper()
	if pacer == nil {
		var err error
		if pacer, err = app.NewPacer(6000, w.clock); err != nil {
			t.Fatal(err)
		}
	}
	wk, err := app.NewChunkWorker(app.ChunkDeps{
		Store: w.s, Keys: w.keys, MailKeys: w.mailKeys, Relay: r, Pacer: pacer,
		Mail: w.mailOptions(t, "relay.example", 465), Clock: w.clock, Rand: rand.Reader, Log: w.log,
	})
	if err != nil {
		t.Fatalf("NewChunkWorker: %v", err)
	}
	return wk
}

// runMailing runs the mailing job of the mailing id once, as River would.
func runMailing(t *testing.T, wk *app.MailingWorker, id int64) error {
	t.Helper()
	return wk.Work(t.Context(), &river.Job[app.MailingArgs]{Args: app.MailingArgs{Mailing: id}})
}

// runChunk runs the job of the chunk chunk of the mailing id once, with
// ctx, as River would.
func runChunk(ctx context.Context, wk *app.ChunkWorker, id int64, chunk int) error {
	return wk.Work(ctx, &river.Job[app.ChunkArgs]{Args: app.ChunkArgs{Mailing: id, Chunk: chunk}})
}

// chunks returns the chunk jobs queued so far, in the order they were
// queued.
func (w *mailingWorld) chunks() []app.ChunkArgs {
	w.jobs.mu.Lock()
	defer w.jobs.mu.Unlock()
	var out []app.ChunkArgs
	for _, a := range w.jobs.args {
		if c, ok := a.(app.ChunkArgs); ok {
			out = append(out, c)
		}
	}
	return out
}

// send snapshots the mailing id and runs each of its chunks once through
// r, failing the test on an error that is not a snooze.
func (w *mailingWorld) send(t *testing.T, r app.Relay, id int64) {
	t.Helper()
	if err := runMailing(t, w.mailingWorker(t, true), id); err != nil {
		t.Fatalf("the mailing job: %v", err)
	}
	wk := w.chunkWorker(t, r, nil)
	for _, c := range w.chunks() {
		if c.Mailing != id {
			continue
		}
		if err := runChunk(t.Context(), wk, c.Mailing, c.Chunk); err != nil && !errors.As(err, new(*river.JobSnoozeError)) {
			t.Fatalf("chunk %d: %v", c.Chunk, err)
		}
	}
}

// mailingRow is a mailing's state and counts.
type mailingRow struct {
	state, reason                 string
	total, sent, refused, dropped int64
}

// row returns the state and counts of the mailing id.
func (w *mailingWorld) row(t *testing.T, id int64) mailingRow {
	t.Helper()
	var r mailingRow
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT state, reason, total, sent, refused, dropped FROM mailings
		WHERE id = ?`, id).Scan(&r.state, &r.reason, &r.total, &r.sent, &r.refused, &r.dropped); err != nil {
		t.Fatal(err)
	}
	return r
}

// recipients returns how many recipient rows are left, of every mailing.
func (w *mailingWorld) recipients(t *testing.T) int64 {
	t.Helper()
	return w.id(t, `SELECT count(*) FROM mailing_recipients`)
}

// postPublicID returns the public ID of the post id.
func (w *mailingWorld) postPublicID(t *testing.T, id int64) string {
	t.Helper()
	var p string
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT public_id FROM posts WHERE id = ?`, id).Scan(&p); err != nil {
		t.Fatal(err)
	}
	return p
}

// sentTexts returns the decoded text part of each message srv took, by
// its recipient.
func sentTexts(t *testing.T, srv *relaytest.Server) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, m := range srv.Messages() {
		_, text := readable(t, m.Raw)
		out[strings.Join(m.To, ",")] = text
	}
	return out
}

// TestNothingSentThatMustNotBe: a newsletter whose post, blog, blog's
// standing, writer, site or mail changes during the hold so that it must
// not go reaches no relay, and its mailing ends dropped with the reason,
// logged once; a post deleted during the hold takes its mailing with it.
func TestNothingSentThatMustNotBe(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	for _, c := range []struct {
		reason string
		during func(t *testing.T, w *mailingWorld, post int64)
	}{
		{"mail-off", nil},
		{"site-off", func(t *testing.T, w *mailingWorld, _ int64) {
			w.exec(t, `UPDATE site_settings SET subscriptions = 0`)
		}},
		{"blog-off", func(t *testing.T, w *mailingWorld, _ int64) { w.exec(t, `UPDATE blogs SET mail_on = 0`) }},
		{"not-public", func(t *testing.T, w *mailingWorld, post int64) {
			w.exec(t, `UPDATE posts SET state = 'draft' WHERE id = ?`, post)
			w.exec(t, `DELETE FROM revisions WHERE post_id = ?`, post)
		}},
		{"not-public", func(t *testing.T, w *mailingWorld, _ int64) { w.exec(t, `UPDATE blogs SET visibility = 'private'`) }},
		{"not-public", func(t *testing.T, w *mailingWorld, _ int64) { w.exec(t, `UPDATE blogs SET visibility = 'unlisted'`) }},
		{"not-public", func(t *testing.T, w *mailingWorld, _ int64) { w.exec(t, `UPDATE blogs SET standing = 'suspended'`) }},
		{"writer-off", func(t *testing.T, w *mailingWorld, _ int64) {
			w.exec(t, `UPDATE users SET state = 'disabled' WHERE id = ?`, w.owner)
		}},
		{"skipped", func(t *testing.T, w *mailingWorld, post int64) {
			w.exec(t, `UPDATE posts SET mail_skip = 1 WHERE id = ?`, post)
		}},
	} {
		t.Run(c.reason, func(t *testing.T) {
			w, _ := newMailingWorldAt(t)
			w.reader(t, "reader@example.org")
			post := w.post(t, "Hello", "<p>A new post.</p>")
			id := w.mailing(t, post)
			if c.during != nil {
				c.during(t, w, post)
			}
			srv, r := startTestRelay(t, relaytest.Config{}, mailRelaySeed)
			if err := runMailing(t, w.mailingWorker(t, c.during != nil), id); err != nil {
				t.Fatalf("the mailing job: %v", err)
			}
			for _, ch := range w.chunks() {
				if err := runChunk(t.Context(), w.chunkWorker(t, r, nil), ch.Mailing, ch.Chunk); err != nil {
					t.Errorf("chunk %d: %v", ch.Chunk, err)
				}
			}
			if n := srv.Mails(); n != 0 {
				t.Errorf("the relay took %d MAIL FROM, want none", n)
			}
			if got := w.row(t, id); got.state != "dropped" || got.reason != c.reason || got.sent != 0 {
				t.Errorf("the mailing is %+v, want dropped for %s", got, c.reason)
			}
			if n := w.recipients(t); n != 0 {
				t.Errorf("%d recipients are kept, want none", n)
			}
			wantLogged(t, w.logs, "a newsletter was not sent", "INFO", 1, "reader@example.org")
			if want := `"post":"` + w.postPublicID(t, post) + `","reason":"` + c.reason + `"`; !strings.Contains(w.logs.String(), want) {
				t.Errorf("the record does not hold %s:\n%s", want, w.logs)
			}
		})
	}
	t.Run("deleted", func(t *testing.T) {
		w, _ := newMailingWorldAt(t)
		w.reader(t, "reader@example.org")
		post := w.post(t, "Hello", "<p>A new post.</p>")
		id := w.mailing(t, post)
		w.exec(t, `DELETE FROM posts WHERE id = ?`, post)
		if err := runMailing(t, w.mailingWorker(t, true), id); err != nil {
			t.Fatalf("the mailing job of a mailing gone: %v", err)
		}
		if n := len(w.chunks()); n != 0 {
			t.Errorf("%d chunks were queued, want none", n)
		}
		if n := w.id(t, `SELECT count(*) FROM mailings`); n != 0 {
			t.Errorf("%d mailings are kept, want none", n)
		}
	})
}

// TestEditDuringHoldSendsNewText: an edit of the public text during the
// hold is what goes out, as the snapshot is taken when the hold ends.
func TestEditDuringHoldSendsNewText(t *testing.T) {
	t.Parallel()
	w, _ := newMailingWorldAt(t)
	w.reader(t, "reader@example.org")
	post := w.post(t, "Hello", "<p>The first words.</p>")
	id := w.mailing(t, post)
	w.exec(t, `UPDATE revisions SET html = '<p>The mended words.</p>' WHERE post_id = ?`, post)
	srv, r := startTestRelay(t, relaytest.Config{}, mailRelaySeed)
	w.send(t, r, id)
	text := sentTexts(t, srv)["reader@example.org"]
	if !strings.Contains(text, "The mended words.") || strings.Contains(text, "first words") {
		t.Errorf("the newsletter says:\n%s\nwant the mended words alone", text)
	}
}

// unsubscribeLink matches the link in a List-Unsubscribe header, and
// takes its token.
var unsubscribeLink = regexp.MustCompile(`^<https://blog\.example/_/unsubscribe/([A-Za-z0-9_-]+)>$`)

// TestChunksAndMarks: 120 subscribers go in three chunks of 50, each
// gets one message, and each message carries its own unsubscribe link,
// in its header and its text, whose token checks.
func TestChunksAndMarks(t *testing.T) {
	t.Parallel()
	w, _ := newMailingWorldAt(t)
	addresses := w.readers(t, 120)
	id := w.news(t)
	srv, r := startTestRelay(t, relaytest.Config{}, mailRelaySeed)
	w.send(t, r, id)
	want := []app.ChunkArgs{{Mailing: id, Chunk: 0}, {Mailing: id, Chunk: 1}, {Mailing: id, Chunk: 2}}
	if got := w.chunks(); !slices.Equal(got, want) {
		t.Errorf("queued the chunks %+v, want 0, 1 and 2", got)
	}
	u, err := app.NewUnsubscribe(app.UnsubscribeDeps{MailOn: true, Store: w.s, Keys: w.mailKeys})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	tokens := map[string]bool{}
	for _, m := range srv.Messages() {
		seen[strings.Join(m.To, ",")]++
		msg, err := netmail.ReadMessage(strings.NewReader(string(m.Raw)))
		if err != nil {
			t.Fatal(err)
		}
		link := unsubscribeLink.FindStringSubmatch(msg.Header.Get("List-Unsubscribe"))
		if link == nil {
			t.Fatalf("the List-Unsubscribe header is %q", msg.Header.Get("List-Unsubscribe"))
		}
		if ok, err := u.Check(t.Context(), link[1]); err != nil || !ok {
			t.Errorf("the token to %v checks %t, %v; want true", m.To, ok, err)
		}
		if _, text := readable(t, m.Raw); !strings.Contains(strings.ReplaceAll(text, " \n", ""), link[1]) {
			t.Errorf("the text to %v does not carry its token", m.To)
		}
		tokens[link[1]] = true
	}
	for _, a := range addresses {
		if seen[a] != 1 {
			t.Errorf("%s got %d messages, want 1", a, seen[a])
		}
	}
	if len(seen) != 120 || len(tokens) != 120 {
		t.Errorf("%d recipients and %d tokens, want 120 of each", len(seen), len(tokens))
	}
	if got := w.row(t, id); got != (mailingRow{state: "sent", total: 120, sent: 120}) {
		t.Errorf("the mailing is %+v, want sent to 120", got)
	}
}

// TestRecipientsLeaveNoTrace: once a mailing ends, sent or partly, none
// of its recipients is kept, nor its rendered parts.
func TestRecipientsLeaveNoTrace(t *testing.T) {
	t.Parallel()
	w, _ := newMailingWorldAt(t)
	w.readers(t, 3)
	sent := w.news(t)
	srv, r := startTestRelay(t, relaytest.Config{}, mailRelaySeed)
	w.send(t, r, sent)
	if n := len(srv.Messages()); n != 3 {
		t.Fatalf("the relay took %d messages, want 3", n)
	}
	if got := w.row(t, sent); got != (mailingRow{state: "sent", total: 3, sent: 3}) {
		t.Errorf("the mailing is %+v, want sent to 3", got)
	}
	if n := w.recipients(t); n != 0 {
		t.Errorf("%d recipients are kept once the mailing ended, want none", n)
	}
	if n := w.id(t, `SELECT count(*) FROM mailings WHERE subject IS NOT NULL OR html IS NOT NULL OR text IS NOT NULL
		OR placeholder IS NOT NULL`); n != 0 {
		t.Errorf("%d mailings keep their parts once ended, want none", n)
	}
}

// TestFinalStates: a mailing ends sent when nothing was dropped, even
// with no one to send to; partly, with the reason, when some went and
// some were dropped; and dropped when none went, for no-smtputf8 when
// every drop was an address the relay could not take.
func TestFinalStates(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name      string
		addresses []string
		want      mailingRow
	}{
		{"no one", nil, mailingRow{state: "sent"}},
		{"all sent", []string{"a@example.org", "b@example.org"}, mailingRow{state: "sent", total: 2, sent: 2}},
		{
			"one unsendable",
			[]string{"a@example.org", "jöran@example.org"},
			mailingRow{state: "partly", reason: "no-smtputf8", total: 2, sent: 1, dropped: 1},
		},
		{
			"all unsendable",
			[]string{"jöran@example.org", "åsa@example.org"},
			mailingRow{state: "dropped", reason: "no-smtputf8", total: 2, dropped: 2},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, _ := newMailingWorldAt(t)
			for _, a := range c.addresses {
				w.reader(t, a)
			}
			id := w.news(t)
			_, r := startTestRelay(t, relaytest.Config{}, mailRelaySeed)
			w.send(t, r, id)
			if got := w.row(t, id); got != c.want {
				t.Errorf("the mailing is %+v, want %+v", got, c.want)
			}
			if n := w.id(t, `SELECT count(*) FROM subscribers WHERE refusal_days > 0`); n != 0 {
				t.Errorf("%d subscribers have refusal days, want none", n)
			}
		})
	}
}

// TestMembersOnlyReachesMembers: on a members-only site, a newsletter
// leaves out the subscribers by address, dropped for site-off, and goes
// to each member at their account's address; a member whose account is
// disabled or pending, or has no address, is dropped, with no refusal
// day.
func TestMembersOnlyReachesMembers(t *testing.T) {
	t.Parallel()
	w, _ := newMailingWorldAt(t)
	w.exec(t, `UPDATE site_settings SET members_only = 1`)
	w.readers(t, 2)
	w.member(t, w.user(t, "mel", account.RoleUser, account.StateActive, "mel@example.org"))
	w.member(t, w.user(t, "dis", account.RoleUser, account.StateDisabled, "dis@example.org"))
	w.member(t, w.user(t, "pen", account.RoleUser, account.StatePending, "pen@example.org"))
	w.member(t, w.user(t, "bare", account.RoleUser, account.StateActive, ""))
	id := w.news(t)
	srv, r := startTestRelay(t, relaytest.Config{}, mailRelaySeed)
	w.send(t, r, id)
	var to []string
	for _, m := range srv.Messages() {
		to = append(to, m.To...)
	}
	if !slices.Equal(to, []string{"mel@example.org"}) {
		t.Errorf("the relay took messages to %v, want mel@example.org alone", to)
	}
	if got := w.row(t, id); got != (mailingRow{state: "partly", reason: "site-off", total: 3, sent: 1, dropped: 2}) {
		t.Errorf("the mailing is %+v, want partly: 1 sent and 2 dropped for site-off, the members left out", got)
	}
	if n := w.id(t, `SELECT count(*) FROM subscribers WHERE refusal_days > 0`); n != 0 {
		t.Errorf("%d subscribers have refusal days, want none", n)
	}
	if n := w.id(t, `SELECT count(*) FROM subscribers`); n != 6 {
		t.Errorf("%d subscribers are kept, want all 6", n)
	}
}

// TestMembersOnlyAddressesAlone: a members-only blog whose subscribers
// are all by address sends nothing, and its mailing ends dropped for
// site-off, as a site switched off would.
func TestMembersOnlyAddressesAlone(t *testing.T) {
	t.Parallel()
	w, _ := newMailingWorldAt(t)
	w.exec(t, `UPDATE site_settings SET members_only = 1`)
	w.readers(t, 2)
	id := w.news(t)
	srv, r := startTestRelay(t, relaytest.Config{}, mailRelaySeed)
	w.send(t, r, id)
	if n := srv.Mails(); n != 0 {
		t.Errorf("the relay took %d MAIL FROM, want none", n)
	}
	if got := w.row(t, id); got != (mailingRow{state: "dropped", reason: "site-off", total: 2, dropped: 2}) {
		t.Errorf("the mailing is %+v, want dropped for site-off", got)
	}
}

// TestMemberAtCurrentAddress: on a public site a member and a subscriber
// by address both get the newsletter, the member at their account's
// address as it is when the mailing is sent; and the relay's refusal of
// that address counts a refusal day on the member's subscription.
func TestMemberAtCurrentAddress(t *testing.T) {
	t.Parallel()
	w, _ := newMailingWorldAt(t)
	w.reader(t, "reader@example.org")
	mel := w.user(t, "mel", account.RoleUser, account.StateActive, "mel@example.org")
	sub := w.member(t, mel)
	w.exec(t, `UPDATE account_addresses SET address = ? WHERE user_id = ?`,
		w.seal(t, "mel.new@example.org", app.AccountAddressField(), int64(mel)), mel)
	id := w.news(t)
	srv, r := startTestRelay(t, relaytest.Config{Rcpt: map[string]relaytest.Reply{
		"mel.new@example.org": {Code: 550, Enhanced: [3]int{5, 1, 1}, Text: "No such mailbox"},
	}}, mailRelaySeed)
	w.send(t, r, id)
	var to []string
	for _, m := range srv.Messages() {
		to = append(to, m.To...)
	}
	if !slices.Equal(to, []string{"reader@example.org"}) {
		t.Errorf("the relay took messages to %v, want the reader's alone", to)
	}
	if n := w.id(t, `SELECT refusal_days FROM subscribers WHERE id = ?`, sub); n != 1 {
		t.Errorf("the member's subscription has %d refusal days, want 1", n)
	}
	if got := w.row(t, id); got != (mailingRow{state: "sent", total: 2, sent: 1, refused: 1}) {
		t.Errorf("the mailing is %+v, want sent: 1 sent and 1 refused", got)
	}
}

// TestPlaceholderPerMailing: each mailing has a placeholder of its own,
// which a post's text cannot know, so the prefix written in a post stays
// as written and takes no subscriber's link.
func TestPlaceholderPerMailing(t *testing.T) {
	t.Parallel()
	w, _ := newMailingWorldAt(t)
	w.reader(t, "reader@example.org")
	first := w.mailing(t, w.post(t, "One", "<p>Write PISATI-UNSUBSCRIBE-URL here.</p>"))
	second := w.mailing(t, w.post(t, "Two", "<p>Another.</p>"))
	wk := w.mailingWorker(t, true)
	for _, id := range []int64{first, second} {
		if err := runMailing(t, wk, id); err != nil {
			t.Fatal(err)
		}
	}
	var a, b sql.NullString
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT (SELECT placeholder FROM mailings WHERE id = ?),
		(SELECT placeholder FROM mailings WHERE id = ?)`, first, second).Scan(&a, &b); err != nil {
		t.Fatal(err)
	}
	if !a.Valid || !b.Valid || a.String == b.String || !strings.HasPrefix(a.String, "PISATI-UNSUBSCRIBE-URL-") {
		t.Errorf("the placeholders are %q and %q, want two of their own", a.String, b.String)
	}
	srv, r := startTestRelay(t, relaytest.Config{}, mailRelaySeed)
	if err := runChunk(t.Context(), w.chunkWorker(t, r, nil), first, 0); err != nil {
		t.Fatal(err)
	}
	text := sentTexts(t, srv)["reader@example.org"]
	if !strings.Contains(text, "Write PISATI-UNSUBSCRIBE-URL here.") || strings.Contains(text, a.String) {
		t.Errorf("the newsletter says:\n%s\nwant the post's words as written, and no placeholder", text)
	}
}

// TestExcerptNewsletter: a blog that sends excerpts sends the post's
// start and a link to the rest.
func TestExcerptNewsletter(t *testing.T) {
	t.Parallel()
	w, _ := newMailingWorldAt(t)
	w.exec(t, `UPDATE blogs SET mail_length = 'excerpt'`)
	w.reader(t, "reader@example.org")
	long := "<p>" + strings.Repeat("word ", 160) + "</p><p>The tail.</p>"
	id := w.mailing(t, w.post(t, "Long", long))
	srv, r := startTestRelay(t, relaytest.Config{}, mailRelaySeed)
	w.send(t, r, id)
	text := sentTexts(t, srv)["reader@example.org"]
	if strings.Contains(text, "The tail.") || !strings.Contains(text, "Read the full post") {
		t.Errorf("the newsletter says:\n%s\nwant the start and a link to the rest", text)
	}
}

// TestNewMailingWorkerRefuses: NewMailingWorker refuses deps without what
// it needs, and with mail off needs no text, relay or random source.
func TestNewMailingWorkerRefuses(t *testing.T) {
	t.Parallel()
	if _, err := app.NewMailingWorker(app.MailingDeps{}); err == nil {
		t.Error("NewMailingWorker of nothing = nil error, want one")
	}
	w, _ := newMailingWorldAt(t)
	if _, err := app.NewMailingWorker(app.MailingDeps{
		Store: w.s, Mail: app.MailOptions{On: true}, Clock: w.clock,
		Log: w.log,
	}); err == nil {
		t.Error("NewMailingWorker with mail on and no text = nil error, want one")
	}
	if _, err := app.NewMailingWorker(app.MailingDeps{Store: w.s, Clock: w.clock, Log: w.log}); err != nil {
		t.Errorf("NewMailingWorker with mail off = %v, want none", err)
	}
	if _, err := app.NewChunkWorker(app.ChunkDeps{}); err == nil {
		t.Error("NewChunkWorker of nothing = nil error, want one")
	}
	if _, err := app.NewChunkWorker(app.ChunkDeps{
		Store: w.s, Mail: app.MailOptions{On: true}, Clock: w.clock,
		Log: w.log,
	}); err == nil {
		t.Error("NewChunkWorker with mail on and no relay = nil error, want one")
	}
}

// addressRelay is a relay that answers each recipient as answers says,
// accepting every other, or that cannot be opened while down is set; it
// records what it was given.
type addressRelay struct {
	mu      sync.Mutex
	answers map[string]error
	down    error
	sent    []relay.Message
	opens   int
}

// answer has f answer to from now on with err, nil to accept it.
func (f *addressRelay) answer(to string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.answers == nil {
		f.answers = map[string]error{}
	}
	f.answers[to] = err
}

// sentTo returns the kind and the recipient of each message f was given.
func (f *addressRelay) sentTo() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, m := range f.sent {
		out = append(out, m.Envelope.Kind.String()+" "+m.Envelope.To.String())
	}
	return out
}

func (f *addressRelay) Open(context.Context) (app.RelayConn, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.opens++
	if f.down != nil {
		return nil, f.down
	}
	return addressConn{f}, nil
}

// addressConn is a connection to an addressRelay.
type addressConn struct{ f *addressRelay }

func (c addressConn) Send(_ context.Context, m relay.Message) error {
	c.f.mu.Lock()
	defer c.f.mu.Unlock()
	c.f.sent = append(c.f.sent, m)
	return c.f.answers[m.Envelope.To.String()]
}

func (addressConn) Close() error { return nil }

// errRefusedForGood is the relay's permanent refusal of a recipient.
var errRefusedForGood = &relay.RefusalError{Reply: mailkit.ParseReply(550, "5.1.1 No such mailbox"), Stage: mail.StageRcpt}

// errRelayDown is a relay that cannot be reached.
var errRelayDown = &relay.FailureError{Kind: relay.ErrConnect, Cause: errors.New("connection refused")}

// TestMembersLeftOutAtSnapshot: members who are disabled, pending or have
// no confirmed address when the mailing starts are left out of it
// entirely: no recipient, and counted neither in its total nor dropped,
// so a mailing that reached everyone else ends sent.
func TestMembersLeftOutAtSnapshot(t *testing.T) {
	t.Parallel()
	w, _ := newMailingWorldAt(t)
	w.reader(t, "reader@example.org")
	w.member(t, w.user(t, "mel", account.RoleUser, account.StateActive, "mel@example.org"))
	w.member(t, w.user(t, "dis", account.RoleUser, account.StateDisabled, "dis@example.org"))
	w.member(t, w.user(t, "pen", account.RoleUser, account.StatePending, "pen@example.org"))
	w.member(t, w.user(t, "bare", account.RoleUser, account.StateActive, ""))
	id := w.news(t)
	if err := runMailing(t, w.mailingWorker(t, true), id); err != nil {
		t.Fatal(err)
	}
	if n := w.recipients(t); n != 2 {
		t.Errorf("the mailing has %d recipients, want 2: the reader and mel", n)
	}
	_, r := startTestRelay(t, relaytest.Config{}, mailRelaySeed)
	wk := w.chunkWorker(t, r, nil)
	for _, c := range w.chunks() {
		if err := runChunk(t.Context(), wk, c.Mailing, c.Chunk); err != nil {
			t.Fatalf("chunk %d: %v", c.Chunk, err)
		}
	}
	if got := w.row(t, id); got != (mailingRow{state: "sent", total: 2, sent: 2}) {
		t.Errorf("the mailing is %+v, want sent to 2, the members left out uncounted", got)
	}
}

// TestMailingCutoffFromDue: a newsletter stored with no cut-off of its
// own, 0 or its due time, is cut off a day after it was due all the same:
// the sweep leaves it until then, and its job sends it.
func TestMailingCutoffFromDue(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		cutoff func(due time.Time) int64
	}{
		{"zero", func(time.Time) int64 { return 0 }},
		{"due", func(due time.Time) int64 { return due.UnixMilli() }},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, clock := newMailingWorldAt(t)
			w.readers(t, 2)
			id := w.news(t)
			w.exec(t, `UPDATE mailings SET cutoff_at = ? WHERE id = ?`, c.cutoff(clock.now()), id)
			sweep(t, w, clock.now)
			if got := w.row(t, id); got.state != "waiting" {
				t.Fatalf("after the sweep the mailing is %+v, want waiting", got)
			}
			_, r := startTestRelay(t, relaytest.Config{}, mailRelaySeed)
			w.send(t, r, id)
			if got := w.row(t, id); got != (mailingRow{state: "sent", total: 2, sent: 2}) {
				t.Errorf("the mailing is %+v, want sent to 2", got)
			}
		})
	}
	t.Run("a day on", func(t *testing.T) {
		w, clock := newMailingWorldAt(t)
		w.readers(t, 2)
		id := w.news(t)
		w.exec(t, `UPDATE mailings SET cutoff_at = 0 WHERE id = ?`, id)
		clock.set(clock.now().Add(app.NewsletterLife))
		if err := runMailing(t, w.mailingWorker(t, true), id); err != nil {
			t.Fatal(err)
		}
		if got := w.row(t, id); got != (mailingRow{state: "dropped", reason: "relay-failing"}) {
			t.Errorf("the mailing is %+v, want dropped for relay-failing", got)
		}
	})
}

// failingText builds every message as mailview does, but no newsletter.
type failingText struct{ mailview.Texts }

func (failingText) Newsletter(mail.Format, app.NewsletterMail) (app.Snapshot, error) {
	return app.Snapshot{}, errors.New("a newsletter cannot be built")
}

// TestSnapshotBugAtCutoff: a newsletter whose snapshot cannot be built
// fails its job every try, logged at error level with the mailing and
// the cause, and stays waiting; at its cut-off it ends dropped for
// relay-failing, the nearest reason there is.
func TestSnapshotBugAtCutoff(t *testing.T) {
	t.Parallel()
	for _, by := range []string{"job", "sweep"} {
		t.Run(by, func(t *testing.T) {
			w, clock := newMailingWorldAt(t)
			w.readers(t, 2)
			id := w.news(t)
			opts := w.mailOptions(t, "relay.example", 465)
			wk, err := app.NewMailingWorker(app.MailingDeps{
				Store: w.s, Text: failingText{}, Mail: opts, Mode: site.ModeMulti, Jobs: w.jobs, Clock: w.clock,
				Rand: rand.Reader, Log: w.log,
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := runMailing(t, wk, id); err == nil {
				t.Fatal("the mailing job succeeded, want an error")
			}
			if got := w.row(t, id); got.state != "waiting" {
				t.Fatalf("the mailing is %+v, want waiting", got)
			}
			var public string
			if err := w.s.DB().QueryRowContext(t.Context(), `SELECT public_id FROM mailings WHERE id = ?`, id).
				Scan(&public); err != nil {
				t.Fatal(err)
			}
			wantLogged(t, w.logs, "a newsletter was not sent", "ERROR", 1, "")
			if got := w.logs.String(); !strings.Contains(got, `"mailing":"`+public+`"`) ||
				!strings.Contains(got, "a newsletter cannot be built") || !strings.Contains(got, `"reason":"relay-failing"`) {
				t.Errorf("the log does not name the mailing, the cause and the reason:\n%s", got)
			}
			clock.set(clock.now().Add(app.NewsletterLife + time.Hour))
			if by == "job" {
				if err := runMailing(t, wk, id); err != nil {
					t.Fatal(err)
				}
			} else {
				sweep(t, w, clock.now)
			}
			if got := w.row(t, id); got != (mailingRow{state: "dropped", reason: "relay-failing"}) {
				t.Errorf("the mailing is %+v, want dropped for relay-failing", got)
			}
		})
	}
}

// sweep runs every mail sweep of w once, as of clock.
func sweep(t *testing.T, w *mailingWorld, clock func() time.Time) {
	t.Helper()
	sweeps, err := app.NewMailSweeps(app.MailSweepsDeps{On: true, Store: w.s, Jobs: w.jobs, Clock: clock, Log: w.log})
	if err != nil {
		t.Fatal(err)
	}
	if err := app.SweepNow(t.Context(), slog.New(slog.DiscardHandler), sweeps.Sweeps()...); err != nil {
		t.Fatal(err)
	}
}

// TestSnapshotForLaysOutEachRecipient: the text of a Snapshot's copy for
// one recipient is the snapshot's text with the placeholder replaced by
// the recipient's link, then laid out as format=flowed, line for line as
// mailkit.EncodeFlowed lays out the whole, however long the link makes
// the line it is on; a prepared snapshot gives every recipient the same.
func TestSnapshotForLaysOutEachRecipient(t *testing.T) {
	t.Parallel()
	const ph = "PISATI-UNSUBSCRIBE-URL-00112233445566778899aabbccddeeff"
	long := "https://blog.example/_/unsubscribe/" + strings.Repeat("A", 60)
	cases := []struct{ name, text, placeholder string }{
		{"no placeholder", strings.Repeat("words ", 40) + "\n\nend", ""},
		{"footer line", strings.Repeat("words ", 40) + "\n\n> quoted " + strings.Repeat("deep ", 20) +
			"\n\n—\nYou're getting this.\nUnsubscribe: " + ph + "\n1 Street", ph},
		{"twice on a line", "a " + ph + " b " + ph + " c", ph},
		{"first and last line", ph + "\nmiddle " + strings.Repeat("x ", 50) + "\n" + ph, ph},
		{"quoted", "> see " + ph, ph},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := app.Snapshot{Subject: "S", HTML: "<p>" + c.placeholder + "</p>", Text: c.text, Placeholder: c.placeholder}
			p := s.Prepare()
			for _, link := range []string{long, "https://b.example/u/x", long + "&b"} {
				text := c.text
				if c.placeholder != "" {
					text = strings.ReplaceAll(text, c.placeholder, link)
				}
				want := mailkit.EncodeFlowed(text, mailkit.FlowedWidth)
				for _, got := range []app.MailParts{s.For(link), p.For(link)} {
					if got.Flowed != want {
						t.Errorf("the text for %q is\n%q\nwant\n%q", link, got.Flowed, want)
					}
					if got.Subject != "S" {
						t.Errorf("the subject is %q, want S", got.Subject)
					}
					if c.placeholder != "" && got.HTML != "<p>"+html.EscapeString(link)+"</p>" {
						t.Errorf("the HTML is %q, want the link escaped in it", got.HTML)
					}
				}
			}
		})
	}
}

// BenchmarkSnapshotFor makes 50 recipients' copies, a chunk's worth, of
// a snapshot whose post is one line of 256 KiB.
func BenchmarkSnapshotFor(b *testing.B) {
	const ph = "PISATI-UNSUBSCRIBE-URL-00112233445566778899aabbccddeeff"
	s := app.Snapshot{Text: strings.Repeat("words ", 256<<10/6) + "\n\nUnsubscribe: " + ph, Placeholder: ph}
	for b.Loop() {
		p := s.Prepare()
		for range app.NewsletterChunk {
			p.For("https://blog.example/_/unsubscribe/token")
		}
	}
}
