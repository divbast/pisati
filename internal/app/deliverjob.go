// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"bytes"
	"context"
	"crypto/tls"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/pisati-platform/pisati/internal/activitypub"
	"github.com/pisati-platform/pisati/internal/activitypub/httpsig"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/federation"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/jobs"
	"github.com/pisati-platform/pisati/internal/outbound"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

const (
	// A delivery: 15 s in all, no redirect followed, and 64 KiB of the
	// answer read, since nothing of it is used.
	deliveryTimeout                      = 15 * time.Second
	deliveryBytes     outbound.ByteLimit = 64 << 10
	deliveryRedirects                    = 0
	// deliveryAttempts is how many times a delivery is tried, on the jobs
	// backoff: about 2 days, as Mastodon tries.
	deliveryAttempts = 16
	// hostSlotCount is the most deliveries that run to one server at once.
	hostSlotCount = 2
	// hostFullWait is how long a delivery that finds its server's slots
	// taken waits before it is tried again: about one delivery's time.
	hostFullWait = 5 * time.Second
)

// DeliveryOptions are the outbound options of the client that delivers
// activities: 15 s, 64 KiB of the answer, and no redirect followed.
func DeliveryOptions() outbound.Options {
	return outbound.Options{Timeout: deliveryTimeout, MaxBody: deliveryBytes, MaxRedirects: deliveryRedirects}
}

// DeliverArgs are the arguments of a delivery job: the activity's row in
// the outbox, and the row of the inbox it goes to. A delivery is queued
// once by its arguments.
type DeliverArgs struct {
	Outbox int64 `json:"outbox"`
	Inbox  int64 `json:"inbox"`
}

// Kind returns deliver, the kind River runs the delivery worker for.
func (DeliverArgs) Kind() string { return "deliver" }

// InsertOpts puts a delivery on the deliveries queue, with its own
// attempts, queued once by its arguments while one of them waits or runs,
// so that a fan-out run again does not queue it twice. One that is done,
// cancelled or discarded does not count: its inbox row is gone by then,
// and no later delivery names the same rows, but were one to, it must
// still be sent.
func (DeliverArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		Queue: jobs.QueueDeliveries, MaxAttempts: deliveryAttempts,
		UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: []rivertype.JobState{
			rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRetryable,
			rivertype.JobStateRunning, rivertype.JobStateScheduled,
		}},
	}
}

// DeliverDeps is what NewDeliverWorker builds a DeliverWorker from, each
// required: the store the outbox is in; Federation, whose settings, lists
// and keys decide and sign each delivery; Client, the outbound client made
// from DeliveryOptions; Clock; and Log, the operator's log.
type DeliverDeps struct {
	Store      *store.Store
	Federation *Federation
	Client     *outbound.Client
	Clock      func() time.Time
	Log        *slog.Logger
}

// DeliverWorker runs delivery jobs. Each, when it runs:
//   - finds its inbox and its activity, and is done when either is gone,
//     as when the post a create was about was deleted;
//   - drops the delivery, deleting its inbox, while federation is off,
//     when the lists do not admit the inbox's server, and when the actor
//     no longer federates and has not departed: the blog is hidden;
//   - waits hostFullWait when hostSlotCount deliveries run to the server
//     already, which River does not count as an attempt;
//   - signs the stored body with the actor's key, made at its first use,
//     and posts it to the inbox, through the delivery client;
//   - records the server's health: an answer clears its failing, and a
//     failure to answer or an answer that may pass marks it failing;
//   - acts on federation.Answer: delivered or refused for good, the inbox
//     is deleted, and a refusal cancels the job; an answer that may pass,
//     a certificate that does not verify among them, is tried again,
//     until the last attempt, which deletes the inbox. An inbox at an
//     address the guard refuses is refused for good, and nothing
//     connects.
//
// The last inbox done deletes the activity and its body, and erases the
// key of an actor that departed once it has nothing more to send. An
// error names the server by its host alone.
type DeliverWorker struct {
	river.WorkerDefaults[DeliverArgs]

	store  *store.Store
	fed    *Federation
	client *outbound.Client
	clock  func() time.Time
	log    *slog.Logger
	slots  *hostSlots
}

// NewDeliverWorker returns the worker d describes, or an error naming each
// of its fields that is missing.
func NewDeliverWorker(d DeliverDeps) (*DeliverWorker, error) {
	var errs []error
	if d.Store.DB() == nil {
		errs = append(errs, errors.New("app.NewDeliverWorker was given a store that store.Open did not return, "+bug))
	}
	if err := d.Federation.Made(); err != nil {
		errs = append(errs, fmt.Errorf("app.NewDeliverWorker was given no Federation: %w", err))
	}
	if d.Client == nil {
		errs = append(errs, errors.New("app.NewDeliverWorker was given no client for deliveries, "+bug))
	}
	if d.Clock == nil {
		errs = append(errs, errors.New("app.NewDeliverWorker was given no clock, "+bug))
	}
	if d.Log == nil {
		errs = append(errs, errors.New("app.NewDeliverWorker was given no logger, "+bug))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &DeliverWorker{
		store: d.Store, fed: d.Federation, client: d.Client, clock: d.Clock, log: d.Log, slots: newHostSlots(hostSlotCount),
	}, nil
}

// delivery is what a delivery job found: the inbox row, the activity's
// row, and whether it is to be sent, dropped, or is done already.
type delivery struct {
	verdict deliveryVerdict
	inbox   storedb.OutboxInbox
	outbox  storedb.Outbox
}

// deliveryVerdict is what a delivery job does with what it found.
type deliveryVerdict uint8

const (
	// deliveryGone: the inbox or the activity is gone; nothing to send.
	deliveryGone deliveryVerdict = iota + 1
	// deliveryDropped: the delivery is not made, and its inbox goes.
	deliveryDropped
	// deliverySend: the delivery is made.
	deliverySend
)

// Work runs the delivery j.
func (w *DeliverWorker) Work(ctx context.Context, j *river.Job[DeliverArgs]) error {
	a := j.Args
	if a.Outbox <= 0 || a.Inbox <= 0 {
		return river.JobCancel(fmt.Errorf("a delivery names the activity %d and the inbox %d, which are none, %s",
			a.Outbox, a.Inbox, bug))
	}
	d, err := w.find(ctx, a)
	if err != nil {
		return err
	}
	switch d.verdict {
	case deliveryGone:
		return w.finish(ctx, a.Outbox, 0)
	case deliveryDropped:
		return w.finish(ctx, a.Outbox, a.Inbox)
	case deliverySend:
	default:
		return fmt.Errorf("a delivery's verdict is none of the verdicts, %s", bug)
	}
	host := d.inbox.Host
	if !w.slots.take(host) {
		return river.JobSnooze(hostFullWait)
	}
	defer w.slots.give(host)
	key, err := w.fed.ActorKey(ctx, d.outbox.ActorID)
	if errors.Is(err, ErrActorGone) {
		return w.finish(ctx, a.Outbox, a.Inbox)
	}
	if err != nil {
		return err
	}
	out, sendErr := w.send(ctx, d, key)
	return w.deliverySettle(ctx, j, host, out, sendErr)
}

// deliverySettle records how the delivery j to host went, out, its error
// sendErr, and finishes it when it is done: delivered, refused, sent
// nowhere, or failed on its last attempt. It returns what the job ends
// with.
func (w *DeliverWorker) deliverySettle(ctx context.Context, j *river.Job[DeliverArgs], host string, out sent,
	sendErr error,
) error {
	a := j.Args
	switch out {
	case sentDelivered, sentRefused:
		if err := w.recordDelivered(ctx, host); err != nil {
			return err
		}
		if err := w.finish(ctx, a.Outbox, a.Inbox); err != nil {
			return err
		}
		if out == sentRefused {
			return river.JobCancel(sendErr)
		}
		return nil
	case sentNowhere:
		if err := w.finish(ctx, a.Outbox, a.Inbox); err != nil {
			return err
		}
		return river.JobCancel(sendErr)
	case sentRetry:
		// A try the stop cut short says nothing of the server.
		if ctx.Err() == nil {
			if err := w.recordFailed(ctx, host); err != nil {
				return errors.Join(sendErr, err)
			}
		}
		if j.Attempt >= j.MaxAttempts {
			if err := w.finish(ctx, a.Outbox, a.Inbox); err != nil {
				return errors.Join(sendErr, err)
			}
		}
		return sendErr
	}
	return fmt.Errorf("a delivery's outcome is none of the outcomes, %s", bug)
}

// find reads what the delivery a needs, and decides whether it is made.
func (w *DeliverWorker) find(ctx context.Context, a DeliverArgs) (delivery, error) {
	q := w.store.Queries()
	in, err := q.OutboxInboxByID(ctx, a.Inbox)
	if errors.Is(err, sql.ErrNoRows) {
		return delivery{verdict: deliveryGone}, nil
	}
	if err != nil {
		return delivery{}, fmt.Errorf("an inbox cannot be read from the outbox: %w", err)
	}
	if in.OutboxID != a.Outbox {
		return delivery{}, river.JobCancel(fmt.Errorf("a delivery names an inbox of another activity, %s", bug))
	}
	row, err := q.OutboxByID(ctx, a.Outbox)
	if errors.Is(err, sql.ErrNoRows) {
		return delivery{verdict: deliveryGone}, nil
	}
	if err != nil {
		return delivery{}, fmt.Errorf("an activity cannot be read from the outbox: %w", err)
	}
	if !row.FannedAt.Valid || len(row.Body) == 0 {
		return delivery{}, river.JobCancel(fmt.Errorf("a delivery was queued for an activity with no body, %s", bug))
	}
	d := delivery{verdict: deliveryDropped, inbox: in, outbox: row}
	set, err := w.fed.Settings(ctx)
	if err != nil {
		return delivery{}, err
	}
	if set.Federation != site.On {
		return d, nil
	}
	lists, err := w.fed.Lists(ctx)
	if err != nil {
		return delivery{}, err
	}
	if lists.Admit(in.Host, set.Mode) != federation.Admitted {
		return d, nil
	}
	rule := w.fed.Federating
	if OutboxKind(row.Kind) == OutboxDelete {
		rule = w.fed.WouldFederate
	}
	on, err := w.actorSends(ctx, row.ActorID, rule)
	if err != nil || !on {
		return d, err
	}
	d.verdict = deliverySend
	return d, nil
}

// actorSends reports whether the local actor actor may still send: it
// departed, and sends its last activities; it is the site's; or its blog
// is on the fediverse by federating: for a goodbye, the Delete of a post,
// that is Federation.WouldFederate, so that a blog that only a suspension
// or its writer being turned off keeps from the fediverse sends it too.
func (w *DeliverWorker) actorSends(ctx context.Context, actor int64,
	federating func(context.Context, blog.ID) (bool, error),
) (bool, error) {
	row, err := w.store.Queries().LocalActorByID(ctx, actor)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("an actor cannot be read from the database: %w", err)
	}
	switch {
	case row.DepartedAt.Valid, row.PublicID == siteActorID:
		return true, nil
	case row.BlogID.Valid:
		return federating(ctx, blog.ID(row.BlogID.Int64))
	}
	return false, nil
}

// sent is how a delivery's request ended.
type sent uint8

const (
	// sentDelivered: the inbox took it.
	sentDelivered sent = iota + 1
	// sentRefused: the inbox refused it for good.
	sentRefused
	// sentNowhere: the inbox is at an address Pisati does not send to, and
	// nothing connected.
	sentNowhere
	// sentRetry: it may succeed later.
	sentRetry
)

// send posts the activity d holds to its inbox, signed with key.
func (w *DeliverWorker) send(ctx context.Context, d delivery, key ActorKey) (sent, error) {
	host := d.inbox.Host
	fail := func(kind error, what string) error {
		return &remoteError{kind: kind, msg: serverName(host) + " " + what}
	}
	inbox, err := activitypub.ParseIRI(d.inbox.Inbox)
	if err != nil || !strings.EqualFold(inbox.Host(), host) {
		return sentNowhere, fail(ErrRemoteInvalid, "has an inbox at an address Pisati does not send to")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, inbox.String(), bytes.NewReader(d.outbox.Body))
	if err != nil {
		return sentNowhere, fail(ErrRemoteInvalid, "has an inbox at an address Pisati cannot ask")
	}
	req.Header.Set("Content-Type", activitypub.ContentType)
	if err := httpsig.SignCavage(req, d.outbox.Body, key.Signer, w.clock()); err != nil {
		return 0, fmt.Errorf("a delivery to %s cannot be signed: %w", serverName(host), err)
	}
	resp, err := w.client.Do(ctx, req)
	if err != nil {
		return deliveryFailed(ctx, host, err)
	}
	// Nothing of the answer is used: what of it is read, up to the
	// client's bound, is read only so that the connection may be used
	// again, and an error reading it or closing it changes nothing of the
	// outcome, which the status gives.
	_, readErr := io.Copy(io.Discard, resp.Body)
	if err := errors.Join(readErr, resp.Body.Close()); err != nil {
		w.log.DebugContext(ctx, "an answer to a delivery could not be read to its end", "host", host)
	}
	code := strconv.Itoa(resp.StatusCode)
	switch federation.Answer(resp.StatusCode) {
	case federation.Delivered:
		return sentDelivered, nil
	case federation.Final:
		return sentRefused, fail(ErrRemoteInvalid, "refused a delivery for good: it answered "+code)
	case federation.Retry:
	}
	return sentRetry, fail(ErrRemoteUnavailable, "did not take a delivery: it answered "+code)
}

// deliveryFailed returns how a delivery to host whose request the client
// could not send, with err, ended: an address the guard refuses is
// refused for good, and anything else, a certificate that does not verify
// among them, may pass. err's text, which may hold the inbox's address,
// is not shown.
func deliveryFailed(ctx context.Context, host string, err error) (sent, error) {
	e := func(kind error, what string) error {
		return &remoteError{kind: kind, msg: serverName(host) + " " + what, cause: err}
	}
	_, untrusted := errors.AsType[*tls.CertificateVerificationError](err)
	switch {
	case ctx.Err() != nil:
		return sentRetry, e(ErrRemoteUnavailable, "was not reached: the delivery was stopped")
	case errors.Is(err, outbound.ErrAddressRefused):
		return sentNowhere, e(ErrRemoteInvalid, "has an inbox at an address Pisati does not connect to")
	case untrusted:
		return sentRetry, e(ErrRemoteUnavailable, "has a certificate Pisati does not trust now")
	case errors.Is(err, outbound.ErrTooManyRedirects):
		return sentRetry, e(ErrRemoteUnavailable, "answered a delivery with a redirect, which Pisati does not follow")
	}
	return sentRetry, e(ErrRemoteUnavailable, "could not be reached, or did not answer in time")
}

// recordDelivered records that host answered a delivery.
func (w *DeliverWorker) recordDelivered(ctx context.Context, host string) error {
	now := sql.NullInt64{Int64: w.clock().UnixMilli(), Valid: true}
	return w.recordHealth(ctx, host, func(q *storedb.Queries) error {
		return q.RecordDelivered(ctx, storedb.RecordDeliveredParams{Host: host, DeliveredAt: now})
	})
}

// recordFailed records that a delivery to host failed, now, on today's
// UTC day.
func (w *DeliverWorker) recordFailed(ctx context.Context, host string) error {
	at := w.clock()
	now := sql.NullInt64{Int64: at.UnixMilli(), Valid: true}
	day := sql.NullInt64{Int64: federation.FailingDay(at), Valid: true}
	return w.recordHealth(ctx, host, func(q *storedb.Queries) error {
		return q.RecordFailed(ctx, storedb.RecordFailedParams{Host: host, FailedAt: now, FailedDay: day})
	})
}

// recordHealth runs save, which saves the health of host, in a write
// transaction.
func (w *DeliverWorker) recordHealth(ctx context.Context, host string, save func(*storedb.Queries) error) error {
	return inTx(ctx, w.store, func(q *storedb.Queries, _ *opLog) error {
		if err := save(q); err != nil {
			return fmt.Errorf("the health of %s cannot be saved in the database: %w", serverName(host), err)
		}
		return nil
	})
}

// finish deletes the inbox row inbox, 0 for none, and the activity
// outbox once it has no inbox left, erasing a departed actor's key once
// it has nothing more to send, all in one write transaction.
func (w *DeliverWorker) finish(ctx context.Context, outbox, inbox int64) error {
	return inTx(ctx, w.store, func(q *storedb.Queries, _ *opLog) error {
		if inbox > 0 {
			if _, err := q.DeleteOutboxInbox(ctx, inbox); err != nil {
				return fmt.Errorf("a finished inbox cannot be deleted from the outbox: %w", err)
			}
		}
		row, err := q.OutboxByID(ctx, outbox)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("an activity cannot be read from the outbox: %w", err)
		}
		return finishOutbox(ctx, q, row.ID, row.ActorID)
	})
}
