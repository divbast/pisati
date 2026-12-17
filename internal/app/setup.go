// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync/atomic"

	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/store"
	"github.com/divbast/pisati/internal/store/storedb"
)

// FieldToken is the setup token a visitor types on the setup page.
const FieldToken Field = "token"

// The messages the operator's log tells of the setup page with. Neither
// holds what was typed.
const (
	setupWrongToken = "wrong setup token typed on the setup page"
	setupOwnerMade  = "site's owner made on the setup page, and its browser sent to set up how the owner signs in"
)

// SetupDeps is what NewSetup builds Setup from: the store its transaction
// runs in; the accounts the owner is made among; the sessions its
// browser's session is started and ended through; Token, the setup token
// the operator gave, the zero SetupToken when none was given; and Logger,
// the operator's log. All but Token are required.
type SetupDeps struct {
	Store    *store.Store
	Accounts *Accounts
	Sessions *Sessions
	Token    auth.SetupToken
	Logger   *slog.Logger
}

// Setup makes the site's first owner, for a visitor who has the setup
// token: the operator's way to set up a new site without the command line.
// The owner it makes holds no sign-in method, and the visitor's browser
// gets a session that may only set it up, as every new account's does: it
// enrols as any account enrols. Until it has, the site is not set up yet;
// an owner never set up is swept UnenrolledLimit after its making, as
// every account made by its user is, so that an abandoned setup frees the
// owner's place.
//
// Its methods are safe for concurrent use. The zero Setup has no
// database: its methods return an error.
type Setup struct {
	store    *store.Store
	accounts *Accounts
	sessions *Sessions
	token    auth.SetupToken
	logger   *slog.Logger
	// done is whether State has found an owner that has set up how it
	// signs in. It is never cleared: the site keeps an owner once it has one,
	// as ownership only moves, and the owner's account is never deleted.
	done atomic.Bool
}

// NewSetup returns the Setup d describes, or an error naming each of d's
// fields that is missing.
func NewSetup(d SetupDeps) (*Setup, error) {
	var errs []error
	missing := func(field, what string) {
		errs = append(errs, fmt.Errorf("app.NewSetup was given no SetupDeps.%s: %s, %s", field, what, bug))
	}
	if d.Store.DB() == nil {
		missing("Store", "a store that store.Open returned")
	}
	if d.Accounts.Made() != nil {
		missing("Accounts", "Accounts that NewAccounts made")
	}
	if d.Sessions.Made() != nil {
		missing("Sessions", "Sessions that NewSessions made")
	}
	if d.Logger == nil {
		missing("Logger", "the operator's log")
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &Setup{store: d.Store, accounts: d.Accounts, sessions: d.Sessions, token: d.Token, logger: d.Logger}, nil
}

// Made returns nil for a Setup that NewSetup made, and an error for any
// other, the zero Setup and a nil one among them, whose methods can do
// nothing: as a caller wiring it up checks.
func (s *Setup) Made() error {
	if s == nil || s.store == nil {
		return errors.New("app.Setup was used without app.NewSetup, " + bug)
	}
	return nil
}

// HasToken reports whether the operator gave a setup token, without
// which the setup page is not offered.
func (s *Setup) HasToken() bool {
	return s != nil && s.token.Configured()
}

// SiteState is how far the site is set up. The zero SiteState is none.
type SiteState uint8

// The states of a site.
const (
	// SiteNoOwner is a site with no owner.
	SiteNoOwner SiteState = iota + 1
	// SiteOwnerNotSetUp is a site whose owner has not set up how it signs
	// in.
	SiteOwnerNotSetUp
	// SiteSetUp is a site whose owner has set up how it signs in.
	SiteSetUp
)

// State reports how far the site is set up: SiteSetUp once it has an
// owner that has set up how it signs in, which pisati user create may have
// made as well as Begin, and from then on without reading the database;
// until then, each call reads it, so that the owner counts as soon as it
// has set up how it signs in.
func (s *Setup) State(ctx context.Context) (SiteState, error) {
	if err := s.Made(); err != nil {
		return 0, err
	}
	if s.done.Load() {
		return SiteSetUp, nil
	}
	enrolled, err := s.store.Queries().OwnerEnrolled(ctx)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return SiteNoOwner, nil
	case err != nil:
		return 0, fmt.Errorf("whether the site's owner has set up how it signs in cannot be read from the database: %w",
			err)
	case !enrolled:
		return SiteOwnerNotSetUp, nil
	}
	s.done.Store(true)
	return SiteSetUp, nil
}

// Done reports whether the site is set up, as State says: SiteSetUp.
func (s *Setup) Done(ctx context.Context) (bool, error) {
	st, err := s.State(ctx)
	if err != nil {
		return false, err
	}
	return st == SiteSetUp, nil
}

// Begin makes the site's owner for the visitor who typed the setup token
// typed and the username name, from agent, the browser whose session, if
// any, is prev, and returns the cookie of the browser's new session, which
// may only set up how the owner signs in, of auth.MethodEnrolment.
//
// It checks the token first, before it reads anything, so that a wrong
// one tells nothing of the name, or of the site: a token that is not the
// one the operator gave is an *InvalidError of FieldToken with Wrong, which
// the operator's log tells of, never with what was typed. Then, in one
// write transaction, so that of two visitors at once one alone makes the
// owner:
//   - an owner already, set up or not, is a *ConflictError wrapping
//     ErrOwnerExists;
//   - name, as web trimmed it, is read as a username: one of the wrong
//     length or form is an *InvalidError of FieldUsername with Malformed, and a
//     reserved one with NotAllowed, each wrapping account's error; one an
//     account has, or had, with Taken;
//   - the owner is made, active, of OriginSetup, by the account, with no
//     sign-in method, and its security log records account-created;
//   - prev ends, as a sign-in ends the session its browser came with;
//   - the owner's first session starts, which ends once the owner has set
//     up how it signs in, as any account's does, giving way to a full one.
//
// With no setup token given, Begin is a *NotFoundError, as the setup page is.
func (s *Setup) Begin(ctx context.Context, typed, name string, prev Session, agent auth.Agent) (http.Cookie, error) {
	if err := s.Made(); err != nil {
		return http.Cookie{}, err
	}
	if !s.token.Configured() {
		return http.Cookie{}, &NotFoundError{}
	}
	if !s.token.Matches(typed) {
		s.logger.WarnContext(ctx, setupWrongToken)
		return http.Cookie{}, &InvalidError{Field: FieldToken, Reason: Wrong}
	}
	var c http.Cookie
	err := inTx(ctx, s.store, func(q *storedb.Queries, ops *opLog) error {
		switch _, err := q.OwnerID(ctx); {
		case err == nil:
			return fmt.Errorf("%w: %w", &ConflictError{}, ErrOwnerExists)
		case !errors.Is(err, sql.ErrNoRows):
			return fmt.Errorf("the site's owner cannot be read from the database: %w", err)
		}
		u, err := account.ParseUsername(name)
		if err != nil {
			return usernameRefused(err)
		}
		owner, err := s.accounts.create(ctx, s.accounts.log.in(q, ops), ActorAccount, NewAccount{
			Username: u, Role: account.RoleOwner, State: account.StateActive, Origin: OriginSetup,
		})
		if err != nil {
			return err
		}
		if err := s.sessions.destroyIn(ctx, q, ops, prev, endSignedInAgain); err != nil {
			return err
		}
		if c, err = s.sessions.renew(ctx, q, ops, owner.ID, auth.MethodEnrolment, StepUpNow, agent, startSignIn); err != nil {
			return err
		}
		ops.add(func(ctx context.Context) {
			s.logger.InfoContext(ctx, setupOwnerMade, "account", owner.PublicID.String())
		})
		return nil
	})
	if err != nil {
		return http.Cookie{}, err
	}
	return c, nil
}

// usernameRefused returns the *InvalidError of FieldUsername that err, a
// refusal of account.ParseUsername, comes to, wrapping err: NotAllowed for
// a reserved name, and Malformed for any other.
func usernameRefused(err error) error {
	reason := Malformed
	if errors.Is(err, account.ErrUsernameReserved) {
		reason = NotAllowed
	}
	return fmt.Errorf("%w: %w", &InvalidError{Field: FieldUsername, Reason: reason}, err)
}
