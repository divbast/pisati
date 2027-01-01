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
	"github.com/pisati-platform/pisati/internal/core/admin"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// Changer is who makes a change that the admin panel and the command line
// share: ByOperator, the site's operator, with the command line; or
// ByAdmin, an admin of the site or its owner, in the panel. Each change
// checks a ByAdmin inside its own write transaction, against the
// database as it is then, and writes its entry in the panel's history in
// the same transaction.
//
//sumtype:decl
type Changer interface {
	changer()
}

// ByOperator is the site's operator, with the command line, which may do
// everything the command line offers: nothing about it is checked.
type ByOperator struct{}

// ByAdmin is the owner or an admin of the site, in the admin panel, with
// Session. Inside each change's transaction, the session must still be a
// full one of an active owner or admin, as the database holds the
// account then, else the change is a *NotFoundError; it must have
// stepped up within auth.StepUpWindow, else a *StepUpRequiredError; and
// admin.May must allow the change, else a *ForbiddenError. Each is
// checked in that order, and each refusal changes nothing.
type ByAdmin struct {
	Session Session
}

func (ByOperator) changer() {}
func (ByAdmin) changer()    {}

// changeBy is who makes a change, once begin has let it: the Actor an
// account's security log records it by; and, for the history, the admin,
// by the account's row and public ID, both zero for the command line;
// and when the change is made.
type changeBy struct {
	actor  Actor
	user   auth.UserID
	public account.PublicID
	at     time.Time
}

// begin returns who by is, at now, once by may do act on on, read through
// q, inside the transaction of the change: ByOperator at once, and
// ByAdmin once panelAdmin lets its session in and admin.May allows act on
// on, else a *ForbiddenError. A by that is nil, or none of the variants,
// is a bug, and an error.
func begin(ctx context.Context, q *storedb.Queries, by Changer, now time.Time, act admin.Act, on admin.On) (changeBy,
	error,
) {
	switch by := by.(type) {
	case ByOperator:
		return changeBy{actor: ActorOperatorCLI, at: now}, nil
	case ByAdmin:
		user, role, err := panelAdmin(ctx, q, by.Session, now)
		if err != nil {
			return changeBy{}, err
		}
		if !admin.May(role, act, on) {
			return changeBy{}, &ForbiddenError{}
		}
		return changeBy{actor: ActorAdmin, user: user, public: by.Session.Account().PublicID, at: now}, nil
	}
	return changeBy{}, fmt.Errorf("app was given the changer %T, which it does not know, %s", by, bug)
}

// panelAdmin returns the account of s and its role, as q reads them at
// now, when s may use the admin panel: s is a session that still has the
// ID it was loaded by, of an account that is, as the database holds it now, active and the
// site's owner or an admin, and full, as account.Account.Scope says of
// that account and the method s signed in with; else a *NotFoundError, as
// for anyone who is not an admin. A session that may use the panel but
// has not stepped up within auth.StepUpWindow of now, as Session.Fresh
// says, is a *StepUpRequiredError.
func panelAdmin(ctx context.Context, q *storedb.Queries, s Session, now time.Time) (auth.UserID, account.Role, error) {
	user, role, err := adminSession(ctx, q, s)
	if err != nil {
		return 0, 0, err
	}
	if !s.Fresh(now) {
		return 0, 0, &StepUpRequiredError{}
	}
	return user, role, nil
}

// adminSession is panelAdmin without its last check: it returns the
// account of s and its role when s may use the admin panel, whether or
// not it has stepped up lately, else a *NotFoundError.
func adminSession(ctx context.Context, q *storedb.Queries, s Session) (auth.UserID, account.Role, error) {
	user, ok := s.User()
	if !ok {
		return 0, 0, &NotFoundError{}
	}
	// By its row and the ID it was loaded by, as a row of a session that
	// ended may be given to a new one.
	live, err := heldBy(ctx, q, s)
	if err != nil {
		return 0, 0, err
	}
	if !live {
		return 0, 0, &NotFoundError{}
	}
	standing, err := q.UserStanding(ctx, int64(user))
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, &NotFoundError{}
	}
	if err != nil {
		return 0, 0, fmt.Errorf("the account's role cannot be read from the database: %w", err)
	}
	role, err := account.ParseRole(standing.Role)
	if err != nil {
		return 0, 0, fmt.Errorf("an account in the database cannot be read: %w", err)
	}
	state, err := account.ParseState(standing.State)
	if err != nil {
		return 0, 0, fmt.Errorf("an account in the database cannot be read: %w", err)
	}
	held := account.Account{Role: role, State: state}
	if !role.Privileged() || held.Scope(s.Method()) != account.ScopeFull {
		return 0, 0, &NotFoundError{}
	}
	return user, role, nil
}

// accountOn returns the account acct as an act of by's is done on it: by
// its role, as the caller read it in the change's transaction, and
// whether it is the account of by's session.
func accountOn(by Changer, acct account.Account) admin.On {
	self := false
	if a, ok := by.(ByAdmin); ok {
		user, _ := a.Session.User()
		self = user == acct.ID
	}
	return admin.Account{Role: acct.Role, Self: self}
}

// missing returns what a change by by of an account that does not exist
// answers, through q at now: for ByAdmin, panelAdmin's refusal first, so
// that someone who may not use the panel learns nothing of which accounts
// exist; and else a *NotFoundError.
func missing(ctx context.Context, q *storedb.Queries, by Changer, now time.Time) error {
	if a, ok := by.(ByAdmin); ok {
		if _, _, err := panelAdmin(ctx, q, a.Session, now); err != nil {
			return err
		}
	}
	return &NotFoundError{}
}
