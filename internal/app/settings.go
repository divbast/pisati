// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// Settings reads and changes the site's settings that the operator changes
// with the CLI, which the database keeps in one row. It reads them from
// the database every time, and keeps nothing, so that a change the CLI
// makes beside a running pisati serve applies at once. Its methods are
// safe for concurrent use. The zero Settings has no database: its methods
// return an error.
type Settings struct {
	store   *store.Store
	clock   func() time.Time
	logger  *slog.Logger
	history *AdminHistory
	// mode and origin are the site's mode and address, which the rules
	// Apply keeps are checked against.
	mode   site.Mode
	origin string
	// pages are the site's pages, which a change to the embed hosts draws
	// again: nil until NewSitePages sets it, while the site is wired up.
	pages *SitePages
}

// NewSettings returns the Settings kept in s, which read the time from
// clock and tell log of each invite a change withdraws, for the site of
// the mode m at the address base, or an error naming each that is
// missing: a store Open did not return, a nil clock or log, a mode that
// is none of the modes, or no address.
func NewSettings(s *store.Store, clock func() time.Time, log *slog.Logger, m site.Mode, base config.BaseURL) (*Settings,
	error,
) {
	var errs []error
	if s.DB() == nil {
		errs = append(errs, errors.New("app.NewSettings was given a store that store.Open did not return, "+bug))
	}
	if clock == nil {
		errs = append(errs, errors.New("app.NewSettings was given no clock, "+bug))
	}
	if log == nil {
		errs = append(errs, errors.New("app.NewSettings was given no logger, "+bug))
	}
	if m.String() == "" {
		errs = append(errs, errors.New("app.NewSettings was given a site mode that is none of the modes, "+bug))
	}
	if base.String() == "" {
		errs = append(errs, errors.New("app.NewSettings was given no base URL, "+bug))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &Settings{
		store: s, clock: clock, logger: log, history: newAdminHistory(s, clock, log), mode: m, origin: base.String(),
	}, nil
}

// Made returns nil for Settings that NewSettings made, and an error for
// any other, the zero Settings and a nil one among them, whose methods can
// do nothing: as a caller wiring it up checks.
func (s *Settings) Made() error {
	if s == nil || s.store == nil {
		return errors.New("app.Settings was used without app.NewSettings, " + bug)
	}
	return nil
}

// Get returns the site's settings, as the database holds them now. A
// value the database holds that this Pisati does not write is an error.
func (s *Settings) Get(ctx context.Context) (account.Settings, error) {
	if err := s.Made(); err != nil {
		return account.Settings{}, err
	}
	return settingsIn(ctx, s.store.Queries())
}

// settingsIn reads the site's settings through q.
func settingsIn(ctx context.Context, q *storedb.Queries) (account.Settings, error) {
	row, err := q.SiteSettings(ctx)
	if err != nil {
		return account.Settings{}, fmt.Errorf("the site's settings cannot be read from the database: %w", err)
	}
	var errs []error
	signup, err := account.ParseSignupMode(row.SignupMode)
	if err != nil {
		errs = append(errs, err)
	}
	invites, err := account.ParseInviteMakers(row.InviteMakers)
	if err != nil {
		errs = append(errs, err)
	}
	if err := errors.Join(errs...); err != nil {
		return account.Settings{}, fmt.Errorf("the site's settings in the database cannot be read: %w", err)
	}
	return account.Settings{Signup: signup, Invites: invites}, nil
}

// Set replaces the site's settings with set. A value that is not one of
// its set's constants is a bug, and an error that changes nothing.
func (s *Settings) Set(ctx context.Context, set account.Settings) error {
	_, err := s.Change(ctx, func(to *account.Settings) error {
		*to = set
		return nil
	})
	return err
}

// Change reads the site's settings, has change change them, and saves
// them, all in one write transaction, so that a change made beside it, as
// by another pisati settings set, is not lost: the two run one after the
// other, each on what the one before saved. It
// returns the settings saved. Every invite that still works made by an
// account of a role the saved settings no longer let make invites is
// withdrawn for good in the same transaction, each told to the
// operator's log by its public ID. An error change returns is returned as it
// is, and changes nothing; so does a value change leaves that is not one
// of its set's constants, which is a bug.
func (s *Settings) Change(ctx context.Context, change func(*account.Settings) error) (account.Settings, error) {
	if err := s.Made(); err != nil {
		return account.Settings{}, err
	}
	var saved account.Settings
	err := inTx(ctx, s.store, func(q *storedb.Queries, ops *opLog) (err error) {
		saved, err = s.changeIn(ctx, q, ops, change)
		return err
	})
	if err != nil {
		return account.Settings{}, err
	}
	return saved, nil
}

// changeIn is Change, through q, in the write transaction of its caller.
func (s *Settings) changeIn(ctx context.Context, q *storedb.Queries, ops *opLog, change func(*account.Settings) error) (
	account.Settings, error,
) {
	set, err := settingsIn(ctx, q)
	if err != nil {
		return account.Settings{}, err
	}
	if err := change(&set); err != nil {
		return account.Settings{}, err
	}
	signup, invites := set.Signup.String(), set.Invites.String()
	if signup == "" || invites == "" {
		return account.Settings{}, fmt.Errorf("app.Settings was given a setting that is not one of its constants, %s", bug)
	}
	n, err := q.SetSiteSettings(ctx, storedb.SetSiteSettingsParams{
		SignupMode: signup, InviteMakers: invites, ChangedAt: s.clock().UnixMilli(),
	})
	if err != nil {
		return account.Settings{}, fmt.Errorf("the site's settings cannot be saved in the database: %w", err)
	}
	if n != 1 {
		return account.Settings{}, errors.New("the site's settings cannot be saved, as the database has no row for them: " +
			"the database's schema is damaged; restore a backup with pisati restore")
	}
	// An invite works only while its maker may make invites: those of a
	// role that may no longer are withdrawn for good, so that none works
	// again once the role may again.
	for _, r := range account.Roles() {
		if account.CanInvite(r, set) {
			continue
		}
		ids, err := q.RevokeRolesInvites(ctx, storedb.RevokeRolesInvitesParams{
			Now: s.clock().UnixMilli(), Role: r.String(),
		})
		if err != nil {
			return account.Settings{}, fmt.Errorf("the invites of the role %s cannot be withdrawn in the database: %w", r, err)
		}
		tellRevoked(ops, s.logger, ids, revokedSettings)
	}
	return set, nil
}
