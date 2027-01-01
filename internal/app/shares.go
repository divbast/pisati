// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// SharesDeps is what NewShares builds Shares from, each required: the
// store its transactions run in; Log, the security log a link's making
// and withdrawal are recorded in; Clock; and Rand, which tokens are drawn
// from, safe for concurrent use, as crypto/rand's Reader is.
type SharesDeps struct {
	Store *store.Store
	Log   *SecurityLog
	Clock func() time.Time
	Rand  io.Reader
}

// Shares makes, withdraws and opens the share links that show a draft to
// whoever holds one, without signing in. A post has one link at most,
// and a new one replaces the old. Its token is 256 random bits, of which
// the database holds only the SHA-256, so a copy of the database opens
// no draft. A link works for post.ShareLifetime, while its post is a
// draft and its writer's account is on: post.ShareLive decides. Making
// and withdrawing one are recorded in the writer's security log, with
// nothing of the post, so that a deleted post leaves no trace there.
//
// Every method that names a post finds it through ownedPost, so a post
// of another account and none at all are the same *NotFoundError. Its methods
// are safe for concurrent use. The zero Shares has no database: its
// methods return an error.
type Shares struct {
	store *store.Store
	log   *SecurityLog
	clock func() time.Time
	rnd   io.Reader
}

// NewShares returns the Shares d describes, or an error naming each of
// d's fields that is missing.
func NewShares(d SharesDeps) (*Shares, error) {
	var errs []error
	if d.Store.DB() == nil {
		errs = append(errs, errors.New("app.NewShares was given a store that store.Open did not return, "+bug))
	}
	if d.Log.Made() != nil {
		errs = append(errs, errors.New("app.NewShares was given no Log, a SecurityLog that NewSecurityLog made, "+bug))
	}
	if d.Clock == nil {
		errs = append(errs, errors.New("app.NewShares was given no clock, "+bug))
	}
	if d.Rand == nil {
		errs = append(errs, errors.New("app.NewShares was given no random source, "+bug))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &Shares{store: d.Store, log: d.Log, clock: d.Clock, rnd: d.Rand}, nil
}

// Made returns nil for Shares that NewShares made, and an error for any
// other, the zero Shares and a nil one among them.
func (sh *Shares) Made() error {
	if sh == nil || sh.store == nil {
		return errors.New("app.Shares was used without app.NewShares, " + bug)
	}
	return nil
}

// IssuedShare is a share link just made: its token, which the writer
// sees once, as the URL that holds it, and when it stops working. The
// token redacts itself wherever it is formatted.
type IssuedShare struct {
	Token   auth.Token
	Expires time.Time
}

// ShareStatus is whether a post has a share link that works, as the
// writer's share page shows it. The zero ShareStatus is no link.
type ShareStatus struct {
	expires time.Time
}

// Expires returns when the post's link stops working, or false when it
// has none that works.
func (s ShareStatus) Expires() (time.Time, bool) {
	return s.expires, !s.expires.IsZero()
}

// SharedPost is the draft a working share link shows: the post, by its
// ID and public ID, the blog it is in, its writer and the writer's role,
// which its render is drawn for, the version of its working copy, and
// when the link stops working.
type SharedPost struct {
	Post     post.ID
	PublicID account.PublicID
	Blog     blog.ID
	Writer   auth.UserID
	Role     account.Role
	Version  post.Version
	Expires  time.Time
}

// Make makes a share link for the post id of the account of s, in one
// write transaction, and returns it: a link the post had stops working,
// as a post has one at most, and the account's security log records
// share-made. A post that is not a draft is a *ConflictError wrapping
// post.ErrNotDraft, and gets none; a post of a suspended blog one
// wrapping ErrBlogSuspended. It returns ownedPost's errors.
func (sh *Shares) Make(ctx context.Context, s Session, id account.PublicID) (IssuedShare, error) {
	if err := sh.Made(); err != nil {
		return IssuedShare{}, err
	}
	tok, err := drawToken(sh.rnd, "a share link's token")
	if err != nil {
		return IssuedShare{}, err
	}
	digest := tok.Digest()
	link := post.NewShareLink(sh.clock())
	err = inTx(ctx, sh.store, func(q *storedb.Queries, ops *opLog) error {
		row, err := ownedPost(ctx, q, s, id)
		if err != nil {
			return err
		}
		if err := writable(row.BlogStanding); err != nil {
			return err
		}
		p, _, err := postOf(row)
		if err != nil {
			return err
		}
		if err := post.CanShare(p); err != nil {
			return fmt.Errorf("%w: %w", &ConflictError{}, err)
		}
		if err := q.UpsertShare(ctx, storedb.UpsertShareParams{
			PostID: row.ID, TokenHash: digest[:], CreatedAt: link.Made.UnixMilli(), ExpiresAt: link.Expires.UnixMilli(),
		}); err != nil {
			return fmt.Errorf("the share link cannot be saved in the database: %w", err)
		}
		return sh.log.in(q, ops).record(ctx, s.Account().ID, Event{Kind: EventShareMade, Actor: ActorAccount, Agent: s.Agent()})
	})
	if err != nil {
		return IssuedShare{}, err
	}
	return IssuedShare{Token: tok, Expires: time.UnixMilli(link.Expires.UnixMilli()).UTC()}, nil
}

// Withdraw ends the share link of the post id of the account of s, in
// one write transaction, and the account's security log records
// share-withdrawn. A post with no link is left as it is, and nothing is
// recorded, so that a withdrawal sent twice withdraws once. A post of a
// suspended blog is a *ConflictError wrapping ErrBlogSuspended. It returns
// ownedPost's errors.
func (sh *Shares) Withdraw(ctx context.Context, s Session, id account.PublicID) error {
	if err := sh.Made(); err != nil {
		return err
	}
	return inTx(ctx, sh.store, func(q *storedb.Queries, ops *opLog) error {
		row, err := ownedPost(ctx, q, s, id)
		if err != nil {
			return err
		}
		if err := writable(row.BlogStanding); err != nil {
			return err
		}
		n, err := q.DeleteShare(ctx, row.ID)
		if err != nil {
			return fmt.Errorf("the share link cannot be deleted from the database: %w", err)
		}
		if n == 0 {
			return nil
		}
		return sh.log.in(q, ops).record(ctx, s.Account().ID,
			Event{Kind: EventShareWithdrawn, Actor: ActorAccount, Agent: s.Agent()})
	})
}

// Status returns whether the post id of the account of s has a share
// link that works, and until when. It returns ownedPost's errors.
func (sh *Shares) Status(ctx context.Context, s Session, id account.PublicID) (ShareStatus, error) {
	if err := sh.Made(); err != nil {
		return ShareStatus{}, err
	}
	now := sh.clock()
	var st ShareStatus
	err := sh.store.InReadTx(ctx, func(q *storedb.Queries) error {
		row, err := ownedPost(ctx, q, s, id)
		if err != nil {
			return err
		}
		p, _, err := postOf(row)
		if err != nil {
			return err
		}
		l, err := q.ShareOfPost(ctx, row.ID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("a post's share link cannot be read from the database: %w", err)
		}
		link := post.ShareLink{Made: time.UnixMilli(l.CreatedAt).UTC(), Expires: time.UnixMilli(l.ExpiresAt).UTC()}
		if post.ShareLive(link, now, p, s.Account().State) {
			st.expires = link.Expires
		}
		return nil
	})
	if err != nil {
		return ShareStatus{}, err
	}
	return st, nil
}

// View returns the draft the share link t shows. A link that does not
// work is a *NotFoundError, whatever the reason, as post.ShareLive decides:
// none has the token, as for the zero Token, which reads no database, or
// one withdrawn or replaced; it has expired; its post is no longer a
// draft; or its writer's account is turned off, which a link outlives,
// working again once the account is turned on before it expires.
//
// The link is found by its token's SHA-256, through the database's
// index, and never compared in Go: the digest of a guess tells nothing of
// the digest stored.
func (sh *Shares) View(ctx context.Context, t auth.Token) (SharedPost, error) {
	if err := sh.Made(); err != nil {
		return SharedPost{}, err
	}
	return sh.viewIn(ctx, sh.store.Queries(), t)
}

// viewIn is View, reading through q, so that a caller reads the link and
// what it shows in one transaction.
func (sh *Shares) viewIn(ctx context.Context, q *storedb.Queries, t auth.Token) (SharedPost, error) {
	digest := t.Digest()
	if digest == (auth.Digest{}) {
		return SharedPost{}, &NotFoundError{}
	}
	row, err := q.ShareByHash(ctx, digest[:])
	if errors.Is(err, sql.ErrNoRows) {
		return SharedPost{}, &NotFoundError{}
	}
	if err != nil {
		return SharedPost{}, fmt.Errorf("a share link cannot be read from the database: %w", err)
	}
	shared, p, writer, err := sharedOf(row)
	if err != nil {
		return SharedPost{}, err
	}
	standing, err := standingIn(row.Standing)
	if err != nil {
		return SharedPost{}, err
	}
	link := post.ShareLink{Made: time.UnixMilli(row.CreatedAt).UTC(), Expires: shared.Expires}
	// A suspended blog's link answers as one that does not work.
	if !standing.Reaches() || !post.ShareLive(link, sh.clock(), p, writer) {
		return SharedPost{}, &NotFoundError{}
	}
	return shared, nil
}

// sharedOf returns the share link row as the SharedPost it shows, its
// post, with its state alone, and the state of its writer's account. A
// column that holds what this Pisati never writes is an error.
func sharedOf(row storedb.ShareByHashRow) (SharedPost, post.Post, account.State, error) {
	var errs []error
	shared := SharedPost{
		Post: post.ID(row.PostID), Blog: blog.ID(row.BlogID), Writer: auth.UserID(row.UserID),
		Expires: time.UnixMilli(row.ExpiresAt).UTC(),
	}
	var ok bool
	if shared.PublicID, ok = account.ParsePublicID(row.PublicID); !ok {
		errs = append(errs, errors.New("its post's public ID is not one"))
	}
	if shared.Version, ok = versionOf(row.Version); !ok {
		errs = append(errs, errors.New("its post's version is not one"))
	}
	var p post.Post
	switch row.State {
	case post.StateName(post.Draft{}):
		p.State = post.Draft{}
	case post.StateName(post.Scheduled{}):
		p.State = post.Scheduled{}
	case post.StateName(post.Published{}):
		p.State = post.Published{}
	default:
		errs = append(errs, errors.New("its post's state is not one"))
	}
	var err error
	if shared.Role, err = account.ParseRole(row.WriterRole); err != nil {
		errs = append(errs, err)
	}
	writer, err := account.ParseState(row.WriterState)
	if err != nil {
		errs = append(errs, err)
	}
	if err := errors.Join(errs...); err != nil {
		return SharedPost{}, post.Post{}, 0, fmt.Errorf("a share link in the database cannot be read: %w", err)
	}
	return shared, p, writer, nil
}

// Sweep deletes every share link that has expired by now, and returns
// how many it deleted, those that expired first first, at most 500 in
// each write transaction. On an error it returns the error and how many
// it had deleted before it.
func (sh *Shares) Sweep(ctx context.Context) (int, error) {
	if err := sh.Made(); err != nil {
		return 0, err
	}
	now := sh.clock().UnixMilli()
	n, err := sweepInBatches(ctx, sh.store, func(ctx context.Context, q *storedb.Queries, _ *opLog) (int64, error) {
		return q.DeleteExpiredShares(ctx, storedb.DeleteExpiredSharesParams{Now: now, Batch: rowBatch})
	})
	if err != nil {
		return n, fmt.Errorf("the expired share links cannot be deleted from the database: %w", err)
	}
	return n, nil
}
