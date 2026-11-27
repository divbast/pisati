// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"time"

	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/store"
	"github.com/divbast/pisati/internal/store/storedb"
)

// The bounds of invites.
const (
	// InvitesPerAccount is how many invites that still work an account
	// may have at once: 20.
	InvitesPerAccount = 20
	// MinInviteUses and MaxInviteUses are the fewest and the most
	// accounts one invite may make: 1 and 100.
	MinInviteUses = 1
	MaxInviteUses = 100
	// DefaultInviteUses is how many accounts an invite makes when its
	// maker does not say: 1.
	DefaultInviteUses = 1
	// InviteKept is how long an invite is kept once it no longer works,
	// so that its maker still sees what it made: 30 days, after which
	// Sweep deletes it.
	InviteKept = 30 * 24 * time.Hour
)

// The fields of the form that makes an invite.
const (
	// FieldExpires is how long the invite works.
	FieldExpires Field = "expires"
	// FieldUses is how many accounts it may make.
	FieldUses Field = "uses"
)

// ErrInvitesFull is a new invite from an account that has
// InvitesPerAccount invites that still work: one of them is withdrawn, or
// runs out, first.
var ErrInvitesFull = errors.New("the account has as many invites that still work as it may have")

// InviteExpiry is how long an invite works from its making: a day, 7
// days or 30 days. The zero InviteExpiry is Expiry7Days, the default.
// String spells each as the command line and the form take it, and
// ParseInviteExpiry reads that spelling back.
type InviteExpiry uint8

// How long an invite works.
const (
	// Expiry7Days is 7 days, the default.
	Expiry7Days InviteExpiry = iota
	// Expiry1Day is one day.
	Expiry1Day
	// Expiry30Days is 30 days.
	Expiry30Days
)

// String returns e as the command line and the form spell it: 1d, 7d or
// 30d; "" for any value that is not one of the constants.
func (e InviteExpiry) String() string {
	switch e {
	case Expiry1Day:
		return "1d"
	case Expiry7Days:
		return "7d"
	case Expiry30Days:
		return "30d"
	}
	return ""
}

// Lifetime returns how long an invite of e works: 0 for any value that is
// not one of the constants.
func (e InviteExpiry) Lifetime() time.Duration {
	const day = 24 * time.Hour
	switch e {
	case Expiry1Day:
		return day
	case Expiry7Days:
		return 7 * day
	case Expiry30Days:
		return 30 * day
	}
	return 0
}

// ParseInviteExpiry returns the InviteExpiry that String spells as s, or
// false for any other s.
func ParseInviteExpiry(s string) (InviteExpiry, bool) {
	for _, e := range []InviteExpiry{Expiry1Day, Expiry7Days, Expiry30Days} {
		if e.String() == s {
			return e, true
		}
	}
	return 0, false
}

// InviteSpec is an invite to make: how long it works, and how many
// accounts it may make, 1 to MaxInviteUses.
type InviteSpec struct {
	Expiry InviteExpiry
	Uses   int
}

// InviteMaker is who makes, lists or withdraws invites: *MakerSession, an
// account signed in, or *MakerOperator, the operator with the command
// line. Each is a pointer type, so a value of the struct alone is no
// InviteMaker.
//
//sumtype:decl
type InviteMaker interface {
	inviteMaker()
}

// MakerSession is an account signed in, with Session.
type MakerSession struct {
	Session Session
}

// MakerOperator is the site's operator, with the command line, whose
// invites belong to no account.
type MakerOperator struct{}

func (*MakerSession) inviteMaker()  {}
func (*MakerOperator) inviteMaker() {}

// Each variant is an InviteMaker as a pointer, and only as one.
var (
	_ InviteMaker = (*MakerSession)(nil)
	_ InviteMaker = (*MakerOperator)(nil)
)

// Invite is an invite as its maker sees it: its public ID; Uses, how many
// accounts it has made, of MaxUses; when it stops working; and whether it
// has ended: withdrawn, run out of time, or used up.
type Invite struct {
	ID            account.PublicID
	Uses, MaxUses int
	Expires       time.Time
	Ended         bool
}

// InviteView is what the page of an invite that works shows: when it
// stops working.
type InviteView struct {
	Expires time.Time
}

// InvitesDeps is what NewInvites builds Invites from, each required: the
// store its transactions run in; Logger, the operator's log; Clock; and
// Rand, which gives the invites' tokens and public IDs, and must be safe
// for concurrent use, as crypto/rand's Reader is.
type InvitesDeps struct {
	Store  *store.Store
	Logger *slog.Logger
	Clock  func() time.Time
	Rand   io.Reader
}

// Invites makes, lists, withdraws and checks invites. Its methods are
// safe for concurrent use. The zero Invites has no database: its methods
// return an error.
type Invites struct {
	store  *store.Store
	logger *slog.Logger
	clock  func() time.Time
	rnd    io.Reader
}

// NewInvites returns the Invites d describes, or an error naming each of
// d's fields that is missing.
func NewInvites(d InvitesDeps) (*Invites, error) {
	var errs []error
	missing := func(field, what string) {
		errs = append(errs, fmt.Errorf("app.NewInvites was given no InvitesDeps.%s: %s, %s", field, what, bug))
	}
	if d.Store.DB() == nil {
		missing("Store", "a store that store.Open returned")
	}
	if d.Logger == nil {
		missing("Logger", "the operator's log")
	}
	if d.Clock == nil {
		missing("Clock", "a clock")
	}
	if d.Rand == nil {
		missing("Rand", "a random source")
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &Invites{store: d.Store, logger: d.Logger, clock: d.Clock, rnd: d.Rand}, nil
}

// Made returns nil for Invites that NewInvites made, and an error for any
// other, the zero Invites and a nil one among them, whose methods can do
// nothing: as a caller wiring it up checks.
func (i *Invites) Made() error {
	if i == nil || i.store == nil {
		return errors.New("app.Invites was used without app.NewInvites, " + bug)
	}
	return nil
}

// The messages the operator's log tells of an invite an account makes or
// withdraws with, each with the account's public ID and the invite's,
// never its token. The operator's own are told by the command line.
const (
	inviteMade      = "invite made on the invites page"
	inviteWithdrawn = "invite withdrawn on the invites page"
)

// maker is who an InviteMaker is, as the database holds an invite's
// maker: an account's row, or none for the operator; and the account,
// for one.
type maker struct {
	id      sql.NullInt64
	account account.Account
}

// makerOf returns who by is, once by may list and withdraw its invites:
// any full session, whatever its role or the invites setting now, so that
// an account may still withdraw what it made. It returns *Unauthenticated
// for a MakerSession with no session, and *Forbidden for one whose session
// may not do all its account's role allows.
func makerOf(by InviteMaker) (maker, error) {
	switch by := by.(type) {
	case *MakerOperator:
		return maker{}, nil
	case *MakerSession:
		user, ok := by.Session.User()
		if !ok {
			return maker{}, &Unauthenticated{}
		}
		switch scope := by.Session.Scope(); scope {
		case account.ScopeFull:
		case account.ScopeEnrol, account.ScopeRecover:
			return maker{}, &Forbidden{}
		default:
			return maker{}, fmt.Errorf("a session has the scope %d, which app does not know, %s", scope, bug)
		}
		return maker{id: sql.NullInt64{Int64: int64(user), Valid: true}, account: by.Session.Account()}, nil
	default:
		return maker{}, fmt.Errorf("app.Invites was given the maker %T, which it does not know, %s", by, bug)
	}
}

// MayMake reports whether s may make invites, as the invites page offers
// to: a full session whose account's role may, as the site's invites
// setting says now. Make also asks that it has just stepped up.
func (i *Invites) MayMake(ctx context.Context, s Session) (bool, error) {
	if err := i.Made(); err != nil {
		return false, err
	}
	if _, ok := s.User(); !ok || s.Scope() != account.ScopeFull {
		return false, nil
	}
	set, err := settingsIn(ctx, i.store.Queries())
	if err != nil {
		return false, err
	}
	return account.CanInvite(s.Account().Role, set), nil
}

// Make makes the invite spec describes, by, and returns it and its token,
// which only this answer holds: the database keeps its SHA-256 alone. An
// account makes one only with a full session that has stepped up within
// auth.StepUpWindow, whose role may make invites, as account.CanInvite
// says of the site's invites setting now, and while it has fewer than
// InvitesPerAccount that still work, counted in the same transaction; the
// operator, with the command line, at any time. It returns:
//   - *Unauthenticated for a MakerSession with no session, *Forbidden for
//     one whose session may not do all its role allows, or whose role may
//     not make invites, and *StepUpRequired for one that has not just
//     stepped up;
//   - *Invalid of FieldUses with NotAllowed for uses outside 1 to
//     MaxInviteUses;
//   - a *Conflict wrapping ErrInvitesFull for an account at its bound.
//
// An expiry that is none of the constants is a bug, and an error. An
// account's invite is told to the operator's log.
func (i *Invites) Make(ctx context.Context, by InviteMaker, spec InviteSpec) (Invite, auth.Token, error) {
	if err := i.Made(); err != nil {
		return Invite{}, auth.Token{}, err
	}
	m, err := makerOf(by)
	if err != nil {
		return Invite{}, auth.Token{}, err
	}
	now := i.clock()
	if s, ok := by.(*MakerSession); ok && !s.Session.Fresh(now) {
		// The role first, which a step-up would not change.
		may, err := i.MayMake(ctx, s.Session)
		switch {
		case err != nil:
			return Invite{}, auth.Token{}, err
		case !may:
			return Invite{}, auth.Token{}, &Forbidden{}
		}
		return Invite{}, auth.Token{}, &StepUpRequired{}
	}
	lifetime := spec.Expiry.Lifetime()
	switch {
	case lifetime == 0:
		return Invite{}, auth.Token{}, fmt.Errorf("app.Invites.Make was given the expiry %d, which is none of the "+
			"expiries, %s", spec.Expiry, bug)
	case spec.Uses < MinInviteUses || spec.Uses > MaxInviteUses:
		return Invite{}, auth.Token{}, &Invalid{Field: FieldUses, Reason: NotAllowed}
	}
	var made Invite
	var tok auth.Token
	err = inTx(ctx, i.store, func(q *storedb.Queries, ops *opLog) error {
		if m.id.Valid {
			set, err := settingsIn(ctx, q)
			if err != nil {
				return err
			}
			if !account.CanInvite(m.account.Role, set) {
				return &Forbidden{}
			}
			live, err := q.LiveInvitesOf(ctx, storedb.LiveInvitesOfParams{MakerID: m.id, Now: now.UnixMilli()})
			if err != nil {
				return fmt.Errorf("the account's invites cannot be counted in the database: %w", err)
			}
			if live >= InvitesPerAccount {
				return fmt.Errorf("%w: %w", &Conflict{}, ErrInvitesFull)
			}
		}
		if made, tok, err = i.insert(ctx, q, m, spec, now, now.Add(lifetime)); err != nil {
			return err
		}
		if m.id.Valid {
			public := m.account.PublicID.String()
			ops.add(func(ctx context.Context) {
				i.logger.InfoContext(ctx, inviteMade, "account", public, "invite", made.ID.String())
			})
		}
		return nil
	})
	if err != nil {
		return Invite{}, auth.Token{}, err
	}
	return made, tok, nil
}

// insert stores a new invite of m's, as spec says, made at now and working
// until expires, with a token and a public ID drawn from i's random
// source, through q, and returns it and its token.
func (i *Invites) insert(ctx context.Context, q *storedb.Queries, m maker, spec InviteSpec, now, expires time.Time) (
	Invite, auth.Token, error,
) {
	tok, err := drawToken(i.rnd, "an invite's token")
	if err != nil {
		return Invite{}, auth.Token{}, err
	}
	var b [16]byte
	if _, err := io.ReadFull(i.rnd, b[:]); err != nil {
		return Invite{}, auth.Token{}, fmt.Errorf("the %d random bytes of a new invite's public ID cannot be read: %w", len(b), err)
	}
	public, err := account.NewPublicID(b)
	if err != nil {
		return Invite{}, auth.Token{}, fmt.Errorf("a new invite's public ID cannot be made: %w", err)
	}
	digest := tok.Digest()
	if err := q.InsertInvite(ctx, storedb.InsertInviteParams{
		PublicID: public.String(), TokenHash: digest[:], MakerID: m.id, MaxUses: int64(spec.Uses),
		ExpiresAt: expires.UnixMilli(), CreatedAt: now.UnixMilli(),
	}); err != nil {
		return Invite{}, auth.Token{}, fmt.Errorf("the invite cannot be saved in the database: %w", err)
	}
	return Invite{ID: public, MaxUses: spec.Uses, Expires: time.UnixMilli(expires.UnixMilli()).UTC()}, tok, nil
}

// List calls each with every invite by has made, the newest first, as it
// reads them, rowBatch at a time, so that it holds no more than that many
// however many there are: for an account, the invites it made, which any
// full session of it lists, whatever its role and the invites setting
// now; for the operator, those made with the command line. It returns
// makerOf's errors, and stops at the first error each returns, and
// returns it.
func (i *Invites) List(ctx context.Context, by InviteMaker, each func(Invite) error) error {
	if err := i.Made(); err != nil {
		return err
	}
	m, err := makerOf(by)
	if err != nil {
		return err
	}
	now := i.clock()
	before := int64(math.MaxInt64)
	for {
		rows, err := i.store.Queries().ListInvitesOf(ctx, storedb.ListInvitesOfParams{
			MakerID: m.id, Before: before, Batch: rowBatch,
		})
		if err != nil {
			return fmt.Errorf("the invites cannot be read from the database: %w", err)
		}
		for _, r := range rows {
			public, err := parsePublicID(r.PublicID)
			if err != nil {
				return fmt.Errorf("an invite in the database cannot be read: %w", err)
			}
			if err := each(Invite{
				ID: public, Uses: int(r.Uses), MaxUses: int(r.MaxUses), Expires: time.UnixMilli(r.ExpiresAt).UTC(),
				Ended: r.RevokedAt.Valid || r.ExpiresAt <= now.UnixMilli() || r.Uses >= r.MaxUses,
			}); err != nil {
				return err
			}
			before = r.ID
		}
		if len(rows) < rowBatch {
			return nil
		}
	}
}

// Revoke withdraws the invite id, by, so that it no longer works: an
// account's own, which any full session of it withdraws, stepped up or
// not, and whatever its role and the invites setting now; or, for the
// operator, one made with the command line. An invite withdrawn already
// changes nothing. One that is not by's, or does not exist, is a
// *NotFound; and makerOf's errors are returned. An account's withdrawal is
// told to the operator's log.
func (i *Invites) Revoke(ctx context.Context, by InviteMaker, id account.PublicID) error {
	if err := i.Made(); err != nil {
		return err
	}
	m, err := makerOf(by)
	if err != nil {
		return err
	}
	return inTx(ctx, i.store, func(q *storedb.Queries, ops *opLog) error {
		row, err := q.InviteOf(ctx, storedb.InviteOfParams{PublicID: id.String(), MakerID: m.id})
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return &NotFound{}
		case err != nil:
			return fmt.Errorf("the invite cannot be read from the database: %w", err)
		case row.Revoked:
			return nil
		}
		now := i.clock().UnixMilli()
		if _, err := q.RevokeInvite(ctx, storedb.RevokeInviteParams{Now: sql.NullInt64{Int64: now, Valid: true}, ID: row.ID}); err != nil {
			return fmt.Errorf("the invite cannot be withdrawn in the database: %w", err)
		}
		if m.id.Valid {
			public := m.account.PublicID.String()
			ops.add(func(ctx context.Context) {
				i.logger.InfoContext(ctx, inviteWithdrawn, "account", public, "invite", id.String())
			})
		}
		return nil
	})
}

// Check returns what the page of the invite t shows, and changes nothing,
// so that a chat's preview of the link leaves it as it was: an invite that
// does not exist, has run out of time, been withdrawn or used up, or
// whose maker is an account that is not active, is a *NotFound, as each
// is an invite that does not work, and the zero Token is one too, which
// reads no database.
func (i *Invites) Check(ctx context.Context, t auth.Token) (InviteView, error) {
	if err := i.Made(); err != nil {
		return InviteView{}, err
	}
	digest := t.Digest()
	if digest == (auth.Digest{}) {
		return InviteView{}, &NotFound{}
	}
	expires, err := i.store.Queries().LiveInvite(ctx, storedb.LiveInviteParams{TokenHash: digest[:], Now: i.clock().UnixMilli()})
	if errors.Is(err, sql.ErrNoRows) {
		return InviteView{}, &NotFound{}
	}
	if err != nil {
		return InviteView{}, fmt.Errorf("the invite cannot be read from the database: %w", err)
	}
	return InviteView{Expires: time.UnixMilli(expires).UTC()}, nil
}

// takenInvite is an invite one of whose uses a new account has taken: its
// row, and its public ID.
type takenInvite struct {
	row    inviteRow
	public account.PublicID
}

// takeInviteUse takes one use of the invite t, through q, at now, when it
// works, as Check says, and returns it; or false, taking nothing, when it
// does not, the zero Token among them.
func takeInviteUse(ctx context.Context, q *storedb.Queries, t auth.Token, now time.Time) (takenInvite, bool, error) {
	digest := t.Digest()
	if digest == (auth.Digest{}) {
		return takenInvite{}, false, nil
	}
	row, err := q.TakeInviteUse(ctx, storedb.TakeInviteUseParams{
		Now: sql.NullInt64{Int64: now.UnixMilli(), Valid: true}, TokenHash: digest[:],
	})
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return takenInvite{}, false, nil
	case err != nil:
		return takenInvite{}, false, fmt.Errorf("a use of the invite cannot be taken in the database: %w", err)
	}
	public, err := parsePublicID(row.PublicID)
	if err != nil {
		return takenInvite{}, false, fmt.Errorf("an invite in the database cannot be read: %w", err)
	}
	return takenInvite{row: inviteRow(row.ID), public: public}, true, nil
}

// Sweep deletes every invite that ended InviteKept or more before now,
// however it ended: run out of time, withdrawn, or used up; and returns
// how many it deleted, at most 500 in each write transaction. The accounts
// an invite made keep nothing of it. On an error it returns the error and
// how many it had deleted before it.
func (i *Invites) Sweep(ctx context.Context) (int, error) {
	if err := i.Made(); err != nil {
		return 0, err
	}
	ended := i.clock().Add(-InviteKept).UnixMilli()
	n, err := sweepInBatches(ctx, i.store, func(ctx context.Context, q *storedb.Queries, _ *opLog) (int64, error) {
		return q.SweepInvites(ctx, storedb.SweepInvitesParams{Ended: ended, Batch: rowBatch})
	})
	if err != nil {
		return n, fmt.Errorf("the invites ended %d days ago cannot be deleted from the database: %w",
			int(InviteKept/(24*time.Hour)), err)
	}
	return n, nil
}
