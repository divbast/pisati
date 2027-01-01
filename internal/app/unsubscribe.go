// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// noSubscriber is the row ID a delete is tried with when a token names no
// subscriber: SQLite gives no row the ID 0, so the delete deletes
// nothing, yet the work is the same as for a token that checks.
const noSubscriber = 0

// UnsubscribeDeps is what NewUnsubscribe builds Unsubscribe from. MailOn
// is whether the site sends mail; with it off, only Store is needed, and
// no token checks. With it on, Keys, under which the tokens are made, is
// required too.
type UnsubscribeDeps struct {
	MailOn bool
	Store  *store.Store
	Keys   MailKeys
}

// Unsubscribe checks the token of a newsletter's unsubscribe link, and
// deletes the subscriber it names, an address or a member alike. Its
// methods are safe for concurrent use. The zero Unsubscribe has no
// database: its methods return an error.
type Unsubscribe struct {
	d UnsubscribeDeps
}

// NewUnsubscribe returns the Unsubscribe d describes, or an error naming
// each of d's fields that is missing.
func NewUnsubscribe(d UnsubscribeDeps) (*Unsubscribe, error) {
	var errs []error
	if d.Store.DB() == nil {
		errs = append(errs, errors.New("app.NewUnsubscribe was given a store that store.Open did not return, "+bug))
	}
	if d.MailOn && d.Keys.unsubscribe == nil {
		errs = append(errs, errors.New("app.NewUnsubscribe was given no mail keys, "+bug))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &Unsubscribe{d: d}, nil
}

// Made returns nil for an Unsubscribe that NewUnsubscribe made, and an
// error for any other.
func (u *Unsubscribe) Made() error {
	if u == nil || u.d.Store == nil {
		return errors.New("app.Unsubscribe was used without app.NewUnsubscribe, " + bug)
	}
	return nil
}

// MailOn reports whether the site sends mail, and so whether any token
// checks.
func (u *Unsubscribe) MailOn() bool {
	return u != nil && u.d.MailOn
}

// subscriberOf returns, through q, the ID of the confirmed subscriber
// token names, and true; or noSubscriber and false for a token that is no
// token, names no subscriber, or carries a MAC that does not check. It
// reads one row by its public ID, a unique index, whatever the token,
// one that is no token included, so every token costs the same read.
func (u *Unsubscribe) subscriberOf(ctx context.Context, q *storedb.Queries, token string) (int64, bool, error) {
	id, mac, parsed := ParseUnsubscribe(token)
	// A token that is no token reads the public ID "", which no row has.
	row, err := q.SubscriberByPublicID(ctx, id.String())
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return noSubscriber, false, nil
	case err != nil:
		return noSubscriber, false, fmt.Errorf("a subscriber cannot be read from the database: %w", err)
	}
	if !parsed || !row.ConfirmedAt.Valid || !u.d.Keys.ValidUnsubscribe(id, row.Nonce, mac) {
		return noSubscriber, false, nil
	}
	return row.ID, true, nil
}

// Check reports whether token is the unsubscribe token of a confirmed
// subscriber, with one indexed read and no write, so that a GET of the
// link, as a mail client's scanner makes, leaves it working. It is false
// with mail off.
func (u *Unsubscribe) Check(ctx context.Context, token string) (bool, error) {
	if err := u.Made(); err != nil || !u.d.MailOn {
		return false, err
	}
	_, ok, err := u.subscriberOf(ctx, u.d.Store.Queries(), token)
	return ok, err
}

// Do deletes the subscriber token names, when it checks as Check says, in
// one write transaction, and does nothing for any other token, or with
// mail off. Every token costs the same work: one indexed read and one
// delete by row ID, of no row when it does not check. It returns no
// error for a token that does not check, so that its answer is that of
// one that does.
func (u *Unsubscribe) Do(ctx context.Context, token string) error {
	if err := u.Made(); err != nil || !u.d.MailOn {
		return err
	}
	return inTx(ctx, u.d.Store, func(q *storedb.Queries, _ *opLog) error {
		id, _, err := u.subscriberOf(ctx, q, token)
		if err != nil {
			return err
		}
		if _, err := q.DeleteSubscriber(ctx, id); err != nil {
			return fmt.Errorf("a subscriber cannot be deleted from the database: %w", err)
		}
		return nil
	})
}
