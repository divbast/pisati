// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/riverqueue/river"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/jobs"
	"github.com/pisati-platform/pisati/internal/mailkit"
	"github.com/pisati-platform/pisati/internal/relay"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// ChunkDeps is what NewChunkWorker builds a ChunkWorker from: the store
// its mailings are in; Mail, how the site sends mail; Clock; Rand, the
// source of Message-IDs and of the backoff's jitter (crypto/rand's Reader
// in Pisati); and Log, the operator's log, each required. With mail on,
// these are required too: Keys, which open the addresses; MailKeys, under
// which each unsubscribe link is made; Relay; and Pacer, the site's one
// budget of messages, which the dispatcher shares.
type ChunkDeps struct {
	Store    *store.Store
	Keys     *crypto.Keyring
	MailKeys MailKeys
	Relay    Relay
	Pacer    *Pacer
	Mail     MailOptions
	Clock    func() time.Time
	Rand     io.Reader
	Log      *slog.Logger
}

// ChunkWorker runs mailing-chunk jobs. A run reads its mailing (one gone,
// or not sending, ends it) and, past the mailing's cut-off, deletes the
// chunk's recipients left, counted dropped as mail off, when it is, else
// as the relay failing. Before
// it, it opens one connection to the relay and sends each recipient left
// in the chunk its newsletter, one at a time, each taking the pacer's
// budget at PriorityBulk: the snapshot, with the recipient's own
// unsubscribe link, to the subscriber's sealed address, or to a member's
// account's confirmed address as it is now.
//
// Each recipient is settled in a small transaction of its own as soon as
// the relay answers, so that a run cut short sends again at most the one
// message in flight: accepted, it is counted sent, and its subscriber's
// refusal days start again; refused for good, it is counted refused, and
// counts a refusal day (mail.Refusals), at the third of which the
// subscriber is deleted and logged; an address the relay cannot take, or
// a member no longer reachable, is counted dropped; each is then deleted.
// A recipient refused for now is left, its try counted, and the run goes
// on. A relay that fails, to connect or to take a message, ends the run,
// with the recipient in hand's try counted, and holds back every chunk of
// every mailing for jobs.Backoff of its faults in a row (relayPause), so
// that a relay that is down is tried, and logged, once each time.
//
// A newsletter's run asks again, before it sends, whether it still goes,
// as at its hold's end (mail.AtHoldEnd), as its post, its blog and the
// site are now: one that must not any more, as its post was unpublished,
// its blog made private or its newsletter turned off, its writer turned
// off or the site's subscriptions switched off, sends nothing more, and
// the chunk's recipients left are dropped for that reason. On a site made
// members-only since, its subscribers by address are dropped for site-off,
// and its members still get it.
//
// The cut-off is checked again just before each message goes: past it,
// the run sends nothing more, and drops the chunk's recipients left as at
// its start.
//
// A run that leaves recipients snoozes, never fails, for jobs.Backoff of
// their most tries, or after a fault of the tries of the recipient in hand
// and until the relay is tried again, at the latest until the cut-off, so
// that River's limit on tries never ends a chunk before it. The recipients
// tried least go first, so that one address the relay always fails at
// never keeps the others of its chunk waiting. A run begins no message
// after its chunkBudget: it closes its connection and snoozes for
// chunkPause, counting no try. The run that settles a mailing's last
// recipient ends the mailing in its final state. With mail off a chunk
// with recipients left sends nothing, counts no try, and snoozes for
// mailOffPause, until mail is on again or its cut-off.
//
// The chunk of an admin message sends each account left in it the one
// message the mailing stored, to the account's confirmed address as it is
// now, as account mail, with no unsubscribe link, when the account is
// still active (mail.Receives); one that is not any more, or whose address
// the relay refuses for good, is counted dropped, with no refusal day to
// count it on.
type ChunkWorker struct {
	river.WorkerDefaults[ChunkArgs]

	d     ChunkDeps
	pause relayPause
}

// relayPause holds back every chunk while the relay fails. It is in memory
// alone: a Pisati that starts again tries the relay once more. Its methods
// are safe for concurrent use, as the chunks' two workers need.
type relayPause struct {
	mu sync.Mutex
	// fails is how many faults the relay has had in a row, and failed when
	// the last was recorded.
	fails  int
	failed time.Time
	// until is when a chunk may try the relay again.
	until time.Time
	// heard is whether the relay has answered or failed since Pisati
	// started, so that fails counts from there.
	heard bool
}

// wait returns how long after now a chunk may try the relay, 0 for at
// once.
func (p *relayPause) wait(now time.Time) time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	return max(p.until.Sub(now), 0)
}

// fault records, at now, that the relay failed an attempt that began at
// began, and holds the chunks back for jobs.Backoff of its faults in a
// row. The first since Pisati started goes on from tries, those of the
// recipient in hand with this one, when the relay cannot be connected to,
// or 0. It returns false, and changes nothing, for an attempt that began
// before the last fault was recorded: it is the same fault, which two
// chunks met at once.
func (p *relayPause) fault(began, now time.Time, tries int, jitter func() float64) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if began.Before(p.failed) {
		return false
	}
	p.fails++
	if !p.heard {
		p.fails, p.heard = max(p.fails, tries), true
	}
	p.failed, p.until = now, now.Add(jobs.Backoff(p.fails, jitter))
	return true
}

// answered records that the relay answered a message: its next fault is
// the first again.
func (p *relayPause) answered() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.fails, p.heard = 0, true
}

// NewChunkWorker returns the worker d describes, or an error naming each
// of its fields that is missing.
func NewChunkWorker(d ChunkDeps) (*ChunkWorker, error) {
	var errs []error
	if d.Store.DB() == nil {
		errs = append(errs, errors.New("app.NewChunkWorker was given a store that store.Open did not return, "+bug))
	}
	for _, c := range []struct {
		missing bool
		what    string
	}{
		{d.Clock == nil, "clock"},
		{d.Rand == nil, "random source"},
		{d.Log == nil, "logger"},
		{d.Mail.On && d.Keys == nil, "keyring"},
		{d.Mail.On && d.MailKeys.unsubscribe == nil, "mail keys"},
		{d.Mail.On && d.Relay == nil, "relay"},
		{d.Mail.On && d.Pacer == nil, "pacer"},
		{d.Mail.On && d.Mail.Sender.IsZero(), "sender address"},
		{d.Mail.On && d.Mail.Base.Hostname() == "", "base URL"},
	} {
		if c.missing {
			errs = append(errs, fmt.Errorf("app.NewChunkWorker was given no %s, %s", c.what, bug))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &ChunkWorker{d: d}, nil
}

// chunkRun is one run of a chunk: its mailing, what each message shares,
// its connection, opened at the first message, and what came of it.
type chunkRun struct {
	w    *ChunkWorker
	m    storedb.Mailing
	snap Snapshot
	// news is snap laid out for a newsletter's recipients.
	news    PreparedSnapshot
	blog    storedb.Blog
	site    string
	replyTo mailkit.Address
	conn    RelayConn
	// sendBy is when the run's budget ends: it begins no message then.
	sendBy time.Time
	// began is when the attempt in hand, to connect or to send, began.
	began time.Time
	// tries is the most tries of a recipient the run leaves for a later
	// one, or after a fault those of the recipient in hand, 0 with none.
	tries int64
	fault bool
	// addressesOff is set when the newsletter no longer goes to the
	// subscribers by address, as on a site made members-only since.
	addressesOff bool
	errs         []error
}

// Work runs one chunk job.
func (w *ChunkWorker) Work(ctx context.Context, job *river.Job[ChunkArgs]) error {
	start := w.d.Clock()
	q := w.d.Store.Queries()
	m, err := q.Mailing(ctx, job.Args.Mailing)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("a mailing cannot be read from the database: %w", err)
	}
	if m.State != string(mailingSending) {
		return nil
	}
	if start.UnixMilli() >= m.CutoffAt {
		return w.cutOff(ctx, m, job.Args.Chunk)
	}
	rows, err := q.ChunkRecipients(ctx, storedb.ChunkRecipientsParams{MailingID: m.ID, Chunk: int64(job.Args.Chunk)})
	if err != nil {
		return fmt.Errorf("a chunk's recipients cannot be read from the database: %w", err)
	}
	r := &chunkRun{w: w, m: m, sendBy: start.Add(chunkBudget)}
	if len(rows) == 0 {
		return r.after(ctx)
	}
	if !w.d.Mail.On {
		// No try is counted: nothing was tried, and the tries would hold
		// the newsletter back once mail is on again.
		return r.snooze(mailOffPause)
	}
	if wait := w.pause.wait(start); wait > 0 {
		return r.snooze(wait)
	}
	if m.Kind != mailingKindAdmin {
		reason, addresses, ok, err := w.gateNow(ctx, q, m)
		if err != nil || !ok {
			return err
		}
		if reason != 0 {
			return w.dropChunk(ctx, m, job.Args.Chunk, reason)
		}
		r.addressesOff = !addresses
	}
	if err := r.prepare(ctx, q); err != nil {
		return err
	}
	return r.chunkSend(ctx, job.Args.Chunk, rows)
}

// chunkSend sends the chunk's recipients rows in turn, within the chunk's
// budget, and settles the run: it snoozes the job when the budget runs out,
// cuts the chunk off once the mailing's cut-off passes, and leaves the rest
// for a later run after a fault.
func (r *chunkRun) chunkSend(ctx context.Context, chunk int, rows []storedb.ChunkRecipientsRow) error {
	for _, row := range rows {
		if !r.w.d.Clock().Before(r.sendBy) {
			return r.pause()
		}
		err := r.one(ctx, row)
		if errors.Is(err, errBudgetSpent) {
			return r.pause()
		}
		if errors.Is(err, errPastCutoff) {
			r.close()
			return errors.Join(append(r.errs, r.w.cutOff(ctx, r.m, chunk))...)
		}
		if err != nil {
			r.close()
			return errors.Join(append(r.errs, err)...)
		}
		if r.fault {
			break
		}
	}
	r.close()
	return r.after(ctx)
}

// pause closes the connection of a run whose budget has run out, and
// returns the errors of messages that could not be built, which River
// records before it runs the job again, or else a snooze for chunkPause.
func (r *chunkRun) pause() error {
	r.close()
	if err := errors.Join(r.errs...); err != nil {
		return err
	}
	return river.JobSnooze(chunkPause)
}

// errPastCutoff is what one returns when the mailing's cut-off has come
// before the message in hand went: it is not sent.
var errPastCutoff = errors.New("the newsletter's cut-off has passed")

// cutOff deletes the recipients left of the chunk of m, counted dropped
// for mailSwitch.cut, and ends m once none is left.
func (w *ChunkWorker) cutOff(ctx context.Context, m storedb.Mailing, chunk int) error {
	return w.dropChunk(ctx, m, chunk, mailSwitch(w.d.Mail.On).cut())
}

// gateNow asks again, through q, whether the newsletter m still goes, as
// the post, its blog and the site are now: it returns the reason it must
// not, or 0 when it goes, then whether it goes to the subscribers by
// address too, and true; or false when its post is gone, which takes the
// mailing with it.
func (w *ChunkWorker) gateNow(ctx context.Context, q *storedb.Queries, m storedb.Mailing) (mail.DropReason, bool, bool,
	error,
) {
	if !m.PostID.Valid {
		return 0, false, false, fmt.Errorf("a newsletter's mailing names no post, %s", bug)
	}
	f, ok, err := readNewsletterFacts(ctx, q, m.PostID.Int64)
	if err != nil || !ok {
		return 0, false, false, err
	}
	set, err := siteSettingsIn(ctx, q)
	if err != nil {
		return 0, false, false, err
	}
	g := f.gate(set, w.d.Mail.On)
	switch d := mail.AtHoldEnd(g, f.postFacts()).(type) {
	case mail.Drop:
		return d.Reason, false, true, nil
	case mail.Send:
		return 0, mail.ReachesAddresses(g), true, nil
	default:
		return 0, false, false, fmt.Errorf("mail.AtHoldEnd returned a decision mail does not name, %s", bug)
	}
}

// dropChunk deletes the recipients left of the chunk of m, counted
// dropped for reason, and ends m once none is left.
func (w *ChunkWorker) dropChunk(ctx context.Context, m storedb.Mailing, chunk int, reason mail.DropReason) error {
	var end mailingEnd
	err := w.d.Store.InTx(ctx, func(q *storedb.Queries) error {
		n, err := q.DeleteChunkRecipients(ctx, storedb.DeleteChunkRecipientsParams{MailingID: m.ID, Chunk: int64(chunk)})
		if err != nil {
			return fmt.Errorf("a chunk's recipients cannot be deleted from the database: %w", err)
		}
		if err := dropIn(ctx, q, m.ID, n, reason); err != nil {
			return err
		}
		end, err = endIfSettled(ctx, q, m.ID, w.d.Clock())
		return err
	})
	if err != nil {
		return err
	}
	logEnd(ctx, w.d.Log, end)
	return nil
}

// after ends the run: with the errors of messages that could not be
// built; else, with recipients left, a snooze for the backoff of r.tries,
// and until the relay that failed is tried again, at the latest until the
// cut-off; else, the mailing ended once none of its recipients is left.
func (r *chunkRun) after(ctx context.Context) error {
	w := r.w
	if err := errors.Join(r.errs...); err != nil {
		return err
	}
	if r.tries > 0 {
		wait := jobs.Backoff(int(r.tries), w.jitter)
		if r.fault {
			wait = max(wait, w.pause.wait(w.d.Clock()))
		}
		return r.snooze(wait)
	}
	var end mailingEnd
	err := w.d.Store.InTx(ctx, func(q *storedb.Queries) error {
		var err error
		end, err = endIfSettled(ctx, q, r.m.ID, w.d.Clock())
		return err
	})
	if err != nil {
		return err
	}
	logEnd(ctx, w.d.Log, end)
	return nil
}

// snooze returns the error that has River run the chunk again after wait,
// at the latest at the mailing's cut-off.
func (r *chunkRun) snooze(wait time.Duration) error {
	until := time.UnixMilli(r.m.CutoffAt).Sub(r.w.d.Clock())
	return river.JobSnooze(max(min(wait, until), 0))
}

// prepare reads, through q, what every message of the run shares: the
// mailing's snapshot, and for a newsletter its blog and the blog's
// confirmed reply-to address, for an admin message the site's name.
func (r *chunkRun) prepare(ctx context.Context, q *storedb.Queries) error {
	r.snap = Snapshot{Subject: r.m.Subject.String, HTML: string(r.m.HTML), Text: string(r.m.Text), Placeholder: r.m.Placeholder.String}
	if r.m.Kind == mailingKindAdmin {
		set, err := siteSettingsIn(ctx, q)
		r.site = set.Name.String()
		return err
	}
	r.news = r.snap.Prepare()
	b, err := q.BlogByID(ctx, r.m.BlogID.Int64)
	if err != nil {
		return fmt.Errorf("a newsletter's blog cannot be read from the database: %w", err)
	}
	r.blog = b
	r.replyTo, err = confirmedReplyTo(ctx, q, r.w.d.Keys, b.ID)
	return err
}

// close closes the run's connection, if it opened one: a QUIT that fails
// after the relay has answered for every message changes nothing sent.
func (r *chunkRun) close() {
	if r.conn != nil {
		//nolint:errcheck // every message's outcome is recorded already, and Close closes the connection whatever QUIT does
		r.conn.Close()
		r.conn = nil
	}
}

// to is a recipient as a message is sent to it: its subscriber, its
// address, and its unsubscribe link.
type to struct {
	subscriber storedb.SubscriberRow
	addr       mailkit.Address
	link       string
}

// one sends the recipient row its newsletter, or drops it, and settles
// it. It returns an error only for what ends the run: the database
// failing, ctx ending, or errPastCutoff or errBudgetSpent, with row left
// unsent.
func (r *chunkRun) one(ctx context.Context, row storedb.ChunkRecipientsRow) error {
	if r.m.Kind == mailingKindAdmin {
		return r.oneAccount(ctx, row)
	}
	if !row.SubscriberID.Valid {
		r.errs = append(r.errs, fmt.Errorf("a newsletter's recipient names no subscriber, %s", bug))
		return r.drop(ctx, row, 0)
	}
	rcpt, ok, err := r.recipient(ctx, row.SubscriberID.Int64)
	if _, bad := errors.AsType[unbuildable](err); bad {
		r.errs = append(r.errs, err)
		return r.drop(ctx, row, 0)
	}
	if err != nil {
		return err
	}
	if !ok {
		return r.drop(ctx, row, 0)
	}
	if r.addressesOff && !rcpt.subscriber.UserID.Valid {
		return r.drop(ctx, row, mail.DropSiteOff)
	}
	msg, err := r.message(rcpt)
	if _, bad := errors.AsType[unbuildable](err); bad {
		r.errs = append(r.errs, err)
		return r.drop(ctx, row, 0)
	}
	if err != nil {
		return err
	}
	return r.deliver(ctx, row, msg, rcpt)
}

// oneAccount is one for a recipient of an admin message: an account, which
// receives it only while it is active with a confirmed address, as when
// the message was queued. A refusal of its address settles it dropped:
// there is no subscriber to count a refusal day on.
func (r *chunkRun) oneAccount(ctx context.Context, row storedb.ChunkRecipientsRow) error {
	if !row.UserID.Valid {
		r.errs = append(r.errs, fmt.Errorf("an admin message's recipient names no account, %s", bug))
		return r.drop(ctx, row, 0)
	}
	addr, ok, err := r.accountAddress(ctx, row.UserID.Int64)
	if _, bad := errors.AsType[unbuildable](err); bad {
		r.errs = append(r.errs, err)
		return r.drop(ctx, row, 0)
	}
	if err != nil {
		return err
	}
	if !ok {
		return r.drop(ctx, row, 0)
	}
	msg, err := r.adminMessage(addr)
	if _, bad := errors.AsType[unbuildable](err); bad {
		r.errs = append(r.errs, err)
		return r.drop(ctx, row, 0)
	}
	if err != nil {
		return err
	}
	return r.deliver(ctx, row, msg, to{addr: addr})
}

// deliver sends msg to rcpt, opening the run's connection when it has
// none, takes the pacer's budget, and settles row by the relay's answer.
func (r *chunkRun) deliver(ctx context.Context, row storedb.ChunkRecipientsRow, msg relay.Message, rcpt to) error {
	w := r.w
	if r.conn == nil {
		r.began = w.d.Clock()
		c, err := openRelay(ctx, w.d.Relay)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return r.relayFault(ctx, row, int(row.Tries)+1, err)
		}
		r.conn = c
	}
	if err := takeTurn(ctx, w.d.Pacer, PriorityBulk, w.d.Clock, r.sendBy); err != nil {
		return err
	}
	// The last moment before the message goes: the pacer may have waited.
	// The sweep leaves the mailing for cutoffGrace past the cut-off, longer
	// than a message begun before it can take, so it never drops this
	// recipient while its message is with the relay.
	if !w.d.Clock().Before(time.UnixMilli(r.m.CutoffAt)) {
		return errPastCutoff
	}
	r.began = w.d.Clock()
	sendErr := r.conn.Send(ctx, msg)
	if errors.Is(sendErr, relay.ErrConnect) {
		// The connection is dead, whatever the relay answered first: the
		// next message opens a new one.
		r.close()
	}
	if sendErr == nil {
		// The relay has the message: that is recorded even when Pisati
		// stops now, or its reader would get it twice.
		return errors.Join(r.answered(context.WithoutCancel(ctx), row, rcpt, nil), ctx.Err())
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return r.answered(ctx, row, rcpt, sendErr)
}

// answered settles row, whose message to rcpt the relay answered with
// sendErr.
func (r *chunkRun) answered(ctx context.Context, row storedb.ChunkRecipientsRow, rcpt to, sendErr error) error {
	w := r.w
	if errors.Is(sendErr, relay.ErrMessage) {
		r.errs = append(r.errs, fmt.Errorf("a mailing's message could not be written, %s: %w", bug, sendErr))
		return r.drop(ctx, row, 0)
	}
	switch outcomeOf(sendErr).(type) {
	case mail.Accepted:
		w.pause.answered()
		return r.accepted(ctx, row, rcpt)
	case mail.Refused:
		w.pause.answered()
		return r.refused(ctx, row, rcpt)
	case mail.Unsendable:
		return r.drop(ctx, row, mail.DropNoSMTPUTF8)
	case mail.TryLater:
		w.pause.answered()
		return r.retry(ctx, row)
	case mail.RelayFault:
		r.close()
		return r.relayFault(ctx, row, 0, sendErr)
	default:
		return fmt.Errorf("a send came to an outcome mail does not name, %s", bug)
	}
}

// accountAddress returns the confirmed address of the account id, and
// true, when an admin message goes to it now; or false when it is gone,
// not active, or has none.
func (r *chunkRun) accountAddress(ctx context.Context, id int64) (mailkit.Address, bool, error) {
	q := r.w.d.Store.Queries()
	acc, ok, err := mailAccount(ctx, q, id)
	if err != nil || !ok || !receivesAdmin(acc.state) {
		return mailkit.Address{}, false, err
	}
	a, err := q.AccountAddress(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return mailkit.Address{}, false, nil
	}
	if err != nil {
		return mailkit.Address{}, false, fmt.Errorf("an account's address cannot be read from the database: %w", err)
	}
	plain, err := r.w.d.Keys.Open(a.Address, AccountAddressField().Assoc(id))
	if err != nil {
		return mailkit.Address{}, false, unbuildablef("an address in the database cannot be opened: %w", err)
	}
	addr, err := mailkit.ParseAddress(string(plain))
	clear(plain)
	if err != nil {
		return mailkit.Address{}, false, unbuildablef("an address in the database is not one, %s: %w", bug, err)
	}
	return addr, true, nil
}

// adminMessage returns the admin message to addr: from the site, marked as
// automatic, with the text the mailing stored, already laid out, and no
// unsubscribe link.
func (r *chunkRun) adminMessage(addr mailkit.Address) (relay.Message, error) {
	w := r.w
	e, err := mail.AccountEnvelope(mail.Sender{Name: r.site, Address: w.d.Mail.Sender}, addr, mail.KindAdminMessage)
	if err != nil {
		return relay.Message{}, unbuildablef("an admin message has no envelope, %s: %w", bug, err)
	}
	var id [16]byte
	if _, err := io.ReadFull(w.d.Rand, id[:]); err != nil {
		return relay.Message{}, fmt.Errorf("the random bytes of a Message-ID cannot be read: %w", err)
	}
	return relay.Message{
		Envelope: e, Subject: r.snap.Subject, Date: w.d.Clock().UTC(),
		MessageID: mailkit.MessageID(id, w.d.Mail.Base.Hostname()), Flowed: r.snap.Text,
	}, nil
}

// recipient returns the subscriber id as its message goes to it, and
// true; or false when it is gone, or a member who is no longer active or
// has no confirmed address.
func (r *chunkRun) recipient(ctx context.Context, id int64) (to, bool, error) {
	w := r.w
	q := w.d.Store.Queries()
	sub, err := q.Subscriber(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return to{}, false, nil
	}
	if err != nil {
		return to{}, false, fmt.Errorf("a subscriber cannot be read from the database: %w", err)
	}
	sealed, assoc := sub.Address, SubscriberAddressField().Assoc(sub.ID)
	if sub.UserID.Valid {
		acc, ok, err := mailAccount(ctx, q, sub.UserID.Int64)
		if err != nil || !ok || acc.state != account.StateActive {
			return to{}, false, err
		}
		a, err := q.AccountAddress(ctx, sub.UserID.Int64)
		if errors.Is(err, sql.ErrNoRows) {
			return to{}, false, nil
		}
		if err != nil {
			return to{}, false, fmt.Errorf("an account's address cannot be read from the database: %w", err)
		}
		sealed, assoc = a.Address, AccountAddressField().Assoc(sub.UserID.Int64)
	}
	plain, err := w.d.Keys.Open(sealed, assoc)
	if err != nil {
		return to{}, false, unbuildablef("an address in the database cannot be opened: %w", err)
	}
	addr, err := mailkit.ParseAddress(string(plain))
	clear(plain)
	if err != nil {
		return to{}, false, unbuildablef("an address in the database is not one, %s: %w", bug, err)
	}
	public, ok := account.ParsePublicID(sub.PublicID)
	if !ok {
		return to{}, false, unbuildablef("a subscriber in the database has a public ID that is not one, %s", bug)
	}
	token := w.d.MailKeys.UnsubscribeToken(public, sub.Nonce)
	link := strings.TrimSuffix(w.d.Mail.Base.String(), "/") + unsubscribePath + token
	return to{subscriber: sub, addr: addr, link: link}, true, nil
}

// message returns the newsletter to t.
func (r *chunkRun) message(t to) (relay.Message, error) {
	w := r.w
	parts := r.news.For(t.link)
	e, err := mail.BlogEnvelope(mail.Sender{Name: r.blog.Title, Address: w.d.Mail.Sender}, r.replyTo, t.addr,
		mail.KindNewsletter, mail.List{ID: r.blog.PublicID, Host: w.d.Mail.Base.Hostname(), UnsubscribeURL: t.link})
	if err != nil {
		return relay.Message{}, unbuildablef("a newsletter has no envelope, %s: %w", bug, err)
	}
	var id [16]byte
	if _, err := io.ReadFull(w.d.Rand, id[:]); err != nil {
		return relay.Message{}, fmt.Errorf("the random bytes of a Message-ID cannot be read: %w", err)
	}
	return relay.Message{
		Envelope: e, Subject: parts.Subject, Date: w.d.Clock().UTC(),
		MessageID: mailkit.MessageID(id, w.d.Mail.Base.Hostname()), Flowed: parts.Flowed, HTML: parts.HTML,
	}, nil
}

// settle deletes the recipient row and, when it was still there, runs
// then, in one transaction, then ends the mailing if that was its last
// recipient. A recipient already gone, as one the sweep dropped past the
// cut-off, is counted no more.
func (r *chunkRun) settle(ctx context.Context, row storedb.ChunkRecipientsRow,
	then func(q *storedb.Queries) error,
) error {
	w := r.w
	var end mailingEnd
	err := w.d.Store.InTx(ctx, func(q *storedb.Queries) error {
		n, err := q.DeleteMailingRecipient(ctx, row.ID)
		if err != nil {
			return fmt.Errorf("a newsletter's recipient cannot be deleted from the database: %w", err)
		}
		if n == 0 {
			return nil
		}
		if err := then(q); err != nil {
			return err
		}
		end, err = endIfSettled(ctx, q, r.m.ID, w.d.Clock())
		return err
	})
	if err != nil {
		return err
	}
	logEnd(ctx, w.d.Log, end)
	return nil
}

// accepted settles row, which the relay accepted: counted sent, with its
// subscriber's, if it has one, refusal days set back to none.
func (r *chunkRun) accepted(ctx context.Context, row storedb.ChunkRecipientsRow, t to) error {
	return r.settle(ctx, row, func(q *storedb.Queries) error {
		if err := q.AddMailingSent(ctx, storedb.AddMailingSentParams{ID: r.m.ID, N: 1}); err != nil {
			return fmt.Errorf("a mailing's messages sent cannot be counted in the database: %w", err)
		}
		if t.subscriber.ID == 0 {
			return nil
		}
		if _, err := q.SetSubscriberRefusals(ctx, storedb.SetSubscriberRefusalsParams{ID: t.subscriber.ID}); err != nil {
			return fmt.Errorf("a subscriber's refusal days cannot be stored in the database: %w", err)
		}
		return nil
	})
}

// refused settles row, which the relay refused for good: counted
// refused, with one more refusal day for its subscriber, who is deleted,
// and logged, at the last. An account's row is counted dropped instead.
func (r *chunkRun) refused(ctx context.Context, row storedb.ChunkRecipientsRow, t to) error {
	w := r.w
	if t.subscriber.ID == 0 {
		// An account has no subscriber row to count a refusal day on.
		return r.drop(ctx, row, 0)
	}
	removed := false
	err := r.settle(ctx, row, func(q *storedb.Queries) error {
		if err := q.AddMailingRefused(ctx, storedb.AddMailingRefusedParams{ID: r.m.ID, N: 1}); err != nil {
			return fmt.Errorf("a mailing's messages refused cannot be counted in the database: %w", err)
		}
		sub, err := q.Subscriber(ctx, t.subscriber.ID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("a subscriber cannot be read from the database: %w", err)
		}
		had := mail.Refusals{Days: int(sub.RefusalDays), Last: mail.Day(sub.LastRefusalDay.Int64)}
		next, remove := had.Refused(mail.DayOf(w.d.Clock()))
		if remove {
			if _, err := q.DeleteSubscriber(ctx, sub.ID); err != nil {
				return fmt.Errorf("a subscriber cannot be deleted from the database: %w", err)
			}
			removed = true
			return nil
		}
		if _, err := q.SetSubscriberRefusals(ctx, storedb.SetSubscriberRefusalsParams{
			ID: sub.ID, RefusalDays: int64(next.Days), LastRefusalDay: sql.NullInt64{Int64: int64(next.Last), Valid: true},
		}); err != nil {
			return fmt.Errorf("a subscriber's refusal days cannot be stored in the database: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if removed {
		w.d.Log.InfoContext(ctx, subscriberRemovedMsg, "blog", r.blog.PublicID, "subscriber", t.subscriber.PublicID)
	}
	return nil
}

// drop settles row unsent, counted dropped for reason, 0 for none.
func (r *chunkRun) drop(ctx context.Context, row storedb.ChunkRecipientsRow, reason mail.DropReason) error {
	return r.settle(ctx, row, func(q *storedb.Queries) error {
		return dropIn(ctx, q, r.m.ID, 1, reason)
	})
}

// relayFault deals with a relay that failed with err, with row in hand: it
// ends the run and holds back every chunk, logs the fault unless another
// run has recorded it, and leaves row for a later run. tries is as
// relayPause.fault takes it: a message the relay failed to take may be
// that recipient's trouble alone, so its tries hold back no other chunk.
func (r *chunkRun) relayFault(ctx context.Context, row storedb.ChunkRecipientsRow, tries int, err error) error {
	w := r.w
	r.fault = true
	if w.pause.fault(r.began, w.d.Clock(), tries, w.jitter) {
		w.relayFailed(ctx, err)
	}
	r.tries = 0
	return r.retry(ctx, row)
}

// retry counts one more try of row, which waits for a later run.
func (r *chunkRun) retry(ctx context.Context, row storedb.ChunkRecipientsRow) error {
	if _, err := r.w.d.Store.Queries().RetryMailingRecipient(ctx, row.ID); err != nil {
		return fmt.Errorf("a newsletter's recipient's try cannot be counted in the database: %w", err)
	}
	r.tries = max(r.tries, row.Tries+1)
	return nil
}

// relayFailed logs a relay that failed with err.
func (w *ChunkWorker) relayFailed(ctx context.Context, err error) {
	stage, code := relayFault(err)
	// The relay's error is left out: its text may quote the recipient.
	w.d.Log.WarnContext(ctx, relayFailMsg, "host", w.d.Mail.RelayHost, "port", w.d.Mail.RelayPort, "stage", stage,
		"code", code)
}

// jitter returns a number in [0, 1) from the random source, or 0.5, which
// adds no jitter, when it fails.
func (w *ChunkWorker) jitter() float64 {
	var b [8]byte
	if _, err := io.ReadFull(w.d.Rand, b[:]); err != nil {
		return 0.5
	}
	return float64(binary.BigEndian.Uint64(b[:])>>11) / (1 << 53)
}
