// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/store"
	"github.com/divbast/pisati/internal/store/storedb"
)

// Settings reads and changes the site's settings that the operator
// changes with the CLI, which the database keeps in one row. It reads them from
// the database every time, and keeps nothing, so that a change the CLI
// makes beside a running pisati serve applies at once. Its methods are
// safe for concurrent use. The zero Settings has no database: its methods
// return an error.
type Settings struct {
	store *store.Store
}

// NewSettings returns the Settings kept in s, or an error for a store Open
// did not return.
func NewSettings(s *store.Store) (*Settings, error) {
	if s.DB() == nil {
		return nil, errors.New("app.NewSettings was given a store that store.Open did not return, " + bug)
	}
	return &Settings{store: s}, nil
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
	mfa, err := account.ParseMFARule(row.MfaRule)
	if err != nil {
		errs = append(errs, err)
	}
	if err := errors.Join(errs...); err != nil {
		return account.Settings{}, fmt.Errorf("the site's settings in the database cannot be read: %w", err)
	}
	return account.Settings{Signup: signup, Invites: invites, MFA: mfa}, nil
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
// returns the settings saved. An error change returns is returned as it
// is, and changes nothing; so does a value change leaves that is not one
// of its set's constants, which is a bug.
func (s *Settings) Change(ctx context.Context, change func(*account.Settings) error) (account.Settings, error) {
	if err := s.Made(); err != nil {
		return account.Settings{}, err
	}
	var saved account.Settings
	err := s.store.InTx(ctx, func(q *storedb.Queries) error {
		set, err := settingsIn(ctx, q)
		if err != nil {
			return err
		}
		if err := change(&set); err != nil {
			return err
		}
		signup, invites, mfa := set.Signup.String(), set.Invites.String(), set.MFA.String()
		if signup == "" || invites == "" || mfa == "" {
			return fmt.Errorf("app.Settings was given a setting that is not one of its constants, %s", bug)
		}
		n, err := q.SetSiteSettings(ctx, storedb.SetSiteSettingsParams{SignupMode: signup, InviteMakers: invites, MfaRule: mfa})
		if err != nil {
			return fmt.Errorf("the site's settings cannot be saved in the database: %w", err)
		}
		if n != 1 {
			return errors.New("the site's settings cannot be saved, as the database has no row for them: the " +
				"database's schema is damaged; restore a backup with pisati restore")
		}
		saved = set
		return nil
	})
	if err != nil {
		return account.Settings{}, err
	}
	return saved, nil
}
