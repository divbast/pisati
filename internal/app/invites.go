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
	"net/http"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/admin"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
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
	// InvitesShown is how many invites Page gives at most: 200, as the
	// security page shows the newest 200 events.
	InvitesShown = 200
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

// ErrSingleMode is an invite asked for on a site in single mode, which
// has one account: Make and MakeOnPage refuse it, as a *ForbiddenError for an
// account, and make nothing.
var ErrSingleMode = errors.New("the site is in single mode, so it has one account and makes no invite")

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
// account signed in; *MakerOperator, the operator with the command line;
// or *MakerAdmin, an admin of the site in the admin panel, who lists and
// withdraws every invite, and makes none. Each is a pointer type, so a
// value of the struct alone is no InviteMaker.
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

// MakerAdmin is an admin of the site, in the admin panel, with Session,
// which is checked as ByAdmin is: it lists and withdraws every invite,
// whoever made it, and makes none.
type MakerAdmin struct {
	Session Session
}

func (*MakerSession) inviteMaker()  {}
func (*MakerOperator) inviteMaker() {}
func (*MakerAdmin) inviteMaker()    {}

// Each variant is an InviteMaker as a pointer, and only as one.
var (
	_ InviteMaker = (*MakerSession)(nil)
	_ InviteMaker = (*MakerOperator)(nil)
	_ InviteMaker = (*MakerAdmin)(nil)
)

// Invite is an invite as its maker sees it: its public ID; Maker, the
// username of the account that made it, the zero Username for one the
// operator made; Uses, how many accounts it has made, of MaxUses; when it
// stops working; and whether it has ended: withdrawn, run out of time, or
// used up.
type Invite struct {
	ID            account.PublicID
	Maker         account.Username
	Uses, MaxUses int
	Expires       time.Time
	Ended         bool
}

// InviteView is what the page of an invite that works shows: when it
// stops working.
type InviteView struct {
	Expires time.Time
}

// InvitesDeps is what NewInvites builds Invites from, each required but
// Flows: the store its transactions run in; Logger, the operator's log;
// Clock; and Rand, which gives the invites' tokens and public IDs, and
// must be safe for concurrent use, as crypto/rand's Reader is. Flows
// keeps the invites page's step, as Step and MakeOnPage say; the command
// line, which has no keyring, gives none, and its Invites then refuse
// those two. Mode is the site's mode, config.Site.Mode, whose zero value
// is multi: in single mode no invite is made.
type InvitesDeps struct {
	Store  *store.Store
	Logger *slog.Logger
	Clock  func() time.Time
	Rand   io.Reader
	Flows  *Flows
	Mode   site.Mode
}

// Invites makes, lists, withdraws and checks invites. Its methods are
// safe for concurrent use. The zero Invites has no database: its methods
// return an error.
type Invites struct {
	store   *store.Store
	history *AdminHistory
	logger  *slog.Logger
	clock   func() time.Time
	rnd     io.Reader
	// flows is nil for the command line's Invites.
	flows *Flows
	mode  site.Mode
}

// NewInvites returns the Invites d describes, or an error naming each of
// d's fields that is missing.
func NewInvites(d InvitesDeps) (*Invites, error) {
	if err := missingDeps("app.NewInvites", "InvitesDeps",
		depNeed{"Store", "a store that store.Open returned", d.Store.DB() == nil},
		depNeed{"Logger", "the operator's log", d.Logger == nil},
		depNeed{"Clock", "a clock", d.Clock == nil},
		depNeed{"Rand", "a random source", d.Rand == nil},
		depNeed{"Flows", "Flows that NewFlows made, or nil for none", d.Flows != nil && d.Flows.Made() != nil},
		depNeed{"Mode", "one of the site's modes", d.Mode.String() == ""},
	); err != nil {
		return nil, err
	}
	return &Invites{
		store: d.Store, history: newAdminHistory(d.Store, d.Clock, d.Logger), logger: d.Logger, clock: d.Clock, rnd: d.Rand,
		flows: d.Flows, mode: d.Mode,
	}, nil
}

// Steps returns nil for Invites that keep the invites page's step, which
// NewInvites made with Flows, and an error for any other: as the site,
// whose page needs it, checks as it is wired up.
func (i *Invites) Steps() error {
	if err := i.Made(); err != nil {
		return err
	}
	if i.flows == nil {
		return errors.New("app.Invites was made with no Flows, so it keeps no step of the invites page, " + bug)
	}
	return nil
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
	// inviteRevoked is the operator's record of an invite withdrawn for
	// good, as its maker may no longer make invites.
	inviteRevoked = "invite withdrawn for good, as its maker may no longer make invites"
)

// revokedFor is why invites were withdrawn for good, as the operator's
// record of each says.
type revokedFor string

// The reasons.
const (
	revokedTurnedOff revokedFor = "its maker's account was turned off"
	revokedRole      revokedFor = "its maker's new role may not make invites"
	revokedSettings  revokedFor = "the site's settings no longer let its maker's role make invites"
)

// revokeInvitesOf withdraws for good, through q, every invite of the
// account maker's that still works, at now, as when it may no longer make
// invites, and holds in ops the operator's record of each, for why, by
// its public ID: so that none works again once the account may again.
func revokeInvitesOf(ctx context.Context, q *storedb.Queries, ops *opLog, logger *slog.Logger, maker auth.UserID,
	now time.Time, why revokedFor,
) error {
	ids, err := q.RevokeMakersInvites(ctx, storedb.RevokeMakersInvitesParams{
		Now: now.UnixMilli(), MakerID: sql.NullInt64{Int64: int64(maker), Valid: true},
	})
	if err != nil {
		return fmt.Errorf("the account's invites cannot be withdrawn in the database: %w", err)
	}
	tellRevoked(ops, logger, ids, why)
	return nil
}

// tellRevoked holds in ops the operator's record of each invite of ids,
// withdrawn for good for why.
func tellRevoked(ops *opLog, logger *slog.Logger, ids []string, why revokedFor) {
	for _, id := range ids {
		ops.add(func(ctx context.Context) { logger.InfoContext(ctx, inviteRevoked, "invite", id, "why", string(why)) })
	}
}

// maker is who an InviteMaker is, as the database holds an invite's
// maker: an account's row, or none for the operator; and the account,
// for one.
type maker struct {
	id      sql.NullInt64
	account account.Account
}

// makerOf returns who by is, once by may list and withdraw its invites: any
// full session, whatever its role or the invites setting now, so that an
// account may still withdraw what it made. It returns *UnauthenticatedError
// for a MakerSession with no session, and *ForbiddenError for one whose
// session may not do all its account's role allows, and for a MakerAdmin,
// which makes no invite, and lists and withdraws through adminMaker.
func makerOf(by InviteMaker) (maker, error) {
	switch by := by.(type) {
	case *MakerOperator:
		return maker{}, nil
	case *MakerAdmin:
		return maker{}, &ForbiddenError{}
	case *MakerSession:
		user, ok := by.Session.User()
		if !ok {
			return maker{}, &UnauthenticatedError{}
		}
		switch scope := by.Session.Scope(); scope {
		case account.ScopeFull:
		case account.ScopeEnrol, account.ScopeRecover:
			return maker{}, &ForbiddenError{}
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
// setting says now, on a site that is not in single mode. Make also asks that it has just stepped up.
func (i *Invites) MayMake(ctx context.Context, s Session) (bool, error) {
	if err := i.Made(); err != nil {
		return false, err
	}
	if _, ok := s.User(); !ok || s.Scope() != account.ScopeFull || i.mode == site.ModeSingle {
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
//   - *UnauthenticatedError for a MakerSession with no session,
//     *ForbiddenError for one whose session may not do all its role allows,
//     whose account is not active as the transaction reads it, or whose
//     role may not make invites, and *StepUpRequiredError for one that has
//     not just stepped up;
//   - *InvalidError of FieldUses with NotAllowed for uses outside 1 to
//     MaxInviteUses;
//   - a *ConflictError wrapping ErrInvitesFull for an account at its bound;
//   - ErrSingleMode on a site in single mode, for the operator, and for an
//     account a *ForbiddenError that wraps it, before anything else.
//
// An expiry that is none of the constants is a bug, and an error. An
// account's invite is told to the operator's log.
func (i *Invites) Make(ctx context.Context, by InviteMaker, spec InviteSpec) (Invite, auth.Token, error) {
	m, now, err := i.mayMake(ctx, by, spec)
	if err != nil {
		return Invite{}, auth.Token{}, err
	}
	var made Invite
	var tok auth.Token
	err = inTx(ctx, i.store, func(q *storedb.Queries, ops *opLog) error {
		var err error
		made, tok, err = i.makeIn(ctx, q, ops, m, spec, now)
		return err
	})
	if err != nil {
		return Invite{}, auth.Token{}, err
	}
	return made, tok, nil
}

// mayMake returns who by is, and the time, once by may make the invite
// spec describes, as Make judges it before its transaction.
func (i *Invites) mayMake(ctx context.Context, by InviteMaker, spec InviteSpec) (maker, time.Time, error) {
	if err := i.Made(); err != nil {
		return maker{}, time.Time{}, err
	}
	m, err := makerOf(by)
	if err != nil {
		return maker{}, time.Time{}, err
	}
	if i.mode == site.ModeSingle {
		if m.id.Valid {
			return maker{}, time.Time{}, fmt.Errorf("%w: %w", &ForbiddenError{}, ErrSingleMode)
		}
		return maker{}, time.Time{}, ErrSingleMode
	}
	now := i.clock()
	if s, ok := by.(*MakerSession); ok && !s.Session.Fresh(now) {
		// The role first, which a step-up would not change.
		may, err := i.MayMake(ctx, s.Session)
		switch {
		case err != nil:
			return maker{}, time.Time{}, err
		case !may:
			return maker{}, time.Time{}, &ForbiddenError{}
		}
		return maker{}, time.Time{}, &StepUpRequiredError{}
	}
	switch {
	case spec.Expiry.Lifetime() == 0:
		return maker{}, time.Time{}, fmt.Errorf("app.Invites.Make was given the expiry %d, which is none of the "+
			"expiries, %s", spec.Expiry, bug)
	case spec.Uses < MinInviteUses || spec.Uses > MaxInviteUses:
		return maker{}, time.Time{}, &InvalidError{Field: FieldUses, Reason: NotAllowed}
	}
	return m, now, nil
}

// mayInviteIn returns nil when the account id, as q reads it at now, is
// active, its role may make invites, and it has fewer than
// InvitesPerAccount that still work, and the error that says why not
// otherwise.
func mayInviteIn(ctx context.Context, q *storedb.Queries, id int64, now time.Time) error {
	set, err := settingsIn(ctx, q)
	if err != nil {
		return err
	}
	// The role and the state as they are now, which the operator may
	// have changed since the session was read: an account turned off
	// in between has had its invites withdrawn, and makes none.
	standing, err := q.UserStanding(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return &UnauthenticatedError{}
	}
	if err != nil {
		return fmt.Errorf("the account's role cannot be read from the database: %w", err)
	}
	role, err := account.ParseRole(standing.Role)
	if err != nil {
		return fmt.Errorf("an account in the database cannot be read: %w", err)
	}
	state, err := account.ParseState(standing.State)
	if err != nil {
		return fmt.Errorf("an account in the database cannot be read: %w", err)
	}
	if state != account.StateActive || !account.CanInvite(role, set) {
		return &ForbiddenError{}
	}
	live, err := q.LiveInvitesOf(ctx, storedb.LiveInvitesOfParams{MakerID: sql.NullInt64{Int64: id, Valid: true}, Now: now.UnixMilli()})
	if err != nil {
		return fmt.Errorf("the account's invites cannot be counted in the database: %w", err)
	}
	if live >= InvitesPerAccount {
		return fmt.Errorf("%w: %w", &ConflictError{}, ErrInvitesFull)
	}
	return nil
}

// makeIn makes the invite spec describes, by m, at now, through q, the
// transaction Make runs, and holds in ops the operator's record of an
// account's invite: once the account, as q reads it, is active, its role
// may make invites, and it has fewer than InvitesPerAccount that still
// work. An account that is not active is *ForbiddenError, and makes nothing.
func (i *Invites) makeIn(ctx context.Context, q *storedb.Queries, ops *opLog, m maker, spec InviteSpec, now time.Time) (
	Invite, auth.Token, error,
) {
	if m.id.Valid {
		if err := mayInviteIn(ctx, q, m.id.Int64, now); err != nil {
			return Invite{}, auth.Token{}, err
		}
	}
	made, tok, err := i.insert(ctx, q, m, spec, now, now.Add(spec.Expiry.Lifetime()))
	if err != nil {
		return Invite{}, auth.Token{}, err
	}
	if m.id.Valid {
		public := m.account.PublicID.String()
		ops.add(func(ctx context.Context) {
			i.logger.InfoContext(ctx, inviteMade, "account", public, "invite", made.ID.String())
		})
	}
	return made, tok, nil
}

// InviteStep is what the invites page shows of its step, as Step gives
// it: the invite its form has just made, the one time the page shows it,
// and the flow cookie the page sets, the zero http.Cookie when the
// browser keeps its own.
type InviteStep struct {
	Flow http.Cookie
	// made is the token of the invite to show, the zero Token for none.
	made auth.Token
}

// Made returns the token of the invite the page's form has just made, and
// true, the one time the page shows it; false when it shows none.
func (s InviteStep) Made() (auth.Token, bool) {
	return s.made, s.made.Digest() != (auth.Digest{})
}

// Step returns the step of the invites page that s's account sees, with
// flow, the token of the browser's flow cookie: a FlowInvite, which the
// page's form makes its invite in, as MakeOnPage says, so that a form
// sent twice makes one invite. While flow names a live step of the
// account whose form has made nothing, the page keeps it, and the step
// sets no cookie. Once its form has made an invite, the step gives that
// invite's token, this once, and a new step, which replaces it, in one
// transaction, so that the page shown again shows it no more, and the
// token is no longer kept anywhere but in that answer. Any other flow,
// or none, the page replaces with a new step. An account that may not
// make invites, as MayMake says, gets no step, and sees nothing. It
// returns makerOf's errors, and an error for Invites that keep no steps,
// as Steps says.
func (i *Invites) Step(ctx context.Context, s Session, flow auth.Token) (InviteStep, error) {
	if err := i.Steps(); err != nil {
		return InviteStep{}, err
	}
	if _, err := makerOf(&MakerSession{Session: s}); err != nil {
		return InviteStep{}, err
	}
	may, err := i.MayMake(ctx, s)
	if err != nil || !may {
		return InviteStep{}, err
	}
	user, _ := s.User()
	f, live, err := i.flows.Load(ctx, flow, FlowInvite)
	if err != nil {
		return InviteStep{}, err
	}
	if st, mine := inviteStepOf(f, user); live && !f.Spent && mine && st.Made.Digest() == (auth.Digest{}) {
		return InviteStep{}, nil
	}
	var step InviteStep
	err = inTx(ctx, i.store, func(q *storedb.Queries, ops *opLog) error {
		var err error
		if step.made, err = i.inviteStepMade(ctx, q, flow, user); err != nil {
			return err
		}
		step.Flow, err = i.flows.start(ctx, q, ops, flow, FlowInvite, ForUser(user), s.Agent(), &InviteState{})
		if errors.Is(err, ErrAccountGone) {
			return &UnauthenticatedError{}
		}
		return err
	})
	if err != nil {
		return InviteStep{}, err
	}
	return step, nil
}

// inviteStepMade returns, through q, the token of the invite that flow's
// step of the invites page of user has made, for Step to show once; the
// zero Token when flow names no unspent step of user, or its form has
// made nothing.
func (i *Invites) inviteStepMade(ctx context.Context, q *storedb.Queries, flow auth.Token, user auth.UserID) (
	auth.Token, error,
) {
	d := flow.Digest()
	if d == (auth.Digest{}) {
		return auth.Token{}, nil
	}
	sf, ok, err := i.flows.read(ctx, q, d, FlowInvite)
	if err != nil {
		return auth.Token{}, err
	}
	if st, mine := inviteStepOf(sf.flow, user); ok && !sf.flow.Spent && mine {
		return st.Made, nil
	}
	return auth.Token{}, nil
}

// inviteStepOf returns f's state as a step of the invites page of user,
// or false when f is of another account, or none.
func inviteStepOf(f Flow, user auth.UserID) (*InviteState, bool) {
	st, ok := f.State.(*InviteState)
	owner, mine := f.User()
	return st, ok && st != nil && mine && owner == user
}

// MakeOnPage makes the invite spec describes, by s, as Make does, in the
// step of the invites page that flow names, which Step began: in one
// transaction, which claims the step first, makes the invite, and keeps
// its token in the step, sealed, for the page to show once. A step whose
// form has made its invite already makes none: of a form sent twice, at
// once or one after the other, the second finds the first's invite, and
// is done as the first is, so that the page either is sent to shows that
// one invite. It returns ErrFlowGone, making nothing, when flow names no
// live step of s's account; Make's errors, judged first, the role before
// the step, and again in the transaction as Make judges them; and an error for Invites that keep no
// steps, as Steps says.
func (i *Invites) MakeOnPage(ctx context.Context, s Session, flow auth.Token, spec InviteSpec) error {
	if err := i.Steps(); err != nil {
		return err
	}
	m, now, err := i.mayMake(ctx, &MakerSession{Session: s}, spec)
	if err != nil {
		return err
	}
	// The role before the step, as a role that may not make invites gets
	// no step to claim.
	if may, err := i.MayMake(ctx, s); err != nil {
		return err
	} else if !may {
		return &ForbiddenError{}
	}
	user, _ := s.User()
	return inTx(ctx, i.store, func(q *storedb.Queries, ops *opLog) error {
		claim, won, err := i.flows.Claim(ctx, q, flow, FlowInvite)
		switch {
		case err != nil:
			return err
		case !won:
			return ErrFlowGone
		}
		sf, ok, err := i.flows.read(ctx, q, flow.Digest(), FlowInvite)
		if err != nil {
			return err
		}
		st, mine := inviteStepOf(sf.flow, user)
		switch {
		case !ok, !mine:
			return ErrFlowGone
		case st.Made.Digest() != (auth.Digest{}):
			// The form sent again: the step keeps the invite its first
			// submit made, for the page to show.
			return i.flows.SaveClaimed(ctx, q, claim, st)
		}
		_, tok, err := i.makeIn(ctx, q, ops, m, spec, now)
		if err != nil {
			return err
		}
		return i.flows.SaveClaimed(ctx, q, claim, &InviteState{Made: tok})
	})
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
// now; for the operator, every invite, whoever made it, each naming its
// maker. An invite is ended once it has run out of time, been withdrawn or
// used up, or while its maker may not make invites, as inviteWorks says
// of the settings as List reads them first. For an admin, every invite,
// as for the operator, once panelAdmin lets its session in, else its
// refusal. It returns makerOf's errors, and stops at the first error each
// returns, and returns it.
func (i *Invites) List(ctx context.Context, by InviteMaker, each func(Invite) error) error {
	if err := i.Made(); err != nil {
		return err
	}
	q := i.store.Queries()
	m, err := i.lister(ctx, q, by)
	if err != nil {
		return err
	}
	set, err := settingsIn(ctx, q)
	if err != nil {
		return err
	}
	now := i.clock()
	before := int64(math.MaxInt64)
	for {
		rows, err := i.batchOf(ctx, q, m, before)
		if err != nil {
			return fmt.Errorf("the invites cannot be read from the database: %w", err)
		}
		for _, r := range rows {
			inv, err := inviteOf(r, now, set)
			if err != nil {
				return err
			}
			if err := each(inv); err != nil {
				return err
			}
			before = r.ID
		}
		if len(rows) < rowBatch {
			return nil
		}
	}
}

// batchOf returns the batch of m's invites whose IDs come before before,
// through q: an account's by its maker's index, and the operator's, every
// invite, by the key.
func (i *Invites) batchOf(ctx context.Context, q *storedb.Queries, m maker, before int64) ([]storedb.ShownInvitesOfRow,
	error,
) {
	if !m.id.Valid {
		rows, err := q.ListAllInvites(ctx, storedb.ListAllInvitesParams{Before: before, Batch: rowBatch})
		out := make([]storedb.ShownInvitesOfRow, 0, len(rows))
		for _, r := range rows {
			out = append(out, storedb.ShownInvitesOfRow(r))
		}
		return out, err
	}
	rows, err := q.ListInvitesOf(ctx, storedb.ListInvitesOfParams{MakerID: m.id, Before: before, Batch: rowBatch})
	out := make([]storedb.ShownInvitesOfRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, storedb.ShownInvitesOfRow(r))
	}
	return out, err
}

// inviteOf returns the Invite a row of ShownInvitesOf holds, as it is at
// now under set, or an error for a row that holds what this Pisati does
// not write. ListInvitesOf's and ListAllInvites' rows are converted to it,
// whose columns they share.
func inviteOf(r storedb.ShownInvitesOfRow, now time.Time, set account.Settings) (Invite, error) {
	public, err := parsePublicID(r.PublicID)
	if err != nil {
		return Invite{}, fmt.Errorf("an invite in the database cannot be read: %w", err)
	}
	var maker account.Username
	if r.Maker.Valid {
		if maker, err = account.ParseUsername(r.Maker.String); err != nil {
			return Invite{}, fmt.Errorf("an invite in the database cannot be read: its maker's username: %w", err)
		}
	}
	works, err := makerMay(r.MakerRole, r.MakerState, set)
	if err != nil {
		return Invite{}, err
	}
	return Invite{
		ID: public, Maker: maker, Uses: int(r.Uses), MaxUses: int(r.MaxUses), Expires: time.UnixMilli(r.ExpiresAt).UTC(),
		Ended: r.RevokedAt.Valid || r.ExpiresAt <= now.UnixMilli() || r.Uses >= r.MaxUses || !works,
	}, nil
}

// Page returns the invites the account of s has made, as its invites page
// shows them, InvitesShown at most: every one that has not ended, the
// newest first, then those that have, the newest first, as many as are
// left room for; one whose maker may no longer make invites is shown as
// ended, as List shows it. It reads no more rows than it returns, and
// reads them all in one read transaction, so that an invite that ends
// meanwhile is shown once. It returns makerOf's errors.
func (i *Invites) Page(ctx context.Context, s Session) ([]Invite, error) {
	return i.page(ctx, s, func() {})
}

// page is Page, calling between once it has read the invites that have
// not ended, before it reads those that have.
func (i *Invites) page(ctx context.Context, s Session, between func()) ([]Invite, error) {
	if err := i.Made(); err != nil {
		return nil, err
	}
	m, err := makerOf(&MakerSession{Session: s})
	if err != nil {
		return nil, err
	}
	now := i.clock()
	var page []Invite
	err = i.store.InReadTx(ctx, func(q *storedb.Queries) error {
		set, err := settingsIn(ctx, q)
		if err != nil {
			return err
		}
		for _, live := range []int64{1, 0} {
			if live == 0 {
				between()
			}
			rows, err := q.ShownInvitesOf(ctx, storedb.ShownInvitesOfParams{
				MakerID: m.id, Now: now.UnixMilli(), Live: live, Batch: int64(InvitesShown - len(page)),
			})
			if err != nil {
				return fmt.Errorf("the invites cannot be read from the database: %w", err)
			}
			for _, r := range rows {
				inv, err := inviteOf(r, now, set)
				if err != nil {
					return err
				}
				page = append(page, inv)
			}
			if len(page) >= InvitesShown {
				return nil
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return page, nil
}

// Revoke withdraws the invite id, by, so that it no longer works: an
// account's own, which any full session of it withdraws, stepped up or
// not, and whatever its role and the invites setting now; or, for the
// operator, any invite, whoever made it. An invite withdrawn already
// changes nothing. One that is not by's to withdraw, or does not exist,
// is a *NotFoundError; and makerOf's errors are returned. For an admin,
// any invite, as for the operator, by admin.ActInvites on the site, checked
// as ByAdmin is, inside the transaction, before anything else. An
// account's withdrawal is told to the operator's log.
func (i *Invites) Revoke(ctx context.Context, by InviteMaker, id account.PublicID) error {
	if err := i.Made(); err != nil {
		return err
	}
	return inTx(ctx, i.store, func(q *storedb.Queries, ops *opLog) error {
		m, who, recorded, err := i.withdrawer(ctx, q, by)
		if err != nil {
			return err
		}
		row, err := inviteToWithdraw(ctx, q, m, id)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return &NotFoundError{}
		case err != nil:
			return fmt.Errorf("the invite cannot be read from the database: %w", err)
		case row.Revoked:
			return nil
		}
		now := i.clock().UnixMilli()
		if _, err := q.RevokeInvite(ctx, storedb.RevokeInviteParams{Now: sql.NullInt64{Int64: now, Valid: true}, ID: row.ID}); err != nil {
			return fmt.Errorf("the invite cannot be withdrawn in the database: %w", err)
		}
		if recorded {
			if err := i.history.record(ctx, q, ops, who, Entry{
				Kind: admin.KindInviteWithdrawn, Target: EntryTarget{Kind: TargetInvite, PublicID: id.String()},
			}); err != nil {
				return err
			}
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

// lister returns who by is as List reads its invites through q: an admin
// as the operator, every invite, once panelAdmin lets its session in now;
// any other as makerOf says.
func (i *Invites) lister(ctx context.Context, q *storedb.Queries, by InviteMaker) (maker, error) {
	a, ok := by.(*MakerAdmin)
	if !ok {
		return makerOf(by)
	}
	if a == nil {
		return maker{}, fmt.Errorf("app.Invites was given a nil maker, %s", bug)
	}
	if _, _, err := panelAdmin(ctx, q, a.Session, i.clock()); err != nil {
		return maker{}, err
	}
	return maker{}, nil
}

// withdrawer returns who by is as Revoke withdraws an invite, inside its
// transaction q, and, for the panel's history, as which changer, and
// whether the history records it: an admin as the operator, any invite,
// once begin lets it do admin.ActInvites, and the operator, each recorded;
// an account, as makerOf says, not recorded.
func (i *Invites) withdrawer(ctx context.Context, q *storedb.Queries, by InviteMaker) (maker, changeBy, bool, error) {
	var c Changer
	switch by := by.(type) {
	case *MakerAdmin:
		if by == nil {
			return maker{}, changeBy{}, false, fmt.Errorf("app.Invites was given a nil maker, %s", bug)
		}
		c = ByAdmin{Session: by.Session}
	case *MakerOperator:
		c = ByOperator{}
	case *MakerSession:
		m, err := makerOf(by)
		return m, changeBy{}, false, err
	default:
		return maker{}, changeBy{}, false, fmt.Errorf("app.Invites was given the maker %T, which it does not know, %s",
			by, bug)
	}
	who, err := begin(ctx, q, c, i.clock(), admin.ActInvites, admin.Site{})
	if err != nil {
		return maker{}, changeBy{}, false, err
	}
	return maker{}, who, true, nil
}

// inviteToWithdraw returns the invite id, through q, when m may withdraw
// it: an account's own, found by its public ID and checked for the maker,
// or, for the operator, any.
func inviteToWithdraw(ctx context.Context, q *storedb.Queries, m maker, id account.PublicID) (storedb.InviteOfRow, error) {
	if !m.id.Valid {
		row, err := q.AnyInviteOf(ctx, id.String())
		return storedb.InviteOfRow(row), err
	}
	return q.InviteOf(ctx, storedb.InviteOfParams{PublicID: id.String(), MakerID: m.id})
}

// Check returns what the page of the invite t shows, and changes nothing,
// so that a chat's preview of the link leaves it as it was. An invite that
// does not work is a *NotFoundError: one that does not exist, has run out of
// time, been withdrawn or used up, or whose maker is an account that may
// no longer make invites, as inviteWorks judges it now; and the zero Token
// is one too, which reads no database.
func (i *Invites) Check(ctx context.Context, t auth.Token) (InviteView, error) {
	if err := i.Made(); err != nil {
		return InviteView{}, err
	}
	if t.Digest() == (auth.Digest{}) {
		return InviteView{}, &NotFoundError{}
	}
	q := i.store.Queries()
	set, err := settingsIn(ctx, q)
	if err != nil {
		return InviteView{}, err
	}
	row, ok, err := liveInvite(ctx, q, t, i.clock(), set)
	switch {
	case err != nil:
		return InviteView{}, err
	case !ok:
		return InviteView{}, &NotFoundError{}
	}
	return InviteView{Expires: time.UnixMilli(row.ExpiresAt).UTC()}, nil
}

// takenInvite is an invite one of whose uses a new account has taken: its
// row, and its public ID.
type takenInvite struct {
	row    inviteRow
	public account.PublicID
}

// liveInvite returns the row of the invite t, through q, when it works at
// now: it has not ended, and inviteWorks says its maker may still make
// invites under set, the site's settings as the caller read them through
// q; or false, when it does not, the zero Token among them, which reads
// nothing.
func liveInvite(ctx context.Context, q *storedb.Queries, t auth.Token, now time.Time, set account.Settings) (
	storedb.LiveInviteRow, bool, error,
) {
	digest := t.Digest()
	if digest == (auth.Digest{}) {
		return storedb.LiveInviteRow{}, false, nil
	}
	row, err := q.LiveInvite(ctx, storedb.LiveInviteParams{TokenHash: digest[:], Now: now.UnixMilli()})
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return storedb.LiveInviteRow{}, false, nil
	case err != nil:
		return storedb.LiveInviteRow{}, false, fmt.Errorf("the invite cannot be read from the database: %w", err)
	}
	works, err := inviteWorks(row, set)
	if err != nil || !works {
		return storedb.LiveInviteRow{}, false, err
	}
	return row, true, nil
}

// inviteWorks reports whether the maker of row, an invite that has not
// ended, still lets it work under set, as makerMay says.
func inviteWorks(row storedb.LiveInviteRow, set account.Settings) (bool, error) {
	return makerMay(row.MakerRole, row.MakerState, set)
}

// makerMay reports whether an invite's maker, of role and state as its
// row reads them, both NULL for the operator, lets the invite work under
// set: always for the operator's, and for an account's only while the
// account is active and may make invites, as account.CanInvite says of
// its role now. An invite works only while its maker could make it again.
func makerMay(role, state sql.NullString, set account.Settings) (bool, error) {
	if !role.Valid {
		return true, nil
	}
	var errs []error
	r, err := account.ParseRole(role.String)
	if err != nil {
		errs = append(errs, err)
	}
	st, err := account.ParseState(state.String)
	if err != nil {
		errs = append(errs, err)
	}
	if err := errors.Join(errs...); err != nil {
		return false, fmt.Errorf("an invite's maker in the database cannot be read: %w", err)
	}
	return st == account.StateActive && account.CanInvite(r, set), nil
}

// takeInviteUse takes one use of the invite t, through q, at now, when it
// works, as liveInvite says under set, the settings the caller's
// transaction read, and returns it; or false, taking nothing, when it does
// not, the zero Token among them.
func takeInviteUse(ctx context.Context, q *storedb.Queries, t auth.Token, now time.Time, set account.Settings) (
	takenInvite, bool, error,
) {
	row, ok, err := liveInvite(ctx, q, t, now, set)
	if err != nil || !ok {
		return takenInvite{}, false, err
	}
	n, err := q.TakeInviteUse(ctx, storedb.TakeInviteUseParams{Now: sql.NullInt64{Int64: now.UnixMilli(), Valid: true}, ID: row.ID})
	switch {
	case err != nil:
		return takenInvite{}, false, fmt.Errorf("a use of the invite cannot be taken in the database: %w", err)
	case n == 0:
		return takenInvite{}, false, nil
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
