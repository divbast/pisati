// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/admin"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// FieldNote is the note an applicant writes as it applies for an account.
const FieldNote Field = "note"

// ErrNoApplication is an approval or a decline of an account that has no
// application waiting: one that is not pending, or that has not yet set
// up how it signs in, which finishes its application.
var ErrNoApplication = errors.New("the account has no application waiting for approval")

// SignupForm is what a visitor sends to make an account: the username and
// the note as typed, which Begin reads; Invite, the token of the invite
// the visitor came with, the zero Token for none; Agent, the browser and
// system the visitor came from; and Session, the browser's own session,
// the zero Session for none, which ends as the new account's starts.
type SignupForm struct {
	Username, Note string
	Invite         auth.Token
	Agent          auth.Agent
	Session        Session
}

// SignupDeps is what NewSignups builds Signups from, each required: the
// store its transactions run in; the accounts a new one is made among;
// the sessions its browser's session is started and ended through;
// Logger, the operator's log; Clock; and Mode, the site's mode,
// config.Site.Mode, whose zero value is multi: in single mode no one signs
// up, as site.SignUpOpen says, not even with an invite.
type SignupDeps struct {
	Store    *store.Store
	Accounts *Accounts
	Sessions *Sessions
	Logger   *slog.Logger
	Clock    func() time.Time
	Mode     site.Mode
}

// Signups makes the accounts visitors ask for, through the sign-up form,
// the application form or an invite, as the site's sign-up mode says, and
// lets the operator approve or decline the applications. Its methods are
// safe for concurrent use. The zero Signups has no database: its methods
// return an error.
type Signups struct {
	store    *store.Store
	accounts *Accounts
	sessions *Sessions
	logger   *slog.Logger
	clock    func() time.Time
	mode     site.Mode
}

// NewSignups returns the Signups d describes, or an error naming each of
// d's fields that is missing.
func NewSignups(d SignupDeps) (*Signups, error) {
	if err := missingDeps("app.NewSignups", "SignupDeps",
		depNeed{"Store", "a store that store.Open returned", d.Store.DB() == nil},
		depNeed{"Accounts", "Accounts that NewAccounts made", d.Accounts.Made() != nil},
		depNeed{"Sessions", "Sessions that NewSessions made", d.Sessions.Made() != nil},
		depNeed{"Logger", "the operator's log", d.Logger == nil},
		depNeed{"Clock", "a clock", d.Clock == nil},
		depNeed{"Mode", "one of the site's modes", d.Mode.String() == ""},
	); err != nil {
		return nil, err
	}
	return &Signups{
		store: d.Store, accounts: d.Accounts, sessions: d.Sessions, logger: d.Logger, clock: d.Clock, mode: d.Mode,
	}, nil
}

// Made returns nil for Signups that NewSignups made, and an error for any
// other, the zero Signups and a nil one among them, whose methods can do
// nothing: as a caller wiring it up checks.
func (s *Signups) Made() error {
	if s == nil || s.store == nil {
		return errors.New("app.Signups was used without app.NewSignups, " + bug)
	}
	return nil
}

// The message the operator's log tells of an account a visitor made with.
const signedUp = "account made by sign-up, and its browser sent to set up how it signs in"

// Begin makes the account f asks for, and returns the cookie of the
// browser's new session, which may only set up how the account signs in,
// of auth.MethodEnrolment. It does it all in one write transaction, so
// that of two visitors at once who ask for one name, or for an invite's
// last use, one alone gets it:
//   - with an invite, it takes one of the invite's uses: an invite that
//     does not work, as Invites.Check says, its maker's right to make
//     invites judged under the settings this transaction reads, is a
//     *NotFoundError, whatever else f holds, so that it tells nothing of a
//     name;
//   - the site's sign-up mode then decides, as account.EntryFor says: no
//     account, as a closed sign-up without an invite, is a *ForbiddenError,
//     whatever else f holds;
//   - f's username is read as one: one of the wrong length or form is an
//     *InvalidError of FieldUsername with Malformed, and a reserved one with
//     NotAllowed, each wrapping account's error; for an application, the
//     note too, of 1 to account.MaxNoteChars characters: none is an
//     *InvalidError of FieldNote with Required, a longer one TooLong, and one
//     of control characters or bytes that are not text Malformed. A name
//     and a note both refused are joined, so that the form says both;
//   - the account is made, a user, of OriginSignup, or of OriginInvite
//     naming its invite, by the account itself: active, or pending with
//     its note while sign-up needs approval; a name an account has, or
//     had, is an *InvalidError of FieldUsername with Taken;
//   - f's session ends, as a sign-in ends the session its browser came
//     with, and the account's first session starts, which ends once the
//     account has set up how it signs in: an active account's gives way
//     to a full session, and an applicant's to none, as its application
//     waits.
//
// The operator's log tells of the account made, with its public ID, its
// origin and its state, and the invite's public ID, never its token.
func (s *Signups) Begin(ctx context.Context, f SignupForm) (http.Cookie, error) {
	if err := s.Made(); err != nil {
		return http.Cookie{}, err
	}
	via := account.ViaDirect
	// In single mode an invite, which a multi site may have made, opens
	// nothing: it is not used, and the sign-up is refused as closed.
	if f.Invite.Digest() != (auth.Digest{}) && s.mode != site.ModeSingle {
		via = account.ViaInvite
	}
	var c http.Cookie
	err := inTx(ctx, s.store, func(q *storedb.Queries, ops *opLog) error {
		set, err := settingsIn(ctx, q)
		if err != nil {
			return err
		}
		var used takenInvite
		if via == account.ViaInvite {
			var ok bool
			if used, ok, err = takeInviteUse(ctx, q, f.Invite, s.clock(), set); err != nil {
				return err
			}
			if !ok {
				return &NotFoundError{}
			}
		}
		n, err := newSignup(account.EntryFor(site.SignUpOpen(s.mode, set.Signup), via), f)
		if err != nil {
			return err
		}
		n.invite = used.row
		made, err := s.accounts.create(ctx, s.accounts.log.in(q, ops), ActorAccount, n)
		if err != nil {
			return err
		}
		if err := s.sessions.destroyIn(ctx, q, ops, f.Session, endSignedInAgain); err != nil {
			return err
		}
		if c, err = s.sessions.renew(ctx, q, ops, made.ID, auth.MethodEnrolment, StepUpNow, f.Agent, startSignIn); err != nil {
			return err
		}
		attrs := []any{"account", made.PublicID.String(), "origin", n.Origin.String(), "state", n.State.String()}
		if used.row > 0 {
			attrs = append(attrs, "invite", used.public.String())
		}
		ops.add(func(ctx context.Context) { s.logger.InfoContext(ctx, signedUp, attrs...) })
		return nil
	})
	if err != nil {
		return http.Cookie{}, err
	}
	return c, nil
}

// newSignup returns the account that f asks for, as entry says it starts,
// or what refuses it: *ForbiddenError for no account; the refusals of f's
// username and, for an application, of its note, joined.
func newSignup(entry account.Entry, f SignupForm) (NewAccount, error) {
	n := NewAccount{Role: account.RoleUser, State: account.StateActive, Origin: OriginSignup}
	if f.Invite.Digest() != (auth.Digest{}) {
		n.Origin = OriginInvite
	}
	switch entry {
	case account.EntryActive:
	case account.EntryPending:
		n.State = account.StatePending
	case account.EntryRefused:
		return NewAccount{}, &ForbiddenError{}
	default:
		return NewAccount{}, fmt.Errorf("account.EntryFor gave the entry %d, which app.Signups does not know, %s", entry, bug)
	}
	var errs []error
	u, err := account.ParseUsername(f.Username)
	if err != nil {
		errs = append(errs, usernameRefused(err))
	}
	if n.State == account.StatePending {
		note, err := account.ParseNote(f.Note)
		if err != nil {
			errs = append(errs, noteRefused(err))
		}
		n.Note = note
	}
	if err := errors.Join(errs...); err != nil {
		return NewAccount{}, err
	}
	n.Username = u
	return n, nil
}

// noteRefused returns the *InvalidError of FieldNote that err, a refusal of
// account.ParseNote, comes to, wrapping err: Required for an empty note,
// TooLong for a long one, and Malformed for any other.
func noteRefused(err error) error {
	reason := Malformed
	switch {
	case errors.Is(err, account.ErrNoteEmpty):
		reason = Required
	case errors.Is(err, account.ErrNoteLong):
		reason = TooLong
	}
	return fmt.Errorf("%w: %w", &InvalidError{Field: FieldNote, Reason: reason}, err)
}

// Application is an applicant's account, as the operator sees it before
// approving or declining it: its username, its note, and when it applied.
type Application struct {
	Username account.Username
	Note     account.Note
	Applied  time.Time
}

// List calls each with every application waiting: every pending account
// that has set up how it signs in, which finishes its application, the
// oldest first, as it reads them: it reads rowBatch at a time, so that it
// holds no more than that many however many there are. An account still
// setting up how it signs in is no application yet, and is not listed.
// It stops at the first error each returns, and returns it. Applications
// made, approved or declined while it reads may or may not be among those
// it gives, as each batch is a read of its own.
func (s *Signups) List(ctx context.Context, each func(Application) error) error {
	if err := s.Made(); err != nil {
		return err
	}
	var afterCreated, afterID int64 = -1, 0
	for {
		rows, err := s.store.Queries().ListApplications(ctx, storedb.ListApplicationsParams{
			AfterCreated: afterCreated, AfterID: afterID, Batch: rowBatch,
		})
		if err != nil {
			return fmt.Errorf("the applications cannot be read from the database: %w", err)
		}
		for _, r := range rows {
			a, err := applicationOf(r)
			if err != nil {
				return err
			}
			if err := each(a); err != nil {
				return err
			}
			afterCreated, afterID = r.CreatedAt, r.ID
		}
		if len(rows) < rowBatch {
			return nil
		}
	}
}

// applicationOf returns the Application a row of ListApplications holds,
// or an error when it holds what this Pisati does not write.
func applicationOf(r storedb.ListApplicationsRow) (Application, error) {
	var errs []error
	u, err := account.ParseUsername(r.Username)
	if err != nil {
		errs = append(errs, err)
	}
	note, err := account.ParseNote(r.ApplicationNote.String)
	if err != nil {
		errs = append(errs, err)
	}
	if err := errors.Join(errs...); err != nil {
		return Application{}, fmt.Errorf("an application in the database cannot be read: %w", err)
	}
	return Application{Username: u, Note: note, Applied: time.UnixMilli(r.CreatedAt).UTC()}, nil
}

// application runs fn on the account u, by, in one write transaction, as
// Accounts.changeAs does, by admin.ActSignups on the site, once it is an
// application waiting, as List gives them: an account that is not one is a
// *ConflictError wrapping ErrNoApplication, and no account u a
// *NotFoundError. A by that is none of the changers is a bug, and an error
// that changes nothing.
func (s *Signups) application(ctx context.Context, by Changer, u account.Username,
	fn func(*storedb.Queries, *logTx, account.Account, changeBy) error,
) error {
	if err := s.Made(); err != nil {
		return err
	}
	return inTx(ctx, s.store, func(q *storedb.Queries, ops *opLog) error {
		who, err := begin(ctx, q, by, s.clock(), admin.ActSignups, admin.Site{})
		if err != nil {
			return err
		}
		acct, ok, err := s.accounts.find(ctx, q, u)
		if err != nil {
			return err
		}
		if !ok {
			return &NotFoundError{}
		}
		enrolled, err := q.UserEnrolled(ctx, int64(acct.ID))
		if err != nil {
			return fmt.Errorf("whether the account has set up how it signs in cannot be read from the database: %w", err)
		}
		if acct.State != account.StatePending || !enrolled {
			return fmt.Errorf("%w: %w", &ConflictError{}, ErrNoApplication)
		}
		return fn(q, s.accounts.log.in(q, ops), acct, who)
	})
}

// Approve approves the application of the account u, by: in one
// transaction, the account becomes active, gets its first blog
// (giveFirstBlog), and its security log records approved, by by. It may
// then sign in. An account with no application waiting, as List says, is
// a *ConflictError wrapping ErrNoApplication; no account u, a *NotFoundError.
func (s *Signups) Approve(ctx context.Context, by Changer, u account.Username) error {
	return s.application(ctx, by, u, func(q *storedb.Queries, log *logTx, acct account.Account, who changeBy) error {
		if err := setState(ctx, q, acct.ID, account.StateActive); err != nil {
			return err
		}
		acct.State = account.StateActive
		if err := giveFirstBlog(ctx, q, s.accounts.rnd, acct, s.clock()); err != nil {
			return err
		}
		if err := s.accounts.history.record(ctx, q, log.ops, who, Entry{
			Kind: admin.KindSignupApproved, Target: accountTarget(acct),
		}); err != nil {
			return err
		}
		return log.record(ctx, acct.ID, Event{Kind: EventApproved, Actor: who.actor})
	})
}

// Decline declines the application of the account u, by: in one
// transaction, its sessions end, if it has any, and the account is
// deleted with every row of it. It leaves no tombstone, as an application
// was never public, so its username is free again. An account with no
// application waiting, as List says, is a *ConflictError wrapping
// ErrNoApplication; no account u, a *NotFoundError.
func (s *Signups) Decline(ctx context.Context, by Changer, u account.Username) error {
	return s.application(ctx, by, u, func(q *storedb.Queries, log *logTx, acct account.Account, who changeBy) error {
		// Written while the account is there, which the deletion then
		// leaves known by its public ID alone.
		if err := s.accounts.history.record(ctx, q, log.ops, who, Entry{
			Kind: admin.KindSignupDeclined, Target: accountTarget(acct),
		}); err != nil {
			return err
		}
		if _, err := s.sessions.endAll(ctx, q, log.ops, acct.ID, acct.PublicID, endDeclined); err != nil {
			return err
		}
		if _, err := q.DeleteUser(ctx, int64(acct.ID)); err != nil {
			return fmt.Errorf("the declined account cannot be deleted from the database: %w", err)
		}
		return nil
	})
}
