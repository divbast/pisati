// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	netmail "net/mail"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/riverqueue/river"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/mailkit"
	"github.com/pisati-platform/pisati/internal/mailview"
	"github.com/pisati-platform/pisati/internal/relay"
	"github.com/pisati-platform/pisati/internal/relay/relaytest"
	"github.com/pisati-platform/pisati/internal/store"
)

// updateMail rewrites the dispatcher's golden files from what it sends
// now: go test ./internal/app -run '^TestDispatchGolden$' -args -update-mail.
var updateMail = flag.Bool("update-mail", false, "rewrite the dispatcher's golden files from what it sends now")

// The relay's account in these tests, and its password, which has a
// letter outside English so that a leak of it is easy to find.
const (
	mailRelayUser = "pisati"
	mailRelaySeed = "relay-passwörd-of-the-dispatcher"
)

// mailNow is when every test of the dispatcher outside a bubble starts.
var mailNow = time.Date(2026, 12, 10, 9, 30, 0, 0, time.UTC)

// mailWorld is a site with mail on, its outbox, and what sends it.
type mailWorld struct {
	s     *store.Store
	keys  *crypto.Keyring
	clock func() time.Time
	logs  *logBuffer
	log   *slog.Logger
	jobs  *queuedJobs
	queue app.MailQueue
}

// newMailWorld returns a mailWorld on s, whose fields keys open, reading
// the time with clock.
func newMailWorld(t testing.TB, s *store.Store, keys *crypto.Keyring, clock func() time.Time) *mailWorld {
	t.Helper()
	logs := &logBuffer{}
	log := slog.New(slog.NewJSONHandler(logs, nil))
	w := &mailWorld{s: s, keys: keys, clock: clock, logs: logs, log: log, jobs: &queuedJobs{}}
	q, err := app.NewMailQueue(app.MailQueueDeps{On: true, Store: s, Jobs: w.jobs, Clock: clock, Log: log})
	if err != nil {
		t.Fatalf("NewMailQueue: %v", err)
	}
	w.queue = q
	return w
}

// newMailWorldAt returns a mailWorld on a new store, at mailNow, and the
// clock to move it with.
func newMailWorldAt(t *testing.T) (*mailWorld, *fakeClock) {
	t.Helper()
	s, _ := newStore(t)
	keys, _ := newKeyring(t, s)
	clock := newFakeClock(mailNow)
	return newMailWorld(t, s, keys, clock.now), clock
}

// seal returns plain sealed for the row id of f.
func (w *mailWorld) seal(t *testing.T, plain string, f crypto.Field, id int64) []byte {
	t.Helper()
	b, err := w.keys.Seal([]byte(plain), f.Assoc(id))
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	return b
}

// lookup returns 32 random bytes, a lookup no other row has.
func lookup(t *testing.T) []byte {
	t.Helper()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

// exec runs query on w's store, failing the test on an error.
func (w *mailWorld) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := w.s.DB().ExecContext(t.Context(), query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

// id runs query, which returns one ID, on w's store.
func (w *mailWorld) id(t *testing.T, query string, args ...any) int64 {
	t.Helper()
	var id int64
	if err := w.s.DB().QueryRowContext(t.Context(), query, args...).Scan(&id); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return id
}

// user stores an account named name, of role and state, with address as
// its confirmed address, none when "".
func (w *mailWorld) user(t *testing.T, name string, role account.Role, st account.State, address string) auth.UserID {
	t.Helper()
	handle := sha256.Sum256([]byte(name))
	id := w.id(t, `INSERT INTO users (public_id, username, role, state, origin, webauthn_handle, created_at)
		VALUES (?, ?, ?, ?, 'cli', ?, 1) RETURNING id`, newPublicID(t).String(), name, role.String(), st.String(), handle[:])
	if address != "" {
		w.exec(t, `INSERT INTO account_addresses (user_id, address, lookup, confirmed_at) VALUES (?, ?, ?, 1)`, id,
			w.seal(t, address, app.AccountAddressField(), id), lookup(t))
	}
	return auth.UserID(id)
}

// notice raises a notice of kind for user, naming Firefox on Linux.
func (w *mailWorld) notice(t *testing.T, user auth.UserID, kind string) int64 {
	t.Helper()
	return w.id(t, `INSERT INTO notices (public_id, user_id, kind, agent_browser, agent_system, created_at, expires_at)
		VALUES (?, ?, ?, 'firefox', 'linux', ?, ?) RETURNING id`, newPublicID(t).String(), user, kind,
		w.clock().Add(-time.Minute).UnixMilli(), w.clock().Add(14*24*time.Hour).UnixMilli())
}

// change stores a change of kind of user's address, from old to to, each
// none when "", made a minute ago.
func (w *mailWorld) change(t *testing.T, user auth.UserID, kind, to, old string) int64 {
	t.Helper()
	made := w.clock().Add(-time.Minute)
	var newLookup []byte
	if to != "" {
		newLookup = lookup(t)
	}
	var confirmed sql.NullInt64
	if kind == "remove" {
		confirmed = sql.NullInt64{Int64: made.UnixMilli(), Valid: true}
	}
	id := w.id(t, `INSERT INTO address_changes (public_id, user_id, kind, new_address, new_lookup, old_address,
		created_at, confirm_by, report_by, confirmed_at)
		VALUES (?, ?, ?, CASE WHEN ? THEN x'' END, ?, CASE WHEN ? THEN x'' END, ?, ?, ?, ?) RETURNING id`,
		newPublicID(t).String(), user, kind, to != "", newLookup, old != "", made.UnixMilli(),
		made.Add(app.AddressLinkLife).UnixMilli(), made.Add(app.ReportLinkLife).UnixMilli(), confirmed)
	if to != "" {
		w.exec(t, `UPDATE address_changes SET new_address = ? WHERE id = ?`, w.seal(t, to, app.NewAddressField(), id), id)
	}
	if old != "" {
		w.exec(t, `UPDATE address_changes SET old_address = ? WHERE id = ?`, w.seal(t, old, app.OldAddressField(), id), id)
	}
	return id
}

// blog stores a public blog of owner, ana-writes titled Ana Writes,
// whose newsletter is in format.
func (w *mailWorld) blog(t *testing.T, owner auth.UserID, format mail.Format) int64 {
	t.Helper()
	const name, title = "ana-writes", "Ana Writes"
	return w.id(t, `INSERT INTO blogs (public_id, user_id, name, title, description, visibility, maths, signature,
		renderer_version, renderer_fingerprint, rendered_role, render_stamp, created_at, mail_on, mail_format)
		VALUES (?, ?, ?, ?, '', 'public', 0, '', 0, '', 'user', 'old', 1, 1, ?) RETURNING id`,
		newPublicID(t).String(), owner, name, title, format.String())
}

// subscriber stores address as a subscriber of blog, waiting for its
// confirmation.
func (w *mailWorld) subscriber(t *testing.T, blog int64, address string) int64 {
	t.Helper()
	id := w.id(t, `INSERT INTO subscribers (public_id, blog_id, address, lookup, created_at, expires_at)
		VALUES (?, ?, x'', ?, ?, ?) RETURNING id`, newPublicID(t).String(), blog, lookup(t), w.clock().UnixMilli(),
		w.clock().Add(app.SubscribeLinkLife).UnixMilli())
	w.exec(t, `UPDATE subscribers SET address = ? WHERE id = ?`, w.seal(t, address, app.SubscriberAddressField(), id), id)
	return id
}

// replyTo stores address as blog's confirmed reply-to address.
func (w *mailWorld) replyTo(t *testing.T, blog int64, address string) {
	t.Helper()
	w.exec(t, `INSERT INTO blog_reply_to (blog_id, address, confirmed_at) VALUES (?, ?, 1)`, blog,
		w.seal(t, address, app.ReplyToField(), blog))
}

// pendingReplyTo stores address as blog's reply-to address, waiting for
// its confirmation.
func (w *mailWorld) pendingReplyTo(t *testing.T, blog int64, address string) {
	t.Helper()
	w.exec(t, `INSERT INTO blog_reply_to (blog_id, address, expires_at) VALUES (?, ?, ?)`, blog,
		w.seal(t, address, app.ReplyToField(), blog), w.clock().Add(app.ReplyToLinkLife).UnixMilli())
}

// put queues m through w's queue.
func (w *mailWorld) put(t *testing.T, m app.OutboxMessage) {
	t.Helper()
	if err := app.QueueMail(t.Context(), w.s, w.queue, m); err != nil {
		t.Fatalf("queue %s: %v", m.Kind, err)
	}
}

// outbox returns how many messages wait in w's outbox.
func (w *mailWorld) outbox(t *testing.T) int {
	t.Helper()
	return int(w.id(t, `SELECT count(*) FROM mail_outbox`))
}

// mailOptions are the options of w's site, whose relay is at host:port.
func (w *mailWorld) mailOptions(t *testing.T, host string, port int) app.MailOptions {
	t.Helper()
	sender, err := mailkit.ParseAddress("noreply@blog.example")
	if err != nil {
		t.Fatal(err)
	}
	return app.MailOptions{
		On: true, Sender: sender, Base: baseURL(t, httpsBase), RelayHost: host, RelayPort: port, Rate: 6000,
	}
}

// mailKeys returns the keys mail is made under in w's store.
func (w *mailWorld) mailKeys(t *testing.T) app.MailKeys {
	t.Helper()
	k, err := app.LoadMailKeys(t.Context(), w.s, w.keys, rand.Reader)
	if err != nil {
		t.Fatalf("LoadMailKeys: %v", err)
	}
	return k
}

// worker returns the dispatcher of w's outbox, through r, at host:port.
func (w *mailWorld) worker(t *testing.T, r app.Relay, host string, port int) *app.DispatchWorker {
	t.Helper()
	pacer, err := app.NewPacer(6000, w.clock)
	if err != nil {
		t.Fatal(err)
	}
	wk, err := app.NewDispatchWorker(app.DispatchDeps{
		Store: w.s, Keys: w.keys, MailKeys: w.mailKeys(t), Relay: r, Pacer: pacer, Text: mailview.Texts{},
		Mail: w.mailOptions(t, host, port), Jobs: w.jobs, Clock: w.clock, Rand: rand.Reader, Log: w.log,
	})
	if err != nil {
		t.Fatalf("NewDispatchWorker: %v", err)
	}
	return wk
}

// dispatch runs wk once, as River would.
func dispatch(t *testing.T, wk *app.DispatchWorker) error {
	t.Helper()
	return wk.Work(t.Context(), &river.Job[app.DispatchArgs]{})
}

// startTestRelay starts a relay of c, signing in the tests' account, and
// returns it with a Relay that reaches it with password.
func startTestRelay(t *testing.T, c relaytest.Config, password string) (*relaytest.Server, app.SMTPRelay) {
	t.Helper()
	ca := relaytest.NewCA(t, "127.0.0.1")
	c.Security, c.Cert, c.Username, c.Secret = relaytest.Implicit, ca.Cert, mailRelayUser, mailRelaySeed
	srv := relaytest.Start(t, c)
	sec, err := config.NewSecret([]byte(password))
	if err != nil {
		t.Fatal(err)
	}
	r, err := relay.New(relay.Options{
		Host: srv.Host, Port: srv.Port, Security: config.SecurityTLS, Username: mailRelayUser, Password: sec,
		Roots: ca.Pool, Helo: "blog.example",
	})
	if err != nil {
		t.Fatalf("relay.New: %v", err)
	}
	return srv, app.RelayOf(r)
}

// fakeRelay is a relay that answers every message with reply, or that
// cannot be opened when open is set; it records what it was given.
type fakeRelay struct {
	mu    sync.Mutex
	reply error
	open  error
	sent  []relay.Message
	opens int
}

// answer has f answer every message from now on with reply.
func (f *fakeRelay) answer(reply error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reply = reply
}

// sentTo returns the kinds of the messages f was given, each with its
// recipient.
func (f *fakeRelay) sentTo() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, m := range f.sent {
		out = append(out, m.Envelope.Kind.String()+" "+m.Envelope.To.String())
	}
	return out
}

func (f *fakeRelay) Open(context.Context) (app.RelayConn, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.opens++
	if f.open != nil {
		return nil, f.open
	}
	return fakeConn{f}, nil
}

// sentCount returns how many messages f was given.
func (f *fakeRelay) sentCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sent)
}

// fakeConn is a connection to a fakeRelay.
type fakeConn struct{ f *fakeRelay }

func (c fakeConn) Send(_ context.Context, m relay.Message) error {
	c.f.mu.Lock()
	defer c.f.mu.Unlock()
	c.f.sent = append(c.f.sent, m)
	return c.f.reply
}

func (fakeConn) Close() error { return nil }

// errTryLater is the relay's temporary refusal of a recipient.
var errTryLater = &relay.RefusalError{Reply: mailkit.ParseReply(451, "4.3.0 Try again later"), Stage: mail.StageRcpt}

// TestDispatchSendsAndDeletes: a message queued is sent, once, to its
// recipient's address, and its row is gone; with nothing left to send,
// the dispatcher queues no next run.
func TestDispatchSendsAndDeletes(t *testing.T) {
	t.Parallel()
	w, _ := newMailWorldAt(t)
	ana := w.user(t, "ana", account.RoleUser, account.StateActive, "ana@example.org")
	w.put(t, app.OutboxMessage{Kind: mail.KindMethodChanged, User: ana})
	srv, r := startTestRelay(t, relaytest.Config{}, mailRelaySeed)
	before := len(w.jobs.at)
	if err := dispatch(t, w.worker(t, r, srv.Host, srv.Port)); err != nil {
		t.Fatalf("Work: %v", err)
	}
	msgs := srv.Messages()
	if len(msgs) != 1 || len(msgs[0].To) != 1 || msgs[0].To[0] != "ana@example.org" {
		t.Fatalf("the relay got %+v, want one message to ana@example.org", msgs)
	}
	if n := w.outbox(t); n != 0 {
		t.Errorf("%d messages wait after the send, want none", n)
	}
	if n := len(w.jobs.at) - before; n != 0 {
		t.Errorf("the dispatcher queued %d next runs with nothing left, want none", n)
	}
}

// TestDispatchRetriesThenDrops: a temporary refusal moves the message's
// next try by the backoff, and queues the next run for then; past its
// cut-off the message is dropped, unsent, with one record in the log.
func TestDispatchRetriesThenDrops(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	keys, _ := newKeyring(t, s)
	synctest.Test(t, func(t *testing.T) {
		w := newMailWorld(t, s, keys, time.Now)
		ana := w.user(t, "ana", account.RoleUser, account.StateActive, "ana@example.org")
		w.put(t, app.OutboxMessage{Kind: mail.KindMethodChanged, User: ana})
		f := &fakeRelay{reply: errTryLater}
		wk := w.worker(t, f, "relay.example", 465)
		start := time.Now()
		if err := dispatch(t, wk); err != nil {
			t.Fatalf("Work: %v", err)
		}
		var tries, next int64
		if err := s.DB().QueryRowContext(t.Context(), `SELECT tries, next_at FROM mail_outbox`).Scan(&tries, &next); err != nil {
			t.Fatal(err)
		}
		wait := time.UnixMilli(next).Sub(start)
		if tries != 1 || wait < 24*time.Second || wait > 36*time.Second {
			t.Errorf("after a 451 the message has %d tries and waits %v, want 1 and 30 s ± 20%%", tries, wait)
		}
		if at := w.jobs.at; len(at) != 1 || !at[0].at.Equal(time.UnixMilli(next)) {
			t.Errorf("queued the next runs %+v, want one at the message's next try", at)
		}
		time.Sleep(app.AccountMailLife + time.Hour)
		if err := dispatch(t, wk); err != nil {
			t.Fatalf("Work: %v", err)
		}
		if n := w.outbox(t); n != 0 {
			t.Errorf("%d messages wait past their cut-off, want none", n)
		}
		if n := f.sentCount(); n != 1 {
			t.Errorf("the relay was given %d messages, want the first alone", n)
		}
		wantLogged(t, w.logs, "a message could not be sent in time and was dropped", "INFO", 1, "ana@example.org")
	})
}

// TestDispatchSnoozesOnRelayFault: a relay that cannot be reached leaves
// the message for a later try, and the run snoozes until then rather
// than fail, with one warning naming the relay.
func TestDispatchSnoozesOnRelayFault(t *testing.T) {
	t.Parallel()
	w, _ := newMailWorldAt(t)
	ana := w.user(t, "ana", account.RoleUser, account.StateActive, "ana@example.org")
	w.put(t, app.OutboxMessage{Kind: mail.KindMethodChanged, User: ana})
	f := &fakeRelay{open: &relay.FailureError{Kind: relay.ErrConnect, Cause: errors.New("connection refused")}}
	err := dispatch(t, w.worker(t, f, "relay.example", 465))
	if snooze, ok := errors.AsType[*river.JobSnoozeError](err); !ok || snooze.Duration < 24*time.Second ||
		snooze.Duration > 36*time.Second {
		t.Errorf("Work = %v, want a snooze until the message's next try", err)
	}
	if n := w.outbox(t); n != 1 {
		t.Errorf("%d messages wait, want the one", n)
	}
	wantLogged(t, w.logs, "the relay failed", "WARN", 1, "ana@example.org")
	if !strings.Contains(w.logs.String(), `"host":"relay.example","port":465`) {
		t.Errorf("the warning does not name the relay:\n%s", w.logs)
	}
}

// TestDispatchSettlesWhatWasAccepted: a message the relay accepted just as
// Pisati stops leaves the outbox, so that it does not go twice.
func TestDispatchSettlesWhatWasAccepted(t *testing.T) {
	t.Parallel()
	w, _ := newMailWorldAt(t)
	w.put(t, app.OutboxMessage{Kind: mail.KindMethodChanged, User: anaOf(t, w)})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	wk := w.worker(t, &stoppingRelay{stop: cancel}, "relay.example", 465)
	if err := wk.Work(ctx, &river.Job[app.DispatchArgs]{}); !errors.Is(err, context.Canceled) {
		t.Errorf("the stopped run = %v, want context.Canceled", err)
	}
	if n := w.outbox(t); n != 0 {
		t.Errorf("%d messages wait, want none: the relay has the one", n)
	}
}

// TestDispatchGoesOnAfterADeadConnection: as in a chunk, a connection that
// dies as the relay refuses a recipient holds up no other message.
func TestDispatchGoesOnAfterADeadConnection(t *testing.T) {
	t.Parallel()
	w, _ := newMailWorldAt(t)
	bob := w.user(t, "bob", account.RoleUser, account.StateActive, "bob@example.org")
	w.put(t, app.OutboxMessage{Kind: mail.KindMethodChanged, User: anaOf(t, w)})
	w.put(t, app.OutboxMessage{Kind: mail.KindMethodChanged, User: bob})
	r := &dyingRelay{}
	if err := dispatch(t, w.worker(t, r, "relay.example", 465)); err != nil {
		t.Errorf("Work = %v, want both messages dealt with in one run", err)
	}
	if got := r.sentTo(); !slices.Equal(got, []string{"method-changed bob@example.org"}) || r.opens != 2 {
		t.Errorf("the relay took %v over %d connections, want bob's message over the second", got, r.opens)
	}
	if strings.Contains(w.logs.String(), "the relay failed") {
		t.Errorf("the relay is logged as failing:\n%s", w.logs)
	}
}

// TestDispatchHoldsBackOnlyTheBadAddress: a message the relay drops the
// connection for waits for its own tries, and the others due with it a few
// minutes at most, well inside a reset link's life.
func TestDispatchHoldsBackOnlyTheBadAddress(t *testing.T) {
	t.Parallel()
	w, clock := newMailWorldAt(t)
	bob := w.user(t, "bob", account.RoleUser, account.StateActive, "bob@example.org")
	w.put(t, app.OutboxMessage{Kind: mail.KindMethodChanged, User: bob})
	w.exec(t, `UPDATE mail_outbox SET tries = 8`)
	w.put(t, app.OutboxMessage{Kind: mail.KindReset, User: anaOf(t, w)})
	f := &addressRelay{}
	f.answer("bob@example.org", errRelayDown)
	wk := w.worker(t, f, "relay.example", 465)
	d, ok := snoozed(dispatch(t, wk))
	if !ok || d > 5*time.Minute {
		t.Errorf("the dispatcher waits %v, %v, want 5 minutes at most", d, ok)
	}
	clock.set(clock.now().Add(5 * time.Minute))
	if err := dispatch(t, wk); err != nil {
		t.Errorf("Work after the wait = %v, want the reset sent and no fault", err)
	}
	if got := f.sentTo(); len(got) != 2 || !strings.HasPrefix(got[1], "reset ") {
		t.Errorf("the relay was given %v, want bob's message once, then the reset", got)
	}
}

// TestDispatchRechecksReceiver: an account disabled between the queueing
// and the send gets no reset link, but still gets its new-browser alert.
func TestDispatchRechecksReceiver(t *testing.T) {
	t.Parallel()
	w, _ := newMailWorldAt(t)
	ana := w.user(t, "ana", account.RoleUser, account.StateActive, "ana@example.org")
	w.put(t, app.OutboxMessage{Kind: mail.KindReset, User: ana})
	w.put(t, app.OutboxMessage{Kind: mail.KindNewBrowser, User: ana, Notice: w.notice(t, ana, "new-browser")})
	w.exec(t, `UPDATE users SET state = 'disabled' WHERE id = ?`, ana)
	f := &fakeRelay{}
	if err := dispatch(t, w.worker(t, f, "relay.example", 465)); err != nil {
		t.Fatalf("Work: %v", err)
	}
	if len(f.sent) != 1 || f.sent[0].Envelope.Kind != mail.KindNewBrowser {
		t.Errorf("sent %d messages, want the new-browser alert alone", len(f.sent))
	}
	if n := w.outbox(t); n != 0 {
		t.Errorf("%d messages wait, want none", n)
	}
	if n := w.id(t, `SELECT count(*) FROM reset_tokens`); n != 0 {
		t.Errorf("%d reset links were made for a disabled account, want none", n)
	}
}

// TestDispatchSkipsEndedChange: the old address's notice of a change a
// report ended while the notice waited is not sent, and the change gets
// no report link; another change's notice still goes.
func TestDispatchSkipsEndedChange(t *testing.T) {
	t.Parallel()
	w, _ := newMailWorldAt(t)
	ana := w.user(t, "ana", account.RoleUser, account.StateActive, "ana@example.org")
	ended := w.change(t, ana, "remove", "", "x@example.org")
	live := w.change(t, w.user(t, "bob", account.RoleUser, account.StateActive, ""), "remove", "", "y@example.org")
	w.put(t, app.OutboxMessage{Kind: mail.KindAddressRemoved, Change: ended})
	w.put(t, app.OutboxMessage{Kind: mail.KindAddressRemoved, Change: live})
	w.exec(t, `UPDATE address_changes SET ended_at = confirmed_at WHERE id = ?`, ended)
	f := &fakeRelay{}
	if err := dispatch(t, w.worker(t, f, "relay.example", 465)); err != nil {
		t.Fatalf("Work: %v", err)
	}
	if len(f.sent) != 1 || f.sent[0].Envelope.To.String() != "y@example.org" {
		t.Errorf("sent %d messages, want the live change's notice alone", len(f.sent))
	}
	if n := w.outbox(t); n != 0 {
		t.Errorf("%d messages wait, want none", n)
	}
	if n := w.id(t, `SELECT count(*) FROM address_changes WHERE id = ? AND report_token IS NOT NULL`, ended); n != 0 {
		t.Error("the ended change got a report link")
	}
}

// TestDispatchUnsendable: a message to an address whose local part is not
// ASCII, through a relay without SMTPUTF8, is dropped unsent, with the
// approved line in the log.
func TestDispatchUnsendable(t *testing.T) {
	t.Parallel()
	w, _ := newMailWorldAt(t)
	jo := w.user(t, "joran", account.RoleUser, account.StateActive, "jöran@example.org")
	w.put(t, app.OutboxMessage{Kind: mail.KindMethodChanged, User: jo})
	srv, r := startTestRelay(t, relaytest.Config{}, mailRelaySeed)
	if err := dispatch(t, w.worker(t, r, srv.Host, srv.Port)); err != nil {
		t.Fatalf("Work: %v", err)
	}
	if n := srv.Mails(); n != 0 {
		t.Errorf("the relay took %d MAIL FROM, want none", n)
	}
	if n := w.outbox(t); n != 0 {
		t.Errorf("%d messages wait, want none", n)
	}
	wantLogged(t, w.logs, "a message could not be sent: the relay does not take this address", "INFO", 1, "jöran")
	if !strings.Contains(w.logs.String(), `"kind":"method-changed","account":"`) {
		t.Errorf("the record does not name the kind and the account:\n%s", w.logs)
	}
}

// TestMailOffQueuesNothing: with mail off, queueing writes nothing and
// queues no job.
func TestMailOffQueuesNothing(t *testing.T) {
	t.Parallel()
	w, _ := newMailWorldAt(t)
	ana := w.user(t, "ana", account.RoleUser, account.StateActive, "ana@example.org")
	off, err := app.NewMailQueue(app.MailQueueDeps{On: false})
	if err != nil {
		t.Fatalf("NewMailQueue: %v", err)
	}
	for _, q := range []app.MailQueue{off, {}} {
		if err := app.QueueMail(t.Context(), w.s, q, app.OutboxMessage{Kind: mail.KindMethodChanged, User: ana}); err != nil {
			t.Fatalf("queue: %v", err)
		}
	}
	if n := w.outbox(t); n != 0 || len(w.jobs.args) != 0 {
		t.Errorf("with mail off, %d messages and %d jobs were queued, want none", n, len(w.jobs.args))
	}
}

// TestQueueChecksReceiver: a message is queued only for a recipient that
// receives its kind: none for an account with no address, a pending
// account, or a disabled account's reset link.
func TestQueueChecksReceiver(t *testing.T) {
	t.Parallel()
	w, _ := newMailWorldAt(t)
	bare := w.user(t, "bare", account.RoleUser, account.StateActive, "")
	pending := w.user(t, "pending", account.RoleUser, account.StatePending, "pending@example.org")
	disabled := w.user(t, "disabled", account.RoleUser, account.StateDisabled, "disabled@example.org")
	w.put(t, app.OutboxMessage{Kind: mail.KindMethodChanged, User: bare})
	w.put(t, app.OutboxMessage{Kind: mail.KindMethodChanged, User: pending})
	w.put(t, app.OutboxMessage{Kind: mail.KindReset, User: disabled})
	if n := w.outbox(t); n != 0 {
		t.Errorf("%d messages were queued, want none", n)
	}
	w.put(t, app.OutboxMessage{Kind: mail.KindMethodChanged, User: disabled})
	if n := w.outbox(t); n != 1 {
		t.Errorf("%d messages were queued for a disabled account's security notice, want 1", n)
	}
}

// failingInsertJobs is a Jobs whose every insert fails.
type failingInsertJobs struct{}

func (failingInsertJobs) InsertTx(context.Context, *sql.Tx, river.JobArgs) (bool, error) {
	return false, errors.New("no job today")
}

func (failingInsertJobs) InsertTxAt(context.Context, *sql.Tx, river.JobArgs, time.Time) (bool, error) {
	return false, errors.New("no job today")
}

// TestQueuedAfterCommitAndBySweep: the job that sends a message is queued
// once the message's transaction commits; without that, as from a command
// with no jobs, or when queueing it fails, which is logged once, the
// sweep queues it while a message is due.
func TestQueuedAfterCommitAndBySweep(t *testing.T) {
	t.Parallel()
	w, clock := newMailWorldAt(t)
	ana := w.user(t, "ana", account.RoleUser, account.StateActive, "ana@example.org")
	w.put(t, app.OutboxMessage{Kind: mail.KindMethodChanged, User: ana})
	if len(w.jobs.args) != 1 {
		t.Fatalf("queued %d jobs after the commit, want 1", len(w.jobs.args))
	}
	if _, ok := w.jobs.args[0].(app.DispatchArgs); !ok {
		t.Errorf("queued %T, want DispatchArgs", w.jobs.args[0])
	}
	w.exec(t, `DELETE FROM mail_outbox`)

	for _, c := range []struct {
		name string
		jobs app.Jobs
	}{{"no jobs", nil}, {"jobs that fail", failingInsertJobs{}}} {
		t.Run(c.name, func(t *testing.T) {
			logs := &logBuffer{}
			q, err := app.NewMailQueue(app.MailQueueDeps{
				On: true, Store: w.s, Jobs: c.jobs, Clock: clock.now, Log: slog.New(slog.NewJSONHandler(logs, nil)),
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := app.QueueMail(t.Context(), w.s, q, app.OutboxMessage{Kind: mail.KindMethodChanged, User: ana}); err != nil {
				t.Fatalf("queue: %v", err)
			}
			if c.jobs != nil {
				wantLogged(t, logs, "a message waits for the next sweep, as the job that sends it could not be queued",
					"WARN", 1, "ana@example.org")
			} else if logs.String() != "" {
				t.Errorf("logged %s, want nothing", logs)
			}
			swept := &queuedJobs{}
			sweeps, err := app.NewMailSweeps(app.MailSweepsDeps{On: true, Store: w.s, Jobs: swept, Clock: clock.now, Log: slog.New(slog.DiscardHandler)})
			if err != nil {
				t.Fatal(err)
			}
			if err := app.SweepNow(t.Context(), slog.New(slog.DiscardHandler), sweeps.Sweeps()...); err != nil {
				t.Fatal(err)
			}
			if len(swept.args) != 1 {
				t.Errorf("the sweep queued %d jobs, want 1", len(swept.args))
			}
			w.exec(t, `DELETE FROM mail_outbox`)
		})
	}
}

// TestMailSweeps: each sweep deletes what has run out, and a mail limit
// used within the day stays;
// with mail off, the messages past their cut-off go too, and no job is
// queued.
func TestMailSweeps(t *testing.T) {
	t.Parallel()
	w, clock := newMailWorldAt(t)
	ana := w.user(t, "ana", account.RoleUser, account.StateActive, "ana@example.org")
	bob := w.user(t, "bob", account.RoleUser, account.StateActive, "bob@example.org")
	now := clock.now()
	w.exec(t, `INSERT INTO reset_tokens (user_id, token, made_at, expires_at) VALUES (?, ?, 1, ?), (?, ?, 1, ?)`,
		ana, lookup(t), now.UnixMilli(), bob, lookup(t), now.Add(time.Minute).UnixMilli())
	blog := w.blog(t, ana, mail.FormatText)
	w.subscriber(t, blog, "sub@example.org")
	w.pendingReplyTo(t, blog, "replies@example.org")
	w.change(t, ana, "add", "new@example.org", "")
	later := now.Add(app.ReportLinkLife)
	w.exec(t, `INSERT INTO mail_windows (lookup, purpose, count, window_start, last_at) VALUES (?, 'reset', 1, 1, ?), (?, 'reset', 1, 1, ?)`,
		lookup(t), later.Add(-25*time.Hour).UnixMilli(), lookup(t), later.Add(-23*time.Hour).UnixMilli())
	w.put(t, app.OutboxMessage{Kind: mail.KindMethodChanged, User: ana})
	clock.set(later)
	jobs := &queuedJobs{}
	sweeps, err := app.NewMailSweeps(app.MailSweepsDeps{On: false, Store: w.s, Clock: clock.now, Log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	if err := app.SweepNow(t.Context(), slog.New(slog.DiscardHandler), sweeps.Sweeps()...); err != nil {
		t.Fatal(err)
	}
	for table, want := range map[string]int64{
		"reset_tokens": 0, "subscribers": 0, "blog_reply_to": 0, "address_changes": 0, "mail_windows": 1,
		"mail_outbox": 0,
	} {
		if n := w.id(t, `SELECT count(*) FROM `+table); n != want {
			t.Errorf("%s holds %d rows after the sweeps, want %d", table, n, want)
		}
	}
	if len(jobs.args) != 0 {
		t.Errorf("with mail off the sweeps queued %d jobs, want none", len(jobs.args))
	}
	if _, err := app.NewMailSweeps(app.MailSweepsDeps{On: true, Store: w.s, Clock: clock.now, Log: slog.New(slog.DiscardHandler)}); err == nil {
		t.Error("NewMailSweeps with mail on and no Jobs = nil error, want one")
	}
}

// TestMailSweepsKeepWhatLives: a sweep keeps what has not run out.
func TestMailSweepsKeepWhatLives(t *testing.T) {
	t.Parallel()
	w, clock := newMailWorldAt(t)
	ana := w.user(t, "ana", account.RoleUser, account.StateActive, "ana@example.org")
	now := clock.now()
	w.exec(t, `INSERT INTO reset_tokens (user_id, token, made_at, expires_at) VALUES (?, ?, 1, ?)`, ana, lookup(t),
		now.Add(time.Minute).UnixMilli())
	blog := w.blog(t, ana, mail.FormatText)
	w.subscriber(t, blog, "sub@example.org")
	w.pendingReplyTo(t, blog, "replies@example.org")
	w.change(t, ana, "add", "new@example.org", "")
	w.exec(t, `INSERT INTO mail_windows (lookup, purpose, count, window_start, last_at) VALUES (?, 'reset', 1, 1, ?)`,
		lookup(t), now.Add(-23*time.Hour).UnixMilli())
	w.put(t, app.OutboxMessage{Kind: mail.KindMethodChanged, User: ana})
	sweeps, err := app.NewMailSweeps(app.MailSweepsDeps{On: false, Store: w.s, Clock: clock.now, Log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	if err := app.SweepNow(t.Context(), slog.New(slog.DiscardHandler), sweeps.Sweeps()...); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"reset_tokens", "subscribers", "blog_reply_to", "address_changes", "mail_windows", "mail_outbox"} {
		if n := w.id(t, `SELECT count(*) FROM `+table); n != 1 {
			t.Errorf("%s holds %d rows after the sweeps, want 1", table, n)
		}
	}
}

// kindCase is a message of one kind, queued in a mailWorld, and where
// its link's token is stored, "" for a kind with no link.
type kindCase struct {
	kind mail.Kind
	// setUp stores what the message is about, and returns the message.
	setUp func(t *testing.T, w *mailWorld) app.OutboxMessage
	// token reads the hash of the stored token.
	token string
}

// everyKind is every kind the dispatcher sends, each set up for ana,
// whose address is ana@example.org.
var everyKind = []kindCase{
	{kind: mail.KindMethodChanged, setUp: func(t *testing.T, w *mailWorld) app.OutboxMessage {
		return app.OutboxMessage{Kind: mail.KindMethodChanged, User: anaOf(t, w)}
	}},
	{kind: mail.KindRecoveryUsed, setUp: func(t *testing.T, w *mailWorld) app.OutboxMessage {
		ana := anaOf(t, w)
		w.exec(t, `INSERT INTO recovery_codes (user_id, code_hash) VALUES (?, ?), (?, ?)`, ana, lookup(t), ana, lookup(t))
		return app.OutboxMessage{Kind: mail.KindRecoveryUsed, User: ana}
	}},
	{kind: mail.KindSecondStepFailed, setUp: func(t *testing.T, w *mailWorld) app.OutboxMessage {
		ana := anaOf(t, w)
		return app.OutboxMessage{Kind: mail.KindSecondStepFailed, User: ana, Notice: w.notice(t, ana, "second-step-failed")}
	}},
	{kind: mail.KindNewBrowser, setUp: func(t *testing.T, w *mailWorld) app.OutboxMessage {
		ana := anaOf(t, w)
		return app.OutboxMessage{Kind: mail.KindNewBrowser, User: ana, Notice: w.notice(t, ana, "new-browser")}
	}},
	{kind: mail.KindAdminReset, setUp: func(t *testing.T, w *mailWorld) app.OutboxMessage {
		return app.OutboxMessage{Kind: mail.KindAdminReset, User: anaOf(t, w), Detail: app.ResetPassword.String()}
	}},
	{kind: mail.KindReset, token: `SELECT token FROM reset_tokens`, setUp: func(t *testing.T, w *mailWorld) app.OutboxMessage {
		return app.OutboxMessage{Kind: mail.KindReset, User: anaOf(t, w)}
	}},
	{kind: mail.KindAddressConfirm, token: `SELECT confirm_token FROM address_changes`, setUp: func(t *testing.T, w *mailWorld) app.OutboxMessage {
		return app.OutboxMessage{Kind: mail.KindAddressConfirm, Change: w.change(t, anaOf(t, w), "add", "ana.new@example.org", "")}
	}},
	{kind: mail.KindAddressChanging, token: `SELECT report_token FROM address_changes`, setUp: func(t *testing.T, w *mailWorld) app.OutboxMessage {
		return app.OutboxMessage{
			Kind: mail.KindAddressChanging, Change: w.change(t, anaOf(t, w), "change", "ana.new@example.org", "ana@example.org"),
		}
	}},
	{kind: mail.KindAddressRemoved, token: `SELECT report_token FROM address_changes`, setUp: func(t *testing.T, w *mailWorld) app.OutboxMessage {
		return app.OutboxMessage{Kind: mail.KindAddressRemoved, Change: w.change(t, anaOf(t, w), "remove", "", "ana@example.org")}
	}},
	{kind: mail.KindAddressTaken, setUp: func(t *testing.T, w *mailWorld) app.OutboxMessage {
		return app.OutboxMessage{Kind: mail.KindAddressTaken, User: anaOf(t, w)}
	}},
	{kind: mail.KindAddressReported, setUp: func(t *testing.T, w *mailWorld) app.OutboxMessage {
		bob := w.user(t, "bob", account.RoleUser, account.StateActive, "")
		ch := w.change(t, bob, "change", "bob.new@example.org", "bob@example.org")
		w.exec(t, `UPDATE users SET role = 'admin' WHERE username = 'ana'`)
		return app.OutboxMessage{Kind: mail.KindAddressReported, User: anaOf(t, w), Change: ch}
	}},
	{kind: mail.KindBlogStanding, setUp: func(t *testing.T, w *mailWorld) app.OutboxMessage {
		ana := anaOf(t, w)
		blog := w.blog(t, ana, mail.FormatText)
		w.exec(t, `UPDATE blogs SET standing = 'hidden', standing_reason = 'Spam links', standing_at = ? WHERE id = ?`,
			w.clock().UnixMilli(), blog)
		return app.OutboxMessage{Kind: mail.KindBlogStanding, User: ana, Blog: blog, Detail: "hidden"}
	}},
	{kind: mail.KindAdminDigest, setUp: func(t *testing.T, w *mailWorld) app.OutboxMessage {
		return app.OutboxMessage{Kind: mail.KindAdminDigest, User: anaOf(t, w), Detail: "2,1"}
	}},
	{kind: mail.KindTokenMade, setUp: func(t *testing.T, w *mailWorld) app.OutboxMessage {
		ana := anaOf(t, w)
		blog := w.blog(t, ana, mail.FormatText)
		public := newPublicID(t).String()
		token := w.id(t, `INSERT INTO api_tokens (public_id, user_id, name, digest, may_read, may_create, may_update,
			may_delete, all_blogs, created_at, expires_at) VALUES (?, ?, 'laptop script', randomblob(32), 1, 0, 1, 0, 0, ?, ?)
			RETURNING id`, public, ana, w.clock().UnixMilli(), w.clock().Add(90*24*time.Hour).UnixMilli())
		w.exec(t, `INSERT INTO api_token_blogs (token_id, blog_id) VALUES (?, ?)`, token, blog)
		return app.OutboxMessage{Kind: mail.KindTokenMade, User: ana, Detail: public}
	}},
	{kind: mail.KindSubscribeConfirm, token: `SELECT confirm_token FROM subscribers`, setUp: func(t *testing.T, w *mailWorld) app.OutboxMessage {
		blog := w.blog(t, anaOf(t, w), mail.FormatHTML)
		w.replyTo(t, blog, "ana.replies@example.org")
		return app.OutboxMessage{Kind: mail.KindSubscribeConfirm, Subscriber: w.subscriber(t, blog, "ana@example.org")}
	}},
	{kind: mail.KindTest, setUp: func(t *testing.T, w *mailWorld) app.OutboxMessage {
		ana := anaOf(t, w)
		blog := w.blog(t, ana, mail.FormatHTML)
		w.replyTo(t, blog, "ana.replies@example.org")
		return app.OutboxMessage{Kind: mail.KindTest, User: ana, Post: w.publicPost(t, blog, "Hello", "<p>A new post.</p>")}
	}},
	{kind: mail.KindReplyToConfirm, token: `SELECT token FROM blog_reply_to`, setUp: func(t *testing.T, w *mailWorld) app.OutboxMessage {
		blog := w.blog(t, anaOf(t, w), mail.FormatText)
		w.pendingReplyTo(t, blog, "ana@example.org")
		addr, err := mailkit.ParseAddress("ana@example.org")
		if err != nil {
			t.Fatal(err)
		}
		return app.OutboxMessage{
			Kind: mail.KindReplyToConfirm, Blog: blog, Detail: hex.EncodeToString(w.mailKeys(t).AddressLookup(addr)),
		}
	}},
}

// textUnsubscribeLink matches the unsubscribe link of a newsletter, in a
// message's text.
var textUnsubscribeLink = regexp.MustCompile(`(/_/unsubscribe/)[A-Za-z0-9_-]{64}`)

// listID matches the blog's public ID in a List-Id header, which each run
// draws anew.
var listID = regexp.MustCompile(`(?m)^(List-Id: .*<)[a-z2-7]{26}(\.list)`)

// anaOf returns ana's account in w, storing it on first use.
func anaOf(t *testing.T, w *mailWorld) auth.UserID {
	t.Helper()
	var id int64
	err := w.s.DB().QueryRowContext(t.Context(), `SELECT id FROM users WHERE username = 'ana'`).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return w.user(t, "ana", account.RoleUser, account.StateActive, "ana@example.org")
	}
	if err != nil {
		t.Fatal(err)
	}
	return auth.UserID(id)
}

// tokenLink matches a link with its token, in a message's text.
var tokenLink = regexp.MustCompile(`(/login/reset/|/_/email/|/_/email-report/|/_/subscription/|/_/reply-to/)([A-Za-z0-9_-]{43})`)

// TestDispatchGolden: the dispatcher sends each kind's message as its
// golden file holds it, headers and text, its token aside; and stores the
// hash of the token its link carries.
func TestDispatchGolden(t *testing.T) {
	t.Parallel()
	for _, c := range everyKind {
		t.Run(c.kind.String(), func(t *testing.T) {
			w, _ := newMailWorldAt(t)
			w.put(t, c.setUp(t, w))
			srv, r := startTestRelay(t, relaytest.Config{}, mailRelaySeed)
			if err := dispatch(t, w.worker(t, r, srv.Host, srv.Port)); err != nil {
				t.Fatalf("Work: %v", err)
			}
			msgs := srv.Messages()
			if len(msgs) != 1 {
				t.Fatalf("the relay got %d messages, want 1", len(msgs))
			}
			got, text := readable(t, msgs[0].Raw)
			mailGolden(t, c.kind.String()+".txt",
				tokenLink.ReplaceAllString(listID.ReplaceAllString(textUnsubscribeLink.ReplaceAllString(got, "${1}TOKEN"),
					"${1}BLOG${2}"), "${1}TOKEN"))
			m := tokenLink.FindStringSubmatch(text)
			if c.token == "" {
				if m != nil {
					t.Errorf("the message carries a link with a token, %s, want none", m[1])
				}
				return
			}
			if m == nil {
				t.Fatalf("the message carries no link with a token:\n%s", text)
			}
			tok, ok := auth.ParseToken(m[2])
			if !ok {
				t.Fatalf("the link's token %q is not one", m[2])
			}
			var stored []byte
			if err := w.s.DB().QueryRowContext(t.Context(), c.token).Scan(&stored); err != nil {
				t.Fatal(err)
			}
			if digest := tok.Digest(); !bytes.Equal(stored, digest[:]) {
				t.Error("the stored token is not the hash of the link's")
			}
		})
	}
}

// readable returns raw, a message as the relay took it, as its golden
// file holds it: the header fields a reader sees, the text part decoded,
// and whether it has an HTML part; and the text part alone.
func readable(t *testing.T, raw []byte) (string, string) {
	t.Helper()
	m, err := netmail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("ReadMessage: %v", err)
	}
	var b strings.Builder
	dec := new(mime.WordDecoder)
	for _, name := range []string{"From", "To", "Reply-To", "Subject", "Auto-Submitted", "List-Id", "MIME-Version"} {
		v := m.Header.Get(name)
		if v == "" {
			continue
		}
		if d, err := dec.DecodeHeader(v); err == nil {
			v = d
		}
		fmt.Fprintf(&b, "%s: %s\n", name, v)
	}
	media, params, err := mime.ParseMediaType(m.Header.Get("Content-Type"))
	if err != nil {
		t.Fatalf("Content-Type: %v", err)
	}
	var text, html string
	if media == "multipart/alternative" {
		text, html = alternativeParts(t, m.Body, params["boundary"])
	} else {
		text = decodedPart(t, m.Header.Get("Content-Transfer-Encoding"), m.Body)
	}
	fmt.Fprintf(&b, "HTML part: %t\n\n%s", html != "", text)
	return b.String(), text
}

// alternativeParts returns the plain text and the HTML parts of r, a
// multipart/alternative body with boundary, decoded.
func alternativeParts(t *testing.T, r io.Reader, boundary string) (text, html string) {
	t.Helper()
	mr := multipart.NewReader(r, boundary)
	for {
		p, err := mr.NextRawPart()
		if errors.Is(err, io.EOF) {
			return text, html
		}
		if err != nil {
			t.Fatal(err)
		}
		body := decodedPart(t, p.Header.Get("Content-Transfer-Encoding"), p)
		if strings.HasPrefix(p.Header.Get("Content-Type"), "text/html") {
			html = body
		} else {
			text = body
		}
	}
}

// decodedPart returns r, a part in encoding, decoded.
func decodedPart(t *testing.T, encoding string, r io.Reader) string {
	t.Helper()
	if strings.EqualFold(encoding, "quoted-printable") {
		r = quotedprintable.NewReader(r)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(b), "\r\n", "\n")
}

// mailGolden compares got with testdata/dispatch/name, or rewrites the
// file under -update-mail.
func mailGolden(t *testing.T, name, got string) {
	t.Helper()
	dir, err := os.OpenRoot(filepath.Join("testdata", "dispatch"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := dir.Close(); err != nil {
			t.Error(err)
		}
	}()
	if *updateMail {
		if err := dir.WriteFile(name, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := dir.ReadFile(name)
	if err != nil {
		t.Fatalf("%v (run with -update-mail to write it)", err)
	}
	if got != string(want) {
		t.Errorf("%s differs from its golden file:\ngot:\n%s\nwant:\n%s", name, got, want)
	}
}

// TestNoSecretInLogs: across every kind refused, sent through a relay
// that refuses the password, dropped past its cut-off and sent, no record
// of the log holds an address, a token, a link with a token, or the
// relay's password.
func TestNoSecretInLogs(t *testing.T) {
	t.Parallel()
	for _, c := range everyKind {
		t.Run(c.kind.String(), func(t *testing.T) {
			w, clock := newMailWorldAt(t)
			m := c.setUp(t, w)
			addresses := []string{
				"ana@example.org", "ana.new@example.org", "bob@example.org", "bob.new@example.org",
				"ana.replies@example.org",
			}
			refusing := map[string]relaytest.Reply{}
			for _, a := range addresses {
				refusing[a] = relaytest.Reply{Code: 550, Enhanced: [3]int{5, 1, 1}, Text: "No such user " + a}
			}
			srv, r := startTestRelay(t, relaytest.Config{Rcpt: refusing}, mailRelaySeed)
			w.put(t, m)
			if err := dispatch(t, w.worker(t, r, srv.Host, srv.Port)); err != nil {
				t.Fatalf("Work: %v", err)
			}
			wrong, wr := startTestRelay(t, relaytest.Config{}, "not the password")
			w.put(t, m)
			if err := dispatch(t, w.worker(t, wr, wrong.Host, wrong.Port)); !errors.As(err, new(*river.JobSnoozeError)) {
				t.Fatalf("Work = %v, want a snooze", err)
			}
			clock.set(clock.now().Add(8 * 24 * time.Hour))
			if err := dispatch(t, w.worker(t, wr, wrong.Host, wrong.Port)); err != nil {
				t.Fatalf("Work: %v", err)
			}
			good, gr := startTestRelay(t, relaytest.Config{}, mailRelaySeed)
			w.put(t, m)
			if err := dispatch(t, w.worker(t, gr, good.Host, good.Port)); err != nil {
				t.Fatalf("Work: %v", err)
			}
			msgs := good.Messages()
			if len(msgs) != 1 {
				t.Fatalf("the relay got %d messages, want 1", len(msgs))
			}
			logged := w.logs.String()
			if n := strings.Count(logged, "\n"); n < 3 {
				t.Errorf("logged %d records, want one for each failure:\n%s", n, logged)
			}
			_, text := readable(t, msgs[0].Raw)
			secrets := append([]string{"@", mailRelaySeed, "/_/", "/login/reset"}, addresses...)
			if link := tokenLink.FindStringSubmatch(text); link != nil {
				secrets = append(secrets, link[2])
			}
			for _, s := range secrets {
				if strings.Contains(logged, s) {
					t.Errorf("the log holds %q:\n%s", s, logged)
				}
			}
		})
	}
}

// TestNewDispatchWorkerRefuses: each missing dependency is named.
func TestNewDispatchWorkerRefuses(t *testing.T) {
	t.Parallel()
	_, err := app.NewDispatchWorker(app.DispatchDeps{})
	if err == nil {
		t.Fatal("NewDispatchWorker of nothing = nil error, want one")
	}
	for _, want := range []string{
		"store", "keyring", "mail keys", "relay", "pacer", "mail text", "sender", "base URL", "Jobs", "clock",
		"random source", "logger",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("NewDispatchWorker of nothing: %v; want it to name %s", err, want)
		}
	}
}

// TestDispatchNamesRelayStage: a relay that refuses the password is
// logged at the auth stage, with no password and no address.
func TestDispatchNamesRelayStage(t *testing.T) {
	t.Parallel()
	w, _ := newMailWorldAt(t)
	ana := w.user(t, "ana", account.RoleUser, account.StateActive, "ana@example.org")
	w.put(t, app.OutboxMessage{Kind: mail.KindMethodChanged, User: ana})
	srv, r := startTestRelay(t, relaytest.Config{}, "not the password")
	if err := dispatch(t, w.worker(t, r, srv.Host, srv.Port)); !errors.As(err, new(*river.JobSnoozeError)) {
		t.Fatalf("Work = %v, want a snooze", err)
	}
	wantLogged(t, w.logs, "the relay failed", "WARN", 1, "ana@example.org")
	if !strings.Contains(w.logs.String(), `"stage":"auth"`) {
		t.Errorf("the warning does not name the auth stage:\n%s", w.logs)
	}
}

// TestStandingMessageOfAnotherStanding: a message of a blog's standing
// that the blog no longer has, as a later change gave it another, is
// deleted unsent, so that its writer is told only what holds.
func TestStandingMessageOfAnotherStanding(t *testing.T) {
	t.Parallel()
	w, _ := newMailWorldAt(t)
	m := everyKind[slices.IndexFunc(everyKind, func(c kindCase) bool { return c.kind == mail.KindBlogStanding })].setUp(t, w)
	m.Detail = "suspended"
	w.put(t, m)
	srv, r := startTestRelay(t, relaytest.Config{}, mailRelaySeed)
	if err := dispatch(t, w.worker(t, r, srv.Host, srv.Port)); err != nil {
		t.Fatalf("Work: %v", err)
	}
	if n := len(srv.Messages()); n != 0 {
		t.Errorf("the relay got %d messages, want none", n)
	}
	if n := w.id(t, `SELECT count(*) FROM mail_outbox`); n != 0 {
		t.Errorf("the outbox holds %d messages, want none", n)
	}
}

// TestDispatchDropsSuspendedBlogs: a blog suspended while a message sent
// in its name waits, a subscription's or a reply-to address's
// confirmation or a test of a newsletter, has it deleted unsent, as a
// blog that does not exist sends none.
func TestDispatchDropsSuspendedBlogs(t *testing.T) {
	t.Parallel()
	for _, kind := range []mail.Kind{mail.KindSubscribeConfirm, mail.KindReplyToConfirm, mail.KindTest} {
		t.Run(kind.String(), func(t *testing.T) {
			t.Parallel()
			w, _ := newMailWorldAt(t)
			w.put(t, everyKind[slices.IndexFunc(everyKind, func(c kindCase) bool { return c.kind == kind })].setUp(t, w))
			w.exec(t, `UPDATE blogs SET standing = 'suspended'`)
			f := &fakeRelay{}
			if err := dispatch(t, w.worker(t, f, "relay.example", 465)); err != nil {
				t.Fatalf("Work: %v", err)
			}
			if len(f.sent) != 0 {
				t.Errorf("sent %d messages, want none", len(f.sent))
			}
			if n := w.outbox(t); n != 0 {
				t.Errorf("%d messages wait, want none", n)
			}
		})
	}
}

// TestDispatchDropsClosedSubscriptions: the confirmation of a subscription
// that waits while its blog stops offering subscriptions by address is
// deleted unsent.
func TestDispatchDropsClosedSubscriptions(t *testing.T) {
	t.Parallel()
	for _, closed := range []string{
		`UPDATE blogs SET mail_on = 0`,
		`UPDATE blogs SET visibility = 'private'`,
		`UPDATE site_settings SET subscriptions = 0`,
		`UPDATE site_settings SET members_only = 1`,
	} {
		t.Run(closed, func(t *testing.T) {
			t.Parallel()
			w, _ := newMailWorldAt(t)
			w.put(t, everyKind[slices.IndexFunc(everyKind, func(c kindCase) bool {
				return c.kind == mail.KindSubscribeConfirm
			})].setUp(t, w))
			if n := w.outbox(t); n != 1 {
				t.Fatalf("%d messages wait before the change, want the confirmation", n)
			}
			w.exec(t, closed)
			f := &fakeRelay{}
			if err := dispatch(t, w.worker(t, f, "relay.example", 465)); err != nil {
				t.Fatalf("Work: %v", err)
			}
			if len(f.sent) != 0 {
				t.Errorf("sent %d messages, want none", len(f.sent))
			}
			if n := w.outbox(t); n != 0 {
				t.Errorf("%d messages wait, want none", n)
			}
		})
	}
}
