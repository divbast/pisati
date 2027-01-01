// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// ReplyToView is what the page of a reply-to confirmation link shows: the
// address, and the title of the blog whose newsletter it would be the
// reply-to address of.
type ReplyToView struct {
	Address, Blog string
}

// ReplyToDeps is what NewReplyTo builds ReplyTo from. MailOn is whether
// the site sends mail; with it off, only Store is needed, and no link
// works. With it on, Keyring, which opens the address, and Clock are
// required too.
type ReplyToDeps struct {
	MailOn  bool
	Store   *store.Store
	Keyring *crypto.Keyring
	Clock   func() time.Time
}

// ReplyTo confirms a blog's reply-to address by the link mailed to it.
// Its methods are safe for concurrent use. The zero ReplyTo has no
// database: its methods return an error.
type ReplyTo struct {
	d ReplyToDeps
}

// NewReplyTo returns the ReplyTo d describes, or an error naming each of
// d's fields that is missing.
func NewReplyTo(d ReplyToDeps) (*ReplyTo, error) {
	var errs []error
	if d.Store.DB() == nil {
		errs = append(errs, errors.New("app.NewReplyTo was given a store that store.Open did not return, "+bug))
	}
	if d.MailOn {
		if d.Keyring == nil {
			errs = append(errs, errors.New("app.NewReplyTo was given no keyring, "+bug))
		}
		if d.Clock == nil {
			errs = append(errs, errors.New("app.NewReplyTo was given no clock, "+bug))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &ReplyTo{d: d}, nil
}

// Made returns nil for a ReplyTo that NewReplyTo made, and an error for
// any other.
func (r *ReplyTo) Made() error {
	if r == nil || r.d.Store == nil {
		return errors.New("app.ReplyTo was used without app.NewReplyTo, " + bug)
	}
	return nil
}

// MailOn reports whether the site sends mail.
func (r *ReplyTo) MailOn() bool {
	return r != nil && r.d.MailOn
}

// confirmable returns what the link whose token is token confirms, and
// the token's digest, if it still may be at now: mail is on, the token is
// one, its address waits and its link has not ended; else false.
func (r *ReplyTo) confirmable(ctx context.Context, q *storedb.Queries, token string, now time.Time) (ReplyToView, []byte, bool, error) {
	if !r.d.MailOn {
		return ReplyToView{}, nil, false, nil
	}
	t, ok := auth.ParseToken(token)
	if !ok {
		return ReplyToView{}, nil, false, nil
	}
	d := t.Digest()
	row, err := q.BlogReplyToByToken(ctx, d[:])
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return ReplyToView{}, nil, false, nil
	case err != nil:
		return ReplyToView{}, nil, false, fmt.Errorf("a reply-to link cannot be read from the database: %w", err)
	}
	if !row.ExpiresAt.Valid || now.UnixMilli() >= row.ExpiresAt.Int64 {
		return ReplyToView{}, nil, false, nil
	}
	rt, err := q.BlogReplyTo(ctx, row.BlogID)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return ReplyToView{}, nil, false, nil
	case err != nil:
		return ReplyToView{}, nil, false, fmt.Errorf("a blog's reply-to address cannot be read from the database: %w", err)
	}
	if rt.ConfirmedAt.Valid {
		return ReplyToView{}, nil, false, nil
	}
	b, err := q.BlogByID(ctx, row.BlogID)
	if errors.Is(err, sql.ErrNoRows) {
		return ReplyToView{}, nil, false, nil
	}
	if err != nil {
		return ReplyToView{}, nil, false, fmt.Errorf("a blog cannot be read from the database: %w", err)
	}
	addr, err := openReplyTo(r.d.Keyring, rt.Address, row.BlogID)
	if err != nil {
		return ReplyToView{}, nil, false, err
	}
	return ReplyToView{Address: addr.String(), Blog: b.Title}, d[:], true, nil
}

// Check returns what the page of the link whose token is token shows, and
// true; or false when the link does not work: mail is off, or it is
// wrong, used, ended or its address gone. It reads, and changes nothing,
// so that a GET of the link, as a mail client's scanner makes, leaves it
// working.
func (r *ReplyTo) Check(ctx context.Context, token string) (ReplyToView, bool, error) {
	if err := r.Made(); err != nil || !r.d.MailOn {
		return ReplyToView{}, false, err
	}
	v, _, ok, err := r.confirmable(ctx, r.d.Store.Queries(), token, r.d.Clock())
	return v, ok, err
}

// Confirm confirms the address the link whose token is token names, as
// its page's button asks: from then on the blog's newsletters carry it as
// Reply-To. It returns what the page then shows, and true; or false,
// changing nothing, when the link does not work, as Check says.
func (r *ReplyTo) Confirm(ctx context.Context, token string) (ReplyToView, bool, error) {
	if err := r.Made(); err != nil || !r.d.MailOn {
		return ReplyToView{}, false, err
	}
	var v ReplyToView
	var done bool
	err := inTx(ctx, r.d.Store, func(q *storedb.Queries, _ *opLog) error {
		now := r.d.Clock()
		view, digest, ok, err := r.confirmable(ctx, q, token, now)
		if err != nil || !ok {
			return err
		}
		n, err := q.ConfirmBlogReplyTo(ctx, storedb.ConfirmBlogReplyToParams{
			ConfirmedAt: sql.NullInt64{Int64: now.UnixMilli(), Valid: true}, Token: digest,
			Now: sql.NullInt64{Int64: now.UnixMilli(), Valid: true},
		})
		if err != nil {
			return fmt.Errorf("a blog's reply-to address cannot be confirmed in the database: %w", err)
		}
		v, done = view, n == 1
		return nil
	})
	if err != nil {
		return ReplyToView{}, false, err
	}
	return v, done, nil
}
