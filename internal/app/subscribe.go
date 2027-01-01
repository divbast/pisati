// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/pisati-platform/pisati/internal/core/access"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/mailkit"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// MaxSubscribers is how many subscribers one blog keeps, waiting and
// confirmed: a subscription past it gets the answer any other does, and
// no message. It bounds one newsletter's sending.
const MaxSubscribers = 50_000

// nonceBytes is how long the nonce a confirmed subscriber's unsubscribe
// link is made from is.
const nonceBytes = 16

// SubscribeAnswer is what a subscription came to: *SubscribeSent, the one
// answer every address gets, whatever its state, the blog's or the
// window's; *SubscribeInvalid, what was typed being no address, which
// tells nothing of any state; and, for a member of a members-only site,
// *SubscribedMember, subscribed with the account's address,
// *SubscribeNeedsAddress, an account with no confirmed address, and
// *SubscribeMemberFull, a blog at MaxSubscribers. Each is a
// pointer type, so a value of the struct alone is no SubscribeAnswer.
//
//sumtype:decl
type SubscribeAnswer interface {
	subscribeAnswer()
}

// SubscribeSent is the answer to every subscription by address that is
// one, and to a member's that the blog does not take: a link may be on
// its way.
type SubscribeSent struct{}

// SubscribeInvalid is a subscription whose address is no address, for
// Reason, which is Malformed.
type SubscribeInvalid struct {
	Reason Reason
}

// SubscribedMember is a member subscribed with their account's confirmed
// address to Blog, now or before.
type SubscribedMember struct {
	Blog SubscribeBlog
}

// SubscribeNeedsAddress is a member whose account has no confirmed
// address to subscribe to Blog with.
type SubscribeNeedsAddress struct {
	Blog SubscribeBlog
}

// SubscribeMemberFull is a member not subscribed to Blog, which keeps
// MaxSubscribers already. A member is signed in, and the cap says nothing
// of any address, so they are told.
type SubscribeMemberFull struct {
	Blog SubscribeBlog
}

func (*SubscribeSent) subscribeAnswer()         {}
func (*SubscribeInvalid) subscribeAnswer()      {}
func (*SubscribedMember) subscribeAnswer()      {}
func (*SubscribeNeedsAddress) subscribeAnswer() {}
func (*SubscribeMemberFull) subscribeAnswer()   {}

// Each variant is a SubscribeAnswer as a pointer, and only as one.
var (
	_ SubscribeAnswer = (*SubscribeSent)(nil)
	_ SubscribeAnswer = (*SubscribeInvalid)(nil)
	_ SubscribeAnswer = (*SubscribedMember)(nil)
	_ SubscribeAnswer = (*SubscribeNeedsAddress)(nil)
	_ SubscribeAnswer = (*SubscribeMemberFull)(nil)
)

// SubscriptionView is what the page of a subscription's confirmation link
// shows: the address, and the title of the blog it subscribes to.
type SubscriptionView struct {
	Address, Blog string
}

// SubscribeBlog is a blog that offers subscriptions by address, as the
// page every subscription is answered with names it: its name, its
// title, and its owner's username.
type SubscribeBlog struct {
	Name         blog.Name
	Title, Owner string
}

// SubscriptionsDeps is what NewSubscriptions builds Subscriptions from.
// MailOn is whether the site sends mail; with it off, only Store is
// needed, no one subscribes and no link works. With it on, each other
// field is required: Keyring, which seals and opens addresses; Keys, by
// which an address is looked up and its window counted; Mail, which
// queues the confirmations; Clock; and Rand, which draws public IDs and
// nonces, safe for concurrent use as crypto/rand's Reader is.
type SubscriptionsDeps struct {
	MailOn  bool
	Store   *store.Store
	Keyring *crypto.Keyring
	Keys    MailKeys
	Mail    MailQueue
	Clock   func() time.Time
	Rand    io.Reader
}

// Subscriptions lets readers subscribe to a blog by email, with double
// opt-in: an address waits until the link mailed to it is opened and its
// page's button pressed, and is deleted when that has not happened within
// SubscribeLinkLife. On a members-only site only members subscribe, each
// with their account's confirmed address, at once.
//
// A subscription by address answers the same whatever the address's
// state, the blog's or its window's, and does the same database work up
// to its answer: one write transaction that writes the address's
// subscribe window, whatever else it does. Its methods are safe for
// concurrent use. The zero Subscriptions has no database: its methods
// return an error.
type Subscriptions struct {
	d SubscriptionsDeps
}

// NewSubscriptions returns the Subscriptions d describes, or an error
// naming each of d's fields that is missing.
func NewSubscriptions(d SubscriptionsDeps) (*Subscriptions, error) {
	var errs []error
	if d.Store.DB() == nil {
		errs = append(errs, errors.New("app.NewSubscriptions was given a store that store.Open did not return, "+bug))
	}
	if d.MailOn {
		for _, c := range []struct {
			missing bool
			what    string
		}{
			{d.Keyring == nil, "keyring"},
			{d.Keys.lookup == nil, "mail keys"},
			{!d.Mail.on, "mail queue that queues"},
			{d.Clock == nil, "clock"},
			{d.Rand == nil, "random source"},
		} {
			if c.missing {
				errs = append(errs, fmt.Errorf("app.NewSubscriptions was given no %s, %s", c.what, bug))
			}
		}
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &Subscriptions{d: d}, nil
}

// Made returns nil for Subscriptions that NewSubscriptions made, and an
// error for any other.
func (s *Subscriptions) Made() error {
	if s == nil || s.d.Store == nil {
		return errors.New("app.Subscriptions was used without app.NewSubscriptions, " + bug)
	}
	return nil
}

// MailOn reports whether the site sends mail, and so whether any blog
// offers subscriptions.
func (s *Subscriptions) MailOn() bool {
	return s != nil && s.d.MailOn
}

// subscribeGate returns the gate of the blog row, whose writer's account
// is in the state writer, on a site of set that sends mail when mailOn.
func subscribeGate(mailOn bool, set site.Settings, row storedb.Blog, writer string) (mail.Gate, error) {
	settings, err := mailSettingsOf(row)
	if err != nil {
		return mail.Gate{}, err
	}
	vis, ok := blog.ParseVisibility(row.Visibility)
	if !ok {
		return mail.Gate{}, errors.New("a blog in the database has a visibility that is not one, " + bug)
	}
	state, err := account.ParseState(writer)
	if err != nil {
		return mail.Gate{}, fmt.Errorf("a blog's writer's state in the database: %w", err)
	}
	standing, err := standingIn(row.Standing)
	if err != nil {
		return mail.Gate{}, err
	}
	return mail.Gate{
		Relay: mailOn, Site: set.Subscriptions, MembersOnly: set.MembersOnly == site.On, Blog: settings,
		Visibility: vis, Writer: state, Standing: standing,
	}, nil
}

// offeredBlog is a blog as a subscription reads it: its row, its owner's
// username, and how it offers subscriptions now.
type offeredBlog struct {
	row   storedb.Blog
	owner string
	offer mail.Offer
}

// blogIn returns the blog id through q, with how it offers subscriptions,
// and true; or false when there is none.
func (s *Subscriptions) blogIn(ctx context.Context, q *storedb.Queries, id account.PublicID) (offeredBlog, bool, error) {
	row, err := q.SubscribeBlog(ctx, id.String())
	if errors.Is(err, sql.ErrNoRows) {
		return offeredBlog{}, false, nil
	}
	if err != nil {
		return offeredBlog{}, false, fmt.Errorf("a blog cannot be read from the database: %w", err)
	}
	set, err := siteSettingsIn(ctx, q)
	if err != nil {
		return offeredBlog{}, false, err
	}
	g, err := subscribeGate(s.d.MailOn, set, row.Blog, row.WriterState)
	if err != nil {
		return offeredBlog{}, false, err
	}
	return offeredBlog{row: row.Blog, owner: row.WriterUsername, offer: mail.Offers(g)}, true, nil
}

// Offered returns the blog id, and true, while it offers subscriptions by
// address; false for a blog that does not, one of a members-only site
// among them, and for none.
func (s *Subscriptions) Offered(ctx context.Context, id account.PublicID) (SubscribeBlog, bool, error) {
	if err := s.Made(); err != nil || !s.d.MailOn {
		return SubscribeBlog{}, false, err
	}
	b, ok, err := s.blogIn(ctx, s.d.Store.Queries(), id)
	if err != nil || !ok || b.offer != mail.OfferByAddress {
		return SubscribeBlog{}, false, err
	}
	named, err := b.named()
	if err != nil {
		return SubscribeBlog{}, false, err
	}
	return named, true, nil
}

// named returns b as the pages that answer a subscription name it.
func (b offeredBlog) named() (SubscribeBlog, error) {
	name, err := blog.ParseName(b.row.Name)
	if err != nil {
		return SubscribeBlog{}, fmt.Errorf("a blog's name in the database: %w", err)
	}
	return SubscribeBlog{Name: name, Title: b.row.Title, Owner: b.owner}, nil
}

// Subscribe subscribes the address typed, as it was typed, to the blog
// id. What is no address is *SubscribeInvalid, Malformed, with nothing
// written. Every address is *SubscribeSent, once one write transaction has
// committed that writes the address's subscribe window and, by the
// address's state:
//   - a new one is stored waiting for SubscribeLinkLife, and its
//     confirmation is queued if the window lets one through;
//   - a waiting one has a new confirmation queued, and waits
//     SubscribeLinkLife from now, if the window lets one through;
//   - a confirmed one has nothing done;
//
// and nothing is done for a blog that does not offer subscriptions by
// address, one at MaxSubscribers for a new address, or none. It returns
// *NotFoundError with mail off.
func (s *Subscriptions) Subscribe(ctx context.Context, id account.PublicID, typed string) (SubscribeAnswer, error) {
	if err := s.Made(); err != nil {
		return nil, err
	}
	if !s.d.MailOn {
		return nil, &NotFoundError{}
	}
	addr, ok := typedAddress(typed)
	if !ok {
		return &SubscribeInvalid{Reason: Malformed}, nil
	}
	lookup := s.d.Keys.AddressLookup(addr)
	err := inTx(ctx, s.d.Store, func(q *storedb.Queries, ops *opLog) error {
		now := s.d.Clock()
		w, err := openWindow(ctx, q, mail.WindowSubscribe, lookup, now)
		if err != nil {
			return err
		}
		if err := s.subscribeIn(ctx, q, ops, id, addr, lookup, &w, now); err != nil {
			return err
		}
		return w.store(ctx, q, now)
	})
	if err != nil {
		return nil, err
	}
	return &SubscribeSent{}, nil
}

// subscribeIn does, through q, what Subscribe does for addr, whose keyed
// hash is lookup, by the state of the address and the blog id, counting
// in w each confirmation it queues.
func (s *Subscriptions) subscribeIn(ctx context.Context, q *storedb.Queries, ops *opLog, id account.PublicID,
	addr mailkit.Address, lookup []byte, w *window, now time.Time,
) error {
	b, ok, err := s.blogIn(ctx, q, id)
	if err != nil || !ok || b.offer != mail.OfferByAddress {
		return err
	}
	cur, err := q.SubscriberByLookup(ctx, storedb.SubscriberByLookupParams{BlogID: b.row.ID, Lookup: lookup})
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return s.newSubscriber(ctx, q, ops, b.row.ID, addr, lookup, w, now)
	case err != nil:
		return fmt.Errorf("a subscriber cannot be read from the database: %w", err)
	case cur.ConfirmedAt.Valid || !w.admits():
		return nil
	}
	w.take()
	// The link the new message carries says it works for three days, so
	// the subscription waits that long from now.
	if _, err := q.RenewSubscriber(ctx, storedb.RenewSubscriberParams{
		ExpiresAt: sql.NullInt64{Int64: now.Add(SubscribeLinkLife).UnixMilli(), Valid: true}, ID: cur.ID,
	}); err != nil {
		return fmt.Errorf("a subscriber's wait cannot be renewed in the database: %w", err)
	}
	return s.d.Mail.queue(ctx, q, ops, OutboxMessage{Kind: mail.KindSubscribeConfirm, Subscriber: cur.ID})
}

// newSubscriber stores addr, whose keyed hash is lookup, waiting as a
// subscriber of the blog blogID, unless the blog keeps MaxSubscribers
// already, and queues its confirmation if w lets one through.
func (s *Subscriptions) newSubscriber(ctx context.Context, q *storedb.Queries, ops *opLog, blogID int64,
	addr mailkit.Address, lookup []byte, w *window, now time.Time,
) error {
	n, err := q.CountSubscribers(ctx, blogID)
	if err != nil {
		return fmt.Errorf("a blog's subscribers cannot be counted in the database: %w", err)
	}
	if n >= MaxSubscribers {
		return nil
	}
	public, err := s.publicID()
	if err != nil {
		return err
	}
	id, err := q.InsertSubscriber(ctx, storedb.InsertSubscriberParams{
		PublicID: public.String(), BlogID: blogID, Lookup: lookup, CreatedAt: now.UnixMilli(),
		ExpiresAt: sql.NullInt64{Int64: now.Add(SubscribeLinkLife).UnixMilli(), Valid: true},
	})
	if err != nil {
		return fmt.Errorf("a subscriber cannot be stored in the database: %w", err)
	}
	sealed, err := s.d.Keyring.Seal([]byte(addr.String()), SubscriberAddressField().Assoc(id))
	if err != nil {
		return fmt.Errorf("a subscriber's address cannot be sealed: %w", err)
	}
	if err := q.SealSubscriber(ctx, storedb.SealSubscriberParams{Address: sealed, ID: id}); err != nil {
		return fmt.Errorf("a subscriber's address cannot be stored in the database: %w", err)
	}
	if !w.admits() {
		return nil
	}
	w.take()
	return s.d.Mail.queue(ctx, q, ops, OutboxMessage{Kind: mail.KindSubscribeConfirm, Subscriber: id})
}

// typedAddress returns the address typed is, once trimmed, and true; or
// false for text that is no address.
func typedAddress(typed string) (mailkit.Address, bool) {
	addr, err := mailkit.ParseAddress(strings.TrimSpace(typed))
	return addr, err == nil
}

// publicID returns a public ID drawn from the random source.
func (s *Subscriptions) publicID() (account.PublicID, error) {
	var b [16]byte
	if _, err := io.ReadFull(s.d.Rand, b[:]); err != nil {
		return account.PublicID{}, fmt.Errorf("the %d random bytes of a subscriber's public ID cannot be read: %w", len(b), err)
	}
	id, err := account.NewPublicID(b)
	if err != nil {
		return account.PublicID{}, fmt.Errorf("a subscriber's public ID cannot be made: %w", err)
	}
	return id, nil
}

// nonce returns nonceBytes drawn from the random source.
func (s *Subscriptions) nonce() ([]byte, error) {
	b := make([]byte, nonceBytes)
	if _, err := io.ReadFull(s.d.Rand, b); err != nil {
		return nil, fmt.Errorf("the %d random bytes of a subscriber's nonce cannot be read: %w", len(b), err)
	}
	return b, nil
}

// SubscribeMember subscribes the member sess is signed in as to the blog
// id, on a members-only site, with their account's confirmed address, in
// one write transaction: confirmed at once, with no message and no link.
// It returns *SubscribedMember for a member subscribed now or before,
// *SubscribeNeedsAddress for one whose account has no confirmed address,
// and *SubscribeSent, doing nothing, for a session that is not a member's
// and a blog that does not offer subscriptions to members, as for a blog
// that offers nothing. At MaxSubscribers no row is added, and it returns
// *SubscribeMemberFull. It returns *NotFoundError with mail off.
func (s *Subscriptions) SubscribeMember(ctx context.Context, sess Session, id account.PublicID) (SubscribeAnswer, error) {
	if err := s.Made(); err != nil {
		return nil, err
	}
	if !s.d.MailOn {
		return nil, &NotFoundError{}
	}
	m, ok := sess.Asker().(access.Member)
	if !ok {
		return &SubscribeSent{}, nil
	}
	var answer SubscribeAnswer
	err := inTx(ctx, s.d.Store, func(q *storedb.Queries, _ *opLog) error {
		var err error
		answer, err = s.memberIn(ctx, q, m.User, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return answer, nil
}

// memberIn does, through q, what SubscribeMember does for user.
func (s *Subscriptions) memberIn(ctx context.Context, q *storedb.Queries, user auth.UserID, id account.PublicID) (SubscribeAnswer, error) {
	b, ok, err := s.blogIn(ctx, q, id)
	if err != nil {
		return nil, err
	}
	if !ok || b.offer != mail.OfferToMembers {
		return &SubscribeSent{}, nil
	}
	named, err := b.named()
	if err != nil {
		return nil, err
	}
	if _, err := q.AccountAddress(ctx, int64(user)); errors.Is(err, sql.ErrNoRows) {
		return &SubscribeNeedsAddress{Blog: named}, nil
	} else if err != nil {
		return nil, fmt.Errorf("an account's address cannot be read from the database: %w", err)
	}
	member := sql.NullInt64{Int64: int64(user), Valid: true}
	switch _, err := q.MemberSubscriber(ctx, storedb.MemberSubscriberParams{BlogID: b.row.ID, UserID: member}); {
	case err == nil:
		return &SubscribedMember{Blog: named}, nil
	case !errors.Is(err, sql.ErrNoRows):
		return nil, fmt.Errorf("a member's subscription cannot be read from the database: %w", err)
	}
	n, err := q.CountSubscribers(ctx, b.row.ID)
	if err != nil {
		return nil, fmt.Errorf("a blog's subscribers cannot be counted in the database: %w", err)
	}
	if n >= MaxSubscribers {
		return &SubscribeMemberFull{Blog: named}, nil
	}
	public, err := s.publicID()
	if err != nil {
		return nil, err
	}
	nonce, err := s.nonce()
	if err != nil {
		return nil, err
	}
	if _, err := q.InsertMemberSubscriber(ctx, storedb.InsertMemberSubscriberParams{
		PublicID: public.String(), BlogID: b.row.ID, UserID: member, CreatedAt: s.d.Clock().UnixMilli(), Nonce: nonce,
	}); err != nil {
		return nil, fmt.Errorf("a member's subscription cannot be stored in the database: %w", err)
	}
	return &SubscribedMember{Blog: named}, nil
}

// confirmable returns what the link whose token is token confirms, with
// its subscriber's ID, if it still may be at now: the token is one, its
// subscriber waits, its link has not ended and its blog is not
// suspended; else false.
func (s *Subscriptions) confirmable(ctx context.Context, q *storedb.Queries, token string, now time.Time) (SubscriptionView, int64, bool, error) {
	t, ok := auth.ParseToken(token)
	if !ok {
		return SubscriptionView{}, 0, false, nil
	}
	d := t.Digest()
	row, err := q.SubscriberByConfirmToken(ctx, storedb.SubscriberByConfirmTokenParams{
		ConfirmToken: d[:], Now: sql.NullInt64{Int64: now.UnixMilli(), Valid: true},
	})
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return SubscriptionView{}, 0, false, nil
	case err != nil:
		return SubscriptionView{}, 0, false, fmt.Errorf("a subscription's link cannot be read from the database: %w", err)
	}
	sub, err := q.Subscriber(ctx, row.ID)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return SubscriptionView{}, 0, false, nil
	case err != nil:
		return SubscriptionView{}, 0, false, fmt.Errorf("a subscriber cannot be read from the database: %w", err)
	}
	if sub.ConfirmedAt.Valid || len(sub.Address) == 0 {
		return SubscriptionView{}, 0, false, nil
	}
	b, err := q.BlogByID(ctx, sub.BlogID)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return SubscriptionView{}, 0, false, nil
	case err != nil:
		return SubscriptionView{}, 0, false, fmt.Errorf("a blog cannot be read from the database: %w", err)
	}
	// A suspended blog's link answers as one whose blog is gone.
	if standing, err := standingIn(b.Standing); err != nil || !standing.Reaches() {
		return SubscriptionView{}, 0, false, err
	}
	plain, err := s.d.Keyring.Open(sub.Address, SubscriberAddressField().Assoc(sub.ID))
	if err != nil {
		return SubscriptionView{}, 0, false, fmt.Errorf("a subscriber's address cannot be opened: %w", err)
	}
	defer clear(plain)
	return SubscriptionView{Address: string(plain), Blog: b.Title}, sub.ID, true, nil
}

// Check returns what the page of the link whose token is token shows, and
// true; or false when the link does not work: mail is off, or it is
// wrong, used, ended or its subscriber gone. It reads, and changes
// nothing, so that a GET of the link, as a mail client's scanner makes,
// leaves it working.
func (s *Subscriptions) Check(ctx context.Context, token string) (SubscriptionView, bool, error) {
	if err := s.Made(); err != nil || !s.d.MailOn {
		return SubscriptionView{}, false, err
	}
	v, _, ok, err := s.confirmable(ctx, s.d.Store.Queries(), token, s.d.Clock())
	return v, ok, err
}

// Confirm confirms the subscription the link whose token is token names,
// as its page's button asks, in one write transaction: the subscriber is
// confirmed, given the nonce its unsubscribe link is made from, and its
// link and its end are cleared. It returns what the page then shows, and
// true; or false, changing nothing, when the link does not work, as Check
// says.
func (s *Subscriptions) Confirm(ctx context.Context, token string) (SubscriptionView, bool, error) {
	if err := s.Made(); err != nil || !s.d.MailOn {
		return SubscriptionView{}, false, err
	}
	var v SubscriptionView
	var done bool
	err := inTx(ctx, s.d.Store, func(q *storedb.Queries, _ *opLog) error {
		now := s.d.Clock()
		view, id, ok, err := s.confirmable(ctx, q, token, now)
		if err != nil || !ok {
			return err
		}
		nonce, err := s.nonce()
		if err != nil {
			return err
		}
		n, err := q.ConfirmSubscriber(ctx, storedb.ConfirmSubscriberParams{
			ConfirmedAt: sql.NullInt64{Int64: now.UnixMilli(), Valid: true}, Nonce: nonce, ID: id,
		})
		if err != nil {
			return fmt.Errorf("a subscriber cannot be confirmed in the database: %w", err)
		}
		v, done = view, n == 1
		return nil
	})
	if err != nil {
		return SubscriptionView{}, false, err
	}
	return v, done, nil
}
