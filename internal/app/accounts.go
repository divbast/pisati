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
	"time"

	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/admin"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// The fields the account use cases name in an InvalidError.
const (
	// FieldUsername is an account's username.
	FieldUsername Field = "username"
	// FieldRole is the role an account is given.
	FieldRole Field = "role"
)

// UnenrolledLimit is how long an account that someone made for
// themselves may go without setting up how it signs in: 30 minutes from
// its making, after which SweepUnenrolled deletes it.
const UnenrolledLimit = 30 * time.Minute

// The ways the account use cases refuse a change that the account's state
// does not allow, each beside a *ConflictError.
var (
	// ErrOwnerDisabled is the site's owner asked to be turned off: the
	// operator moves ownership to another account first.
	ErrOwnerDisabled = errors.New("the site's owner cannot be turned off: ownership moves to another account first")
	// ErrAwaitingApproval is a pending account asked to be turned off or
	// on: an application is approved or declined, never turned off and on,
	// which would make the account active without its approval.
	ErrAwaitingApproval = errors.New("the account is waiting for its application to be approved")
	// ErrNotEnrolled is an account asked to own the site before it has set
	// up how it signs in: the site would have an owner no one can sign in
	// as, and the sweep of accounts never set up would take it.
	ErrNotEnrolled = errors.New("the account has not set up how it signs in")
	// ErrOwnerExists is a new account asked to be the site's owner while
	// the site has one: ownership moves only by TransferOwner.
	ErrOwnerExists = errors.New("the site has an owner already")
	// ErrSingleHasAccount is a new account asked for on a site in single
	// mode that has its one account already.
	ErrSingleHasAccount = errors.New("the site is in single mode, and has its one account")
)

// Origin is how an account was made: by the operator, with the CLI; as
// the site's owner, through the setup page; by its user, through the
// sign-up form, an invite or a first sign-in with the OIDC provider.
// String spells each as the database holds it. The zero Origin is none.
type Origin uint8

// The origins.
const (
	// OriginCLI is the operator, with pisati user create.
	OriginCLI Origin = iota + 1
	// OriginSetup is the setup page, which makes the site's owner.
	OriginSetup
	// OriginSignup is the sign-up form, open or by application.
	OriginSignup
	// OriginInvite is an invite.
	OriginInvite
	// OriginProvider is a first sign-in with the OIDC provider.
	OriginProvider
)

// String returns o as the database spells it, as in signup; "" for the
// zero Origin and for any value that is not one of the constants.
func (o Origin) String() string {
	switch o {
	case OriginCLI:
		return "cli"
	case OriginSetup:
		return "setup"
	case OriginSignup:
		return "signup"
	case OriginInvite:
		return "invite"
	case OriginProvider:
		return "provider"
	}
	return ""
}

// originOf returns the Origin that String spells as s, and true; or
// false for any other s, "" included.
func originOf(s string) (Origin, bool) {
	for o := OriginCLI; o <= OriginProvider; o++ {
		if o.String() == s {
			return o, true
		}
	}
	return 0, false
}

// actor returns who makes an account of origin o: the operator for
// OriginCLI, and the visitor, as the account, for every other.
func (o Origin) actor() Actor {
	if o == OriginCLI {
		return ActorOperatorCLI
	}
	return ActorAccount
}

// NewAccount is an account to make: its username, role and state, how it
// is made, and Note, what an applicant wrote as it applied, the zero Note
// for none. It holds no sign-in method: every account starts with none,
// and sets them up as it enrols.
type NewAccount struct {
	Username account.Username
	Role     account.Role
	State    account.State
	Origin   Origin
	Note     account.Note
	// invite is the row of the invite that makes the account, 0 for none:
	// only an invite's use, in this package, makes one with it.
	invite inviteRow
}

// inviteRow is the ID of an invite's row, as the database numbers it.
type inviteRow int64

// AccountsDeps is what NewAccounts builds Accounts from. Clock reads the
// time; Rand, which must be safe for concurrent use, as crypto/rand's
// Reader is, gives the accounts' public IDs and WebAuthn user handles;
// Logger takes the operator's record of each account deleted. Provider,
// which may be left zero, is the site's OIDC provider, as config
// reads it, the zero OIDC for a site with none: an account's export names
// its link to that provider, by its issuer, and by the name it goes by.
// Ways is how the site lets an account sign in, the one SignInWays serve
// and the command line build and give every use case: its provider is
// Provider's issuer, and its password sign-in judges a reset of the
// password alone. Jobs queues the job that draws an account's posts again
// when a change of role moves its trust; nil for Accounts that never
// change a role, whose SetRole and TransferOwner then refuse, as a bug,
// a change that would queue one. Core is the core renderer whose parser
// finds the tags of each post an export holds, as a render of its text
// records them; it draws no maths, so it needs no maths engine.
type AccountsDeps struct {
	Store    *store.Store
	Sessions *Sessions
	Log      *SecurityLog
	Clock    func() time.Time
	Rand     io.Reader
	Logger   *slog.Logger
	Provider config.OIDC
	Ways     SignInWays
	Jobs     Jobs
	Core     *render.Renderer
	// Keyring opens the addresses an export holds: the account's own, and
	// its blogs' reply-to and subscribers. It may be nil for Accounts that
	// never export, as the command line's do: an export of an account that
	// holds an address then fails, as a bug.
	Keyring *crypto.Keyring
	// Mode is the site's mode: in single mode, no account is made once
	// the site has one. The zero Mode is multi.
	Mode site.Mode
	// Base is the site's address, which an export's fediverse handles
	// take their host from. The zero BaseURL, as the command line has,
	// leaves them out.
	Base config.BaseURL
}

// Accounts makes, reads and changes accounts, each change in one write
// transaction with the events it adds to the account's security log. Its
// methods are safe for concurrent use. The zero Accounts has no database:
// its methods return an error.
type Accounts struct {
	store    *store.Store
	sessions *Sessions
	log      *SecurityLog
	clock    func() time.Time
	rnd      io.Reader
	logger   *slog.Logger
	// provider is the site's OIDC provider, the zero siteProvider for none.
	provider siteProvider
	// ways is how the site lets an account sign in: the provider, which
	// an account's links are counted at, and whether a password signs in,
	// which a reset of the password alone is judged by.
	ways SignInWays
	// jobs queues the jobs a change of role causes; nil for none.
	jobs Jobs
	// core finds the tags of the posts an export holds.
	core *render.Renderer
	// keys opens the addresses an export holds; nil for none.
	keys *crypto.Keyring
	// mode is the site's mode.
	mode site.Mode
	// host is the site's host, "" when the site's address is not known.
	host string
	// history is the panel's history, which records the changes the
	// panel and the command line make.
	history *AdminHistory
}

// siteProvider is the site's OIDC provider as an export names a link to
// it: its issuer, as a link stores it, and the name it goes by. The zero
// siteProvider is a site with none.
type siteProvider struct {
	issuer, name string
}

// NewAccounts returns the Accounts d describes, or an error naming each of
// d's fields that is missing: a store Open did not return, or a nil
// Sessions, SecurityLog, Clock, Rand or Logger; an error for a Provider
// with an issuer but no name of 1 to config.MaxProviderNameChars
// characters of text, which config refuses; and one for Ways that name
// another provider than Provider, or one when Provider names none.
func NewAccounts(d AccountsDeps) (*Accounts, error) {
	var errs []error
	if d.Store.DB() == nil {
		errs = append(errs, errors.New("app.NewAccounts was given a store that store.Open did not return, "+bug))
	}
	if d.Sessions == nil {
		errs = append(errs, errors.New("app.NewAccounts was given no Sessions, "+bug))
	}
	if d.Log == nil {
		errs = append(errs, errors.New("app.NewAccounts was given no SecurityLog, "+bug))
	}
	if d.Clock == nil {
		errs = append(errs, errors.New("app.NewAccounts was given no clock, "+bug))
	}
	if d.Rand == nil {
		errs = append(errs, errors.New("app.NewAccounts was given no random source, "+bug))
	}
	if d.Logger == nil {
		errs = append(errs, errors.New("app.NewAccounts was given no logger, "+bug))
	}
	if d.Core == nil {
		errs = append(errs, errors.New("app.NewAccounts was given no core renderer, "+bug))
	}
	var provider siteProvider
	// The issuer as NewOIDC spells it, which is what a link stores.
	if issuer, set := d.Provider.Issuer.Get(); set {
		provider = siteProvider{issuer: issuer.String(), name: d.Provider.Name}
		if !providerName(d.Provider.Name) {
			errs = append(errs, fmt.Errorf("app.NewAccounts was given a provider whose name is not 1 to %d characters "+
				"of text, which config refuses, %s", config.MaxProviderNameChars, bug))
		}
	}
	if d.Mode.String() == "" {
		errs = append(errs, fmt.Errorf("app.NewAccounts was given the site mode %d, which is none of the modes, %s",
			d.Mode, bug))
	}
	if d.Ways.linksAt() != (SignInWays{Provider: d.Provider.Issuer}).linksAt() {
		errs = append(errs, errors.New("app.NewAccounts was given Ways whose provider is not Provider's issuer, "+bug))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &Accounts{
		store: d.Store, sessions: d.Sessions, log: d.Log, clock: d.Clock, rnd: d.Rand, logger: d.Logger,
		provider: provider, ways: d.Ways, jobs: d.Jobs, core: d.Core, keys: d.Keyring, mode: d.Mode, host: d.Base.Hostname(),
		history: newAdminHistory(d.Store, d.Clock, d.Logger),
	}, nil
}

// Made returns nil for Accounts that NewAccounts made, and an error for
// any other, the zero Accounts and a nil one among them, whose methods
// can do nothing: as a caller wiring it up checks.
func (a *Accounts) Made() error {
	if a == nil || a.store == nil {
		return errors.New("app.Accounts was used without app.NewAccounts, " + bug)
	}
	return nil
}

// Create makes the account n describes, by, and records account-created
// in its security log, in one transaction, as create does.
func (a *Accounts) Create(ctx context.Context, by Actor, n NewAccount) (account.Account, error) {
	if err := a.Made(); err != nil {
		return account.Account{}, err
	}
	var made account.Account
	err := inTx(ctx, a.store, func(q *storedb.Queries, ops *opLog) error {
		var err error
		made, err = a.create(ctx, a.log.in(q, ops), by, n)
		return err
	})
	if err != nil {
		return account.Account{}, err
	}
	return made, nil
}

// CreateWithLink makes the account n describes, by, as Create does, and a
// one-time link that sets it up, of LinkEnrol, in one transaction, so that
// there is never an account without its link, and returns them both. The
// account holds no sign-in method until its link is spent, which starts
// the one session that may set it up (Links.Use). It refuses what Create
// refuses, the same way: a second owner among them.
func (a *Accounts) CreateWithLink(ctx context.Context, by Actor, n NewAccount) (account.Account, IssuedLink, error) {
	if err := a.Made(); err != nil {
		return account.Account{}, IssuedLink{}, err
	}
	var made account.Account
	var link IssuedLink
	err := inTx(ctx, a.store, func(q *storedb.Queries, ops *opLog) error {
		var err error
		if made, err = a.create(ctx, a.log.in(q, ops), by, n); err != nil {
			return err
		}
		link, err = issueLink(ctx, q, a.rnd, made.Created, made.ID, LinkEnrol)
		return err
	})
	if err != nil {
		return account.Account{}, IssuedLink{}, err
	}
	return made, link, nil
}

// Reset makes a one-time link that resets how the account u signs in, as k
// says, for the operator, by, to pass on, and returns the account and the
// link; its link before, if any, no longer works. When at is
// ResetWhenLinkUsed, it changes nothing else, as OWASP's Forgot Password
// cheat sheet asks: the account keeps its password, its sessions and the
// browsers it signed in from until the link is spent (Links.Use). When at
// is ResetAtOnce, as for an account that someone else may sign in to, it
// does in the same transaction what the spend would: it removes what k
// resets, ends every session, forgets every browser, ends the pending
// second steps and records the reset, whatever was left to remove; the
// link then sets the account up again, and its spend records no second
// reset. A reset of the password alone, ResetPassword, keeps every other
// way the account signs in, so only an account that keeps a second factor
// beside a new password may have one: its authenticator app, or a passkey
// or a provider that proves two factors without the password it has; any
// other, one with a password alone or with no password, is a *ConflictError
// wrapping ErrResetNeedsMethods, through ErrResetNoSecondFactor,
// ErrResetNoPassword or, for one with no way to sign in at all,
// ErrResetNotSetUp, which say which, and ResetMethods serves it; so is
// one whose link would set up nothing while the site lets an account
// sign in as its ways say, as PasswordResetSetsUpNothing says, through
// ErrResetSetsUpNothing, which is judged before the others. An
// account turned off, which could not use the link, is a *ConflictError
// wrapping ErrResetTurnedOff, and no account u a *NotFoundError. A k that is
// none of the kinds, an at that is none of the times, and an actor but the
// operator, the one the link's reset is recorded by, are each a bug, and
// an error that changes nothing.
func (a *Accounts) Reset(ctx context.Context, by Actor, u account.Username, k ResetKind, at ResetTime) (account.Account,
	IssuedLink, error,
) {
	p, ok := k.purpose()
	if !ok || by != ActorOperatorCLI || at.String() == "" {
		return account.Account{}, IssuedLink{}, fmt.Errorf("app.Accounts.Reset was given the kind %d, the time %d and the "+
			"actor %d, but it takes a kind of reset and a time, by the operator, %s", k, at, by, bug)
	}
	var acct account.Account
	var link IssuedLink
	err := a.change(ctx, u, func(_ *sql.Tx, q *storedb.Queries, log *logTx, found account.Account) error {
		if found.State == account.StateDisabled {
			return fmt.Errorf("%w: %w", &ConflictError{}, ErrResetTurnedOff)
		}
		if k == ResetPassword {
			if err := a.resetPasswordRefusal(found); err != nil {
				return err
			}
		}
		if at == ResetAtOnce {
			if err := resetSignIn(ctx, a.sessions, log, found, k, ResetAtOnce); err != nil {
				return err
			}
		}
		now := a.clock()
		if err := a.history.record(ctx, q, log.ops, changeBy{actor: by, at: now}, Entry{
			Kind: admin.KindAccountReset, Target: accountTarget(found),
		}); err != nil {
			return err
		}
		var err error
		acct = found
		link, err = issueLink(ctx, q, a.rnd, now, found.ID, p)
		return err
	})
	if err != nil {
		return account.Account{}, IssuedLink{}, err
	}
	return acct, link, nil
}

// resetPasswordRefusal returns Reset's *ConflictError for a reset of found's
// password alone that the account may not have, and nil for one it may.
// The password alone is reset only when the enrolment then asks for a new
// one: beside the app the account keeps, and, for an account that has a
// password, beside a passkey or a provider that proves two factors
// without it, which the enrolment offers a link's session a new password
// beside.
func (a *Accounts) resetPasswordRefusal(found account.Account) error {
	// The link starts the enrolment, which must have something to offer
	// the account once its password is gone.
	switch nothing, err := PasswordResetSetsUpNothing(found, a.ways); {
	case err != nil:
		return err
	case nothing:
		return fmt.Errorf("%w: %w", &ConflictError{}, ErrResetSetsUpNothing)
	}
	left := found
	left.Methods.Password = false
	kept := left.Missing() == account.MissingPassword ||
		found.Methods.Password && left.Missing() == account.MissingNothing
	switch {
	case kept:
		return nil
	case found.Missing() == account.MissingFirstMethod:
		return fmt.Errorf("%w: %w", &ConflictError{}, ErrResetNotSetUp)
	case !found.Methods.Password:
		return fmt.Errorf("%w: %w", &ConflictError{}, ErrResetNoPassword)
	}
	return fmt.Errorf("%w: %w", &ConflictError{}, ErrResetNoSecondFactor)
}

// create makes the account n describes, by, inside the transaction tx is
// the security log of, so that a caller makes it together with what goes
// with it, and records account-created in its security log through tx, as
// every event of the transaction is. The account has a new public ID and
// WebAuthn user handle, no sign-in method, and has not set up how it signs
// in; it holds n's note and invite, if any. A username that an account
// or a blog has as its name, or that the tombstone of a deleted account
// or blog keeps, is an *InvalidError{FieldUsername, Taken}, checked in tx, as
// usernames and blog names are one namespace; an owner while there is one, a *ConflictError
// wrapping ErrOwnerExists; and any account on a site in single mode that
// has one already, a *ConflictError wrapping ErrSingleHasAccount, so that the
// first account, the owner set up on an empty site, is its only one. An n with a field missing, or made by an actor
// its origin does not have, is a bug, and an error.
func (a *Accounts) create(ctx context.Context, tx *logTx, by Actor, n NewAccount) (account.Account, error) {
	if err := n.check(by); err != nil {
		return account.Account{}, err
	}
	q := tx.q
	free, err := nameFree(ctx, q, blog.NameOf(n.Username))
	if err != nil {
		return account.Account{}, err
	}
	if !free {
		return account.Account{}, &InvalidError{Field: FieldUsername, Reason: Taken}
	}
	if a.mode == site.ModeSingle {
		held, err := q.CountAccountsAndBlogs(ctx)
		if err != nil {
			return account.Account{}, fmt.Errorf("the site's accounts cannot be counted in the database: %w", err)
		}
		if held.Accounts > 0 {
			return account.Account{}, fmt.Errorf("%w: %w", &ConflictError{}, ErrSingleHasAccount)
		}
	}
	if n.Role == account.RoleOwner {
		switch _, err := q.OwnerID(ctx); {
		case err == nil:
			return account.Account{}, fmt.Errorf("%w: %w", &ConflictError{}, ErrOwnerExists)
		case !errors.Is(err, sql.ErrNoRows):
			return account.Account{}, fmt.Errorf("the site's owner cannot be read from the database: %w", err)
		}
	}
	id, handle, err := a.newAccountIDAndHandle()
	if err != nil {
		return account.Account{}, err
	}
	now := a.clock()
	row, err := q.InsertUser(ctx, storedb.InsertUserParams{
		PublicID:        id.String(),
		Username:        n.Username.String(),
		Role:            n.Role.String(),
		State:           n.State.String(),
		Origin:          n.Origin.String(),
		InviteID:        sql.NullInt64{Int64: int64(n.invite), Valid: n.invite > 0},
		ApplicationNote: sql.NullString{String: n.Note.String(), Valid: n.Note != (account.Note{})},
		WebauthnHandle:  handle[:],
		CreatedAt:       now.UnixMilli(),
	})
	if err != nil {
		return account.Account{}, fmt.Errorf("the new account cannot be saved in the database: %w", err)
	}
	user := auth.UserID(row)
	made := account.Account{
		ID:       user,
		PublicID: id,
		Username: n.Username,
		Role:     n.Role,
		State:    n.State,
		Created:  time.UnixMilli(now.UnixMilli()).UTC(),
	}
	// The command line's accounts are in the panel's history; those
	// their own users make are not.
	if by == ActorOperatorCLI {
		if err := a.history.record(ctx, q, tx.ops, changeBy{actor: by, at: now}, Entry{
			Kind: admin.KindAccountCreated, Target: accountTarget(made), New: n.Role.String(),
		}); err != nil {
			return account.Account{}, err
		}
	}
	if err := tx.record(ctx, user, Event{At: now, Kind: EventAccountCreated, Actor: by}); err != nil {
		return account.Account{}, err
	}
	return made, nil
}

// newAccountIDAndHandle returns a new account's public ID and WebAuthn
// user handle, drawn in that order from the random source, or an error
// when the source fails or leaves the handle all zero.
func (a *Accounts) newAccountIDAndHandle() (account.PublicID, [32]byte, error) {
	var publicID [16]byte
	var handle [32]byte
	if _, err := io.ReadFull(a.rnd, publicID[:]); err != nil {
		return account.PublicID{}, handle, fmt.Errorf("the %d random bytes of a new account's public ID cannot be "+
			"read: %w", len(publicID), err)
	}
	if _, err := io.ReadFull(a.rnd, handle[:]); err != nil {
		return account.PublicID{}, handle, fmt.Errorf("the %d random bytes of a new account's WebAuthn user handle "+
			"cannot be read: %w", len(handle), err)
	}
	id, err := account.NewPublicID(publicID)
	if err != nil {
		return account.PublicID{}, handle, fmt.Errorf("a new account's public ID cannot be made: %w", err)
	}
	// All zero is what a source that never filled the buffer leaves.
	if handle == ([32]byte{}) {
		return account.PublicID{}, handle, fmt.Errorf("every one of the %d random bytes read for a new account's "+
			"WebAuthn user handle is zero, which a working random source does not give, so no account is made",
			len(handle))
	}
	return id, handle, nil
}

// check returns an error unless n has every field, each a constant, and
// is made by the actor its origin has: the operator for OriginCLI, and the
// account for every other. Each refusal is a bug in the caller.
func (n NewAccount) check(by Actor) error {
	var errs []error
	if n.Username == (account.Username{}) {
		errs = append(errs, errors.New("it has no username"))
	}
	if n.Role.String() == "" {
		errs = append(errs, fmt.Errorf("its role %d is not a role", n.Role))
	}
	if n.State.String() == "" {
		errs = append(errs, fmt.Errorf("its state %d is not a state", n.State))
	}
	if n.Origin.String() == "" {
		errs = append(errs, fmt.Errorf("its origin %d is not an origin", n.Origin))
	} else if by != n.Origin.actor() {
		errs = append(errs, fmt.Errorf("an account of the origin %s is made by %s, not %q", n.Origin, n.Origin.actor(), by))
	}
	if n.Origin == OriginInvite && n.invite == 0 {
		errs = append(errs, errors.New("an account of the origin invite is made only with the invite that makes it"))
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("app.Accounts cannot make the account asked for, %s: %w", bug, err)
	}
	return nil
}

// Find returns the account named u, or false when there is none. The zero
// Username names none.
func (a *Accounts) Find(ctx context.Context, u account.Username) (account.Account, bool, error) {
	if err := a.Made(); err != nil {
		return account.Account{}, false, err
	}
	return a.find(ctx, a.store.Queries(), u)
}

// find is Find, through q.
func (a *Accounts) find(ctx context.Context, q *storedb.Queries, u account.Username) (account.Account, bool, error) {
	if u == (account.Username{}) {
		return account.Account{}, false, nil
	}
	row, err := q.AccountByUsername(ctx, storedb.AccountByUsernameParams{Issuer: a.ways.linksAt(), Username: u.String()})
	if errors.Is(err, sql.ErrNoRows) {
		return account.Account{}, false, nil
	}
	if err != nil {
		return account.Account{}, false, fmt.Errorf("the account cannot be read from the database: %w", err)
	}
	acct, err := accountOf(storedb.ListAccountsRow(row))
	return acct, err == nil, err
}

// findWithHash returns the account named u, with its password hash as
// its row holds it, or false when there is none, in one read. Unlike
// Find's, the read runs for the zero Username too, whose name, "", no
// account has: so a name that is no username costs a sign-in the read
// that any other name does.
func (a *Accounts) findWithHash(ctx context.Context, u account.Username) (account.Account, sql.NullString, bool, error) {
	if err := a.Made(); err != nil {
		return account.Account{}, sql.NullString{}, false, err
	}
	row, err := a.store.Queries().AccountForSignIn(ctx, storedb.AccountForSignInParams{
		Issuer: a.ways.linksAt(), Username: u.String(),
	})
	if errors.Is(err, sql.ErrNoRows) {
		return account.Account{}, sql.NullString{}, false, nil
	}
	if err != nil {
		return account.Account{}, sql.NullString{}, false, fmt.Errorf("the account cannot be read from the database: %w", err)
	}
	listed := storedb.ListAccountsRow{
		ID: row.ID, PublicID: row.PublicID, Username: row.Username, Role: row.Role, State: row.State,
		CreatedAt: row.CreatedAt, Passkeys: row.Passkeys, Providers: row.Providers,
	}
	// Assigned apart from the literal: the secret scanner takes a field
	// named for a password, given a value in a literal, for a password.
	listed.HasPassword, listed.HasTotp = row.HasPassword, row.HasTotp
	acct, err := accountOf(listed)
	if err != nil {
		return account.Account{}, sql.NullString{}, false, err
	}
	return acct, row.PasswordHash, true, nil
}

// Get returns the account id, or false when there is none.
func (a *Accounts) Get(ctx context.Context, id auth.UserID) (account.Account, bool, error) {
	if err := a.Made(); err != nil {
		return account.Account{}, false, err
	}
	return accountIn(ctx, a.store.Queries(), a.ways, id)
}

// accountExists reports whether there is an account id, read through q.
func accountExists(ctx context.Context, q *storedb.Queries, id auth.UserID) (bool, error) {
	found, err := q.UserExists(ctx, int64(id))
	if err != nil {
		return false, fmt.Errorf("whether the account exists cannot be read from the database: %w", err)
	}
	return found == 1, nil
}

// accountIn returns the account id, read through q, with the sign-in
// methods it holds while the site lets an account sign in as ways says,
// or false when there is none. Every use case reads an account's methods
// through it, or through the account queries given ways.linksAt, so that
// every rule sees the same methods.
func accountIn(ctx context.Context, q *storedb.Queries, ways SignInWays, id auth.UserID) (account.Account, bool,
	error,
) {
	row, err := q.AccountByID(ctx, storedb.AccountByIDParams{Issuer: ways.linksAt(), ID: int64(id)})
	if errors.Is(err, sql.ErrNoRows) {
		return account.Account{}, false, nil
	}
	if err != nil {
		return account.Account{}, false, fmt.Errorf("the account cannot be read from the database: %w", err)
	}
	acct, err := accountOf(storedb.ListAccountsRow(row))
	return acct, err == nil, err
}

// List calls each with every account, in the order of their usernames,
// as it reads them: it reads rowBatch accounts at a time, so it holds no
// more than that many however many there are. It stops at the first
// error each returns, and returns it. Accounts made or renamed while it
// reads may or may not be among those it gives, as each batch is a read
// of its own.
func (a *Accounts) List(ctx context.Context, each func(account.Account) error) error {
	if err := a.Made(); err != nil {
		return err
	}
	after := ""
	for {
		rows, err := a.store.Queries().ListAccounts(ctx, storedb.ListAccountsParams{
			Issuer: a.ways.linksAt(), After: after, Batch: rowBatch,
		})
		if err != nil {
			return fmt.Errorf("the accounts cannot be read from the database: %w", err)
		}
		for _, r := range rows {
			acct, err := accountOf(r)
			if err != nil {
				return err
			}
			if err := each(acct); err != nil {
				return err
			}
			after = r.Username
		}
		if len(rows) < rowBatch {
			return nil
		}
	}
}

// accountOf returns the Account a row of the account queries holds, its
// sign-in methods counted in the same query, or an error when the row
// holds a value this Pisati does not write. AccountByUsername's and
// AccountByID's rows are converted to ListAccounts', whose columns they
// share.
func accountOf(r storedb.ListAccountsRow) (account.Account, error) {
	var errs []error
	username, err := account.ParseUsername(r.Username)
	if err != nil {
		errs = append(errs, err)
	}
	id, err := parsePublicID(r.PublicID)
	if err != nil {
		errs = append(errs, err)
	}
	role, err := account.ParseRole(r.Role)
	if err != nil {
		errs = append(errs, err)
	}
	state, err := account.ParseState(r.State)
	if err != nil {
		errs = append(errs, err)
	}
	if r.ID <= 0 {
		errs = append(errs, fmt.Errorf("its ID %d is not above 0", r.ID))
	}
	if err := errors.Join(errs...); err != nil {
		return account.Account{}, fmt.Errorf("an account in the database cannot be read: %w", err)
	}
	return account.Account{
		ID:       auth.UserID(r.ID),
		PublicID: id,
		Username: username,
		Role:     role,
		State:    state,
		Methods: account.Methods{
			Passkeys:  int(r.Passkeys),
			Providers: int(r.Providers),
			Password:  r.HasPassword,
			TOTP:      r.HasTotp,
		},
		Created: time.UnixMilli(r.CreatedAt).UTC(),
	}, nil
}

// parsePublicID returns the public ID that s, as a row holds it, spells,
// or an error when s spells none: the database holds what this Pisati
// never writes.
func parsePublicID(s string) (account.PublicID, error) {
	id, ok := account.ParsePublicID(s)
	if !ok {
		return account.PublicID{}, errors.New("its public ID is not one that Pisati makes")
	}
	return id, nil
}

// change runs fn on the account u, by, in one write transaction, with the
// transaction itself, in which fn queues the jobs its change causes, and
// its logs inside it, whose records for the operator are written once it
// commits: a *NotFoundError when there is no such account.
func (a *Accounts) change(ctx context.Context, u account.Username, fn func(*sql.Tx, *storedb.Queries, *logTx,
	account.Account) error,
) error {
	if err := a.Made(); err != nil {
		return err
	}
	return inSQLTx(ctx, a.store, func(tx *sql.Tx, q *storedb.Queries, ops *opLog) error {
		acct, ok, err := a.find(ctx, q, u)
		if err != nil {
			return err
		}
		if !ok {
			return &NotFoundError{}
		}
		return fn(tx, q, a.log.in(q, ops), acct)
	})
}

// changeAs runs fn on the account u, by, as change does, once begin has
// let by do act, as act says of the account, on it, inside the same
// transaction, and gives fn who by is. No account u is missing's answer:
// for ByAdmin, a session that may not use the panel learns nothing of
// which accounts exist.
func (a *Accounts) changeAs(ctx context.Context, by Changer, u account.Username, act func(account.Account) admin.Act,
	fn func(*sql.Tx, *storedb.Queries, *logTx, account.Account, changeBy) error,
) error {
	if err := a.Made(); err != nil {
		return err
	}
	return inSQLTx(ctx, a.store, func(tx *sql.Tx, q *storedb.Queries, ops *opLog) error {
		now := a.clock()
		acct, ok, err := a.find(ctx, q, u)
		if err != nil {
			return err
		}
		if !ok {
			return missing(ctx, q, by, now)
		}
		who, err := begin(ctx, q, by, now, act(acct), accountOn(by, acct))
		if err != nil {
			return err
		}
		return fn(tx, q, a.log.in(q, ops), acct, who)
	})
}

// actOn returns act, whatever the account, as changeAs takes it.
func actOn(act admin.Act) func(account.Account) admin.Act {
	return func(account.Account) admin.Act { return act }
}

// roleAct returns the act a change of an account's role from was to to
// is: admin.ActAdmins when either is the owner's or an admin's, and
// admin.ActTrust between trusted and user.
func roleAct(was, to account.Role) admin.Act {
	if was.Privileged() || to.Privileged() {
		return admin.ActAdmins
	}
	return admin.ActTrust
}

// SetRole gives the account u the role r, by, and records role-changed,
// naming r. A role it has already changes nothing, and records nothing.
// Ownership moves only by TransferOwner: a change to or from the owner is
// an *InvalidError{FieldRole, NotAllowed} that wraps
// account.ErrOwnerByTransfer. No account u is a *NotFoundError; an r that is
// not a role, a bug, and an error. A role that, under the site's
// settings, may no longer make invites withdraws for good every invite
// the account made that still works. A role that gives another trust
// (render.TrustOf) queues, in the same transaction, the job that draws the
// account's posts and blogs again (RerenderUser). For ByAdmin, a change
// to or from the owner's or an admin's role is admin.ActAdmins, and one
// between trusted and user admin.ActTrust.
func (a *Accounts) SetRole(ctx context.Context, by Changer, u account.Username, r account.Role) error {
	if r.String() == "" {
		return fmt.Errorf("app.Accounts.SetRole was given the role %d, which is not a role, %s", r, bug)
	}
	act := func(acct account.Account) admin.Act { return roleAct(acct.Role, r) }
	return a.changeAs(ctx, by, u, act, func(tx *sql.Tx, q *storedb.Queries, log *logTx, acct account.Account,
		who changeBy,
	) error {
		if err := account.CanSetRole(acct.Role, r); err != nil {
			if errors.Is(err, account.ErrOwnerByTransfer) {
				return fmt.Errorf("%w: %w", &InvalidError{Field: FieldRole, Reason: NotAllowed}, err)
			}
			return fmt.Errorf("the account's role cannot be changed: %w", err)
		}
		if acct.Role == r {
			return nil
		}
		if err := a.setRole(ctx, tx, q, acct, r); err != nil {
			return err
		}
		set, err := settingsIn(ctx, q)
		if err != nil {
			return err
		}
		if account.CanInvite(acct.Role, set) && !account.CanInvite(r, set) {
			if err := revokeInvitesOf(ctx, q, log.ops, a.logger, acct.ID, a.clock(), revokedRole); err != nil {
				return err
			}
		}
		if err := a.history.record(ctx, q, log.ops, who, Entry{
			Kind: admin.KindRoleChanged, Target: accountTarget(acct), Old: acct.Role.String(), New: r.String(),
		}); err != nil {
			return err
		}
		return log.record(ctx, acct.ID, Event{Kind: EventRoleChanged, Detail: DetailRole(r), Actor: who.actor})
	})
}

// setRole gives the account acct the role r, through q, in tx; and when
// r gives it another trust than its role has, queues the job that draws
// its posts and blogs again.
func (a *Accounts) setRole(ctx context.Context, tx *sql.Tx, q *storedb.Queries, acct account.Account, r account.Role) error {
	if _, err := q.SetUserRole(ctx, storedb.SetUserRoleParams{Role: r.String(), ID: int64(acct.ID)}); err != nil {
		return fmt.Errorf("the account's role cannot be changed in the database: %w", err)
	}
	if render.TrustOf(acct.Role) == render.TrustOf(r) {
		return nil
	}
	return queueRerender(ctx, tx, a.jobs, RerenderArgs{Scope: RerenderUser, ID: int64(acct.ID)})
}

// setState puts the account id in the state st, through q.
func setState(ctx context.Context, q *storedb.Queries, id auth.UserID, st account.State) error {
	if _, err := q.SetUserState(ctx, storedb.SetUserStateParams{State: st.String(), ID: int64(id)}); err != nil {
		return fmt.Errorf("the account's state cannot be changed in the database: %w", err)
	}
	return nil
}

// Disable turns the account u off, by: it can no longer sign in, every
// one of its sessions ends, every browser it signed in from is forgotten
// (its device cookies' rows deleted), and its blogs leave the reader and
// the sitemap, which records that the site's pages changed, all in one
// transaction that records disabled. An account turned off already changes nothing,
// and records nothing. The site's owner is a *ConflictError wrapping
// ErrOwnerDisabled; a pending account, whose application is approved or
// declined instead, a *ConflictError wrapping ErrAwaitingApproval; and no
// account u a *NotFoundError. Every invite the account made that still works
// is withdrawn for good, so that none works again once it is turned on,
// and every blog subscription it holds as a member ends.
func (a *Accounts) Disable(ctx context.Context, by Changer, u account.Username) error {
	return a.changeAs(ctx, by, u, actOn(admin.ActAccount), func(_ *sql.Tx, q *storedb.Queries, log *logTx,
		acct account.Account, who changeBy,
	) error {
		if acct.Role == account.RoleOwner {
			return fmt.Errorf("%w: %w", &ConflictError{}, ErrOwnerDisabled)
		}
		switch acct.State {
		case account.StateDisabled:
			return nil
		case account.StatePending:
			return fmt.Errorf("%w: %w", &ConflictError{}, ErrAwaitingApproval)
		case account.StateActive:
		}
		if err := setState(ctx, q, acct.ID, account.StateDisabled); err != nil {
			return err
		}
		if err := siteChanged(ctx, q, a.clock()); err != nil {
			return err
		}
		if _, err := a.sessions.endAll(ctx, q, log.ops, acct.ID, acct.PublicID, endTurnedOff); err != nil {
			return err
		}
		if err := revokeDevices(ctx, q, acct.ID, DeviceCookie{}); err != nil {
			return err
		}
		if err := revokeInvitesOf(ctx, q, log.ops, a.logger, acct.ID, a.clock(), revokedTurnedOff); err != nil {
			return err
		}
		if err := endMemberSubscriptions(ctx, q, acct.ID); err != nil {
			return err
		}
		if err := endSecondSteps(ctx, log, acct.ID, allSteps); err != nil {
			return err
		}
		if err := a.history.record(ctx, q, log.ops, who, Entry{
			Kind: admin.KindAccountDisabled, Target: accountTarget(acct),
		}); err != nil {
			return err
		}
		return log.record(ctx, acct.ID, Event{Kind: EventDisabled, Actor: who.actor})
	})
}

// Enable turns the account u on again, by, which brings its public blogs
// back to the reader and the sitemap and so records that the site's pages
// changed, and records enabled. An active account changes nothing, and
// records nothing. A pending account is a *ConflictError wrapping
// ErrAwaitingApproval, and no account u a *NotFoundError.
func (a *Accounts) Enable(ctx context.Context, by Changer, u account.Username) error {
	return a.changeAs(ctx, by, u, actOn(admin.ActAccount), func(_ *sql.Tx, q *storedb.Queries, log *logTx,
		acct account.Account, who changeBy,
	) error {
		switch acct.State {
		case account.StateActive:
			return nil
		case account.StatePending:
			return fmt.Errorf("%w: %w", &ConflictError{}, ErrAwaitingApproval)
		case account.StateDisabled:
		}
		if err := setState(ctx, q, acct.ID, account.StateActive); err != nil {
			return err
		}
		if err := siteChanged(ctx, q, a.clock()); err != nil {
			return err
		}
		if err := a.history.record(ctx, q, log.ops, who, Entry{
			Kind: admin.KindAccountEnabled, Target: accountTarget(acct),
		}); err != nil {
			return err
		}
		return log.record(ctx, acct.ID, Event{Kind: EventEnabled, Actor: who.actor})
	})
}

// TransferOwner makes the account to the site's owner, by, in one
// transaction: the owner there is, if any, becomes an admin first, as the
// site has one owner at most, and records gave-ownership; then to becomes
// the owner, and records became-owner. It returns the username of the
// account that owned the site before it, or false when none did: to itself
// when to owned it already, which changes nothing and records nothing. An
// account that is not active is a *ConflictError wrapping
// account.ErrNotActive; one that has not set up how it signs in, a
// *ConflictError wrapping ErrNotEnrolled; and no account to a
// *NotFoundError. Each account whose trust the change moves
// (render.TrustOf), as a user's that becomes the owner, has the job that
// draws its posts and blogs again queued in the same transaction.
func (a *Accounts) TransferOwner(ctx context.Context, by Changer, to account.Username) (account.Username, bool, error) {
	var before account.Username
	owned := false
	err := a.changeAs(ctx, by, to, actOn(admin.ActOwnership), func(tx *sql.Tx, q *storedb.Queries, log *logTx,
		acct account.Account, who changeBy,
	) error {
		if acct.Role == account.RoleOwner {
			before, owned = acct.Username, true
			return nil
		}
		if err := account.CanTakeOwnership(acct); err != nil {
			return fmt.Errorf("%w: %w", &ConflictError{}, err)
		}
		enrolled, err := q.UserEnrolled(ctx, int64(acct.ID))
		if err != nil {
			return fmt.Errorf("whether the account has set up how it signs in cannot be read from the database: %w", err)
		}
		if !enrolled {
			return fmt.Errorf("%w: %w", &ConflictError{}, ErrNotEnrolled)
		}
		switch owner, err := q.OwnerID(ctx); {
		case err == nil:
			row, err := q.AccountByID(ctx, storedb.AccountByIDParams{Issuer: a.ways.linksAt(), ID: owner})
			if err != nil {
				return fmt.Errorf("the site's owner cannot be read from the database: %w", err)
			}
			old, err := accountOf(storedb.ListAccountsRow(row))
			if err != nil {
				return err
			}
			if err := a.setRole(ctx, tx, q, old, account.RoleAdmin); err != nil {
				return err
			}
			if err := log.record(ctx, old.ID, Event{Kind: EventGaveOwnership, Actor: who.actor}); err != nil {
				return err
			}
			before, owned = old.Username, true
		case !errors.Is(err, sql.ErrNoRows):
			return fmt.Errorf("the site's owner cannot be read from the database: %w", err)
		}
		if err := a.setRole(ctx, tx, q, acct, account.RoleOwner); err != nil {
			return err
		}
		if err := a.history.record(ctx, q, log.ops, who, Entry{
			Kind: admin.KindOwnershipMoved, Target: accountTarget(acct),
		}); err != nil {
			return err
		}
		return log.record(ctx, acct.ID, Event{Kind: EventBecameOwner, Actor: who.actor})
	})
	if err != nil {
		return account.Username{}, false, err
	}
	return before, owned, nil
}

// SweepUnenrolled deletes every account that someone made for themselves,
// through the sign-up form, an invite, the OIDC provider or the setup
// page, and that has not set up how it signs in UnenrolledLimit after its
// making, whatever sign-in methods it has stored so far. An account the
// operator made with the CLI is never swept, nor is an owner but the one
// the setup page made: setup's owner is swept, so that an abandoned setup
// frees the owner's place, but no other owner's account is ever taken. A
// swept account was never public, so it leaves no tombstone, and its
// username is free again; the invite that made it, if any, gets its use
// back, in the same transaction, and its sessions end with it, as every
// row of an account does. It returns how many it deleted, the oldest
// first, at most 500 in each write transaction. On an error it returns the
// error and how many it had deleted before it.
func (a *Accounts) SweepUnenrolled(ctx context.Context) (int, error) {
	if err := a.Made(); err != nil {
		return 0, err
	}
	before := a.clock().Add(-UnenrolledLimit).UnixMilli()
	n, err := sweepInBatches(ctx, a.store, func(ctx context.Context, q *storedb.Queries, ops *opLog) (int64, error) {
		rows, err := q.UnenrolledAccounts(ctx, storedb.UnenrolledAccountsParams{MadeBefore: before, Batch: rowBatch})
		if err != nil {
			return 0, err
		}
		for _, r := range rows {
			public, err := parsePublicID(r.PublicID)
			if err != nil {
				return 0, fmt.Errorf("an account in the database cannot be read: %w", err)
			}
			// Its sessions would go with it; they end first, so that the
			// operator's log tells of their end.
			if _, err := a.sessions.endAll(ctx, q, ops, auth.UserID(r.ID), public, endNeverSetUp); err != nil {
				return 0, err
			}
			if r.InviteID.Valid {
				if err := q.GiveBackInviteUse(ctx, r.InviteID.Int64); err != nil {
					return 0, err
				}
			}
			if _, err := q.DeleteUser(ctx, r.ID); err != nil {
				return 0, err
			}
		}
		return int64(len(rows)), nil
	})
	if err != nil {
		return n, fmt.Errorf("the accounts that were never set up cannot be deleted from the database: %w", err)
	}
	return n, nil
}

// SignOutUser signs the account u out everywhere, by: it ends every one
// of its sessions and forgets every browser it signed in from, its device
// cookies' rows deleted, in one transaction that records
// signed-out-everywhere, and returns how many sessions it ended. The event
// is recorded however many there were, none included, as the account was
// signed out all the same. No account u is a *NotFoundError; a by that is
// none of the changers, a bug, and an error that changes nothing.
func (a *Accounts) SignOutUser(ctx context.Context, by Changer, u account.Username) (int, error) {
	ended := 0
	err := a.changeAs(ctx, by, u, actOn(admin.ActAccount), func(_ *sql.Tx, q *storedb.Queries, log *logTx,
		acct account.Account, who changeBy,
	) error {
		if err := a.history.record(ctx, q, log.ops, who, Entry{
			Kind: admin.KindSignedOut, Target: accountTarget(acct),
		}); err != nil {
			return err
		}
		var err error
		ended, err = a.signOut(ctx, q, log, who.actor, acct.ID, acct.PublicID)
		return err
	})
	if err != nil {
		return 0, err
	}
	return ended, nil
}

// SignOutEveryone signs every account out everywhere, by, as SignOutUser
// does each, and returns how many sessions it ended in all. It goes
// through the accounts in the order of their usernames, rowBatch of them
// in each write transaction, so that other writers get the lock between
// them. On an error it returns the error and how many sessions the
// transactions before it ended, whose accounts stay signed out. An
// account that signs in again while it runs may keep that session, as a
// sign-in after the sign-out. An actor that is not one of the constants
// is a bug, and an error that changes nothing.
func (a *Accounts) SignOutEveryone(ctx context.Context, by Actor) (int, error) {
	if err := a.Made(); err != nil {
		return 0, err
	}
	if by.String() == "" {
		return 0, fmt.Errorf("app.Accounts.SignOutEveryone was given the actor %d, which is not one of the actors, %s",
			by, bug)
	}
	ended, after := 0, ""
	for {
		n, read := 0, 0
		err := inTx(ctx, a.store, func(q *storedb.Queries, ops *opLog) error {
			rows, err := q.ListAccounts(ctx, storedb.ListAccountsParams{
				Issuer: a.ways.linksAt(), After: after, Batch: rowBatch,
			})
			if err != nil {
				return fmt.Errorf("the accounts cannot be read from the database: %w", err)
			}
			log := a.log.in(q, ops)
			// The first transaction records the change once, for every
			// account it signs out and those the ones after it do.
			if after == "" && by == ActorOperatorCLI {
				if err := a.history.record(ctx, q, ops, changeBy{actor: by, at: a.clock()}, Entry{
					Kind: admin.KindEveryoneSignedOut, Target: EntryTarget{Kind: TargetSite},
				}); err != nil {
					return err
				}
			}
			for _, r := range rows {
				public, err := parsePublicID(r.PublicID)
				if err != nil {
					return fmt.Errorf("an account in the database cannot be read: %w", err)
				}
				m, err := a.signOut(ctx, q, log, by, auth.UserID(r.ID), public)
				if err != nil {
					return err
				}
				n += m
			}
			if read = len(rows); read > 0 {
				after = rows[read-1].Username
			}
			return nil
		})
		if err != nil {
			return ended, err
		}
		ended += n
		if read < rowBatch {
			return ended, nil
		}
	}
}

// AcknowledgeLog accepts, by, that the security log of the account u was
// changed outside Pisati: its chain holds again from a new entry on, which
// says so, and the entries before it stay, not proven. It returns false,
// and changes nothing, when the log holds. No account u is a
// *NotFoundError. Only the operator with the command line may, as by: any
// other actor is a bug, and an error.
func (a *Accounts) AcknowledgeLog(ctx context.Context, by Actor, u account.Username) (bool, error) {
	if by != ActorOperatorCLI {
		return false, fmt.Errorf("app.Accounts.AcknowledgeLog was given the actor %d, which may not acknowledge a "+
			"security log, %s", by, bug)
	}
	did := false
	err := a.change(ctx, u, func(_ *sql.Tx, _ *storedb.Queries, log *logTx, acct account.Account) error {
		var err error
		did, err = log.acknowledge(ctx, acct, by)
		return err
	})
	return did && err == nil, err
}

// AcknowledgeLogs acknowledges, by, the security log of every account
// whose log does not hold, as AcknowledgeLog does, each in a transaction
// of its own, in the order of their usernames; calls each with the
// account's username after each; and returns how many it acknowledged. It
// takes the write lock only for those. It stops at the first error, its
// own or each's, and returns it with how many it had acknowledged.
func (a *Accounts) AcknowledgeLogs(ctx context.Context, by Actor, each func(account.Username) error) (int, error) {
	n := 0
	err := a.List(ctx, func(acct account.Account) error {
		var found chainFound
		if err := a.store.InReadTx(ctx, func(q *storedb.Queries) error {
			var err error
			found, err = a.log.checkIn(ctx, q, acct.ID)
			return err
		}); err != nil || !found.broken {
			return err
		}
		did, err := a.AcknowledgeLog(ctx, by, acct.Username)
		if err != nil || !did {
			return err
		}
		n++
		return each(acct.Username)
	})
	return n, err
}

// signOut ends every session of the account id, whose public ID is
// public, and forgets every browser it signed in from, as revokeDevices
// does, through q, and records signed-out-everywhere, by, through log, in
// the transaction q runs in. It returns how many sessions it ended.
func (a *Accounts) signOut(ctx context.Context, q *storedb.Queries, log *logTx, by Actor, id auth.UserID,
	public account.PublicID,
) (int, error) {
	n, err := a.sessions.endAll(ctx, q, log.ops, id, public, endSignedOutEverywhere)
	if err != nil {
		return 0, err
	}
	if err := revokeDevices(ctx, q, id, DeviceCookie{}); err != nil {
		return 0, err
	}
	// A sign-in whose first factor passed before the sign-out does not
	// finish after it.
	if err := endSecondSteps(ctx, log, id, allSteps); err != nil {
		return 0, err
	}
	if err := log.record(ctx, id, Event{Kind: EventSignedOutEverywhere, Actor: by}); err != nil {
		return 0, err
	}
	return n, nil
}
