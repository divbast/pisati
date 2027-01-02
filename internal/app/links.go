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
	"net/http"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// LinkLifetime is how long a one-time link works: 24 hours from its
// making, long enough for the operator to pass it on.
const LinkLifetime = 24 * time.Hour

// LinkPurpose is what a one-time link does when it is used. String spells
// each as the database holds it. The zero LinkPurpose is none.
type LinkPurpose uint8

// The purposes of a one-time link.
const (
	// LinkEnrol sets up a new account, which holds no sign-in method.
	LinkEnrol LinkPurpose = iota + 1
	// LinkPassword resets the account's password: used, it removes the
	// password, and the account sets a new one beside the authenticator
	// app it keeps.
	LinkPassword
	// LinkMethods resets every way the account signs in: used, it removes
	// the password, the authenticator app and its recovery codes, every
	// passkey and every linked provider account, and the account sets
	// them up again.
	LinkMethods
)

// String returns p as the database spells it, as in password; "" for the
// zero LinkPurpose and for any value that is not one of the constants.
func (p LinkPurpose) String() string {
	switch p {
	case LinkEnrol:
		return "enrol"
	case LinkPassword:
		return "password"
	case LinkMethods:
		return "methods"
	}
	return ""
}

// ResetKind is what pisati user reset resets: the password alone, or every
// way the account signs in. String spells each as the security log's
// reset event names it. The zero ResetKind is none.
type ResetKind uint8

// The kinds of reset.
const (
	// ResetPassword resets the password, and keeps the authenticator app.
	ResetPassword ResetKind = iota + 1
	// ResetMethods resets every way the account signs in.
	ResetMethods
)

// String returns k as the security log spells it, as in methods; "" for
// the zero ResetKind and for any value that is not one of the constants.
func (k ResetKind) String() string {
	switch k {
	case ResetPassword:
		return "password"
	case ResetMethods:
		return "methods"
	}
	return ""
}

// ResetTime is when a reset removes what it resets: once its link is
// used, or at once, as for an account that someone else may sign in to.
// String spells each as the operator's log names it. The zero ResetTime is
// none.
type ResetTime uint8

// The times a reset takes effect.
const (
	// ResetWhenLinkUsed changes nothing until the link is used, as OWASP's
	// Forgot Password cheat sheet asks: until then, the account signs in
	// as it did.
	ResetWhenLinkUsed ResetTime = iota + 1
	// ResetAtOnce removes what the reset removes now, and the link sets
	// the account up again.
	ResetAtOnce
)

// String returns t's name: when-link-used or at-once; "" for the zero
// ResetTime and any value no constant names.
func (t ResetTime) String() string {
	switch t {
	case ResetWhenLinkUsed:
		return "when-link-used"
	case ResetAtOnce:
		return "at-once"
	}
	return ""
}

// purpose returns the purpose of the link that resets as k says, and false
// for a k that is none of the constants.
func (k ResetKind) purpose() (LinkPurpose, bool) {
	switch k {
	case ResetPassword:
		return LinkPassword, true
	case ResetMethods:
		return LinkMethods, true
	}
	return 0, false
}

// The refusals of a reset that the account's state does not allow, each
// beside a *ConflictError.
var (
	// ErrResetNeedsMethods is a reset of the password alone of an account
	// that would keep no second factor beside a new password: one that
	// signs in with a password alone, or with a provider and nothing to
	// prove a second factor beside it, and one with no password. A reset of
	// every method serves it.
	ErrResetNeedsMethods = errors.New("only the password of an account that keeps a second factor beside it can be " +
		"reset on its own")
	// ErrResetNoPassword is ErrResetNeedsMethods for an account with no
	// password: it wraps ErrResetNeedsMethods.
	ErrResetNoPassword = fmt.Errorf("%w: the account has no password", ErrResetNeedsMethods)
	// ErrResetNotSetUp is ErrResetNeedsMethods for an account with no way
	// to sign in at all, as one whose first link ran out: it wraps
	// ErrResetNeedsMethods.
	ErrResetNotSetUp = fmt.Errorf("%w: the account is not set up yet", ErrResetNeedsMethods)
	// ErrResetNoSecondFactor is ErrResetNeedsMethods for an account with a
	// password and nothing beside it that a reset of the password alone
	// keeps as a second factor, no authenticator app and no passkey: it
	// wraps ErrResetNeedsMethods.
	ErrResetNoSecondFactor = fmt.Errorf("%w: the account has no second factor beside its password", ErrResetNeedsMethods)
	// ErrResetSetsUpNothing is ErrResetNeedsMethods for an account whose
	// link would set up nothing, as PasswordResetSetsUpNothing says: it
	// wraps ErrResetNeedsMethods.
	ErrResetSetsUpNothing = fmt.Errorf("%w: password sign-in is off and the account still has another way to sign in, "+
		"so the link would set up nothing", ErrResetNeedsMethods)
	// ErrResetTurnedOff is a reset of an account that is turned off,
	// which could not use the link: it is turned on first.
	ErrResetTurnedOff = errors.New("the account is turned off, so it could not use a reset link")
)

// IssuedLink is a one-time link just made: its token, which only the
// operator sees, once, as the URL that holds it, and when it stops
// working. The token redacts itself wherever it is formatted.
type IssuedLink struct {
	Token   auth.Token
	Expires time.Time
}

// issueLink makes a one-time link for the account user, for p, inside the
// transaction q runs in, at now, with a token drawn from rnd, and returns
// it: the account's earlier link, if any, is deleted first, as an account
// has one link at most, so that a new link cancels the old. Only the
// token's SHA-256 is stored.
func issueLink(ctx context.Context, q *storedb.Queries, rnd io.Reader, now time.Time, user auth.UserID, p LinkPurpose) (
	IssuedLink, error,
) {
	if user <= 0 || p.String() == "" {
		return IssuedLink{}, fmt.Errorf("app cannot make a one-time link of the purpose %d for the account %d, but it "+
			"takes a purpose and a user ID above 0, %s", p, user, bug)
	}
	if err := q.DeleteUserLinks(ctx, int64(user)); err != nil {
		return IssuedLink{}, fmt.Errorf("the account's earlier one-time link cannot be deleted from the database: %w", err)
	}
	tok, err := drawToken(rnd, "a one-time link's token")
	if err != nil {
		return IssuedLink{}, err
	}
	digest := tok.Digest()
	expires := now.Add(LinkLifetime)
	if err := q.InsertLink(ctx, storedb.InsertLinkParams{
		TokenHash: digest[:], UserID: int64(user), Purpose: p.String(), CreatedAt: now.UnixMilli(),
		ExpiresAt: expires.UnixMilli(),
	}); err != nil {
		return IssuedLink{}, fmt.Errorf("the one-time link cannot be saved in the database: %w", err)
	}
	return IssuedLink{Token: tok, Expires: time.UnixMilli(expires.UnixMilli()).UTC()}, nil
}

// LinkView is what a live one-time link's page shows: whose account it is
// for, and what it does.
type LinkView struct {
	Username account.Username
	Purpose  LinkPurpose
}

// UsedLink is what spending a one-time link gives its browser: Session,
// the cookie of a new session that may only set up how its account signs
// in, which the browser sets in place of the one it had; and Device, the
// browser's new device cookie for the account. When SignIn is true, the
// account has nothing to set up, and kept a way to sign in, as a reset of
// its password while password sign-in is off leaves one with a passkey
// or a link to the provider: then no session starts, Session is the
// cookie that expires the browser's, and the browser goes to sign in.
type UsedLink struct {
	Session, Device http.Cookie
	SignIn          bool
}

// LinksDeps is what NewLinks builds Links from, each required: the store
// its transactions run in; the sessions a link starts and ends; the
// security log a reset is recorded in; the throttle that gives the
// browser its device cookie; Logger, the operator's log; and Clock.
type LinksDeps struct {
	Store    *store.Store
	Sessions *Sessions
	Log      *SecurityLog
	Throttle *Throttle
	Logger   *slog.Logger
	Clock    func() time.Time
	// Ways is how the site lets an account sign in, as serve builds it
	// from the settings: an account's links to providers count only at
	// its provider's issuer, and an enrolment offers a password only while
	// it lets a password sign in.
	Ways SignInWays
}

// Links shows and spends the one-time links that the operator's pisati
// user create and pisati user reset make, as OWASP's Forgot Password
// cheat sheet asks of a reset: a link works once, for LinkLifetime, and
// an account has one at most, a new one cancelling the old; its page
// changes nothing, so that a link's preview in a chat spends nothing,
// and only its form, posted, spends it; a reset changes nothing of the
// account until then; and spending it signs no one in, but starts a
// session that may only set up how the account signs in, which ends once
// it has, so that the browser signs in as any other does.
//
// Its methods are safe for concurrent use. The zero Links has no
// database: its methods return an error.
type Links struct {
	store    *store.Store
	sessions *Sessions
	log      *SecurityLog
	throttle *Throttle
	logger   *slog.Logger
	clock    func() time.Time
	// passwords is whether a password signs in, and provider whether the
	// site offers an OIDC provider.
	ways SignInWays
}

// NewLinks returns the Links d describes, or an error naming each of d's
// fields that is missing.
func NewLinks(d LinksDeps) (*Links, error) {
	if err := missingDeps("app.NewLinks", "LinksDeps",
		depNeed{"Store", "a store that store.Open returned", d.Store.DB() == nil},
		depNeed{"Sessions", "Sessions that NewSessions made", d.Sessions.Made() != nil},
		depNeed{"Log", "a SecurityLog that NewSecurityLog made", d.Log.Made() != nil},
		depNeed{"Throttle", "a Throttle that NewThrottle made", d.Throttle.Made() != nil},
		depNeed{"Logger", "the operator's log", d.Logger == nil},
		depNeed{"Clock", "a clock", d.Clock == nil},
	); err != nil {
		return nil, err
	}
	return &Links{
		store: d.Store, sessions: d.Sessions, log: d.Log, throttle: d.Throttle, logger: d.Logger, clock: d.Clock,
		ways: d.Ways,
	}, nil
}

// Made returns nil for Links that NewLinks made, and an error for any
// other, the zero Links and a nil one among them, whose methods can do
// nothing: as a caller wiring it up checks.
func (l *Links) Made() error {
	if l == nil || l.store == nil {
		return errors.New("app.Links was used without app.NewLinks, " + bug)
	}
	return nil
}

// Check returns what the page of the one-time link t shows, and changes
// nothing: a link that does not exist, has expired or been used, been
// replaced by a newer one, or whose account is turned off, is a
// *NotFoundError, as each is a link that does not work, and the zero Token is
// one too, which reads no database.
func (l *Links) Check(ctx context.Context, t auth.Token) (LinkView, error) {
	if err := l.Made(); err != nil {
		return LinkView{}, err
	}
	digest := t.Digest()
	if digest == (auth.Digest{}) {
		return LinkView{}, &NotFoundError{}
	}
	row, err := l.store.Queries().LiveLink(ctx, storedb.LiveLinkParams{TokenHash: digest[:], Now: l.clock().UnixMilli()})
	if errors.Is(err, sql.ErrNoRows) {
		return LinkView{}, &NotFoundError{}
	}
	if err != nil {
		return LinkView{}, fmt.Errorf("the one-time link cannot be read from the database: %w", err)
	}
	var errs []error
	p, err := parseSpelt(row.Purpose, LinkEnrol, "a one-time link's purpose")
	if err != nil {
		errs = append(errs, err)
	}
	u, err := account.ParseUsername(row.Username)
	if err != nil {
		errs = append(errs, err)
	}
	st, err := account.ParseState(row.State)
	if err != nil {
		errs = append(errs, err)
	}
	if err := errors.Join(errs...); err != nil {
		return LinkView{}, fmt.Errorf("a one-time link in the database cannot be read: %w", err)
	}
	if st == account.StateDisabled {
		return LinkView{}, &NotFoundError{}
	}
	return LinkView{Username: u, Purpose: p}, nil
}

// errLinkTurnedOff is a one-time link spent for an account turned off,
// whose spending rolls back, so that the link still works once the
// account is turned on again.
var errLinkTurnedOff = errors.New("the one-time link's account is turned off")

// Use spends the one-time link t, from agent, the browser whose device
// cookie is device, and whose session, if any, is prev, and returns what
// it gives the browser, in one transaction:
//   - the link is deleted, so that of two requests that spend it at once
//     one alone finds it;
//   - prev ends, as a sign-in ends the session its browser came with;
//   - for a reset, the account loses what the link resets: its password,
//     for LinkPassword, and every sign-in method, for LinkMethods; every
//     one of its sessions ends, every browser it signed in from is
//     forgotten, its pending second steps end, as a change of password
//     ends them, and its security log records reset, of the kind the
//     link names, by the operator, who made the link;
//   - for every link, any other session of the account ends, so that the
//     one this link starts is the only session that may only set it up;
//   - a new session of the account starts, of auth.MethodEnrolment,
//     marked as a link's, so that it ends once it has set the account up;
//   - the browser gets a new device cookie for the account, as OWASP's
//     device-cookie scheme gives one when a reset link is used.
//
// A link that does not work, as Check says, is a *NotFoundError, and changes
// nothing; but one that prev, a session still under the ID it was loaded
// by, is the session of, as when the browser posts the link's form again
// once it has set prev's cookie, is the zero UsedLink: the browser goes
// on setting up the account, with the cookies it has.
func (l *Links) Use(ctx context.Context, t auth.Token, prev Session, agent auth.Agent, device DeviceCookie) (UsedLink,
	error,
) {
	if err := l.Made(); err != nil {
		return UsedLink{}, err
	}
	digest := t.Digest()
	if digest == (auth.Digest{}) {
		return UsedLink{}, &NotFoundError{}
	}
	var used UsedLink
	err := inTx(ctx, l.store, func(q *storedb.Queries, ops *opLog) error {
		row, err := q.SpendLink(ctx, storedb.SpendLinkParams{TokenHash: digest[:], Now: l.clock().UnixMilli()})
		if errors.Is(err, sql.ErrNoRows) {
			return linkNotSpent(ctx, q, prev, digest)
		}
		if err != nil {
			return fmt.Errorf("the one-time link cannot be spent in the database: %w", err)
		}
		p, err := parseSpelt(row.Purpose, LinkEnrol, "a one-time link's purpose")
		if err != nil {
			return fmt.Errorf("a one-time link in the database cannot be read: %w", err)
		}
		acct, err := l.linkAccount(ctx, q, auth.UserID(row.UserID))
		if err != nil {
			return err
		}
		used, err = l.spend(ctx, q, ops, acct, p, prev, agent, device)
		if err != nil || used.SignIn {
			return err
		}
		if _, err := q.MarkLinkSession(ctx, storedb.MarkLinkSessionParams{TokenHash: digest[:], UserID: int64(acct.ID)}); err != nil {
			return fmt.Errorf("the session a one-time link started cannot be marked in the database: %w", err)
		}
		return nil
	})
	switch {
	case errors.Is(err, errLinkTurnedOff):
		return UsedLink{}, &NotFoundError{}
	case errors.Is(err, errSpentHere):
		return UsedLink{}, nil
	}
	if err != nil {
		return UsedLink{}, err
	}
	return used, nil
}

// linkNotSpent returns why a one-time link whose token hashes to digest
// was not spent, through q: errSpentHere when prev is the session it
// started, and *NotFoundError otherwise.
func linkNotSpent(ctx context.Context, q *storedb.Queries, prev Session, digest auth.Digest) error {
	if here, err := spentHere(ctx, q, prev, digest); err != nil {
		return err
	} else if here {
		return errSpentHere
	}
	return &NotFoundError{}
}

// linkAccount returns, through q, the account user a spent one-time link
// is for: *NotFoundError when there is none, and errLinkTurnedOff when it is
// disabled.
func (l *Links) linkAccount(ctx context.Context, q *storedb.Queries, user auth.UserID) (account.Account, error) {
	acct, ok, err := accountIn(ctx, q, l.ways, user)
	switch {
	case err != nil:
		return account.Account{}, err
	case !ok:
		return account.Account{}, &NotFoundError{}
	case acct.State == account.StateDisabled:
		return account.Account{}, errLinkTurnedOff
	}
	return acct, nil
}

// errSpentHere is a one-time link posted again from the session it
// started, which Use answers with the zero UsedLink.
var errSpentHere = errors.New("the one-time link was spent already, by the session that posts it again")

// spentHere reports whether prev, the session a one-time link is posted
// from, is the one the link whose token hashes to digest started, through
// q, while it still has the ID it was loaded by: false for the zero
// Session.
func spentHere(ctx context.Context, q *storedb.Queries, prev Session, digest auth.Digest) (bool, error) {
	if _, ok := prev.User(); !ok {
		return false, nil
	}
	here, err := q.SpentHere(ctx, storedb.SpentHereParams{ID: prev.id, IDHash: prev.digest[:], TokenHash: digest[:]})
	if err != nil {
		return false, fmt.Errorf("whether a session started from a one-time link cannot be read from the database: %w", err)
	}
	return here == 1, nil
}

// The messages the operator's log tells of a link with.
const (
	linkUsed = "one-time link used, and its browser sent to set up how the account signs in"
	linkKept = "one-time link used, and its browser sent to sign in with the way the account kept"
)

// spend is Use's change, inside the transaction q runs in, for acct, the
// account of a link of purpose p just deleted.
func (l *Links) spend(ctx context.Context, q *storedb.Queries, ops *opLog, acct account.Account, p LinkPurpose,
	prev Session, agent auth.Agent, device DeviceCookie,
) (UsedLink, error) {
	if err := l.sessions.destroyIn(ctx, q, ops, prev, endSignedInAgain); err != nil {
		return UsedLink{}, err
	}
	log := l.log.in(q, ops)
	switch p {
	case LinkEnrol:
		// A new account's link: the account holds nothing to reset.
	case LinkPassword:
		if err := resetSignIn(ctx, l.sessions, log, acct, ResetPassword, ResetWhenLinkUsed); err != nil {
			return UsedLink{}, err
		}
	case LinkMethods:
		if err := resetSignIn(ctx, l.sessions, log, acct, ResetMethods, ResetWhenLinkUsed); err != nil {
			return UsedLink{}, err
		}
	default:
		return UsedLink{}, fmt.Errorf("a one-time link has the purpose %d, which app.Links does not know, %s", p, bug)
	}
	if _, err := l.sessions.endAll(ctx, q, ops, acct.ID, acct.PublicID, endLinkUsed); err != nil {
		return UsedLink{}, err
	}
	// After the reset forgot every browser, so that this one is known.
	fresh, _, err := l.throttle.succeed(ctx, q, acct.ID, device)
	if err != nil {
		return UsedLink{}, err
	}
	now, ok, err := accountIn(ctx, q, l.ways, acct.ID)
	switch {
	case err != nil:
		return UsedLink{}, err
	case !ok:
		return UsedLink{}, &NotFoundError{}
	}
	// An account that the reset left with nothing to set up, as one that
	// kept a passkey or a link to the provider while password sign-in is
	// off, signs in that way: a session here would be a page with no way on.
	o, err := offers(account.ScopeEnrol, now, startLink, l.ways)
	if err != nil {
		return UsedLink{}, err
	}
	if len(o) == 0 {
		ops.add(func(ctx context.Context) {
			l.logger.InfoContext(ctx, linkKept, "account", acct.PublicID.String(), "purpose", p.String())
		})
		return UsedLink{Session: l.sessions.Clear(), Device: fresh, SignIn: true}, nil
	}
	session, err := l.sessions.renew(ctx, q, ops, acct.ID, auth.MethodEnrolment, StepUpNow, agent, startLink)
	if err != nil {
		return UsedLink{}, err
	}
	ops.add(func(ctx context.Context) {
		l.logger.InfoContext(ctx, linkUsed, "account", acct.PublicID.String(), "purpose", p.String())
	})
	return UsedLink{Session: session, Device: fresh}, nil
}

// resetSignIn removes from acct, as log's transaction reads it, what k
// resets, ends every session of it through sessions, forgets every
// browser it signed in from, ends its pending second steps, and ends its
// tokens, as endTokens does, at the time at names: the operator's reset
// at once, or the spend of a reset's link. It records reset, of kind k,
// by the operator: always for a reset at
// once, which is the operator's action taking effect whatever is left to
// remove; and for a spend, only when acct held anything k removes, so that
// the spend of a reset at once's link, which finds nothing left, records
// none. The reset raises no notice here: the enrolment that follows raises
// the change's one, once the account has set up what the reset removed. A
// reset at once also queues the admin-reset message, naming k, to the
// account, which then learns of the reset before anyone uses its link; a
// spend queues none, as the person spending the link knows of it, and the
// enrolment's notice mails the change. An at that is none of the times is
// a bug, and an error.
func resetSignIn(ctx context.Context, sessions *Sessions, log *logTx, acct account.Account, k ResetKind, at ResetTime) error {
	why := endReset
	switch at {
	case ResetWhenLinkUsed:
	case ResetAtOnce:
		why = endResetAtOnce
	default:
		return fmt.Errorf("app cannot reset at the time %d, which is none of the times, %s", at, bug)
	}
	q, user := log.q, acct.ID
	if _, err := q.ClearPasswordHash(ctx, int64(user)); err != nil {
		return fmt.Errorf("the account's password cannot be removed from the database: %w", err)
	}
	steps, held := passwordSteps, acct.Methods.Password
	if k == ResetMethods {
		steps, held = allSteps, acct.Methods != (account.Methods{})
		if err := resetMethodsCleared(ctx, q, user); err != nil {
			return err
		}
	}
	if _, err := sessions.endAll(ctx, q, log.ops, user, acct.PublicID, why); err != nil {
		return err
	}
	if err := revokeDevices(ctx, q, user, DeviceCookie{}); err != nil {
		return err
	}
	if err := endSecondSteps(ctx, log, user, steps); err != nil {
		return err
	}
	if err := endTokens(ctx, log, user, ActorOperatorCLI, auth.Agent{}); err != nil {
		return err
	}
	if !held && at == ResetWhenLinkUsed {
		return nil
	}
	if err := log.recordWithoutNotice(ctx, user, Event{Kind: EventReset, Detail: DetailReset(k), Actor: ActorOperatorCLI}); err != nil {
		return err
	}
	if at == ResetWhenLinkUsed {
		return nil
	}
	return log.queueMail(ctx, OutboxMessage{Kind: mail.KindAdminReset, User: user, Detail: k.String()})
}

// resetMethodsCleared removes, through q, every way the account user
// signs in but its password: its TOTP key, its recovery codes, its
// passkeys and its linked provider accounts.
func resetMethodsCleared(ctx context.Context, q *storedb.Queries, user auth.UserID) error {
	if _, err := q.ClearTOTP(ctx, int64(user)); err != nil {
		return fmt.Errorf("the account's TOTP key cannot be removed from the database: %w", err)
	}
	if err := q.DeleteRecoveryCodes(ctx, int64(user)); err != nil {
		return fmt.Errorf("the account's recovery codes cannot be deleted from the database: %w", err)
	}
	if err := q.DeleteUserPasskeys(ctx, int64(user)); err != nil {
		return fmt.Errorf("the account's passkeys cannot be deleted from the database: %w", err)
	}
	if err := q.DeleteUserIdentities(ctx, int64(user)); err != nil {
		return fmt.Errorf("the account's linked provider accounts cannot be unlinked in the database: %w", err)
	}
	return nil
}

// Sweep deletes every one-time link that has expired by now, and returns
// how many it deleted, those that expired first first, at most 500 in
// each write transaction. On an error it returns the error and how many it
// had deleted before it.
func (l *Links) Sweep(ctx context.Context) (int, error) {
	if err := l.Made(); err != nil {
		return 0, err
	}
	now := l.clock().UnixMilli()
	n, err := sweepInBatches(ctx, l.store, func(ctx context.Context, q *storedb.Queries, _ *opLog) (int64, error) {
		return q.SweepLinks(ctx, storedb.SweepLinksParams{Now: now, Batch: rowBatch})
	})
	if err != nil {
		return n, fmt.Errorf("the expired one-time links cannot be deleted from the database: %w", err)
	}
	return n, nil
}
