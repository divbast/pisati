// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/riverqueue/river"

	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/jobs"
	"github.com/pisati-platform/pisati/internal/mailkit"
	"github.com/pisati-platform/pisati/internal/relay"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// dispatchBatch is how many due messages one run of the dispatcher sends
// at most, over one connection: as a newsletter's chunk.
const dispatchBatch = 50

// dispatchBudget is how long after its start one run of the dispatcher may
// begin a message: then it stops and queues itself again, so that at a low
// rate a run never meets the jobs' time limit, as sendMargin says: as a
// newsletter's chunk.
const dispatchBudget = 150 * time.Second

// The paths of the links account and blog messages carry, each followed
// by its token.
const (
	resetPath        = "/login/reset/"
	addressPath      = "/_/email/"
	reportPath       = "/_/email-report/"
	subscriptionPath = "/_/subscription/"
	replyToPath      = "/_/reply-to/"
)

// What the operator's log is told of a message the dispatcher drops, and
// of a relay that fails.
const (
	droppedMsg    = "a message could not be sent in time and was dropped"
	unsendableMsg = "a message could not be sent: the relay does not take this address"
	refusedMsg    = "a message was refused by the relay and dropped"
	relayFailMsg  = "the relay failed"
)

// unbuildable is an error building a message that no later try can mend:
// what the message is about, or Pisati, is wrong. The dispatcher counts it
// a try of the message, so that the message moves out of the way of the
// others until its cut-off, and reports it once the run ends. Any other
// error building a message, as the database failing, ends the run, and the
// message is not counted a try.
type unbuildable struct{ err error }

func (u unbuildable) Error() string { return u.err.Error() }

func (u unbuildable) Unwrap() error { return u.err }

// unbuildablef returns an unbuildable error, formatted as fmt.Errorf
// formats it.
func unbuildablef(format string, a ...any) error {
	return unbuildable{err: fmt.Errorf(format, a...)}
}

// MailParts are a message's subject, fit for its header, its text, laid
// out as format=flowed, and its HTML, "" for none.
type MailParts struct {
	Subject, Flowed, HTML string
}

// AccountMail are the values an account message names; each kind names
// some of them.
type AccountMail struct {
	// Site is the site's name, and Base its address.
	Site, Base string
	// Username is the account's username: the reporter's in an
	// address-reported message.
	Username string
	// Agent is the browser and system an alert names.
	Agent auth.Agent
	// Reset is what an admin reset.
	Reset ResetKind
	// Link is the message's link, with its token.
	Link string
	// At is when what it tells of happened.
	At time.Time
	// CodesLeft is how many recovery codes the account has left.
	CodesLeft int
	// Blog is the name of the blog a standing's message is about,
	// Standing the standing an admin gave it, and Reason the reason they
	// gave, "" for none; At is then when they gave it.
	Blog     string
	Standing blog.Standing
	Reason   string
	// Signups and Reports are how many sign-ups and reports an admin
	// digest tells are waiting.
	Signups, Reports int
	// Token is the token a token-made message tells of, as it is when
	// the message is sent.
	Token TokenInfo
}

// BlogMail are the values a blog's confirmation names.
type BlogMail struct {
	// Blog is the blog's title, and Owner its owner's username.
	Blog, Owner string
	// Link is the message's link, with its token.
	Link string
	// Palette is the blog's colours, for HTML.
	Palette mail.Palette
}

// MailText writes the words and looks of each message the dispatcher and
// the newsletters send: internal/mailview in Pisati, which sits above
// this package.
type MailText interface {
	// Account returns the account message of kind k, from v.
	Account(k mail.Kind, v AccountMail) (MailParts, error)
	// Blog returns the blog confirmation of kind k, in format f, from v.
	Blog(k mail.Kind, f mail.Format, v BlogMail) (MailParts, error)
	// Newsletter returns the newsletter of a post, in the blog's format
	// f, from v, written once for every subscriber, with a placeholder
	// made from v's Unique where each one's unsubscribe link goes.
	Newsletter(f mail.Format, v NewsletterMail) (Snapshot, error)
	// Admin returns the message the site's admins send to its accounts,
	// from the site's name, the admin's subject and text: the text laid
	// out as format=flowed already, and ending with its own footer.
	Admin(site, subject, text string) (MailParts, error)
}

// DispatchDeps is what NewDispatchWorker builds a DispatchWorker from, each
// required: the store whose outbox it sends; Keys, which open the
// addresses; MailKeys, under which the unsubscribe link of a test of a
// newsletter is made, and a reply-to address is known again; Relay; Pacer,
// the site's one budget of messages; Text, which writes each message; Mail,
// how the site sends mail; Mode, the site's mode, which says where a post's
// address is; Jobs, which queues the worker's next run (jobs.Running in
// Pisati); Clock; Rand, the source of tokens, Message-IDs and the backoff's
// jitter (crypto/rand's Reader in Pisati); and Log, the operator's log.
type DispatchDeps struct {
	Store    *store.Store
	Keys     *crypto.Keyring
	MailKeys MailKeys
	Relay    Relay
	Pacer    *Pacer
	Text     MailText
	Mail     MailOptions
	Mode     site.Mode
	Jobs     Jobs
	Clock    func() time.Time
	Rand     io.Reader
	Log      *slog.Logger
}

// DispatchWorker runs mail-dispatch jobs. Each takes the messages of the
// outbox that are due, the earliest first, up to dispatchBatch of them,
// and sends them over one connection to the relay, taking the pacer's
// budget at PriorityAccount for each. It builds each message as the
// database holds what it is about at that moment, asking mail.Receives
// again; one whose recipient no longer receives it, or is gone, is
// deleted unsent. A message past its cut-off is deleted unsent and
// logged.
//
// The token of a message's link is made as the message is built, and
// stored as its hash in the transaction that deletes the message once the
// relay accepts it, so that a message sent again leaves only its newest
// link working. A message the relay refuses for good, or whose address
// the relay cannot take, is deleted and logged; one it refuses for now
// is tried again after jobs.Backoff of its own tries, at the latest at
// its cut-off. A relay that fails, to connect or to take a message, ends
// the run, and every message due waits the backoff, so that a relay that
// is down is tried, and logged, once each time.
//
// A run never relies on River's retries for the relay: it queues itself
// again for the earliest message left, and snoozes, rather than fail,
// when the relay failed. It returns an error for a message it cannot
// build, after it has dealt with the others, and ends at once with the
// error of a database that fails, counting no try of the message in hand.
//
// It relies on running alone, as the mail queue's one worker does: two
// runs at once would send the same messages twice.
type DispatchWorker struct {
	river.WorkerDefaults[DispatchArgs]

	d DispatchDeps
}

// NewDispatchWorker returns the worker d describes, or an error naming
// each of its fields that is missing.
func NewDispatchWorker(d DispatchDeps) (*DispatchWorker, error) {
	var errs []error
	if d.Store.DB() == nil {
		errs = append(errs, errors.New("app.NewDispatchWorker was given a store that store.Open did not return, "+bug))
	}
	for _, c := range []struct {
		missing bool
		what    string
	}{
		{d.Keys == nil, "keyring"},
		{d.MailKeys.unsubscribe == nil, "mail keys"},
		{d.Relay == nil, "relay"},
		{d.Pacer == nil, "pacer"},
		{d.Text == nil, "mail text"},
		{d.Mail.Sender.IsZero(), "sender address"},
		{d.Mail.Base.Hostname() == "", "base URL"},
		{d.Jobs == nil, "Jobs"},
		{d.Clock == nil, "clock"},
		{d.Rand == nil, "random source"},
		{d.Log == nil, "logger"},
	} {
		if c.missing {
			errs = append(errs, fmt.Errorf("app.NewDispatchWorker was given no %s, %s", c.what, bug))
		}
	}
	if err := modeKnown(d.Mode); err != nil {
		errs = append(errs, err)
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &DispatchWorker{d: d}, nil
}

// run is one run of the dispatcher: its connection, opened at the first
// message that needs it, and what went wrong.
type run struct {
	w    *DispatchWorker
	conn RelayConn
	// sendBy is when the run's budget ends: it begins no message then.
	sendBy time.Time
	// fault is set when the relay failed, with faulted the message in
	// hand then, and most how many faults the others' wait grows with:
	// connectFaultsMost or sendFaultsMost.
	fault   bool
	faulted storedb.MailOutbox
	most    int
	errs    []error
}

// Work runs one dispatch job: it sends what is due, then queues the next
// run.
func (w *DispatchWorker) Work(ctx context.Context, _ *river.Job[DispatchArgs]) error {
	start := w.d.Clock()
	rows, err := w.d.Store.Queries().DueMailOutbox(ctx, storedb.DueMailOutboxParams{
		Now: start.UnixMilli(), Limit: dispatchBatch,
	})
	if err != nil {
		return fmt.Errorf("the messages due cannot be read from the database's outbox: %w", err)
	}
	r := &run{w: w, sendBy: start.Add(dispatchBudget)}
	more := len(rows) == dispatchBatch
	for _, row := range rows {
		if !w.d.Clock().Before(r.sendBy) {
			more = true
			break
		}
		err := r.one(ctx, row)
		if errors.Is(err, errBudgetSpent) {
			more = true
			break
		}
		if err != nil {
			r.close()
			return err
		}
		if r.fault {
			break
		}
	}
	r.close()
	var again error
	switch {
	case r.fault:
		again = w.backOff(ctx, r.faulted, r.most)
	case more:
		again = w.queueAt(ctx, w.d.Clock())
	default:
		again = w.queueNext(ctx)
	}
	return errors.Join(append(r.errs, again)...)
}

// nextDue returns when the earliest message left is due, and true; or
// false when none is left.
func (w *DispatchWorker) nextDue(ctx context.Context) (time.Time, bool, error) {
	next, err := w.d.Store.Queries().NextMailOutbox(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, fmt.Errorf("the next message cannot be read from the database's outbox: %w", err)
	}
	return time.UnixMilli(next), true, nil
}

// backOff deals with a relay that failed with row in hand: it counts one
// more try of row, and makes it due again after jobs.Backoff of its tries,
// and every other message due now after the same, counted to most, each at
// its cut-off when that is sooner; then it returns the error that has River
// run this job again when the others are due. So a relay that is down is
// tried once each time, however many messages wait.
func (w *DispatchWorker) backOff(ctx context.Context, row storedb.MailOutbox, most int) error {
	now := w.d.Clock()
	wait := jobs.Backoff(int(row.Tries)+1, w.jitter)
	others := min(wait, jobs.Backoff(most, w.jitter))
	next := now.Add(wait).UnixMilli()
	err := w.d.Store.InTx(ctx, func(q *storedb.Queries) error {
		if _, err := q.RetryMailOutbox(ctx, storedb.RetryMailOutboxParams{
			ID: row.ID, NextAt: min(next, row.CutoffAt),
		}); err != nil {
			return err
		}
		_, err := q.DeferMailOutbox(ctx, storedb.DeferMailOutboxParams{
			NextAt: now.Add(others).UnixMilli(), Now: now.UnixMilli(),
		})
		return err
	})
	if err != nil {
		return fmt.Errorf("the next try of the messages due cannot be stored in the database's outbox: %w", err)
	}
	return river.JobSnooze(others)
}

// queueNext queues the next run for when the earliest message left is
// due, none when none is left.
func (w *DispatchWorker) queueNext(ctx context.Context) error {
	at, ok, err := w.nextDue(ctx)
	if err != nil || !ok {
		return err
	}
	return w.queueAt(ctx, at)
}

// queueAt queues the next run for at.
func (w *DispatchWorker) queueAt(ctx context.Context, at time.Time) error {
	return w.d.Store.InSQLTx(ctx, func(tx *sql.Tx, _ *storedb.Queries) error {
		_, err := w.d.Jobs.InsertTxAt(ctx, tx, DispatchArgs{}, at)
		return err
	})
}

// close closes the run's connection, if it opened one: a QUIT that fails
// after the relay has answered for every message changes nothing sent.
func (r *run) close() {
	if r.conn != nil {
		//nolint:errcheck // every message's outcome is recorded already, and Close closes the connection whatever QUIT does
		r.conn.Close()
		r.conn = nil
	}
}

// prepared is a message built to send: the message, what stores its
// link's token once it is accepted, and the log keys of its recipient.
type prepared struct {
	msg  relay.Message
	save func(context.Context, *storedb.Queries) error
	who  []any
}

// one sends the message row, or drops it, and records what came of it.
// It returns an error only for what ends the run: the database failing,
// ctx ending, or errBudgetSpent, with row left unsent.
func (r *run) one(ctx context.Context, row storedb.MailOutbox) error {
	w := r.w
	q := w.d.Store.Queries()
	kind, ok := mail.ParseKind(row.Kind)
	if !ok {
		r.errs = append(r.errs, fmt.Errorf("a message in the outbox has the kind %q, which is none, %s", row.Kind, bug))
		return w.delete(ctx, row)
	}
	now := w.d.Clock()
	if now.UnixMilli() >= row.CutoffAt {
		return r.dropPastCutoff(ctx, q, kind, row)
	}
	p, send, err := w.build(ctx, q, kind, row, now)
	if _, ok := errors.AsType[unbuildable](err); ok {
		r.errs = append(r.errs, err)
		return w.retry(ctx, row)
	}
	if err != nil {
		return err
	}
	if !send {
		return w.delete(ctx, row)
	}
	if r.conn == nil {
		c, err := openRelay(ctx, w.d.Relay)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			r.fault, r.faulted, r.most = true, row, connectFaultsMost
			w.relayFailed(ctx, err)
			return nil
		}
		r.conn = c
	}
	if err := takeTurn(ctx, w.d.Pacer, PriorityAccount, w.d.Clock, r.sendBy); err != nil {
		return err
	}
	sendErr := r.conn.Send(ctx, p.msg)
	if errors.Is(sendErr, relay.ErrConnect) {
		// The connection is dead, whatever the relay answered first: the
		// next message opens a new one.
		r.close()
	}
	if sendErr == nil {
		// The relay has the message: that is recorded even when Pisati
		// stops now, or its recipient would get it twice.
		return errors.Join(r.settleSend(context.WithoutCancel(ctx), kind, row, p, nil), ctx.Err())
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return r.settleSend(ctx, kind, row, p, sendErr)
}

// dropPastCutoff drops the message row, of kind kind, past its cut-off,
// and logs it, even when its recipient cannot be read, through q: the
// log then names no one.
func (r *run) dropPastCutoff(ctx context.Context, q *storedb.Queries, kind mail.Kind, row storedb.MailOutbox) error {
	w := r.w
	var who []any
	if to, ok, err := resolveRecipient(ctx, q, refsOf(kind, row)); err != nil {
		r.errs = append(r.errs, err)
	} else if ok {
		who = to.who
	}
	if err := w.delete(ctx, row); err != nil {
		return err
	}
	w.d.Log.InfoContext(ctx, droppedMsg, append([]any{"kind", kind.String()}, who...)...)
	return nil
}

// settleSend records what came of sending p, the message row of kind
// kind, which the relay answered with sendErr.
func (r *run) settleSend(ctx context.Context, kind mail.Kind, row storedb.MailOutbox, p prepared, sendErr error) error {
	w := r.w
	if errors.Is(sendErr, relay.ErrMessage) {
		r.errs = append(r.errs, fmt.Errorf("a message of kind %s could not be written, %s: %w", kind, bug, sendErr))
		return w.retry(ctx, row)
	}
	switch outcomeOf(sendErr).(type) {
	case mail.Accepted:
		return w.sent(ctx, row, p)
	case mail.Refused:
		if err := w.delete(ctx, row); err != nil {
			return err
		}
		stage, code := relayFault(sendErr)
		w.d.Log.InfoContext(ctx, refusedMsg, append([]any{"kind", kind.String(), "stage", stage, "code", code},
			p.who...)...)
		return nil
	case mail.Unsendable:
		if err := w.delete(ctx, row); err != nil {
			return err
		}
		w.d.Log.InfoContext(ctx, unsendableMsg, append([]any{"kind", kind.String()}, p.who...)...)
		return nil
	case mail.TryLater:
		return w.retry(ctx, row)
	case mail.RelayFault:
		r.fault, r.faulted, r.most = true, row, sendFaultsMost
		w.relayFailed(ctx, sendErr)
		r.close()
		return nil
	default:
		return fmt.Errorf("a send came to an outcome mail does not name, %s", bug)
	}
}

// relayFailed logs a relay that failed with err.
func (w *DispatchWorker) relayFailed(ctx context.Context, err error) {
	stage, code := relayFault(err)
	// The relay's error is left out: its text may quote the recipient.
	w.d.Log.WarnContext(ctx, relayFailMsg, "host", w.d.Mail.RelayHost, "port", w.d.Mail.RelayPort, "stage", stage,
		"code", code)
}

// sent records that the relay accepted p: it deletes row and stores the
// token of p's link, in one transaction, unless the row is gone, as when
// what it was about was deleted while it was sent.
func (w *DispatchWorker) sent(ctx context.Context, row storedb.MailOutbox, p prepared) error {
	return w.d.Store.InTx(ctx, func(q *storedb.Queries) error {
		n, err := q.DeleteMailOutbox(ctx, row.ID)
		if err != nil {
			return fmt.Errorf("a message sent cannot be deleted from the database's outbox: %w", err)
		}
		if n == 0 || p.save == nil {
			return nil
		}
		return p.save(ctx, q)
	})
}

// delete deletes row from the outbox.
func (w *DispatchWorker) delete(ctx context.Context, row storedb.MailOutbox) error {
	if _, err := w.d.Store.Queries().DeleteMailOutbox(ctx, row.ID); err != nil {
		return fmt.Errorf("a message cannot be deleted from the database's outbox: %w", err)
	}
	return nil
}

// retry counts one more try of row, and makes it due again after
// jobs.Backoff of its tries, at the latest at its cut-off, when it is
// dropped.
func (w *DispatchWorker) retry(ctx context.Context, row storedb.MailOutbox) error {
	next := w.d.Clock().Add(jobs.Backoff(int(row.Tries)+1, w.jitter)).UnixMilli()
	if _, err := w.d.Store.Queries().RetryMailOutbox(ctx, storedb.RetryMailOutboxParams{
		ID: row.ID, NextAt: min(next, row.CutoffAt),
	}); err != nil {
		return fmt.Errorf("a message's next try cannot be stored in the database's outbox: %w", err)
	}
	return nil
}

// jitter returns a number in [0, 1) from the random source, or 0.5, which
// adds no jitter, when it fails.
func (w *DispatchWorker) jitter() float64 {
	var b [8]byte
	if _, err := io.ReadFull(w.d.Rand, b[:]); err != nil {
		return 0.5
	}
	return float64(binary.BigEndian.Uint64(b[:])>>11) / (1 << 53)
}

// build builds the message row, of kind k, as the database holds what it
// is about now, and reports whether it is to be sent: false when its
// recipient is gone or no longer receives it.
func (w *DispatchWorker) build(ctx context.Context, q *storedb.Queries, k mail.Kind, row storedb.MailOutbox,
	now time.Time,
) (prepared, bool, error) {
	to, ok, err := resolveRecipient(ctx, q, refsOf(k, row))
	if err != nil || !ok || !mail.Receives(k, to.state, to.confirmation) {
		return prepared{}, false, err
	}
	plain, err := w.d.Keys.Open(to.sealed, to.assoc)
	if err != nil {
		return prepared{}, false, unbuildablef("an address in the database cannot be opened: %w", err)
	}
	addr, err := mailkit.ParseAddress(string(plain))
	clear(plain)
	if err != nil {
		return prepared{}, false, unbuildablef("an address in the database is not one, %s: %w", bug, err)
	}
	if k == mail.KindReplyToConfirm && row.Detail != hex.EncodeToString(w.d.MailKeys.AddressLookup(addr)) {
		// The writer has changed the address since: the new one has a
		// message of its own.
		return prepared{}, false, nil
	}
	var b builder
	switch k.Group() {
	case mail.GroupSecurity, mail.GroupService:
		b, err = w.accountMessage(ctx, q, k, row, to, now)
	case mail.GroupBlog:
		if k == mail.KindTest {
			b, err = w.testMessage(ctx, q, row, to)
			break
		}
		b, err = w.blogMessage(ctx, q, k, to, now)
	case mail.GroupBulk:
		err = unbuildablef("a message of kind %s is not sent from the outbox, %s", k, bug)
	}
	if err != nil {
		return prepared{}, false, err
	}
	m, err := w.message(b, addr, k, now)
	if err != nil {
		return prepared{}, false, err
	}
	return prepared{msg: m, save: b.save, who: to.who}, true, nil
}

// builder is what a message is made from: its sender's name, its
// reply-to address, its parts, and what stores its link's token.
type builder struct {
	from    string
	replyTo mailkit.Address
	// list is what a newsletter's list headers name, the zero List for a
	// message that is no newsletter.
	list  mail.List
	parts MailParts
	save  func(context.Context, *storedb.Queries) error
}

// message returns the message b makes, to to, of kind k, dated now.
func (w *DispatchWorker) message(b builder, to mailkit.Address, k mail.Kind, now time.Time) (relay.Message, error) {
	from := mail.Sender{Name: b.from, Address: w.d.Mail.Sender}
	var e mail.Envelope
	var err error
	if k.Group() == mail.GroupBlog {
		e, err = mail.BlogEnvelope(from, b.replyTo, to, k, b.list)
	} else {
		e, err = mail.AccountEnvelope(from, to, k)
	}
	if err != nil {
		return relay.Message{}, unbuildablef("a message of kind %s has no envelope, %s: %w", k, bug, err)
	}
	var id [16]byte
	if _, err := io.ReadFull(w.d.Rand, id[:]); err != nil {
		return relay.Message{}, fmt.Errorf("the random bytes of a Message-ID cannot be read: %w", err)
	}
	return relay.Message{
		Envelope: e, Subject: b.parts.Subject, Date: now.UTC(),
		MessageID: mailkit.MessageID(id, w.d.Mail.Base.Hostname()), Flowed: b.parts.Flowed, HTML: b.parts.HTML,
	}, nil
}

// link returns a new token, and the link of path with it.
func (w *DispatchWorker) link(path string) (auth.Token, string, error) {
	t, err := drawToken(w.d.Rand, "a link's token")
	if err != nil {
		return auth.Token{}, "", err
	}
	return t, strings.TrimSuffix(w.d.Mail.Base.String(), "/") + path + t.Reveal(), nil
}

// accountMessage returns what the account message row, of kind k, to to,
// is made from.
func (w *DispatchWorker) accountMessage(ctx context.Context, q *storedb.Queries, k mail.Kind, row storedb.MailOutbox,
	to recipient, now time.Time,
) (builder, error) {
	set, err := siteSettingsIn(ctx, q)
	if err != nil {
		return builder{}, err
	}
	v := AccountMail{
		Site: set.Name.String(), Base: strings.TrimSuffix(w.d.Mail.Base.String(), "/"), Username: to.account.Username,
		At: time.UnixMilli(row.CreatedAt).UTC(),
	}
	b, err := w.accountDetail(ctx, q, k, row, to, now, &v)
	if err != nil {
		return builder{}, err
	}
	parts, err := w.d.Text.Account(k, v)
	if err != nil {
		return builder{}, unbuildablef("a message of kind %s cannot be written, %s: %w", k, bug, err)
	}
	b.from, b.parts = set.Name.String(), parts
	return b, nil
}

// accountDetail fills in v what the account message row, of kind k, to
// to, says beside what every account message says, and returns the
// message's builder with what saves its link when it carries one.
func (w *DispatchWorker) accountDetail(ctx context.Context, q *storedb.Queries, k mail.Kind, row storedb.MailOutbox,
	to recipient, now time.Time, v *AccountMail,
) (builder, error) {
	var err error
	var save func(context.Context, *storedb.Queries) error
	switch k {
	case mail.KindRecoveryUsed:
		v.CodesLeft, err = recoveryCodesLeft(ctx, q, to.account.ID)
		return builder{}, err
	case mail.KindSecondStepFailed, mail.KindNewBrowser:
		v.Agent, v.At, err = noticeAgent(ctx, q, row)
		return builder{}, err
	case mail.KindAdminReset:
		v.Reset, err = adminResetOf(row.Detail)
		return builder{}, err
	case mail.KindReset:
		save, err = w.resetLinkSave(v, to, now)
		return builder{save: save}, err
	case mail.KindAddressConfirm:
		save, err = w.addressConfirmSave(v, to)
		return builder{save: save}, err
	case mail.KindAddressChanging, mail.KindAddressRemoved:
		save, err = w.addressReportSave(v, to)
		return builder{save: save}, err
	case mail.KindAddressReported:
		v.Username, err = reporterOf(ctx, q, row)
		return builder{}, err
	case mail.KindBlogStanding:
		return builder{}, standingOf(to.blog, v)
	case mail.KindAdminDigest:
		v.Signups, v.Reports, err = digestCountsOf(row.Detail)
		return builder{}, err
	case mail.KindTokenMade:
		v.Token, err = madeTokenOf(ctx, q, to.account.ID, row.Detail, now)
		return builder{}, err
	case mail.KindMethodChanged, mail.KindAddressTaken, mail.KindSubscribeConfirm, mail.KindReplyToConfirm,
		mail.KindTest, mail.KindNewsletter, mail.KindAdminMessage:
	}
	return builder{}, nil
}

// standingOf fills in v what a standing's message says of the blog b:
// its name, its standing, the reason given and when.
func standingOf(b storedb.Blog, v *AccountMail) error {
	standing, err := standingIn(b.Standing)
	if err != nil {
		return unbuildablef("%w", err)
	}
	if !b.StandingAt.Valid {
		return unbuildablef("a blog's standing changed at no time, %s", bug)
	}
	v.Blog, v.Standing, v.Reason, v.At = b.Name, standing, b.StandingReason, time.UnixMilli(b.StandingAt.Int64).UTC()
	return nil
}

// recoveryCodesLeft counts, through q, the recovery codes the account user
// has left.
func recoveryCodesLeft(ctx context.Context, q *storedb.Queries, user int64) (int, error) {
	n, err := q.CountRecoveryCodes(ctx, user)
	if err != nil {
		return 0, fmt.Errorf("an account's recovery codes cannot be counted in the database: %w", err)
	}
	return int(n), nil
}

// adminResetOf returns what an admin reset in the outbox, whose detail is
// detail, reset.
func adminResetOf(detail string) (ResetKind, error) {
	switch detail {
	case ResetPassword.String():
		return ResetPassword, nil
	case ResetMethods.String():
		return ResetMethods, nil
	default:
		return 0, unbuildablef("an admin reset in the outbox says it reset %q, which is nothing, %s", detail, bug)
	}
}

// resetLinkSave puts a new reset link in v, for the account of to, and
// returns what stores its token, made at now, once it is accepted.
func (w *DispatchWorker) resetLinkSave(v *AccountMail, to recipient, now time.Time,
) (func(context.Context, *storedb.Queries) error, error) {
	t, link, err := w.link(resetPath)
	if err != nil {
		return nil, err
	}
	v.Link = link
	user, digest := to.account.ID, t.Digest()
	return func(ctx context.Context, q *storedb.Queries) error {
		return wrap(q.SetResetToken(ctx, storedb.SetResetTokenParams{
			UserID: user, Token: digest[:], MadeAt: now.UnixMilli(), ExpiresAt: now.Add(ResetLinkLife).UnixMilli(),
		}), "a reset link's token")
	}, nil
}

// addressConfirmSave puts a new link that confirms the address change of
// to in v, and returns what stores its token once it is accepted.
func (w *DispatchWorker) addressConfirmSave(v *AccountMail, to recipient,
) (func(context.Context, *storedb.Queries) error, error) {
	t, link, err := w.link(addressPath)
	if err != nil {
		return nil, err
	}
	v.Link = link
	change, digest := to.change.ID, t.Digest()
	return func(ctx context.Context, q *storedb.Queries) error {
		_, err := q.SetAddressConfirmToken(ctx, storedb.SetAddressConfirmTokenParams{ID: change, ConfirmToken: digest[:]})
		return wrap(err, "an address's confirmation token")
	}, nil
}

// addressReportSave puts a new link that reports the address change of
// to in v, with the time the change was made, and returns what stores its
// token once it is accepted.
func (w *DispatchWorker) addressReportSave(v *AccountMail, to recipient,
) (func(context.Context, *storedb.Queries) error, error) {
	t, link, err := w.link(reportPath)
	if err != nil {
		return nil, err
	}
	v.Link = link
	v.At = time.UnixMilli(to.change.CreatedAt).UTC()
	change, digest := to.change.ID, t.Digest()
	return func(ctx context.Context, q *storedb.Queries) error {
		_, err := q.SetAddressReportToken(ctx, storedb.SetAddressReportTokenParams{ID: change, ReportToken: digest[:]})
		return wrap(err, "an address change's report token")
	}, nil
}

// wrap returns err, saying what could not be stored, or nil.
func wrap(err error, what string) error {
	if err != nil {
		return fmt.Errorf("%s cannot be stored in the database: %w", what, err)
	}
	return nil
}

// noticeAgent returns the browser and system the notice of row names, and
// when it was raised.
func noticeAgent(ctx context.Context, q *storedb.Queries, row storedb.MailOutbox) (auth.Agent, time.Time, error) {
	if !row.NoticeID.Valid {
		return auth.Agent{}, time.Time{}, unbuildablef("a message of kind %s names no notice, %s", row.Kind, bug)
	}
	n, err := q.MailNotice(ctx, row.NoticeID.Int64)
	if err != nil {
		return auth.Agent{}, time.Time{}, fmt.Errorf("a notice cannot be read from the database: %w", err)
	}
	b, berr := auth.ParseBrowser(n.AgentBrowser.String)
	s, serr := auth.ParseSystem(n.AgentSystem.String)
	if err := errors.Join(berr, serr); err != nil {
		return auth.Agent{}, time.Time{}, unbuildablef("a notice in the database names no browser and system: %w", err)
	}
	return auth.Agent{Browser: b, System: s}, time.UnixMilli(n.CreatedAt).UTC(), nil
}

// reporterOf returns the username of the account whose reported change
// row names.
func reporterOf(ctx context.Context, q *storedb.Queries, row storedb.MailOutbox) (string, error) {
	if !row.ChangeID.Valid {
		return "", unbuildablef("an address-reported message names no change, %s", bug)
	}
	ch, err := q.AddressChange(ctx, row.ChangeID.Int64)
	if err != nil {
		return "", fmt.Errorf("an address change cannot be read from the database: %w", err)
	}
	r, ok, err := mailAccount(ctx, q, ch.UserID)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", unbuildablef("the account of an address change is gone, though deleting it deletes the change, %s", bug)
	}
	return r.account.Username, nil
}

// blogMessage returns what the blog confirmation of kind k, to to, is
// made from.
func (w *DispatchWorker) blogMessage(ctx context.Context, q *storedb.Queries, k mail.Kind, to recipient,
	now time.Time,
) (builder, error) {
	settings, err := q.BlogMailSettings(ctx, to.blog.ID)
	if err != nil {
		return builder{}, fmt.Errorf("a blog's newsletter settings cannot be read from the database: %w", err)
	}
	f, ok := mail.ParseFormat(settings.MailFormat)
	if !ok {
		return builder{}, unbuildablef("a blog in the database has the newsletter format %q, which is none", settings.MailFormat)
	}
	hue, err := blog.ParseAccentHue(strconv.FormatInt(to.blog.AccentHue, 10))
	if err != nil {
		return builder{}, unbuildablef("a blog in the database has an accent hue that is not one: %w", err)
	}
	v := BlogMail{Blog: to.blog.Title, Owner: to.account.Username, Palette: mail.PaletteFor(hue)}
	b := builder{from: to.blog.Title}
	var t auth.Token
	switch k {
	case mail.KindSubscribeConfirm:
		if t, v.Link, err = w.link(subscriptionPath); err != nil {
			return builder{}, err
		}
		subscriber, digest := to.subscriber, t.Digest()
		b.save = func(ctx context.Context, q *storedb.Queries) error {
			_, err := q.SetSubscriberConfirmToken(ctx, storedb.SetSubscriberConfirmTokenParams{
				ID: subscriber, ConfirmToken: digest[:], ExpiresAt: sql.NullInt64{Int64: now.Add(SubscribeLinkLife).UnixMilli(), Valid: true},
			})
			return wrap(err, "a subscription's confirmation token")
		}
		if b.replyTo, err = confirmedReplyTo(ctx, q, w.d.Keys, to.blog.ID); err != nil {
			return builder{}, err
		}
	case mail.KindReplyToConfirm:
		if t, v.Link, err = w.link(replyToPath); err != nil {
			return builder{}, err
		}
		id, digest := to.blog.ID, t.Digest()
		b.save = func(ctx context.Context, q *storedb.Queries) error {
			_, err := q.SetBlogReplyToToken(ctx, storedb.SetBlogReplyToTokenParams{
				BlogID: id, Token: digest[:], ExpiresAt: sql.NullInt64{Int64: now.Add(ReplyToLinkLife).UnixMilli(), Valid: true},
			})
			return wrap(err, "a reply-to address's confirmation token")
		}
	case mail.KindMethodChanged, mail.KindRecoveryUsed, mail.KindSecondStepFailed, mail.KindNewBrowser,
		mail.KindAdminReset, mail.KindReset, mail.KindAddressConfirm, mail.KindAddressChanging, mail.KindAddressRemoved,
		mail.KindAddressTaken, mail.KindAddressReported, mail.KindBlogStanding, mail.KindTest, mail.KindNewsletter,
		mail.KindAdminMessage, mail.KindAdminDigest, mail.KindTokenMade:
		return builder{}, unbuildablef("a message of kind %s is not a blog's confirmation, %s", k, bug)
	}
	if b.parts, err = w.d.Text.Blog(k, f, v); err != nil {
		return builder{}, unbuildablef("a message of kind %s cannot be written, %s: %w", k, bug, err)
	}
	return b, nil
}

// confirmedReplyTo returns, through q, the blog's confirmed reply-to
// address, opened with keys, or the zero Address for none.
func confirmedReplyTo(ctx context.Context, q *storedb.Queries, keys *crypto.Keyring, blogID int64) (mailkit.Address, error) {
	rt, err := q.BlogReplyTo(ctx, blogID)
	if errors.Is(err, sql.ErrNoRows) {
		return mailkit.Address{}, nil
	}
	if err != nil {
		return mailkit.Address{}, fmt.Errorf("a blog's reply-to address cannot be read from the database: %w", err)
	}
	if !rt.ConfirmedAt.Valid {
		return mailkit.Address{}, nil
	}
	plain, err := keys.Open(rt.Address, ReplyToField().Assoc(blogID))
	if err != nil {
		return mailkit.Address{}, unbuildablef("a blog's reply-to address cannot be opened: %w", err)
	}
	a, err := mailkit.ParseAddress(string(plain))
	clear(plain)
	if err != nil {
		return mailkit.Address{}, unbuildablef("a blog's reply-to address in the database is not one, %s: %w", bug, err)
	}
	return a, nil
}
