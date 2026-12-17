// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/store"
	"github.com/divbast/pisati/internal/store/storedb"
)

// RecoveryCodesLow is how few recovery codes an account may have left
// before its sign-in and security page asks it to make a new set: 3.
const RecoveryCodesLow = 3

// FieldCurrentCode is the code of the account's authenticator app, as a
// form that changes the factors of an account with no password asks for
// it in place of the password.
const FieldCurrentCode Field = "current-code"

// Ask is what a form that changes how an account signs in asks for first,
// beside the change: the account's current credential, as Asks says. The
// zero Ask is none.
type Ask uint8

// What a form asks for first.
const (
	// AskPassword is the account's password.
	AskPassword Ask = iota + 1
	// AskCode is a code of the account's authenticator app, for an
	// account with no password.
	AskCode
	// AskPasskey is one of the account's passkeys, for an account with
	// neither a password nor an authenticator app.
	AskPasskey
)

// Asks returns what a form that changes how a signs in asks for first:
// its password, when it has one; else its authenticator app's code, when
// it has one; else one of its passkeys. The form gives what was typed,
// exactly, as one string, which Manage reads as the credential Asks
// names for the account as the session loaded it, so that what was typed
// for another, or for a code of no form, gets the answer a wrong one
// gets.
func Asks(a account.Account) Ask {
	switch {
	case a.Methods.Password:
		return AskPassword
	case a.Methods.TOTP:
		return AskCode
	}
	return AskPasskey
}

// TakesPasskey reports whether a form that changes how a signs in takes
// one of a's passkeys as its current credential: when Asks says it asks
// for one, and, in place of the app's code, for an account with no
// password that has an app and a passkey, so that either of the factors
// it signs in with confirms a change.
func TakesPasskey(a account.Account) bool {
	switch Asks(a) {
	case AskPasskey:
		return true
	case AskCode:
		return a.Methods.Passkeys > 0
	case AskPassword:
	}
	return false
}

// ManageDeps is what NewManage builds Manage from, each required: the
// store its transactions run in; the use cases whose credentials, flows,
// sessions, security log and device cookies it reads and writes; SignIn,
// whose throttle and checks of a password or a code the current
// credential goes through, as a sign-in's do; Hasher, which hashes a new
// password, the Hasher in main; and Clock.
type ManageDeps struct {
	Store       *store.Store
	Credentials *Credentials
	Flows       *Flows
	Sessions    *Sessions
	Log         *SecurityLog
	Throttle    *Throttle
	SignIn      *SignIn
	Hasher      passwordMaker
	Clock       func() time.Time
}

// Manage changes how an account signs in, and where it is signed in, from
// its sign-in and security page: it changes or removes the password,
// removes the authenticator app or begins setting up another, makes a new
// set of recovery codes, and signs out one of its other sessions, or
// every one. Every change needs a session of account.ScopeFull that
// stepped up within auth.StepUpWindow, as Session.Fresh says, and each
// that changes a factor also the account's current credential, on the
// form itself, as Asks says: the password, or, for an account with none,
// its app's code. The current credential goes through SignIn's throttle,
// as a sign-in's does: a wrong one changes nothing and counts a failure,
// and argon2id never runs inside a write transaction. A removal never
// leaves the account short of what account.Account.CanRemove asks, judged
// again inside its transaction. Each change records its event, which
// raises its notice, and a change of the password or a removal gives the
// session a new ID, in the same transaction. Its methods are safe for
// concurrent use. The zero Manage has no database: its methods return an
// error.
type Manage struct {
	store    *store.Store
	creds    *Credentials
	flows    *Flows
	sessions *Sessions
	log      *SecurityLog
	throttle *Throttle
	signIn   *SignIn
	hasher   passwordMaker
	clock    func() time.Time
}

// NewManage returns the Manage d describes, or an error naming each of
// d's fields that is missing.
func NewManage(d ManageDeps) (*Manage, error) {
	var errs []error
	missing := func(field, what string) {
		errs = append(errs, fmt.Errorf("app.NewManage was given no ManageDeps.%s: %s, %s", field, what, bug))
	}
	if d.Store.DB() == nil {
		missing("Store", "a store that store.Open returned")
	}
	if d.Credentials.Made() != nil {
		missing("Credentials", "Credentials that NewCredentials made")
	}
	if d.Flows.Made() != nil {
		missing("Flows", "Flows that NewFlows made")
	}
	if d.Sessions.Made() != nil {
		missing("Sessions", "Sessions that NewSessions made")
	}
	if d.Log.Made() != nil {
		missing("Log", "a SecurityLog that NewSecurityLog made")
	}
	if d.Throttle.Made() != nil {
		missing("Throttle", "a Throttle that NewThrottle made")
	}
	if d.SignIn.Made() != nil {
		missing("SignIn", "a SignIn that NewSignIn made")
	}
	if d.Hasher == nil {
		missing("Hasher", "the password hasher, a Hasher")
	}
	if d.Clock == nil {
		missing("Clock", "a clock")
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &Manage{
		store: d.Store, creds: d.Credentials, flows: d.Flows, sessions: d.Sessions, log: d.Log, throttle: d.Throttle,
		signIn: d.SignIn, hasher: d.Hasher, clock: d.Clock,
	}, nil
}

// Made returns nil for a Manage that NewManage made, and an error for any
// other, the zero Manage and a nil one among them, whose methods can do
// nothing: as a caller wiring it up checks.
func (m *Manage) Made() error {
	if m == nil || m.store == nil {
		return errors.New("app.Manage was used without app.NewManage, " + bug)
	}
	return nil
}

// gate returns nil when s may make a change here, as sensitive says.
func (m *Manage) gate(s Session) error {
	if err := m.Made(); err != nil {
		return err
	}
	return sensitive(s, m.clock())
}

// ChangePassword replaces the password of s's account with raw, exactly
// as it was typed, never trimmed, when again is raw typed a second time
// and current is the account's current password. It hashes the new
// password with today's params and pepper before its transaction, which
// holds the account to the password checked, stores the hash, records
// password-changed, which raises the change's notice, ends the account's
// second steps after a password, as endSecondSteps says, and gives
// s a new ID, its step-up kept; it returns the new session cookie. It
// returns:
//   - the gate's errors, and *ForbiddenError for an account with no password;
//   - *InvalidError of FieldPasswordAgain with Mismatch when again is not raw,
//     compared in constant time, before any other rule;
//   - *InvalidError of FieldPassword for a password the rules refuse, as
//     Credentials says;
//   - the current credential's answers, as proveCurrent gives them.
func (m *Manage) ChangePassword(ctx context.Context, s Session, current string, raw, again string,
	device DeviceCookie,
) (http.Cookie, error) {
	if err := m.gate(s); err != nil {
		return http.Cookie{}, err
	}
	a := s.Account()
	if !a.Methods.Password {
		return http.Cookie{}, &ForbiddenError{}
	}
	if subtle.ConstantTimeCompare([]byte(raw), []byte(again)) != 1 {
		return http.Cookie{}, &InvalidError{Field: FieldPasswordAgain, Reason: Mismatch}
	}
	p, err := m.creds.checkPassword(raw, a.Username)
	if err != nil {
		return http.Cookie{}, err
	}
	pr, err := m.signIn.proveCurrent(ctx, s, current, device)
	if err != nil {
		return http.Cookie{}, err
	}
	h, err := m.hasher.Hash(ctx, p)
	if err != nil {
		return http.Cookie{}, err
	}
	var c http.Cookie
	err = m.change(ctx, s, pr, device, func(q *storedb.Queries, ops *opLog, now account.Account) error {
		if !now.Methods.Password {
			return &ConflictError{}
		}
		if err := m.creds.setPassword(ctx, q, now.ID, h); err != nil {
			return err
		}
		log := m.log.in(q, ops)
		ev := Event{Kind: EventPasswordChanged, Actor: ActorAccount, Agent: s.Agent()}
		if err := log.record(ctx, now.ID, ev); err != nil {
			return err
		}
		if err := endSecondSteps(ctx, log, now.ID, passwordSteps); err != nil {
			return err
		}
		var err error
		c, err = m.rotate(ctx, q, ops, s)
		return err
	})
	if err != nil {
		return http.Cookie{}, err
	}
	return c, nil
}

// RemovePassword removes the password of s's account, and the recovery
// codes that stand in for a second factor beside it alone, when current
// is the account's current password and what is left meets the rules, as
// account.Account.CanRemove says: judged first, and again inside the
// transaction, which records method-removed for the password, raising
// the change's notice, ends the account's second steps after a password,
// and gives s a new ID, its step-up kept; it returns the new session
// cookie. A removal the rules refuse is a *ConflictError that
// wraps account.ErrLastMethod or account.ErrBelowRule; one of a password
// the account no longer holds a *ConflictError. It returns the gate's errors,
// and the current credential's answers, as proveCurrent gives them.
func (m *Manage) RemovePassword(ctx context.Context, s Session, current string, device DeviceCookie) (http.Cookie, error) {
	return m.remove(ctx, s, current, device, account.RemovePassword, auth.FactorPassword,
		func(q *storedb.Queries, user auth.UserID) error {
			return m.creds.clearPassword(ctx, q, user)
		})
}

// RemoveTOTP removes the authenticator app of s's account, and its
// recovery codes, as RemovePassword removes the password: when current
// is the account's current credential, its password or, for an account
// with none, its app's code, and what is left meets the rules. It records
// method-removed for the app. Passkeys.RemoveTOTP takes a passkey in
// place of the code.
func (m *Manage) RemoveTOTP(ctx context.Context, s Session, current string, device DeviceCookie) (http.Cookie, error) {
	return m.remove(ctx, s, current, device, account.RemoveTOTP, auth.FactorTOTP,
		func(q *storedb.Queries, user auth.UserID) error {
			return m.creds.clearTOTP(ctx, q, user)
		})
}

// remove removes x, the factor f, from s's account with drop, as
// RemovePassword describes.
func (m *Manage) remove(ctx context.Context, s Session, current string, device DeviceCookie, x account.Removal,
	f auth.Factor, drop func(*storedb.Queries, auth.UserID) error,
) (http.Cookie, error) {
	if err := m.gate(s); err != nil {
		return http.Cookie{}, err
	}
	a := s.Account()
	if err := removal(a, x); err != nil {
		return http.Cookie{}, err
	}
	pr, err := m.signIn.proveCurrent(ctx, s, current, device)
	if err != nil {
		return http.Cookie{}, err
	}
	return remover{store: m.store, signIn: m.signIn, log: m.log, sessions: m.sessions}.remove(ctx, s, pr, device, x, f, drop)
}

// remover removes a factor from an account once its current credential
// holds, for Manage and Passkeys alike: through the store its transaction
// runs in, the SignIn whose checks hold the credential, the security log
// and the sessions.
type remover struct {
	store    *store.Store
	signIn   *SignIn
	log      *SecurityLog
	sessions *Sessions
}

// remove removes x, the factor f, from s's account with drop, once pr,
// the current credential checked before it, holds, as
// Manage.RemovePassword describes.
func (r remover) remove(ctx context.Context, s Session, pr proof, device DeviceCookie, x account.Removal, f auth.Factor,
	drop func(*storedb.Queries, auth.UserID) error,
) (http.Cookie, error) {
	var c http.Cookie
	err := changeWith(ctx, r.store, r.signIn, s, pr, device, nil, func(q *storedb.Queries, ops *opLog, now account.Account) error {
		// Judged again as the account is now: another removal may have
		// committed since s was loaded.
		if err := removal(now, x); err != nil {
			return err
		}
		if err := drop(q, now.ID); err != nil {
			return err
		}
		log := r.log.in(q, ops)
		ev := Event{Kind: EventMethodRemoved, Factor: f, Actor: ActorAccount, Agent: s.Agent()}
		if err := log.record(ctx, now.ID, ev); err != nil {
			return err
		}
		if err := endSecondSteps(ctx, log, now.ID, passwordSteps); err != nil {
			return err
		}
		var err error
		c, err = r.sessions.rotate(ctx, q, ops, s, s.Method(), StepUpKept)
		if errors.Is(err, ErrSessionGone) {
			return &UnauthenticatedError{}
		}
		return err
	})
	if err != nil {
		return http.Cookie{}, err
	}
	return c, nil
}

// removal returns nil when a may remove x, as account.Account.CanRemove
// judges it; a *ConflictError that wraps account.ErrLastMethod or
// account.ErrBelowRule, as it says, when the rules refuse it; and a
// *ConflictError when a holds no x, as when another request removed it
// meanwhile.
func removal(a account.Account, x account.Removal) error {
	err := a.CanRemove(x)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, account.ErrLastMethod), errors.Is(err, account.ErrBelowRule), errors.Is(err, account.ErrInvalid):
		return fmt.Errorf("%w: %w", &ConflictError{}, err)
	}
	return fmt.Errorf("account.Account.CanRemove refused a removal for a reason app does not know, %s: %w", bug, err)
}

// rotate gives s a new ID through q, its method and step-up kept, as a
// change of how its account signs in does, and returns its cookie: an
// *UnauthenticatedError when s has ended meanwhile.
func (m *Manage) rotate(ctx context.Context, q *storedb.Queries, ops *opLog, s Session) (http.Cookie, error) {
	c, err := m.sessions.rotate(ctx, q, ops, s, s.Method(), StepUpKept)
	if errors.Is(err, ErrSessionGone) {
		return http.Cookie{}, &UnauthenticatedError{}
	}
	return c, err
}

// change runs fn, a change of s's account, in one write transaction, once
// pr, the current credential checked before it, holds there, as
// SignIn.holdCurrent says, with the account as that transaction reads it:
// *UnauthenticatedError when it has gone. A code that is not right there
// commits its failure alone, and is *InvalidError of FieldCurrentCode with
// Wrong; a password changed since it was checked counts a failure too, as
// SignIn.countChanged says.
func (m *Manage) change(ctx context.Context, s Session, pr proof, device DeviceCookie,
	fn func(*storedb.Queries, *opLog, account.Account) error,
) error {
	return changeWith(ctx, m.store, m.signIn, s, pr, device, nil, fn)
}

// changeWith is Manage.change for any use case whose changes ask for the
// current credential, with the store st its transaction runs in and the
// SignIn signIn whose checks hold pr: a code, or a passkey, that is not
// right there commits its failure alone, and is *InvalidError of the field
// wrongField names, with Wrong. A guard that is not nil judges the
// account as the transaction reads it before pr is held, so that a change
// the account's state refuses there, as a removal another one has
// overtaken, is refused for that, and takes no credential; its error
// rolls the transaction back. A change sent once another submit has
// given s a new ID, as the first of a form sent twice does, is checked for
// first, and is *UnauthenticatedError: it changes nothing, and counts nothing.
func changeWith(ctx context.Context, st *store.Store, signIn *SignIn, s Session, pr proof, device DeviceCookie,
	guard func(account.Account) error, fn func(*storedb.Queries, *opLog, account.Account) error,
) error {
	return changeOnce(ctx, st, signIn, s, pr, device, guard, nil, fn)
}

// changeOnce is changeWith for a change that keeps the session's ID, as
// one that begins a flow does, so that the second of its form sent twice
// cannot be told by the ID: begun, when it is not nil, reports whether
// the change is begun already, as the first submit began it, read through
// the transaction's q once the guard has judged the account, and before
// pr is held. When it is, the change is not made again and pr is not held:
// the code the first took is not checked again, so it counts no failure,
// and changeOnce returns nil, leaving begun to have readied the answer
// the first gave.
func changeOnce(ctx context.Context, st *store.Store, signIn *SignIn, s Session, pr proof, device DeviceCookie,
	guard func(account.Account) error, begun func(*storedb.Queries) (bool, error),
	fn func(*storedb.Queries, *opLog, account.Account) error,
) error {
	user, _ := s.User()
	wrong := false
	err := inTx(ctx, st, func(q *storedb.Queries, ops *opLog) error {
		if held, err := heldBy(ctx, q, s); err != nil {
			return err
		} else if !held {
			// Another submit has given s a new ID, as the first of a form
			// sent twice does: this one changes nothing, and counts nothing.
			return &UnauthenticatedError{}
		}
		now, ok, err := accountIn(ctx, q, signIn.accounts.ways, user)
		switch {
		case err != nil:
			return err
		case !ok:
			return &UnauthenticatedError{}
		}
		if guard != nil {
			if err := guard(now); err != nil {
				return err
			}
		}
		if begun != nil {
			if done, err := begun(q); err != nil || done {
				return err
			}
		}
		right, err := signIn.holdCurrent(ctx, q, ops, now, pr, device)
		switch {
		case err != nil:
			return err
		case !right:
			wrong = true
			return nil
		}
		return fn(q, ops, now)
	})
	if err := signIn.countChanged(ctx, s.Account(), device, err); err != nil {
		return err
	}
	if wrong {
		return &InvalidError{Field: wrongField(pr), Reason: Wrong}
	}
	return nil
}

// SetUpTOTP begins the set-up of an authenticator app for s's account,
// in place of the one it has, if any, when current is its current
// credential: a new key, in a new flow that replaces the browser's, prev,
// marked as begun here, after the current credential, so that the
// enrolment's steps take it up for a full session, which they take up no
// other set-up for. It returns the flow's cookie; nothing changes until
// the enrolment's Finish.
//
// The same form sent again by s, once the first submit has begun its
// set-up, as Flows.begunBy finds it, begins none and checks no credential,
// so the code the first took counts no failure: it returns the zero
// http.Cookie, so the browser keeps the cookie the first gave it, and nil.
// The throttle still judges it first, as it judges every code: one it
// holds back is a *RateLimitedError.
//
// It returns the gate's errors, *ForbiddenError for an account whose current
// credential is a passkey, whose set-up Passkeys.SetUpTOTP begins, and
// the current credential's answers, as proveCurrent gives them.
func (m *Manage) SetUpTOTP(ctx context.Context, s Session, current string, prev auth.Token, device DeviceCookie) (http.Cookie,
	error,
) {
	if err := m.gate(s); err != nil {
		return http.Cookie{}, err
	}
	a := s.Account()
	if Asks(a) == AskPasskey {
		return http.Cookie{}, &ForbiddenError{}
	}
	pr, err := m.signIn.proveCurrent(ctx, s, current, device)
	if err != nil {
		return http.Cookie{}, err
	}
	k, err := m.creds.NewTOTPKey()
	if err != nil {
		return http.Cookie{}, err
	}
	var c http.Cookie
	begun := func(q *storedb.Queries) (bool, error) {
		_, found, err := m.flows.begunBy(ctx, q, s, prev, FlowTOTPSetup, func(st FlowState) bool {
			setup, ok := st.(*TOTPSetupState)
			return ok && setup != nil && setup.CredentialChecked
		})
		return found, err
	}
	err = changeOnce(ctx, m.store, m.signIn, s, pr, device, nil, begun,
		func(q *storedb.Queries, ops *opLog, _ account.Account) error {
			var err error
			c, err = m.flows.startBy(ctx, q, ops, prev, FlowTOTPSetup, s, s.Agent(),
				&TOTPSetupState{Key: k, CredentialChecked: true})
			return err
		})
	if err != nil {
		return http.Cookie{}, err
	}
	return c, nil
}

// NewRecoveryCodes makes a new set of recovery codes for s's account,
// which has a password and an authenticator app, when current is its
// current password: the set is held in a new flow, which replaces the
// browser's, prev, and whose cookie it returns. Nothing changes until
// SaveRecoveryCodes: the account's codes work as before, and the page
// shows the same new set however often it is loaded. It returns the
// gate's errors, *ForbiddenError for an account with no password or no app,
// which has no codes, and the current credential's answers, as
// checkCurrent gives them.
func (m *Manage) NewRecoveryCodes(ctx context.Context, s Session, current string, prev auth.Token,
	device DeviceCookie,
) (http.Cookie, error) {
	if err := m.gate(s); err != nil {
		return http.Cookie{}, err
	}
	a := s.Account()
	if !a.Methods.Password || !a.Methods.TOTP {
		return http.Cookie{}, &ForbiddenError{}
	}
	pr, err := m.signIn.proveCurrent(ctx, s, current, device)
	if err != nil {
		return http.Cookie{}, err
	}
	set, err := m.creds.NewRecoverySet()
	if err != nil {
		return http.Cookie{}, err
	}
	var c http.Cookie
	err = m.change(ctx, s, pr, device, func(q *storedb.Queries, ops *opLog, now account.Account) error {
		if !now.Methods.Password || !now.Methods.TOTP {
			return &ConflictError{}
		}
		var err error
		c, err = m.flows.start(ctx, q, ops, prev, FlowNewCodes, ForUser(now.ID), s.Agent(), &NewCodesState{Codes: set})
		return err
	})
	if err != nil {
		return http.Cookie{}, err
	}
	return c, nil
}

// RecoveryCodes returns the new set of recovery codes the flow that flow
// names holds for s's account: the same set each time, until
// SaveRecoveryCodes makes it active. It returns ErrFlowGone when flow
// names no such set that is live and unsaved, and the gate's errors.
func (m *Manage) RecoveryCodes(ctx context.Context, s Session, flow auth.Token) ([]auth.RecoveryCode, error) {
	if err := m.gate(s); err != nil {
		return nil, err
	}
	user, _ := s.User()
	f, live, err := m.flows.Load(ctx, flow, FlowNewCodes)
	if err != nil {
		return nil, err
	}
	st, mine := newCodesOf(f, user)
	if !live || f.Spent || !mine {
		return nil, ErrFlowGone
	}
	return slices.Clone(st.Codes), nil
}

// newCodesOf returns f's state as a new set of recovery codes for user,
// or false when f is of another account, or none.
func newCodesOf(f Flow, user auth.UserID) (*NewCodesState, bool) {
	st, ok := f.State.(*NewCodesState)
	owner, mine := f.User()
	return st, ok && st != nil && mine && owner == user
}

// SaveRecoveryCodes makes the new set of recovery codes that flow names
// the codes of s's account, in place of its old ones, once saved says
// they are saved: in one transaction, which claims the flow first, so
// that of two saves at once one makes the set active and the other finds
// it done; records recovery-codes-made, which raises the change's notice;
// and spends the flow. Until then the old codes work, and only the new
// ones after. It returns nil for a flow another save has spent already;
// *InvalidError of FieldCodesSaved with Required when saved is not
// CodesSavedTicked, which changes nothing, so that the page shows the
// same codes again; ErrFlowGone when flow names no such set, live and of
// the account, or the account has lost its password or its app
// meanwhile; and the gate's errors.
func (m *Manage) SaveRecoveryCodes(ctx context.Context, s Session, flow auth.Token, saved CodesSaved) error {
	if err := m.gate(s); err != nil {
		return err
	}
	user, _ := s.User()
	return inTx(ctx, m.store, func(q *storedb.Queries, ops *opLog) error {
		claim, won, err := m.flows.Claim(ctx, q, flow, FlowNewCodes)
		if err != nil {
			return err
		}
		sf, ok, err := m.flows.read(ctx, q, flow.Digest(), FlowNewCodes)
		if err != nil {
			return err
		}
		st, mine := newCodesOf(sf.flow, user)
		switch {
		case !ok, !mine:
			return ErrFlowGone
		case !won:
			// A save sent twice: the first spent the flow.
			return nil
		case saved != CodesSavedTicked:
			return &InvalidError{Field: FieldCodesSaved, Reason: Required}
		}
		now, ok, err := accountIn(ctx, q, m.signIn.accounts.ways, user)
		switch {
		case err != nil:
			return err
		case !ok, !now.Methods.Password, !now.Methods.TOTP:
			return ErrFlowGone
		}
		if err := m.creds.replaceRecoveryCodes(ctx, q, now.ID, st.Codes); err != nil {
			return err
		}
		ev := Event{Kind: EventRecoveryCodesMade, Actor: ActorAccount, Agent: s.Agent()}
		if err := m.log.in(q, ops).record(ctx, now.ID, ev); err != nil {
			return err
		}
		return m.flows.Spend(ctx, q, claim)
	})
}

// RevokeSession signs out the session of s's account whose public ID is
// id, as its list of sessions names it, and records session-revoked. It
// returns *NotFoundError when id names no other live session of the account:
// none, another account's, or s itself, which the sign-out form ends; and
// the gate's errors.
func (m *Manage) RevokeSession(ctx context.Context, s Session, id account.PublicID) error {
	if err := m.gate(s); err != nil {
		return err
	}
	return inTx(ctx, m.store, func(q *storedb.Queries, ops *opLog) error {
		ended, err := m.sessions.revoke(ctx, q, ops, s, id)
		switch {
		case err != nil:
			return err
		case !ended:
			return &NotFoundError{}
		}
		user, _ := s.User()
		return m.log.in(q, ops).record(ctx, user, Event{Kind: EventSessionRevoked, Actor: ActorAccount, Agent: s.Agent()})
	})
}

// RevokeOthers signs out every session of s's account but s, and forgets
// every browser the account signed in from but this one, whose device
// cookie is device, so that each is judged by the name's own counter
// again, and ends every second step of the account's sign-ins, so that
// none under way finishes after; it records other-sessions-revoked, and
// returns how many live sessions it ended. It returns the gate's errors.
func (m *Manage) RevokeOthers(ctx context.Context, s Session, device DeviceCookie) (int, error) {
	if err := m.gate(s); err != nil {
		return 0, err
	}
	user, _ := s.User()
	var n int
	err := inTx(ctx, m.store, func(q *storedb.Queries, ops *opLog) error {
		var err error
		if n, err = m.sessions.endOthers(ctx, q, ops, s); err != nil {
			return err
		}
		if err := revokeDevices(ctx, q, user, device); err != nil {
			return err
		}
		log := m.log.in(q, ops)
		if err := endSecondSteps(ctx, log, user, allSteps); err != nil {
			return err
		}
		return log.record(ctx, user, Event{Kind: EventOtherSessionsRevoked, Actor: ActorAccount, Agent: s.Agent()})
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}
