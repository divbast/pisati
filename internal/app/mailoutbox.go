// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/riverqueue/river"

	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/jobs"
	"github.com/pisati-platform/pisati/internal/mailkit"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// How long each link a message carries works, from when it is sent, and
// how long a message waits to be sent before it is dropped. A message
// that carries a link that ends is dropped when its link would end, as a
// dead link is no use; every other is dropped a day after it was queued,
// as a day-old alert still is.
const (
	// ResetLinkLife is how long a reset link works.
	ResetLinkLife = 30 * time.Minute
	// AddressLinkLife is how long a new account address's confirmation
	// link works.
	AddressLinkLife = 24 * time.Hour
	// ReportLinkLife is how long the report link in the old address's
	// notice works, and how long after its confirmation a change can be
	// undone by it.
	ReportLinkLife = 7 * 24 * time.Hour
	// SubscribeLinkLife is how long a subscription's confirmation link
	// works; the subscription is deleted once it ends unconfirmed.
	SubscribeLinkLife = 72 * time.Hour
	// ReplyToLinkLife is how long a blog's reply-to confirmation link
	// works.
	ReplyToLinkLife = 72 * time.Hour
	// AccountMailLife is how long any other message waits to be sent.
	AccountMailLife = 24 * time.Hour
)

// mailLife returns how long after it is queued a message of kind k is
// dropped if it has not gone.
func mailLife(k mail.Kind) time.Duration {
	switch k {
	case mail.KindReset:
		return ResetLinkLife
	case mail.KindAddressConfirm:
		return AddressLinkLife
	case mail.KindSubscribeConfirm:
		return SubscribeLinkLife
	case mail.KindReplyToConfirm:
		return ReplyToLinkLife
	case mail.KindMethodChanged, mail.KindRecoveryUsed, mail.KindSecondStepFailed, mail.KindNewBrowser,
		mail.KindAdminReset, mail.KindAddressChanging, mail.KindAddressRemoved, mail.KindAddressTaken,
		mail.KindAddressReported, mail.KindBlogStanding, mail.KindTest, mail.KindNewsletter, mail.KindAdminMessage,
		mail.KindAdminDigest, mail.KindTokenMade:
	}
	return AccountMailLife
}

// MailOptions are how the site sends mail: whether it does at all,
// which is whether smtp.host is set; the address mail comes from; the
// site's address, which every link starts with; the relay's host and
// port, which the operator's log names; and the most messages a minute.
type MailOptions struct {
	On        bool
	Sender    mailkit.Address
	Base      config.BaseURL
	RelayHost string
	RelayPort int
	Rate      int
}

// OutboxMessage is an account or blog message to queue: its kind, and
// what it is about, by internal ID, 0 for none. Which it names is its
// kind's to say:
//   - the security notices, the alerts, a reset link and the
//     address-taken notice name the account (User); the message of a
//     notice names the notice too (Notice), whose withdrawal deletes it;
//   - an admin reset names the account, with Detail what it reset, as
//     ResetKind.String spells it;
//   - an address's confirmation, the old address's notice and a removed
//     address's notice name the change (Change);
//   - an address-reported message names the admin it goes to (User) and
//     the change reported (Change), which must outlive it: deleting the
//     change deletes the message;
//   - an admin digest names the admin it goes to (User), with Detail the
//     two counts it tells of, as AdminDigest spells them;
//   - a subscription's confirmation names the subscriber (Subscriber):
//     one whose blog no longer offers subscriptions by address when it is
//     sent is not sent;
//   - a reply-to confirmation names the blog (Blog), with Detail the
//     address it asks to confirm, as MailKeys.AddressLookup gives it, in
//     hex: one the writer has changed when it is sent is not sent, as the
//     new address has a message of its own;
//   - a blog's standing changed names its writer (User) and the blog
//     (Blog), with Detail the standing it was given, as blog.Standing
//     spells it: one the blog no longer has when it is sent is not sent,
//     as a later change's message tells its writer;
//   - a token made names its account (User), with Detail the token's
//     public ID: one whose token is gone when it is sent is not sent.
//
// NotBefore holds it back until then; the zero time sends it at once. It
// is dropped all the same at its cut-off, counted from when it is queued.
type OutboxMessage struct {
	Kind                                   mail.Kind
	User                                   auth.UserID
	Change, Subscriber, Blog, Post, Notice int64
	Detail                                 string
	NotBefore                              time.Time
}

// MailQueue queues account and blog messages, each a row of the outbox
// written in the transaction of the change that causes it, and the job
// that sends them once that transaction has committed. Make one with
// NewMailQueue. The zero MailQueue is mail off: it queues nothing.
type MailQueue struct {
	on    bool
	store *store.Store
	jobs  Jobs
	clock func() time.Time
	log   *slog.Logger
}

// MailQueueDeps is what NewMailQueue builds a MailQueue from: On, whether
// mail is on; the store whose outbox it writes; Jobs, which queues the
// job that sends the messages once the change has committed, or nil for a
// command that runs no jobs, whose messages the next sweep of pisati
// serve sends, within 10 minutes; Clock; and Log, the operator's log.
type MailQueueDeps struct {
	On    bool
	Store *store.Store
	Jobs  Jobs
	Clock func() time.Time
	Log   *slog.Logger
}

// NewMailQueue returns the MailQueue d describes, or an error naming each
// of d's fields that is missing: with mail off, it needs none of them.
func NewMailQueue(d MailQueueDeps) (MailQueue, error) {
	if !d.On {
		return MailQueue{}, nil
	}
	var errs []error
	if d.Store.DB() == nil {
		errs = append(errs, errors.New("app.NewMailQueue was given a store that store.Open did not return, "+bug))
	}
	if d.Clock == nil {
		errs = append(errs, errors.New("app.NewMailQueue was given no clock, "+bug))
	}
	if d.Log == nil {
		errs = append(errs, errors.New("app.NewMailQueue was given no logger, "+bug))
	}
	if err := errors.Join(errs...); err != nil {
		return MailQueue{}, err
	}
	return MailQueue{on: true, store: d.Store, jobs: d.Jobs, clock: d.Clock, log: d.Log}, nil
}

// waitsForSweepMsg is what the operator's log is told when the job that
// sends a message just queued could not be queued: the message waits for
// the next sweep.
const waitsForSweepMsg = "a message waits for the next sweep, as the job that sends it could not be queued"

// queue writes m to the outbox through q, the transaction of the change
// that causes it, when mail is on and its recipient, as the database
// holds it now, receives its kind (mail.Receives); otherwise it writes
// nothing. The row is due at m.NotBefore, or now, and dropped at its
// kind's cut-off from now. Once the transaction has committed, ops
// queues the job that sends it, in a transaction of its own; when that
// fails, the error is logged once, and the next sweep queues the job.
func (m MailQueue) queue(ctx context.Context, q *storedb.Queries, ops *opLog, msg OutboxMessage) error {
	if !m.on {
		return nil
	}
	if !outboxKind(msg.Kind) {
		return fmt.Errorf("a message of kind %q cannot be queued in the outbox, %s", msg.Kind, bug)
	}
	refs := outboxRefs{
		kind: msg.Kind, user: int64(msg.User), change: msg.Change, subscriber: msg.Subscriber, blog: msg.Blog,
		post: msg.Post, notice: msg.Notice, detail: msg.Detail,
	}
	to, ok, err := resolveRecipient(ctx, q, refs)
	if err != nil || !ok || !mail.Receives(msg.Kind, to.state, to.confirmation) {
		return err
	}
	now := m.clock()
	cutoff := now.Add(mailLife(msg.Kind))
	next := now
	if msg.NotBefore.After(now) {
		next = msg.NotBefore
	}
	if next.After(cutoff) {
		return fmt.Errorf("a message of kind %q was to wait past its cut-off, %s", msg.Kind, bug)
	}
	if _, err := q.InsertMailOutbox(ctx, storedb.InsertMailOutboxParams{
		Kind: msg.Kind.String(), UserID: nullID(int64(msg.User)), ChangeID: nullID(msg.Change),
		SubscriberID: nullID(msg.Subscriber), BlogID: nullID(msg.Blog), PostID: nullID(msg.Post),
		NoticeID: nullID(msg.Notice), Detail: msg.Detail, CreatedAt: now.UnixMilli(), CutoffAt: cutoff.UnixMilli(),
		NextAt: next.UnixMilli(),
	}); err != nil {
		return fmt.Errorf("a message cannot be queued in the database's outbox: %w", err)
	}
	if m.jobs != nil {
		ops.add(func(ctx context.Context) {
			if err := queueDispatch(ctx, m.store, m.jobs); err != nil {
				m.log.WarnContext(ctx, waitsForSweepMsg, "error", err)
			}
		})
	}
	return nil
}

// outboxKind reports whether k is a kind the outbox holds: account and
// blog mail, never bulk mail.
func outboxKind(k mail.Kind) bool {
	switch k.Group() {
	case mail.GroupSecurity, mail.GroupService, mail.GroupBlog:
		return true
	case mail.GroupBulk:
	}
	return false
}

// nullID returns id as a column that is NULL for 0.
func nullID(id int64) sql.NullInt64 {
	return sql.NullInt64{Int64: id, Valid: id != 0}
}

// DispatchArgs are the arguments of the job that sends the account and
// blog messages that are due, on the mail queue. It is queued once while
// one waits.
type DispatchArgs struct{}

// Kind returns mail-dispatch, the kind River runs DispatchWorker for.
func (DispatchArgs) Kind() string { return "mail-dispatch" }

// InsertOpts puts the job on the mail queue.
func (DispatchArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: jobs.QueueMail}
}

// WaitingOnce marks the job as queued once while one waits.
func (DispatchArgs) WaitingOnce() {}

// RunsSoonest has a job queued for now replace one the dispatcher queued
// for later, as for its next message's retry, so that a message queued
// meanwhile, a reset link among them, is sent at once.
func (DispatchArgs) RunsSoonest() {}

// QueueMailDispatch queues the job that sends the messages that are due,
// through j, in a transaction of s of its own, unless one waits already:
// as pisati serve does once as it starts.
func QueueMailDispatch(ctx context.Context, s *store.Store, j Jobs) error {
	if s.DB() == nil || j == nil {
		return errors.New("app.QueueMailDispatch was given no store or no jobs, " + bug)
	}
	return queueDispatch(ctx, s, j)
}

// queueDispatch queues DispatchArgs through j in a transaction of s.
func queueDispatch(ctx context.Context, s *store.Store, j Jobs) error {
	return s.InSQLTx(ctx, func(tx *sql.Tx, _ *storedb.Queries) error {
		_, err := j.InsertTx(ctx, tx, DispatchArgs{})
		return err
	})
}

// outboxRefs is what an outbox message is about, by internal ID, 0 for
// none, and its detail.
type outboxRefs struct {
	kind                                         mail.Kind
	user, change, subscriber, blog, post, notice int64
	detail                                       string
}

// refsOf returns what row is about.
func refsOf(k mail.Kind, row storedb.MailOutbox) outboxRefs {
	return outboxRefs{
		kind: k, user: row.UserID.Int64, change: row.ChangeID.Int64, subscriber: row.SubscriberID.Int64,
		blog: row.BlogID.Int64, post: row.PostID.Int64, notice: row.NoticeID.Int64, detail: row.Detail,
	}
}

// recipient is who a message goes to, as the database holds it now: the
// state of the account whose mail it is, or of the blog's owner for a
// blog's mail; whether the address is confirmed; the address, sealed, with
// what it is sealed for; the log keys that name the recipient; and what
// the message's text names of the account, the change and the blog.
type recipient struct {
	state        account.State
	confirmation mail.Confirmation
	sealed       []byte
	assoc        []byte
	who          []any
	account      storedb.AccountByIDRow
	change       storedb.AddressChangeRow
	blog         storedb.Blog
	subscriber   int64
}

// resolveRecipient returns who a message about refs goes to, and true; or
// false when it goes to no one now: what it is about is gone, the account
// has no confirmed address, or the address it asks to confirm is
// confirmed already.
func resolveRecipient(ctx context.Context, q *storedb.Queries, refs outboxRefs) (recipient, bool, error) {
	switch refs.kind {
	case mail.KindMethodChanged, mail.KindRecoveryUsed, mail.KindSecondStepFailed, mail.KindNewBrowser,
		mail.KindAdminReset, mail.KindReset, mail.KindAddressTaken, mail.KindAddressReported, mail.KindAdminDigest:
		return accountRecipient(ctx, q, refs)
	case mail.KindAddressConfirm, mail.KindAddressChanging, mail.KindAddressRemoved:
		return changeRecipient(ctx, q, refs)
	case mail.KindSubscribeConfirm:
		return subscriberRecipient(ctx, q, refs)
	case mail.KindReplyToConfirm:
		return replyToRecipient(ctx, q, refs)
	case mail.KindBlogStanding:
		return standingRecipient(ctx, q, refs)
	case mail.KindTokenMade:
		return tokenRecipient(ctx, q, refs)
	case mail.KindTest:
		if refs.post == 0 {
			return recipient{}, false, unbuildablef("a test of a newsletter names no post, %s", bug)
		}
		// A test is sent in its blog's name, which a suspended blog
		// sends nothing in.
		f, ok, err := readNewsletterFacts(ctx, q, refs.post)
		if err != nil || !ok || !f.standing.Reaches() {
			return recipient{}, false, err
		}
		return accountRecipient(ctx, q, refs)
	case mail.KindNewsletter, mail.KindAdminMessage:
	}
	return recipient{}, false, unbuildablef("a message of kind %q is not one the outbox sends, %s", refs.kind, bug)
}

// accountRecipient returns the account refs.user, at its confirmed
// address.
func accountRecipient(ctx context.Context, q *storedb.Queries, refs outboxRefs) (recipient, bool, error) {
	if refs.user == 0 {
		return recipient{}, false, unbuildablef("a message of kind %q names no account, %s", refs.kind, bug)
	}
	r, ok, err := mailAccount(ctx, q, refs.user)
	if err != nil || !ok {
		return recipient{}, false, err
	}
	addr, err := q.AccountAddress(ctx, refs.user)
	if errors.Is(err, sql.ErrNoRows) {
		return recipient{}, false, nil
	}
	if err != nil {
		return recipient{}, false, fmt.Errorf("an account's address cannot be read from the database: %w", err)
	}
	r.confirmation, r.sealed, r.assoc = mail.Confirmed, addr.Address, AccountAddressField().Assoc(refs.user)
	return r, true, nil
}

// mailAccount returns the account id, its state and the log keys naming it,
// and true; or false when it is gone.
func mailAccount(ctx context.Context, q *storedb.Queries, id int64) (recipient, bool, error) {
	row, err := q.AccountByID(ctx, storedb.AccountByIDParams{ID: id})
	if errors.Is(err, sql.ErrNoRows) {
		return recipient{}, false, nil
	}
	if err != nil {
		return recipient{}, false, fmt.Errorf("an account cannot be read from the database: %w", err)
	}
	state, err := account.ParseState(row.State)
	if err != nil {
		return recipient{}, false, unbuildablef("an account in the database has a state that is not one: %w", err)
	}
	return recipient{state: state, account: row, who: []any{"account", row.PublicID}}, true, nil
}

// changeRecipient returns the address the change refs.change moves to,
// for its confirmation, or the one it moves from, for the old address's
// notice; or false for a change a report has ended.
func changeRecipient(ctx context.Context, q *storedb.Queries, refs outboxRefs) (recipient, bool, error) {
	if refs.change == 0 {
		return recipient{}, false, unbuildablef("a message of kind %q names no address change, %s", refs.kind, bug)
	}
	ch, err := q.AddressChange(ctx, refs.change)
	if errors.Is(err, sql.ErrNoRows) {
		return recipient{}, false, nil
	}
	if err != nil {
		return recipient{}, false, fmt.Errorf("an address change cannot be read from the database: %w", err)
	}
	r, ok, err := mailAccount(ctx, q, ch.UserID)
	if err != nil || !ok {
		return recipient{}, false, err
	}
	if ch.EndedAt.Valid {
		// A report ended the change: its links never work again.
		return recipient{}, false, nil
	}
	r.change = ch
	if refs.kind == mail.KindAddressConfirm {
		if ch.ConfirmedAt.Valid || len(ch.NewAddress) == 0 {
			return recipient{}, false, nil
		}
		r.confirmation, r.sealed, r.assoc = mail.Unconfirmed, ch.NewAddress, NewAddressField().Assoc(ch.ID)
		return r, true, nil
	}
	if len(ch.OldAddress) == 0 {
		return recipient{}, false, nil
	}
	// The old address was the account's confirmed address until the
	// change.
	r.confirmation, r.sealed, r.assoc = mail.Confirmed, ch.OldAddress, OldAddressField().Assoc(ch.ID)
	return r, true, nil
}

// subscriberRecipient returns the address of the subscriber
// refs.subscriber, while it waits for its confirmation, with the state of
// its blog's owner; or false when its blog does not offer subscriptions by
// address now, as one suspended, private, or with its newsletter off.
func subscriberRecipient(ctx context.Context, q *storedb.Queries, refs outboxRefs) (recipient, bool, error) {
	if refs.subscriber == 0 {
		return recipient{}, false, unbuildablef("a message of kind %q names no subscriber, %s", refs.kind, bug)
	}
	sub, err := q.Subscriber(ctx, refs.subscriber)
	if errors.Is(err, sql.ErrNoRows) {
		return recipient{}, false, nil
	}
	if err != nil {
		return recipient{}, false, fmt.Errorf("a subscriber cannot be read from the database: %w", err)
	}
	if sub.ConfirmedAt.Valid || len(sub.Address) == 0 {
		return recipient{}, false, nil
	}
	r, ok, err := reachingBlogOwner(ctx, q, sub.BlogID)
	if err != nil || !ok {
		return recipient{}, false, err
	}
	set, err := siteSettingsIn(ctx, q)
	if err != nil {
		return recipient{}, false, err
	}
	g, err := subscribeGate(true, set, r.blog, r.account.State)
	if err != nil {
		return recipient{}, false, unbuildable{err: err}
	}
	if mail.Offers(g) != mail.OfferByAddress {
		return recipient{}, false, nil
	}
	r.confirmation, r.sealed, r.assoc = mail.Unconfirmed, sub.Address, SubscriberAddressField().Assoc(sub.ID)
	r.who, r.subscriber = []any{"subscriber", sub.PublicID}, sub.ID
	return r, true, nil
}

// replyToRecipient returns the reply-to address of the blog refs.blog,
// while it waits for its confirmation, with the state of its owner; or
// false while the blog is suspended.
func replyToRecipient(ctx context.Context, q *storedb.Queries, refs outboxRefs) (recipient, bool, error) {
	if refs.blog == 0 {
		return recipient{}, false, unbuildablef("a message of kind %q names no blog, %s", refs.kind, bug)
	}
	rt, err := q.BlogReplyTo(ctx, refs.blog)
	if errors.Is(err, sql.ErrNoRows) {
		return recipient{}, false, nil
	}
	if err != nil {
		return recipient{}, false, fmt.Errorf("a blog's reply-to address cannot be read from the database: %w", err)
	}
	if rt.ConfirmedAt.Valid {
		return recipient{}, false, nil
	}
	r, ok, err := reachingBlogOwner(ctx, q, refs.blog)
	if err != nil || !ok {
		return recipient{}, false, err
	}
	r.confirmation, r.sealed, r.assoc = mail.Unconfirmed, rt.Address, ReplyToField().Assoc(refs.blog)
	r.who = []any{"blog", r.blog.PublicID}
	return r, true, nil
}

// tokenRecipient returns the account refs.user, at its confirmed
// address; or false when it has no token whose public ID is refs.detail,
// as one deleted with its account, or swept.
func tokenRecipient(ctx context.Context, q *storedb.Queries, refs outboxRefs) (recipient, bool, error) {
	_, err := q.TokenOfUser(ctx, storedb.TokenOfUserParams{PublicID: refs.detail, UserID: refs.user})
	if errors.Is(err, sql.ErrNoRows) {
		return recipient{}, false, nil
	}
	if err != nil {
		return recipient{}, false, fmt.Errorf("a token cannot be read from the database: %w", err)
	}
	return accountRecipient(ctx, q, refs)
}

// standingRecipient returns the writer of the blog refs.blog, at their
// confirmed address, with the blog; or false when the blog no longer has
// the standing refs.detail names, as a later change's message tells.
func standingRecipient(ctx context.Context, q *storedb.Queries, refs outboxRefs) (recipient, bool, error) {
	if refs.blog == 0 {
		return recipient{}, false, unbuildablef("a message of kind %q names no blog, %s", refs.kind, bug)
	}
	owner, ok, err := blogOwner(ctx, q, refs.blog)
	if err != nil || !ok || owner.blog.Standing != refs.detail {
		return recipient{}, false, err
	}
	r, ok, err := accountRecipient(ctx, q, outboxRefs{kind: refs.kind, user: owner.blog.UserID})
	if err != nil || !ok {
		return recipient{}, false, err
	}
	r.blog = owner.blog
	return r, true, nil
}

// reachingBlogOwner returns, as blogOwner does, the blog id with its
// owner's account, and true; or false when either is gone, or the blog's
// standing reaches no one, so that nothing is sent in its name.
func reachingBlogOwner(ctx context.Context, q *storedb.Queries, id int64) (recipient, bool, error) {
	r, ok, err := blogOwner(ctx, q, id)
	if err != nil || !ok {
		return recipient{}, false, err
	}
	standing, err := standingIn(r.blog.Standing)
	if err != nil {
		return recipient{}, false, unbuildable{err: err}
	}
	if !standing.Reaches() {
		return recipient{}, false, nil
	}
	return r, true, nil
}

// blogOwner returns the blog id with its owner's account, and true; or
// false when either is gone.
func blogOwner(ctx context.Context, q *storedb.Queries, id int64) (recipient, bool, error) {
	b, err := q.BlogByID(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return recipient{}, false, nil
	}
	if err != nil {
		return recipient{}, false, fmt.Errorf("a blog cannot be read from the database: %w", err)
	}
	r, ok, err := mailAccount(ctx, q, b.UserID)
	if err != nil || !ok {
		return recipient{}, false, err
	}
	r.blog = b
	return r, true, nil
}
