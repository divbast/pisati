// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/store"
	"github.com/divbast/pisati/internal/store/storedb"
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
