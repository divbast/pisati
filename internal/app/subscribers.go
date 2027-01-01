// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// SubscribersPerPage is how many subscribers one page of a blog's
// subscribers page shows.
const SubscribersPerPage = 100

// exportBatch is how many subscribers an export reads at a time.
const exportBatch = 500

// The header of a blog's subscribers file: an address subscriber's
// address, a member subscriber's username, each row filling one of the
// two, and when it was confirmed.
const (
	csvAddress   = "address"
	csvMember    = "member"
	csvConfirmed = "confirmed"
)

// Subscriber is one confirmed subscriber of a blog, as its owner sees it:
// its public ID; its Address, or, for a member subscriber, the member's
// username, Member, the other ""; and Since, when it was confirmed.
type Subscriber struct {
	ID              account.PublicID
	Address, Member string
	Since           time.Time
}

// SubscriberPage is one page of a blog's confirmed subscribers, the
// newest confirmed first: the blog's Title; Count, how many confirmed
// subscribers it has; the page's Subscribers; Older, the subscriber the
// next older page starts before, the zero PublicID for none; and, when
// HasNewer, Newer, the one the next newer page starts before, the zero
// PublicID for the first page.
type SubscriberPage struct {
	Title       string
	Count       int
	Subscribers []Subscriber
	Older       account.PublicID
	Newer       account.PublicID
	HasNewer    bool
}

// SubscribersDeps is what NewSubscribers builds Subscribers from. MailOn
// is whether the site sends mail; with it off, only Store is needed, and
// no page is shown. With it on, Keyring, which opens the addresses, is
// required too.
type SubscribersDeps struct {
	MailOn  bool
	Store   *store.Store
	Keyring *crypto.Keyring
}

// Subscribers shows a blog's confirmed subscribers to its owner alone, a
// page at a time, removes one, and exports them all as CSV. Its methods
// are safe for concurrent use. The zero Subscribers has no database: its
// methods return an error.
type Subscribers struct {
	d SubscribersDeps
}

// NewSubscribers returns the Subscribers d describes, or an error naming
// each of d's fields that is missing.
func NewSubscribers(d SubscribersDeps) (*Subscribers, error) {
	var errs []error
	if d.Store.DB() == nil {
		errs = append(errs, errors.New("app.NewSubscribers was given a store that store.Open did not return, "+bug))
	}
	if d.MailOn && d.Keyring == nil {
		errs = append(errs, errors.New("app.NewSubscribers was given no keyring, "+bug))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &Subscribers{d: d}, nil
}

// Made returns nil for Subscribers that NewSubscribers made, and an error
// for any other.
func (s *Subscribers) Made() error {
	if s == nil || s.d.Store == nil {
		return errors.New("app.Subscribers was used without app.NewSubscribers, " + bug)
	}
	return nil
}

// MailOn reports whether the site sends mail, and so whether the pages
// are offered.
func (s *Subscribers) MailOn() bool {
	return s != nil && s.d.MailOn
}

// owned returns the blog id of sess's account, when mail is on: *NotFoundError
// for mail off, a blog of another account and none; ownedBlog's other
// errors.
func (s *Subscribers) owned(ctx context.Context, q *storedb.Queries, sess Session, id account.PublicID) (storedb.Blog, error) {
	if err := s.Made(); err != nil {
		return storedb.Blog{}, err
	}
	if !s.d.MailOn {
		return storedb.Blog{}, &NotFoundError{}
	}
	return ownedBlog(ctx, q, sess, id)
}

// subscriberRow is a confirmed subscriber as the database lists it.
type subscriberRow struct {
	id        int64
	public    string
	address   []byte
	confirmed sql.NullInt64
	username  sql.NullString
}

// subscriber returns r as its owner sees it, its address opened.
func (s *Subscribers) subscriber(r subscriberRow) (Subscriber, error) {
	return subscriberOf(s.d.Keyring, r)
}

// subscriberOf returns r as its owner sees it, its address opened with
// keys.
func subscriberOf(keys *crypto.Keyring, r subscriberRow) (Subscriber, error) {
	public, ok := account.ParsePublicID(r.public)
	if !ok || !r.confirmed.Valid {
		return Subscriber{}, errors.New("a confirmed subscriber in the database has no public ID or no time of confirmation, " + bug)
	}
	out := Subscriber{ID: public, Since: time.UnixMilli(r.confirmed.Int64).UTC()}
	if r.username.Valid {
		out.Member = r.username.String
		return out, nil
	}
	if keys == nil {
		return Subscriber{}, errors.New("a subscriber's address was to be opened with no keyring, " + bug)
	}
	plain, err := keys.Open(r.address, SubscriberAddressField().Assoc(r.id))
	if err != nil {
		return Subscriber{}, fmt.Errorf("a subscriber's address cannot be opened: %w", err)
	}
	defer clear(plain)
	out.Address = string(plain)
	return out, nil
}

// cursor is where a page of subscribers starts: before the subscriber
// confirmed at confirmed with the ID id. The zero cursor is the first
// page: SQLite gives no row the ID 0.
type cursor struct {
	confirmed, id int64
}

// cursorOf returns the cursor before, a subscriber's public ID, names on
// the blog blogID; the zero cursor, the first page, for the zero PublicID
// and for one that names no confirmed subscriber of the blog.
func cursorOf(ctx context.Context, q *storedb.Queries, blogID int64, before account.PublicID) (cursor, error) {
	if before == (account.PublicID{}) {
		return cursor{}, nil
	}
	row, err := q.SubscriberByPublicID(ctx, before.String())
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return cursor{}, nil
	case err != nil:
		return cursor{}, fmt.Errorf("a subscriber cannot be read from the database: %w", err)
	case row.BlogID != blogID || !row.ConfirmedAt.Valid:
		return cursor{}, nil
	}
	return cursor{confirmed: row.ConfirmedAt.Int64, id: row.ID}, nil
}

// subscriberBatch returns up to limit of the blog blogID's confirmed
// subscribers, the newest first, before c: the newest of all for the zero
// cursor.
func subscriberBatch(ctx context.Context, q *storedb.Queries, blogID int64, c cursor, limit int64) ([]subscriberRow, error) {
	var out []subscriberRow
	if c == (cursor{}) {
		rows, err := q.NewestSubscribers(ctx, storedb.NewestSubscribersParams{BlogID: blogID, Limit: limit})
		if err != nil {
			return nil, fmt.Errorf("a blog's subscribers cannot be read from the database: %w", err)
		}
		for _, r := range rows {
			out = append(out, subscriberRow{r.ID, r.PublicID, r.Address, r.ConfirmedAt, r.Username})
		}
		return out, nil
	}
	rows, err := q.SubscribersBefore(ctx, storedb.SubscribersBeforeParams{
		BlogID: blogID, ConfirmedAt: sql.NullInt64{Int64: c.confirmed, Valid: true},
		ID: sql.NullInt64{Int64: c.id, Valid: true}, Limit: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("a blog's subscribers cannot be read from the database: %w", err)
	}
	for _, r := range rows {
		out = append(out, subscriberRow{r.ID, r.PublicID, r.Address, r.ConfirmedAt, r.Username})
	}
	return out, nil
}

// List returns the page of the confirmed subscribers of the blog id that
// starts before the subscriber before, SubscribersPerPage of them at
// most, the newest confirmed first; the first page for the zero
// PublicID, and for one that names no confirmed subscriber of the blog.
// It returns *NotFoundError for mail off, a blog of another account, and none.
func (s *Subscribers) List(ctx context.Context, sess Session, id, before account.PublicID) (SubscriberPage, error) {
	q := s.d.Store.Queries()
	row, err := s.owned(ctx, q, sess, id)
	if err != nil {
		return SubscriberPage{}, err
	}
	n, err := q.CountConfirmedSubscribers(ctx, row.ID)
	if err != nil {
		return SubscriberPage{}, fmt.Errorf("a blog's subscribers cannot be counted in the database: %w", err)
	}
	c, err := cursorOf(ctx, q, row.ID, before)
	if err != nil {
		return SubscriberPage{}, err
	}
	rows, err := subscriberBatch(ctx, q, row.ID, c, SubscribersPerPage+1)
	if err != nil {
		return SubscriberPage{}, err
	}
	page := SubscriberPage{Title: row.Title, Count: int(n)}
	if len(rows) > SubscribersPerPage {
		rows = rows[:SubscribersPerPage]
		page.Older, _ = account.ParsePublicID(rows[SubscribersPerPage-1].public)
	}
	for _, r := range rows {
		sub, err := s.subscriber(r)
		if err != nil {
			return SubscriberPage{}, err
		}
		page.Subscribers = append(page.Subscribers, sub)
	}
	if c != (cursor{}) {
		page.HasNewer = true
		if page.Newer, err = newerOf(ctx, q, row.ID, c); err != nil {
			return SubscriberPage{}, err
		}
	}
	return page, nil
}

// newerOf returns the subscriber the page newer than the one before c
// starts before: the page holds c's subscriber and the newer ones up to
// SubscribersPerPage, so it starts before the next one newer still. It is
// the zero PublicID, the first page, when there is none.
func newerOf(ctx context.Context, q *storedb.Queries, blogID int64, c cursor) (account.PublicID, error) {
	rows, err := q.ConfirmedSubscribersAfter(ctx, storedb.ConfirmedSubscribersAfterParams{
		BlogID: blogID, ConfirmedAt: sql.NullInt64{Int64: c.confirmed, Valid: true},
		ID: sql.NullInt64{Int64: c.id, Valid: true}, Limit: SubscribersPerPage,
	})
	if err != nil {
		return account.PublicID{}, fmt.Errorf("a blog's subscribers cannot be read from the database: %w", err)
	}
	if len(rows) < SubscribersPerPage {
		return account.PublicID{}, nil
	}
	sub, err := q.Subscriber(ctx, rows[SubscribersPerPage-1].ID)
	if err != nil {
		return account.PublicID{}, fmt.Errorf("a subscriber cannot be read from the database: %w", err)
	}
	id, ok := account.ParsePublicID(sub.PublicID)
	if !ok {
		return account.PublicID{}, errors.New("a subscriber in the database has a public ID that is not one, " + bug)
	}
	return id, nil
}

// Remove deletes the subscriber of the blog id, so it gets no more posts.
// A subscriber the blog does not have, one of another blog among them,
// is left as it is, with no error: the blog has it no more either way. It
// returns *NotFoundError for mail off, a blog of another account, and none.
func (s *Subscribers) Remove(ctx context.Context, sess Session, id, subscriber account.PublicID) error {
	if err := s.Made(); err != nil {
		return err
	}
	return inTx(ctx, s.d.Store, func(q *storedb.Queries, _ *opLog) error {
		row, err := s.owned(ctx, q, sess, id)
		if err != nil {
			return err
		}
		if _, err := q.DeleteBlogSubscriber(ctx, storedb.DeleteBlogSubscriberParams{
			BlogID: row.ID, PublicID: subscriber.String(),
		}); err != nil {
			return fmt.Errorf("a subscriber cannot be deleted from the database: %w", err)
		}
		return nil
	})
}

// Export writes every confirmed subscriber of the blog id to w as CSV,
// the newest confirmed first, and returns the blog's name, for the file's
// name. The file is UTF-8 with no byte order mark: a header row,
// address,member,confirmed, then one row a subscriber, with its address,
// or a member's username, and the time it was confirmed in RFC 3339, UTC.
// Every cell is escaped as mail.CSVCell says, so that no spreadsheet runs
// one as a formula. It returns *NotFoundError for mail off, a blog of another
// account, and none, having written nothing.
func (s *Subscribers) Export(ctx context.Context, sess Session, id account.PublicID, w io.Writer) (blog.Name, error) {
	q := s.d.Store.Queries()
	row, err := s.owned(ctx, q, sess, id)
	if err != nil {
		return blog.Name{}, err
	}
	name, err := blog.ParseName(row.Name)
	if err != nil {
		return blog.Name{}, fmt.Errorf("a blog's name in the database: %w", err)
	}
	if err := writeSubscribersCSV(ctx, q, s.d.Keyring, row.ID, w); err != nil {
		return blog.Name{}, err
	}
	return name, nil
}

// writeSubscribersCSV writes every confirmed subscriber of the blog blogID
// to w as CSV, read through q, addresses opened with keys: the file Export
// and an account's export hold. It is written as Export says.
func writeSubscribersCSV(ctx context.Context, q *storedb.Queries, keys *crypto.Keyring, blogID int64, w io.Writer) error {
	out := csv.NewWriter(w)
	write := func(cells ...string) error {
		for i, c := range cells {
			cells[i] = mail.CSVCell(c)
		}
		return out.Write(cells)
	}
	if err := write(csvAddress, csvMember, csvConfirmed); err != nil {
		return fmt.Errorf("a blog's subscribers file cannot be written: %w", err)
	}
	var c cursor
	for {
		rows, err := subscriberBatch(ctx, q, blogID, c, exportBatch)
		if err != nil {
			return err
		}
		for _, r := range rows {
			sub, err := subscriberOf(keys, r)
			if err != nil {
				return err
			}
			if err := write(sub.Address, sub.Member, sub.Since.Format(time.RFC3339)); err != nil {
				return fmt.Errorf("a blog's subscribers file cannot be written: %w", err)
			}
		}
		if len(rows) < exportBatch {
			break
		}
		last := rows[len(rows)-1]
		c = cursor{confirmed: last.confirmed.Int64, id: last.id}
	}
	out.Flush()
	if err := out.Error(); err != nil {
		return fmt.Errorf("a blog's subscribers file cannot be written: %w", err)
	}
	return nil
}
