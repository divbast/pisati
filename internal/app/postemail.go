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

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// testSubjectPrefix goes before the subject of a test of a newsletter.
const testSubjectPrefix = "[Test] "

// PostEmailState is where a post stands with its newsletter, as its email
// page tells. The zero PostEmailState is unspecified.
type PostEmailState uint8

// The states.
const (
	// PostEmailNotYet is a post not yet public: its newsletter is queued
	// when it first is.
	PostEmailNotYet PostEmailState = iota + 1
	// PostEmailNever is a post that was public before its blog could send
	// a newsletter: it is queued none.
	PostEmailNever
	// PostEmailWaiting is a newsletter held until its time.
	PostEmailWaiting
	// PostEmailSending is a newsletter going out.
	PostEmailSending
	// PostEmailSent is a newsletter that went to all its subscribers.
	PostEmailSent
	// PostEmailPartly is a newsletter that went to some of them.
	PostEmailPartly
	// PostEmailDropped is a newsletter that went to none.
	PostEmailDropped
)

// SkipOpen reports whether a post in state st may still be marked not to
// be emailed: until its newsletter leaves its hold.
func (st PostEmailState) SkipOpen() bool {
	return st == PostEmailNotYet || st == PostEmailWaiting
}

// PostEmailView is what a post's email page shows: where the post stands
// (State); when its newsletter goes, for one that waits (At); how many
// subscribers it went to (Sent) of how many it was for (Total); why not
// all, for one that did not go to everyone (Reason); whether its writer
// chose not to email it (Skip); whether the writer has an address to send
// a test to (CanTest), which is Address; and its title, "" for none.
type PostEmailView struct {
	State       PostEmailState
	At          time.Time
	Sent, Total int
	Dropped     int
	Reason      mail.DropReason
	Skip        bool
	CanTest     bool
	Address     string
	Title       string
}

// PostEmailDeps is what NewPostEmail builds PostEmail from. MailOn is
// whether the site sends mail; with it off, only Store is needed, and
// PostEmail shows no page. With it on, each other field is required:
// Keyring, which opens the writer's address; Keys, which look the writer
// up for the limit on tests; Mail, which queues a test; and Clock.
type PostEmailDeps struct {
	MailOn  bool
	Store   *store.Store
	Keyring *crypto.Keyring
	Keys    MailKeys
	Mail    MailQueue
	Clock   func() time.Time
}

// PostEmail shows a post's email page to its writer, who may mark the post
// not to be emailed while its newsletter waits, and send themselves a test
// of it. Its methods are safe for concurrent use. The zero PostEmail has
// no database: its methods return an error.
type PostEmail struct {
	d PostEmailDeps
}

// NewPostEmail returns the PostEmail d describes, or an error naming each
// of d's fields that is missing.
func NewPostEmail(d PostEmailDeps) (*PostEmail, error) {
	var errs []error
	if d.Store.DB() == nil {
		errs = append(errs, errors.New("app.NewPostEmail was given a store that store.Open did not return, "+bug))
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
		} {
			if c.missing {
				errs = append(errs, fmt.Errorf("app.NewPostEmail was given no %s, %s", c.what, bug))
			}
		}
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &PostEmail{d: d}, nil
}

// Made returns nil for a PostEmail that NewPostEmail made, and an error
// for any other.
func (e *PostEmail) Made() error {
	if e == nil || e.d.Store == nil {
		return errors.New("app.PostEmail was used without app.NewPostEmail, " + bug)
	}
	return nil
}

// MailOn reports whether the site sends mail, and so whether the page is
// offered.
func (e *PostEmail) MailOn() bool {
	return e != nil && e.d.MailOn
}

// post returns the post id of s's account, through q, when mail is on and
// it is a post, not a page: *NotFoundError for mail off, a page, a post of
// another account and none; ownedPost's other errors.
func (e *PostEmail) post(ctx context.Context, q *storedb.Queries, s Session, id account.PublicID) (storedb.OwnedPostRow, error) {
	if err := e.Made(); err != nil {
		return storedb.OwnedPostRow{}, err
	}
	if !e.d.MailOn {
		return storedb.OwnedPostRow{}, &NotFoundError{}
	}
	row, err := ownedPost(ctx, q, s, id)
	if err != nil {
		return storedb.OwnedPostRow{}, err
	}
	if row.Kind != post.KindPost.String() {
		return storedb.OwnedPostRow{}, &NotFoundError{}
	}
	return row, nil
}

// Show returns what the email page of the post id shows, as the database
// holds it now. It returns *NotFoundError for mail off, a page, a post of
// another account, and none.
func (e *PostEmail) Show(ctx context.Context, s Session, id account.PublicID) (PostEmailView, error) {
	if err := e.Made(); err != nil {
		return PostEmailView{}, err
	}
	var v PostEmailView
	err := e.d.Store.InReadTx(ctx, func(q *storedb.Queries) error {
		row, err := e.post(ctx, q, s, id)
		if err != nil {
			return err
		}
		v.Title = row.Title
		skip, err := q.PostMailSkip(ctx, row.ID)
		if err != nil {
			return fmt.Errorf("a post's choice not to email it cannot be read from the database: %w", err)
		}
		v.Skip = skip == 1
		if err := e.state(ctx, q, row, &v); err != nil {
			return err
		}
		acct, err := writerOf(s)
		if err != nil {
			return err
		}
		return e.address(ctx, q, acct.ID, &v)
	})
	if err != nil {
		return PostEmailView{}, err
	}
	return v, nil
}

// state sets, through q, the state of row's newsletter in v.
func (e *PostEmail) state(ctx context.Context, q *storedb.Queries, row storedb.OwnedPostRow, v *PostEmailView) error {
	m, err := q.MailingOfPost(ctx, sql.NullInt64{Int64: row.ID, Valid: true})
	if errors.Is(err, sql.ErrNoRows) {
		v.State = PostEmailNotYet
		if row.FirstPublicAt.Valid {
			v.State = PostEmailNever
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("a post's newsletter cannot be read from the database: %w", err)
	}
	v.At, v.Sent, v.Total, v.Dropped = time.UnixMilli(m.DueAt), int(m.Sent), int(m.Total), int(m.Dropped)
	v.Reason, _ = mail.ParseDropReason(m.Reason)
	switch mailingState(m.State) {
	case mailingWaiting:
		v.State = PostEmailWaiting
	case mailingSending:
		v.State = PostEmailSending
	case mailingSent:
		v.State = PostEmailSent
	case mailingPartly:
		v.State = PostEmailPartly
	case mailingDropped:
		v.State = PostEmailDropped
	default:
		return fmt.Errorf("a post's newsletter in the database has the state %q, which is none, %s", m.State, bug)
	}
	return nil
}

// address sets, through q, the writer's confirmed address in v, when
// they have one.
func (e *PostEmail) address(ctx context.Context, q *storedb.Queries, user auth.UserID, v *PostEmailView) error {
	a, err := q.AccountAddress(ctx, int64(user))
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("an account's address cannot be read from the database: %w", err)
	}
	plain, err := e.d.Keyring.Open(a.Address, AccountAddressField().Assoc(int64(user)))
	if err != nil {
		return fmt.Errorf("an account's address cannot be opened: %w", err)
	}
	v.Address, v.CanTest = string(plain), true
	clear(plain)
	return nil
}

// EmailChoice is the writer's choice whether a post is emailed.
type EmailChoice bool

// The two choices: email the post, or skip it.
const (
	EmailSent    EmailChoice = false
	EmailSkipped EmailChoice = true
)

// SetSkip stores whether the writer chose not to email the post id, in one
// write transaction. It returns Show's errors, and *ConflictError once its
// newsletter has left its hold: sending, or ended, or wrapping
// ErrBlogSuspended for a post of a suspended blog.
func (e *PostEmail) SetSkip(ctx context.Context, s Session, id account.PublicID, skip EmailChoice) error {
	if err := e.Made(); err != nil {
		return err
	}
	return e.d.Store.InTx(ctx, func(q *storedb.Queries) error {
		row, err := e.post(ctx, q, s, id)
		if err != nil {
			return err
		}
		if err := writable(row.BlogStanding); err != nil {
			return err
		}
		m, err := q.MailingOfPost(ctx, sql.NullInt64{Int64: row.ID, Valid: true})
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("a post's newsletter cannot be read from the database: %w", err)
		}
		if err == nil && mailingState(m.State) != mailingWaiting {
			return &ConflictError{}
		}
		n := int64(0)
		if skip == EmailSkipped {
			n = 1
		}
		if _, err := q.SetPostMailSkip(ctx, storedb.SetPostMailSkipParams{MailSkip: n, ID: row.ID}); err != nil {
			return fmt.Errorf("a post's choice not to email it cannot be stored in the database: %w", err)
		}
		return nil
	})
}

// Test queues a test of the newsletter of the post id to the writer's own
// confirmed address: the newsletter as it would go to subscribers, from the
// post's public revision, or from its newest when it has none, so that a
// draft saved can be tried. At most 5 go in an hour, however many posts
// (mail.WindowTest). It returns Show's errors; *InvalidError of FieldEmail
// with Required for a writer with no confirmed address; *ConflictError for
// a post with no saved revision to send, or wrapping ErrBlogSuspended for
// a post of a suspended blog; and *RateLimitedError past the limit, which
// stores nothing.
func (e *PostEmail) Test(ctx context.Context, s Session, id account.PublicID) error {
	if err := e.Made(); err != nil {
		return err
	}
	acct, err := writerOf(s)
	if err != nil {
		return err
	}
	return inTx(ctx, e.d.Store, func(q *storedb.Queries, ops *opLog) error {
		row, err := e.post(ctx, q, s, id)
		if err != nil {
			return err
		}
		// A suspended blog sends nothing, not even to its writer.
		if err := writable(row.BlogStanding); err != nil {
			return err
		}
		if _, err := q.AccountAddress(ctx, int64(acct.ID)); errors.Is(err, sql.ErrNoRows) {
			return &InvalidError{Field: FieldEmail, Reason: Required}
		} else if err != nil {
			return fmt.Errorf("an account's address cannot be read from the database: %w", err)
		}
		if _, ok, err := readTestFacts(ctx, q, row.ID); err != nil {
			return err
		} else if !ok {
			return &ConflictError{}
		}
		now := e.d.Clock()
		w, err := openWindow(ctx, q, mail.WindowTest, e.d.Keys.Lookup(LookupUser, []byte(acct.PublicID.String())), now)
		if err != nil {
			return err
		}
		if !w.admits() {
			_, span := mail.WindowTest.Limit()
			return &RateLimitedError{RetryAfter: time.UnixMilli(w.start).Add(span).Sub(now)}
		}
		w.take()
		if err := w.store(ctx, q, now); err != nil {
			return err
		}
		return e.d.Mail.queue(ctx, q, ops, OutboxMessage{Kind: mail.KindTest, User: acct.ID, Post: row.ID})
	})
}

// readTestFacts reads, through q, the post id and its blog as a test of
// its newsletter reads them, and true: as readNewsletterFacts does, except
// that a post with no public revision is read from its newest; or false
// when the post, its blog or its owner is gone, or the post has no
// revision.
func readTestFacts(ctx context.Context, q *storedb.Queries, id int64) (newsletterFacts, bool, error) {
	f, ok, err := readNewsletterFacts(ctx, q, id)
	if err != nil || !ok || f.post.HTML.Valid {
		return f, ok, err
	}
	rev, err := q.NewestRevision(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return newsletterFacts{}, false, nil
	}
	if err != nil {
		return newsletterFacts{}, false, fmt.Errorf("a post's newest revision cannot be read from the database: %w", err)
	}
	f.post.Title = sql.NullString{String: rev.Title, Valid: true}
	f.post.HTML = sql.NullString{String: rev.HTML, Valid: true}
	f.post.ExcerptHTML = rev.ExcerptHTML
	f.post.Lang = sql.NullString{String: rev.Lang, Valid: true}
	f.post.Dir = sql.NullString{String: rev.Dir, Valid: true}
	return f, true, nil
}

// testMessage returns what a test of a newsletter, row, to its post's
// writer, to, is made from: the snapshot of the post, as subscribers get
// it, the unsubscribe link of a subscriber that is none, and [Test]
// before the subject.
func (w *DispatchWorker) testMessage(ctx context.Context, q *storedb.Queries, row storedb.MailOutbox, to recipient,
) (builder, error) {
	f, ok, err := readTestFacts(ctx, q, row.PostID.Int64)
	if err != nil {
		return builder{}, err
	}
	if !ok {
		return builder{}, unbuildablef("a test of a newsletter names a post with nothing to send, %s", bug)
	}
	if f.blog.UserID != to.account.ID {
		return builder{}, unbuildablef("a test of a newsletter goes to an account that is not its post's writer's, %s", bug)
	}
	snap, err := newsletterBuilder{text: w.d.Text, base: w.d.Mail.Base, mode: w.d.Mode, rand: w.d.Rand}.snapshot(f)
	if err != nil {
		return builder{}, err
	}
	link, err := w.inertUnsubscribe()
	if err != nil {
		return builder{}, err
	}
	parts := snap.For(link)
	parts.Subject = mail.CleanSubject(testSubjectPrefix + parts.Subject)
	replyTo, err := confirmedReplyTo(ctx, q, w.d.Keys, f.blog.ID)
	if err != nil {
		return builder{}, err
	}
	return builder{
		from: f.blog.Title, replyTo: replyTo, parts: parts,
		list: mail.List{ID: f.blog.PublicID, Host: w.d.Mail.Base.Hostname(), UnsubscribeURL: link},
	}, nil
}

// inertUnsubscribe returns an unsubscribe link of a subscriber that is
// none: made as a subscriber's is, from a public ID and a nonce drawn for
// it alone, so that opening it answers as any link of a subscriber that
// is gone does, and changes nothing.
func (w *DispatchWorker) inertUnsubscribe() (string, error) {
	var b, nonce [16]byte
	for _, dst := range [][]byte{b[:], nonce[:]} {
		if _, err := io.ReadFull(w.d.Rand, dst); err != nil {
			return "", fmt.Errorf("the random bytes of an unsubscribe link cannot be read: %w", err)
		}
	}
	id, err := account.NewPublicID(b)
	if err != nil {
		return "", fmt.Errorf("a public ID cannot be made for an unsubscribe link: %w", err)
	}
	token := w.d.MailKeys.UnsubscribeToken(id, nonce[:])
	return strings.TrimSuffix(w.d.Mail.Base.String(), "/") + unsubscribePath + token, nil
}

// offersMail reports whether the blog b offers subscriptions now, mail
// being on, as its newsletters' links to a post's email page ask.
func offersMail(ctx context.Context, q *storedb.Queries, b storedb.Blog) (bool, error) {
	settings, err := mailSettingsOf(b)
	if err != nil {
		return false, err
	}
	vis, ok := blog.ParseVisibility(b.Visibility)
	if !ok {
		return false, errors.New("a blog in the database has a visibility that is not one, " + bug)
	}
	set, err := siteSettingsIn(ctx, q)
	if err != nil {
		return false, err
	}
	owner, ok, err := mailAccount(ctx, q, b.UserID)
	if err != nil || !ok {
		return false, err
	}
	standing, err := standingIn(b.Standing)
	if err != nil {
		return false, err
	}
	return mail.Offers(mail.Gate{
		Relay: true, Site: set.Subscriptions, MembersOnly: set.MembersOnly == site.On, Blog: settings, Visibility: vis,
		Writer: owner.state, Standing: standing,
	}) != mail.OfferNone, nil
}
