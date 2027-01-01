// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// Notice is a notice as a session shows it: its public ID, its kind, when
// what it tells of happened, in UTC, and, for a kind that names one, the
// browser and system that happened from; the zero Agent for any other.
type Notice struct {
	ID    account.PublicID
	Kind  NoticeKind
	At    time.Time
	Agent auth.Agent
}

// Notices reads the notices that the security log and the sign-in raise,
// as each session of their account shows them: for NoticeWindow after
// what each tells of, until that session dismisses it. Its methods are
// safe for concurrent use. The zero Notices has no database: its methods
// return an error.
type Notices struct {
	store *store.Store
	clock func() time.Time
}

// NewNotices returns the Notices kept in s, reading the time from clock.
// It returns an error for a store Open did not return, or a nil clock.
func NewNotices(s *store.Store, clock func() time.Time) (*Notices, error) {
	var errs []error
	if s.DB() == nil {
		errs = append(errs, errors.New("app.NewNotices was given a store that store.Open did not return, "+bug))
	}
	if clock == nil {
		errs = append(errs, errors.New("app.NewNotices was given no clock, "+bug))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &Notices{store: s, clock: clock}, nil
}

// Made returns nil for Notices that NewNotices made, and an error for any
// other, the zero Notices and a nil one among them, whose methods can do
// nothing: as a caller wiring it up checks.
func (n *Notices) Made() error {
	if n == nil || n.store == nil {
		return errors.New("app.Notices was used without app.NewNotices, " + bug)
	}
	return nil
}

// Live returns the notices s shows now, the newest first: its account's
// that have not expired and that s has not dismissed, rowBatch at most.
// The zero Session, which has no account, shows none, and reads no
// database. A row holding what this Pisati does not write is an error.
func (n *Notices) Live(ctx context.Context, s Session) ([]Notice, error) {
	if err := n.Made(); err != nil {
		return nil, err
	}
	user, ok := s.User()
	if !ok {
		return nil, nil
	}
	rows, err := n.store.Queries().LiveNotices(ctx, storedb.LiveNoticesParams{
		UserID: int64(user), Now: n.clock().UnixMilli(), SessionID: s.id, Most: rowBatch,
	})
	if err != nil {
		return nil, fmt.Errorf("the account's notices cannot be read from the database: %w", err)
	}
	notices := make([]Notice, 0, len(rows))
	for _, r := range rows {
		kind, err := parseSpelt(r.Kind, NoticeMethodChanged, "a kind of notice")
		if err != nil {
			return nil, fmt.Errorf("a notice in the database cannot be read: %w", err)
		}
		id, err := parsePublicID(r.PublicID)
		if err != nil {
			return nil, fmt.Errorf("a notice in the database cannot be read: %w", err)
		}
		nt := Notice{ID: id, Kind: kind, At: time.UnixMilli(r.CreatedAt).UTC()}
		if kind.namesAgent() != (r.AgentBrowser.Valid && r.AgentSystem.Valid) {
			return nil, fmt.Errorf("a notice in the database cannot be read: a notice of the kind %s names a browser and "+
				"system where its kind names none, or names none where its kind names them; %s", kind, restoreAdvice)
		}
		if kind.namesAgent() {
			if nt.Agent, err = agentOf(r.AgentBrowser.String, r.AgentSystem.String); err != nil {
				return nil, fmt.Errorf("a notice in the database cannot be read: %w", err)
			}
		}
		notices = append(notices, nt)
	}
	return notices, nil
}

// Dismiss records that s dismisses the notice whose public ID is id, so
// that s shows it no more, while every other session of the account
// still does. The dismissal belongs to the session's row, so it stays
// when the session gets a new ID, as a step-up gives it, and goes when the
// session ends. A second dismissal changes nothing. A notice that is not
// s's account's, or not there, the zero Session, and a session that has
// ended, are *NotFoundError, which says nothing of whose a notice is.
func (n *Notices) Dismiss(ctx context.Context, s Session, id account.PublicID) error {
	if err := n.Made(); err != nil {
		return err
	}
	user, ok := s.User()
	if !ok {
		return &NotFoundError{}
	}
	return n.store.InTx(ctx, func(q *storedb.Queries) error {
		// A session that ended while its request ran dismisses nothing.
		live, err := q.SessionExists(ctx, s.id)
		if err != nil {
			return fmt.Errorf("the session cannot be read from the database: %w", err)
		}
		if live != 1 {
			return &NotFoundError{}
		}
		notice, err := q.NoticeOf(ctx, storedb.NoticeOfParams{PublicID: id.String(), UserID: int64(user)})
		if errors.Is(err, sql.ErrNoRows) {
			return &NotFoundError{}
		}
		if err != nil {
			return fmt.Errorf("the notice cannot be read from the database: %w", err)
		}
		if err := q.DismissNotice(ctx, storedb.DismissNoticeParams{NoticeID: notice, SessionID: s.id}); err != nil {
			return fmt.Errorf("the notice's dismissal cannot be saved in the database: %w", err)
		}
		return nil
	})
}

// Sweep deletes every notice that has expired, at its expiry or after,
// with the dismissals of it, and returns how many it deleted. It deletes
// the first to expire first, at most 500 in each write transaction. On an
// error it returns the error and how many it had deleted before it.
func (n *Notices) Sweep(ctx context.Context) (int, error) {
	if err := n.Made(); err != nil {
		return 0, err
	}
	before := n.clock().UnixMilli()
	deleted, err := sweepInBatches(ctx, n.store, func(ctx context.Context, q *storedb.Queries, _ *opLog) (int64, error) {
		return q.SweepNotices(ctx, storedb.SweepNoticesParams{Before: before, Batch: rowBatch})
	})
	if err != nil {
		return deleted, fmt.Errorf("the notices that have expired cannot be deleted from the database: %w", err)
	}
	return deleted, nil
}
