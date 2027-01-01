// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
	"github.com/pisati-platform/pisati/internal/throttle"
)

// SecondStepTries is how many wrong codes a sign-in's second step takes:
// at the fifth, the browser starts again from its password.
const SecondStepTries = 5

// errThrottled rolls back the transaction of a step that the throttle
// holds back: at the second step, the flow's claim goes back with it, and
// no try is counted anywhere, as no code was judged; at the first, the
// flow or the session it would have made.
var errThrottled = errors.New("the throttle holds the attempt back")

// The messages a sign-in's step is logged with, at warn level, when it is
// refused, as a wrong password or code is and as every refused sign-in
// is answered alike, and when the throttle holds it back. Each names the
// step, the account's public ID or unknownName, whether the browser's
// device cookie was known at the account, and how many failures the
// name's counter holds; one held back, its wait too. None ever holds the
// name typed, a password, a code or a cookie's value.
const (
	signInRefused  = "sign-in refused, and counted as a failed try for its name or its browser"
	signInHeldBack = "sign-in held back, as too many tries failed before it, and told to wait"
)

// unknownName is what the operator's log says in place of an account's
// public ID, for a sign-in of a name no account has.
const unknownName = "unknown name"

// signInStep is a step of a sign-in, as the operator's log names it.
type signInStep string

// The steps of a sign-in.
const (
	stepPassword signInStep = "password"
	stepCode     signInStep = "code"
	// stepProve is the code an enrolling session gives to prove the
	// second factor its account holds, as after a password reset.
	stepProve signInStep = "prove"
	// stepCurrent is the current password a form that changes the factors
	// of an account set up before asks for.
	stepCurrent signInStep = "current-password"
	// stepCurrentCode is the app's code such a form asks for in place of
	// the password, of an account with none.
	stepCurrentCode signInStep = "current-code"
	// stepStepUp is a step-up: a password and a code, to sign in again.
	stepStepUp signInStep = "step-up"
)

// FieldCurrentPassword is the account's current password, as a form that
// changes its factors asks for it.
const FieldCurrentPassword Field = "current-password"

// attempt is one step of a sign-in as the operator's log tells of it,
// gathered as the step runs and written once it ends: the step; the
// public ID of the account its name has, unless known is false, for a
// name no account has; how the throttle's counters stood once the step
// was refused or held back; and ops, the operator's records of its
// transaction, written once that commits.
type attempt struct {
	step     signInStep
	account  account.PublicID
	known    bool
	standing standing
	ops      opLog
}

// tell logs at's step, which came to r, at warn level, when the step was
// refused or held back: a wrong password, a wrong code, the last of a
// second step's tries, and every sign-in answered as a wrong one, alike;
// and a step the throttle held back, with its wait.
func (s *SignIn) tell(ctx context.Context, at *attempt, r Result) {
	acct := unknownName
	if at.known {
		acct = at.account.String()
	}
	switch r := r.(type) {
	case *Throttled:
		s.logger.WarnContext(ctx, signInHeldBack, "step", string(at.step), "account", acct,
			"device_known", at.standing.deviceKnown, "failures", at.standing.failures, "retry_after", r.RetryAfter.String())
	case *WrongCredentials, *WrongCode:
		s.refusedLog(ctx, at, acct)
	case *StartOver:
		if r.TriesRanOut() {
			s.refusedLog(ctx, at, acct)
		}
	case *SignedIn, *NeedSecondFactor, *NeedPasskey, *AlreadyDone, *Continue, *Waiting, *SignInNext, *GoToProvider,
		*ProviderUnreachable, *ProviderFailed, *ProviderInUse, *ChooseUsername, *SignupRefused, *Linked,
		*SetUpInRecovery:
	}
}

// refusedLog logs at's step, for the account acct, as refused.
func (s *SignIn) refusedLog(ctx context.Context, at *attempt, acct string) {
	s.logger.WarnContext(ctx, signInRefused, "step", string(at.step), "account", acct,
		"device_known", at.standing.deviceKnown, "failures", at.standing.failures)
}

// record records o for who, from the browser whose device cookie is
// device, through q, as Throttle.record does, and, for a failure or an
// attempt no longer admitted, notes in at how the counters then stand.
func (s *SignIn) record(ctx context.Context, q *storedb.Queries, at *attempt, who Who, device DeviceCookie,
	o throttle.Outcome,
) (time.Duration, bool, error) {
	wait, admitted, err := s.throttle.record(ctx, q, who, device, o)
	if err != nil {
		return 0, false, err
	}
	if o == throttle.Failed || !admitted {
		if err := s.note(ctx, q, at, who, device); err != nil {
			return 0, false, err
		}
	}
	return wait, admitted, nil
}

// note notes in at how the counters of who, from the browser whose device
// cookie is device, stand, as q reads them.
func (s *SignIn) note(ctx context.Context, q *storedb.Queries, at *attempt, who Who, device DeviceCookie) error {
	st, err := s.throttle.standing(ctx, q, who, device)
	if err != nil {
		return err
	}
	at.standing = st
	return nil
}

// passwordHasher checks passwords against their hashes, and hashes them,
// as Hasher does: Verify says whether a password is the one a stored hash
// was made from, the zero Hash standing for an account with no password,
// or none at all, at the cost of a real one; Hash makes the hash a rehash
// stores.
type passwordHasher interface {
	Verify(ctx context.Context, p auth.Password, h auth.Hash) (auth.Verdict, error)
	Hash(ctx context.Context, p auth.Password) (auth.Hash, error)
}

// SignInDeps is what NewSignIn builds SignIn from, each required: the
// store the sign-in's transactions run in; the use cases whose accounts,
// credentials, flows, sessions and security log it reads and writes;
// Throttle, which slows guessing; Hasher, which checks passwords and
// hashes them again, the Hasher in main; and Logger, the operator's log,
// which takes what a sign-in does not return: each step refused or held
// back, and a password it could not hash again.
type SignInDeps struct {
	Store       *store.Store
	Accounts    *Accounts
	Credentials *Credentials
	Flows       *Flows
	Sessions    *Sessions
	Log         *SecurityLog
	Throttle    *Throttle
	Hasher      passwordHasher
	Logger      *slog.Logger
}

// SignIn signs a browser in with a password and then, where the account
// has an authenticator app, a code: a TOTP code, or a recovery code in its
// place. Every password and code it judges goes through its Throttle
// first, and each wrong one counts there. Its methods are safe for
// concurrent use. The zero SignIn has no database: its methods return an
// error.
type SignIn struct {
	store    *store.Store
	accounts *Accounts
	creds    *Credentials
	flows    *Flows
	sessions *Sessions
	log      *SecurityLog
	throttle *Throttle
	hasher   passwordHasher
	logger   *slog.Logger
}

// NewSignIn returns the SignIn d describes, or an error naming each of d's
// fields that is missing: a store Open did not return, a use case its
// constructor did not make, no Hasher, or no Logger.
func NewSignIn(d SignInDeps) (*SignIn, error) {
	if err := missingDeps("app.NewSignIn", "SignInDeps",
		append(signInParts(d.Store, d.Credentials, d.Flows, d.Sessions, d.Log, d.Throttle),
			depNeed{"Accounts", "Accounts that NewAccounts made", d.Accounts.Made() != nil},
			depNeed{"Hasher", "the password hasher, a Hasher", d.Hasher == nil},
			depNeed{"Logger", "a logger", d.Logger == nil},
		)...,
	); err != nil {
		return nil, err
	}
	return &SignIn{
		store: d.Store, accounts: d.Accounts, creds: d.Credentials, flows: d.Flows, sessions: d.Sessions, log: d.Log,
		throttle: d.Throttle, hasher: d.Hasher, logger: d.Logger,
	}, nil
}

// signInParts is what SignIn, Manage, Enrolment and Passkeys each need of
// the parts they all take: a store that store.Open returned, and a use
// case its constructor made.
func signInParts(s *store.Store, creds *Credentials, flows *Flows, sessions *Sessions, log *SecurityLog,
	throttle *Throttle,
) []depNeed {
	return []depNeed{
		{"Store", "a store that store.Open returned", s.DB() == nil},
		{"Credentials", "Credentials that NewCredentials made", creds.Made() != nil},
		{"Flows", "Flows that NewFlows made", flows.Made() != nil},
		{"Sessions", "Sessions that NewSessions made", sessions.Made() != nil},
		{"Log", "a SecurityLog that NewSecurityLog made", log.Made() != nil},
		{"Throttle", "a Throttle that NewThrottle made", throttle.Made() != nil},
	}
}

// Made returns nil for a SignIn that NewSignIn made, and an error for any
// other, the zero SignIn and a nil one among them, whose methods can do
// nothing: as a caller wiring it up checks.
func (s *SignIn) Made() error {
	if s == nil || s.store == nil {
		return errors.New("app.SignIn was used without app.NewSignIn, " + bug)
	}
	return nil
}

// PasswordAttempt is a sign-in's first step as the form sent it: Username
// and Password are its two fields exactly as they came, which Password
// parses itself, so that a malformed one gets the same answer as a wrong
// one. Agent is the browser and system it came from; Device the browser's
// device cookie, the zero DeviceCookie for none; Flow the token of its
// flow cookie, the zero Token for none; Session the session the request
// came with, which a sign-in ends, the zero Session for none.
type PasswordAttempt struct {
	Username, Password string
	Agent              auth.Agent
	Device             DeviceCookie
	Flow               auth.Token
	Session            Session
}

// CodeAttempt is a sign-in's second step as the browser sent it: Code, the
// form's one field as web parsed it; Flow, the token of the browser's flow
// cookie, which names the step; and, as for a PasswordAttempt, Agent,
// Device and Session.
type CodeAttempt struct {
	Code    SecondCode
	Flow    auth.Token
	Device  DeviceCookie
	Agent   auth.Agent
	Session Session
}

// SecondCode is a code given at a sign-in's second step, as the form's
// one field parses: *TOTPCode or *RecoveryCode. Each is a pointer type,
// so a value of the struct alone is no SecondCode.
//
//sumtype:decl
type SecondCode interface {
	secondCode()
}

// TOTPCode is a TOTP code, from the account's authenticator app.
type TOTPCode struct {
	Code auth.Code
}

// RecoveryCode is one of the account's recovery codes, in place of a TOTP
// code.
type RecoveryCode struct {
	Code auth.RecoveryCode
}

func (*TOTPCode) secondCode()     {}
func (*RecoveryCode) secondCode() {}

// Each variant is a SecondCode as a pointer, and only as one.
var (
	_ SecondCode = (*TOTPCode)(nil)
	_ SecondCode = (*RecoveryCode)(nil)
)

// Password runs a sign-in's first step, a's username and password, and
// returns what it comes to:
//   - *Throttled, with the wait, when the failures before it hold the
//     attempt back, as the Throttle judges it: by the browser's own
//     counter at the account when a.Device names a browser that has
//     signed in to it, and else by the name's own, whether or not an
//     account has it; before the password is checked, and again as the
//     outcome is recorded, whatever the outcome, a right password
//     included;
//   - *WrongCredentials, unless a.Username, with the space around it
//     dropped, names an account whose password is a.Password, exactly as
//     it was typed, which counts a failure on the counter that judged it;
//   - for the right password, what the account asks for next, as
//     account.Account.AfterPassword says of the account as it is then:
//     *NeedSecondFactor, with the cookie of a new second step, which
//     replaces the browser's flow a.Flow; *NeedPasskey; or, for an account
//     with neither a TOTP key nor a passkey, the end of the sign-in, with
//     auth.MethodPassword, a.Session and a.Device, as finish gives it, to
//     a session that may only enrol a second factor, or, for an account
//     that is not active, the answer to a wrong password. An account gone
//     since its password was checked, or whose password has been cleared
//     since, gets the answer to a wrong password too. All of it runs in
//     one write transaction, after the hashing. When the right password's
//     hash was made with other params than today's, as auth.Match's
//     NeedsRehash says, and the step comes to a second step, a passkey to
//     prove or a session, the password is hashed again, after that
//     transaction has committed, and the new hash stored in a short one,
//     in place of the one checked, as OWASP's Password Storage Cheat
//     Sheet upgrades a work factor at the next sign-in. An answer that
//     shows nothing of the password, a wrong password's or a held-back
//     one's, never costs that second hash. A rehash that fails changes
//     nothing of the answer: it is logged as a warning, with the
//     account's public ID, and the next sign-in tries again.
//
// A step answered as a wrong password, whatever the reason, and one held
// back are each logged as a warning, as attempt's tell says, once the
// step has ended; so is the start of the session a sign-in makes, and the
// end of the one it replaces, once its transaction has committed.
//
// Every attempt reads the database once, in one statement that finds the
// account and its hash, for a name that is no username too. Then the
// throttle judges it, before any hashing, by the name's counter, which a
// name with an account and one with none share the table and the reads
// of, so that an attempt held back costs no hash; and an attempt let
// through verifies exactly one password, against the decoy when no
// account's hash is there to check: for an unknown, malformed or
// tombstoned name, and an account with no password. Its outcome is then
// recorded, in a write transaction for every name. So each wrong answer
// is the same after the same work, and so is each held back; and the
// hashing runs before any write transaction begins. A password that
// auth.ParsePassword refuses is checked as the zero Password, which costs
// nothing and matches nothing, whatever the account.
func (s *SignIn) Password(ctx context.Context, a PasswordAttempt) (Result, error) {
	if err := s.Made(); err != nil {
		return nil, err
	}
	acct, hash, found, err := s.lookUp(ctx, a.Username)
	if err != nil {
		return nil, err
	}
	who := UnknownName(a.Username)
	at := &attempt{step: stepPassword}
	if found {
		who = AccountName(acct)
		at.account, at.known = acct.PublicID, true
	}
	r, match, err := s.password(ctx, at, who, acct.ID, hash, a)
	if err != nil {
		return nil, err
	}
	s.tell(ctx, at, r)
	if match.NeedsRehash && passwordTaken(r) {
		if err := s.rehash(ctx, acct.ID, hash, typed(a.Password)); err != nil {
			// The sign-in has committed: its answer stands, and the next
			// one hashes the password again.
			s.logger.WarnContext(ctx, "password not hashed again, so the account keeps its older hash until it next "+
				"signs in", "account", acct.PublicID.String(), "error", err)
		}
	}
	return r, nil
}

// password is Password's step for who, whose account, if any, is user,
// with hash, the account's hash or the zero Hash, as Password describes,
// noting in at what the operator's log tells of it, and writing the
// records of its transaction once that has committed. It returns the
// verdict of the password too: the zero Match for any but a right one.
func (s *SignIn) password(ctx context.Context, at *attempt, who Who, user auth.UserID, hash auth.Hash,
	a PasswordAttempt,
) (Result, auth.Match, error) {
	wait, admitted, err := s.throttle.Check(ctx, who, a.Device)
	if err != nil {
		return nil, auth.Match{}, err
	}
	if !admitted {
		if err := s.note(ctx, s.store.Queries(), at, who, a.Device); err != nil {
			return nil, auth.Match{}, err
		}
		return &Throttled{RetryAfter: wait}, auth.Match{}, nil
	}
	verdict, err := s.hasher.Verify(ctx, typed(a.Password), hash)
	if err != nil {
		return nil, auth.Match{}, err
	}
	match, ok := verdict.(auth.Match)
	wrong := !ok || !at.known
	if wrong {
		match = auth.Match{}
	}
	var r Result
	err = s.store.InTx(ctx, func(q *storedb.Queries) error {
		var err error
		if wrong {
			// A wrong password, recorded in a write transaction, for every
			// name alike.
			r, err = s.refuse(ctx, q, at, who, a.Device)
			return err
		}
		r, err = s.rightPassword(ctx, q, at, who, user, hash, a)
		return err
	})
	if errors.Is(err, errThrottled) {
		return r, auth.Match{}, nil
	}
	if err != nil {
		return nil, auth.Match{}, err
	}
	at.ops.write(ctx)
	return r, match, nil
}

// passwordTaken reports whether r, what a right password came to, says
// that the password was right: a session, a second step or a passkey to
// prove, and not the answer to a wrong password, nor a held-back one.
func passwordTaken(r Result) bool {
	switch r.(type) {
	case *SignedIn, *NeedSecondFactor, *NeedPasskey:
		return true
	case *WrongCredentials, *Throttled, *WrongCode, *StartOver, *AlreadyDone, *Continue, *Waiting, *SignInNext,
		*GoToProvider, *ProviderUnreachable, *ProviderFailed, *ProviderInUse, *ChooseUsername, *SignupRefused, *Linked,
		*SetUpInRecovery:
		return false
	default:
		return false
	}
}

// rehash hashes p, the right password of the account user, again, with
// today's params, and stores the new hash in place of checked, the hash p
// was checked against, in a write transaction of its own, which changes
// nothing when the account no longer holds checked. The hashing runs
// before that transaction begins, as every hashing does.
func (s *SignIn) rehash(ctx context.Context, user auth.UserID, checked auth.Hash, p auth.Password) error {
	rehashed, err := s.hasher.Hash(ctx, p)
	if err != nil {
		return err
	}
	return s.store.InTx(ctx, func(q *storedb.Queries) error {
		return s.creds.rehashPassword(ctx, q, user, checked, rehashed)
	})
}

// rightPassword is Password's step once a's password was right for the
// account user, against checked, the hash it matched, judged as who's,
// inside the transaction q runs in, which reads the account again, so
// that what it asks for next follows the account as it is now: one that
// has gone, has no password now, as a reset leaves it, or holds another
// hash than checked, as a change of its password leaves it, is answered
// as a wrong password, a failure counted, as the password it was checked
// against is no longer the account's. It returns errThrottled, beside
// *Throttled, for an attempt the throttle no longer admits, so that the
// transaction rolls back. A sign-in it ends with a session ends the
// browser's set-up, a.Flow, too, as endSetUp says. at gets what the
// operator's log tells of it.
func (s *SignIn) rightPassword(ctx context.Context, q *storedb.Queries, at *attempt, who Who, user auth.UserID,
	checked auth.Hash, a PasswordAttempt,
) (Result, error) {
	acct, ok, err := accountIn(ctx, q, s.accounts.ways, user)
	switch {
	case err != nil:
		return nil, err
	case !ok, !acct.Methods.Password:
		// Deleted, or reset, since its password was checked: a wrong
		// password.
		return s.refuse(ctx, q, at, who, a.Device)
	}
	if held, err := heldHash(ctx, q, acct, checked); err != nil {
		return nil, err
	} else if !held {
		// Changed since it was checked: the password given is no longer
		// the account's.
		return s.refuse(ctx, q, at, who, a.Device)
	}
	switch next := acct.AfterPassword(); next {
	case account.NextSecondFactor, account.NextPasskey:
		// A right password that another factor follows: judged again,
		// counted nowhere.
		wait, admitted, err := s.record(ctx, q, at, who, a.Device, throttle.Passed)
		switch {
		case err != nil:
			return nil, err
		case !admitted:
			return &Throttled{RetryAfter: wait}, errThrottled
		case next == account.NextPasskey:
			return &NeedPasskey{}, nil
		}
		c, err := s.flows.start(ctx, q, &at.ops, a.Flow, FlowSecondStep, ForUser(acct.ID), a.Agent,
			&SecondStepState{First: FirstPassword})
		if err != nil {
			return nil, err
		}
		return &NeedSecondFactor{Flow: c}, nil
	case account.NextSignIn:
		r, err := s.finish(ctx, q, at, acct, auth.MethodPassword, StepUpNow, a.Agent, a.Session, a.Device)
		if _, in := r.(*SignedIn); in && err == nil {
			err = errors.Join(withdrawnBy(ctx, q, r, a.Flow, acct.ID), s.flows.endSetUp(ctx, q, a.Flow))
		}
		return r, err
	default:
		return nil, fmt.Errorf("account.Account.AfterPassword gave %d, which app.SignIn does not know, %s", next, bug)
	}
}

// refuse answers an attempt for w, from the browser whose device cookie
// is device, exactly as a wrong password is answered, inside the
// transaction q runs in: a failure recorded on the counter that judges
// the attempt, and *WrongCredentials; or, when that counter no longer
// admits the attempt, *Throttled, beside errThrottled, so that the
// transaction rolls back. Either way at notes how the counters then
// stand, for the operator's log.
func (s *SignIn) refuse(ctx context.Context, q *storedb.Queries, at *attempt, w Who, device DeviceCookie) (Result, error) {
	wait, admitted, err := s.record(ctx, q, at, w, device, throttle.Failed)
	switch {
	case err != nil:
		return nil, err
	case !admitted:
		return &Throttled{RetryAfter: wait}, errThrottled
	}
	return &WrongCredentials{}, nil
}

// typed returns raw as a Password, exactly as it was typed, or the zero
// Password when auth.ParsePassword refuses it: Verify checks the zero
// Password at once, and it matches no hash.
func typed(raw string) auth.Password {
	p, err := auth.ParsePassword(raw)
	if err != nil {
		return auth.Password{}
	}
	return p
}

// lookUp returns the account that raw, a username as a form sent it,
// names once the space around it is dropped, and its password's hash, the
// zero Hash for none; or false when it names none: when it is no
// username, as account.ParseUsername reads one, or no account has it.
// Either way it reads the database once, as Accounts.findWithHash does.
func (s *SignIn) lookUp(ctx context.Context, raw string) (account.Account, auth.Hash, bool, error) {
	u, err := account.ParseUsername(strings.TrimSpace(raw))
	if err != nil {
		// The zero Username, which names no account, but is read for all
		// the same.
		u = account.Username{}
	}
	acct, phc, found, err := s.accounts.findWithHash(ctx, u)
	if err != nil || !found {
		return account.Account{}, auth.Hash{}, false, err
	}
	hash, err := storedHash(acct.ID, phc)
	if err != nil {
		return account.Account{}, auth.Hash{}, false, err
	}
	return acct, hash, true, nil
}

// SecondFactor runs a sign-in's second step, c: its code, on the second
// step that c.Flow names. It returns what the step comes to:
//   - *StartOver when flow names no second step: none, one that the
//     browser's next flow replaced, one that has expired, or one whose
//     tries have run out;
//   - *AlreadyDone when another submit of the step has signed in;
//   - *Throttled, with the wait, when the failures before it hold the code
//     back, as the Throttle judges an attempt at the step's account from
//     c.Device's browser: the step stays as it was, its try not counted;
//   - *WrongCode, with the tries left, for a code that is not right, and
//     *StartOver for the SecondStepTries-th, which, after a password,
//     raises NoticeSecondStepFailed, naming when the step began and the
//     browser it began in; either counts a failure on the throttle's counter that
//     judged it too. A recovery code is never
//     right after a first factor it does not stand in for, as
//     FirstFactor.TakesRecoveryCode says, and no code is right for an
//     account that is not active, whose codes are never checked;
//   - for the right code, the end of the sign-in, as finish gives it:
//     with auth.MethodPasswordTOTP, or auth.MethodProviderTOTP after the
//     OIDC provider, for a TOTP code, and auth.MethodPasswordRecovery for
//     a recovery code.
//
// It runs in one write transaction, which holds, in this order: the
// claim of the flow, which another submit of it waits for and then
// loses; the throttle's judgement; the check of the code, which takes it
// when it is right; and the outcome, which is the session, its events,
// the browser's device cookie and the flow kept spent, or the failure
// counted, on the flow and on the throttle's counter, and the claim given
// back. So a code is taken only together with the outcome it pays for.
// For an account whose state admits it to no session, the code is never
// checked: every code is answered as a wrong one, and none is taken or
// recorded, so that its codes still work once the account is turned on
// again, and the answer shows nothing of its state; it is counted, and
// logged, as an active account's wrong code is. A nil code, or a code of
// no variant, is a bug, and an error.
//
// A wrong code, the last of the tries included, and a code held back are
// each logged as a warning, as attempt's tell says, once the step has
// ended; so is the start of the session a sign-in makes, and the end of
// the one it replaces, once its transaction has committed.
func (s *SignIn) SecondFactor(ctx context.Context, c CodeAttempt) (Result, error) {
	if err := s.Made(); err != nil {
		return nil, err
	}
	if !given(c.Code) {
		return nil, fmt.Errorf("app.SignIn.SecondFactor was given no code, %s", bug)
	}
	var r Result
	at := &attempt{step: stepCode}
	err := s.store.InTx(ctx, func(q *storedb.Queries) error {
		var err error
		r, err = s.secondFactor(ctx, q, at, c)
		return err
	})
	switch {
	case errors.Is(err, errThrottled):
	case err != nil:
		return nil, err
	default:
		at.ops.write(ctx)
	}
	s.tell(ctx, at, r)
	return r, nil
}

// given reports whether code is a code: one of SecondCode's variants, and
// not a nil one.
func given(code SecondCode) bool {
	switch c := code.(type) {
	case *TOTPCode:
		return c != nil
	case *RecoveryCode:
		return c != nil
	}
	return false
}

// secondFactor is SecondFactor's step, inside the transaction q runs in,
// noting in at what the operator's log tells of it. It returns
// errThrottled, beside the result, for a code the throttle holds back, so
// that the transaction rolls back.
func (s *SignIn) secondFactor(ctx context.Context, q *storedb.Queries, at *attempt, c CodeAttempt) (Result, error) {
	return s.secondStepOutcome(ctx, q, at, secondStepRun{
		judged: byThrottle, flow: c.Flow, device: c.Device, agent: c.Agent, session: c.Session,
		check: func(ctx context.Context, q *storedb.Queries, acct account.Account, st *SecondStepState) (auth.Method,
			bool, error,
		) {
			return s.checkIfAdmitted(ctx, q, acct, st.First, c.Code)
		},
		// A wrong code leaves the step as it was.
		failed: func(ctx context.Context, q *storedb.Queries, claim Claimed, _ *SecondStepState) (int, error) {
			return s.flows.Fail(ctx, q, claim, SecondStepTries)
		},
		recovered: codeRecovered,
	})
}

// judgedBy is what judges a second step's factor beside its own tries.
type judgedBy uint8

const (
	// byThrottle is a factor the throttle judges too, by the name's and
	// the device's counters, as a code is, a secret that can be guessed.
	byThrottle judgedBy = iota + 1
	// byTriesAlone is a factor judged by the step's tries alone, as a
	// passkey is, whose signature no guess makes.
	byTriesAlone
)

// secondStepRun is a second step given one second factor, judged as
// judged says: the browser's
// flow, its device cookie, agent and session; check, which judges the
// factor inside the step's transaction, for the account and the step's
// state, and gives the method a right one signs in with; failed, which
// counts a wrong one against the step's tries and returns how many are
// left; and signedIn, when it is not nil, what a right one records beside
// the sign-in, in the same transaction.
type secondStepRun struct {
	judged   judgedBy
	flow     auth.Token
	device   DeviceCookie
	agent    auth.Agent
	session  Session
	check    func(context.Context, *storedb.Queries, account.Account, *SecondStepState) (auth.Method, bool, error)
	failed   func(context.Context, *storedb.Queries, Claimed, *SecondStepState) (int, error)
	signedIn func(context.Context, *storedb.Queries, account.Account) error
	// recovered returns when a recovery set up the factor a right check
	// proved, the method it signs in with, the zero time for none.
	recovered func(context.Context, *storedb.Queries, account.Account, auth.Method) (time.Time, error)
}

// secondStepOutcome is a second step's answer, inside the transaction q
// runs in, for r: it claims the step's flow, judges the factor through the
// throttle, as the name's and the device's counters say, then by r.check;
// a wrong one, as every one of an account that is not active, is counted
// as a failure and against the step's tries, and once they run out after
// a right password the account is told when, and from which browser, the
// password was given; a right one ends the sign-in, as finish does,
// withdraws the notices the flow withdraws, and spends the flow. It
// returns errThrottled, beside the result, for a factor the throttle
// holds back, so that the transaction rolls back, and notes in at what
// the operator's log tells of it.
func (s *SignIn) secondStepOutcome(ctx context.Context, q *storedb.Queries, at *attempt, r secondStepRun) (Result,
	error,
) {
	claim, won, err := s.flows.Claim(ctx, q, r.flow, FlowSecondStep)
	if err != nil {
		return nil, err
	}
	if !won {
		return s.lost(ctx, q, r.flow)
	}
	sf, ok, err := s.flows.read(ctx, q, r.flow.Digest(), FlowSecondStep)
	switch {
	case err != nil:
		return nil, err
	case !ok:
		// It expired between the claim and the read.
		return &StartOver{}, nil
	}
	user, mine := sf.flow.User()
	st, isStep := sf.flow.State.(*SecondStepState)
	if !mine || !isStep || st == nil {
		return nil, fmt.Errorf("a second step's flow names no account, or holds no second step's state, %s", bug)
	}
	acct, ok, err := accountIn(ctx, q, s.accounts.ways, user)
	switch {
	case err != nil:
		return nil, err
	case !ok:
		// The account and, with it, its flow went between the claim and
		// the read.
		return &StartOver{}, nil
	}
	at.account, at.known = acct.PublicID, true
	who := AccountName(acct)
	if res, admitted, err := s.secondStepAdmit(ctx, q, at, r, who); !admitted {
		return res, err
	}
	m, right, err := r.check(ctx, q, acct, st)
	if err != nil {
		return nil, err
	}
	c := secondStepClaimed{claim: claim, sf: sf, st: st, acct: acct, who: who}
	if !right {
		return s.secondStepWrong(ctx, q, at, r, c)
	}
	return s.secondStepRight(ctx, q, at, r, c, m)
}

// secondStepClaimed is a second step's flow as secondStepOutcome has
// claimed and read it: the claim, the stored flow, its state, its
// account, and the account's name as the throttle counts it.
type secondStepClaimed struct {
	claim Claimed
	sf    storedFlow
	st    *SecondStepState
	acct  account.Account
	who   Who
}

// secondStepAdmit judges, through q, a second step that r says the
// throttle judges, at who and r's device: true when the throttle admits
// it, or r's step is judged by its tries alone; false, *Throttled and
// errThrottled when it holds the step back, noted in at.
func (s *SignIn) secondStepAdmit(ctx context.Context, q *storedb.Queries, at *attempt, r secondStepRun, who Who) (
	Result, bool, error,
) {
	if r.judged != byThrottle {
		return nil, true, nil
	}
	wait, admitted, err := s.throttle.check(ctx, q, who, r.device)
	if err != nil {
		return nil, false, err
	}
	if !admitted {
		if err := s.note(ctx, q, at, who, r.device); err != nil {
			return nil, false, err
		}
		return &Throttled{RetryAfter: wait}, false, errThrottled
	}
	return nil, true, nil
}

// secondStepWrong is secondStepOutcome's answer to a wrong factor, and to
// every one of an account that is not active, alike, through q: it counts
// a failure, by the throttle when r says so, and against c's tries; once
// they run out after a right password, the account is told when, and
// from which browser, the password was given.
func (s *SignIn) secondStepWrong(ctx context.Context, q *storedb.Queries, at *attempt, r secondStepRun,
	c secondStepClaimed,
) (Result, error) {
	// The check before ran in this transaction, so the record admits the
	// factor still, and counts it; were it to refuse it, the step is held
	// back, as for the check.
	if r.judged == byThrottle {
		held, admitted, err := s.record(ctx, q, at, c.who, r.device, throttle.Failed)
		switch {
		case err != nil:
			return nil, err
		case !admitted:
			return &Throttled{RetryAfter: held}, errThrottled
		}
	}
	left, err := r.failed(ctx, q, c.claim, c.st)
	if err != nil {
		return nil, err
	}
	if left > 0 {
		return &WrongCode{Left: left}, nil
	}
	// The tries ran out: after a right password, the account is told
	// when, and from which browser, the password was given.
	if c.st.First == FirstPassword {
		if err := s.log.in(q, &at.ops).notice(ctx, c.acct.ID, NoticeSecondStepFailed, c.sf.started, c.sf.agent); err != nil {
			return nil, err
		}
	}
	return &StartOver{triesRanOut: true}, nil
}

// secondStepRight is secondStepOutcome's answer to a right factor, which
// proves m, through q: it ends the sign-in, as finish, or signedIn for a
// step judged by its tries alone, does, withdraws the notices the flow
// withdraws, runs r.signedIn, if any, and spends c's flow.
func (s *SignIn) secondStepRight(ctx context.Context, q *storedb.Queries, at *attempt, r secondStepRun,
	c secondStepClaimed, m auth.Method,
) (Result, error) {
	acct := c.acct
	recovered, err := r.recovered(ctx, q, acct, m)
	if err != nil {
		return nil, err
	}
	su := stepUpFor(recovered, s.log.clock())
	var res Result
	switch r.judged {
	case byThrottle:
		res, err = s.finish(ctx, q, at, acct, m, su, r.agent, r.session, r.device)
	case byTriesAlone:
		// Only an active account's factor is right, so the sign-in is due.
		res, err = s.signedIn(ctx, q, at, acct, m, su, r.agent, r.session, r.device)
	default:
		err = fmt.Errorf("a second step is judged by %d, which app.SignIn does not know, %s", r.judged, bug)
	}
	if err != nil {
		return res, err
	}
	if err := withdrawnBy(ctx, q, res, r.flow, acct.ID); err != nil {
		return nil, err
	}
	if r.signedIn != nil {
		if err := r.signedIn(ctx, q, acct); err != nil {
			return nil, err
		}
	}
	return res, s.flows.Spend(ctx, q, c.claim)
}

// prove proves the second factor of sess, a session that may only enrol,
// with code, from the browser whose device cookie is device, as
// Enrolment.ProveTOTP describes, in one write transaction that holds, in
// this order, as the second step's does: the throttle's judgement at
// sess's account; the check of the code, after the first factor sess
// proved, which takes it when it is right; and the outcome. A wrong code
// counts a failure and is answered, once the transaction has committed,
// as *InvalidError of FieldCode with Wrong; a code sent again once another
// submit has given sess a new ID, as the first of a form sent twice does,
// is *AlreadyDone, checked first, and counts nothing; the right one gives
// sess a new
// ID, in place, signed in with the method the code proves, stepped up
// now, or, after a recovery code, with no step-up, records
// recovery-code-used for a recovery code, then signed-in, and ends the
// browser's set-up, flow, as endSetUp says. The operator's log tells of a
// code refused or held back, as for a second step.
func (s *SignIn) prove(ctx context.Context, sess Session, code SecondCode, device DeviceCookie, flow auth.Token) (Result,
	error,
) {
	if err := s.Made(); err != nil {
		return nil, err
	}
	if !given(code) {
		return nil, fmt.Errorf("app.SignIn.prove was given no code, %s", bug)
	}
	at := &attempt{step: stepProve}
	var r Result
	wrong := false
	err := s.store.InTx(ctx, func(q *storedb.Queries) error {
		if held, err := heldBy(ctx, q, sess); err != nil {
			return err
		} else if !held {
			// The same form sent twice: the first proved the code.
			r = &AlreadyDone{}
			return nil
		}
		var err error
		r, wrong, err = s.proveIn(ctx, q, at, sess, code, device, flow)
		return err
	})
	switch {
	case errors.Is(err, errThrottled):
	case err != nil:
		return nil, err
	default:
		at.ops.write(ctx)
	}
	if wrong {
		s.refusedLog(ctx, at, at.account.String())
		return nil, &InvalidError{Field: FieldCode, Reason: Wrong}
	}
	s.tell(ctx, at, r)
	return r, nil
}

// proveIn is prove's transaction, through q, once heldBy has found sess
// still held: it judges the code by the throttle at sess's account, checks
// it, counts the outcome, and ends prove for the right code. It returns
// true for a wrong code, and *Throttled with errThrottled for one held
// back.
func (s *SignIn) proveIn(ctx context.Context, q *storedb.Queries, at *attempt, sess Session, code SecondCode,
	device DeviceCookie, flow auth.Token,
) (Result, bool, error) {
	user, _ := sess.User()
	acct, ok, err := accountIn(ctx, q, s.accounts.ways, user)
	switch {
	case err != nil:
		return nil, false, err
	case !ok:
		return nil, false, &UnauthenticatedError{}
	}
	who := AccountName(acct)
	at.account, at.known = acct.PublicID, true
	wait, admitted, err := s.throttle.check(ctx, q, who, device)
	if err != nil {
		return nil, false, err
	}
	if !admitted {
		if err := s.note(ctx, q, at, who, device); err != nil {
			return nil, false, err
		}
		return &Throttled{RetryAfter: wait}, false, errThrottled
	}
	first := FirstPassword
	if sess.Method() == auth.MethodProvider || !acct.Methods.Password {
		first = FirstProvider
	}
	m, right, err := s.checkIfAdmitted(ctx, q, acct, first, code)
	if err != nil {
		return nil, false, err
	}
	o := throttle.Succeeded
	if !right {
		o = throttle.Failed
	}
	held, admitted, err := s.record(ctx, q, at, who, device, o)
	switch {
	case err != nil:
		return nil, false, err
	case !admitted:
		return &Throttled{RetryAfter: held}, false, errThrottled
	case !right:
		return nil, true, nil
	}
	r, err := s.proven(ctx, q, at, sess, acct, m, device)
	if err != nil {
		return nil, false, err
	}
	return r, false, s.flows.endSetUp(ctx, q, flow)
}

// proven ends prove for the right code, which proves m, inside the
// transaction q runs in, as prove describes.
func (s *SignIn) proven(ctx context.Context, q *storedb.Queries, at *attempt, sess Session, acct account.Account,
	m auth.Method, device DeviceCookie,
) (Result, error) {
	fresh, _, err := s.throttle.succeed(ctx, q, acct.ID, device)
	if err != nil {
		return nil, err
	}
	log := s.log.in(q, &at.ops)
	su := stepUpOf(sess, s.log.clock())
	recovered, err := codeRecovered(ctx, q, acct, m)
	if err != nil {
		return nil, err
	}
	if stepUpFor(recovered, s.log.clock()) == StepUpNone {
		su = StepUpNone
	}
	if m == auth.MethodPasswordRecovery {
		su = StepUpNone
		if err := log.record(ctx, acct.ID, Event{Kind: EventRecoveryCodeUsed, Actor: ActorAccount, Agent: sess.Agent()}); err != nil {
			return nil, err
		}
		if err := endTokens(ctx, log, acct.ID, ActorAccount, sess.Agent()); err != nil {
			return nil, err
		}
	}
	if err := log.record(ctx, acct.ID, Event{Kind: EventSignedIn, Method: m, Actor: ActorAccount, Agent: sess.Agent()}); err != nil {
		return nil, err
	}
	if _, err := markFirstSignIn(ctx, q, acct.ID, s.log.clock()); err != nil {
		return nil, err
	}
	c, err := s.sessions.rotate(ctx, q, &at.ops, sess, m, su)
	if errors.Is(err, ErrSessionGone) {
		return nil, &UnauthenticatedError{}
	}
	if err != nil {
		return nil, err
	}
	return &SignedIn{Session: c, Device: fresh, Scope: acct.Scope(m)}, nil
}

// codeRecovered returns when a recovery set up the factor a second step's
// code proved for acct, through q, the zero time for none: the app's, for
// a sign-in with a TOTP code, and none for a recovery code.
func codeRecovered(ctx context.Context, q *storedb.Queries, acct account.Account, m auth.Method) (time.Time, error) {
	if m != auth.MethodPasswordTOTP && m != auth.MethodProviderTOTP {
		return time.Time{}, nil
	}
	return totpRecoveredAt(ctx, q, acct.ID)
}

// stepUpOf returns what becomes of the step-up of sess, a session that may
// only enrol, once it has proved its second factor: StepUpNow when its
// first factor is fresh too, as when the session set the account's
// password itself, as setOwnPassword says, or signed in within
// auth.StepUpWindow of now; else StepUpKept, so that a session that signed
// in long ago is no fresher for a factor it has just proved.
func stepUpOf(sess Session, now time.Time) StepUpMark {
	if setOwnPassword(sess) || auth.StepUpFresh(sess.created, now) {
		return StepUpNow
	}
	return StepUpKept
}

// setOwnPassword reports whether sess set its account's password itself,
// in its own enrolment: a session of the enrolment's method, which signs
// in with no password, so that a password its account holds is one it
// set. It has just proved that password, as a sign-in would.
func setOwnPassword(sess Session) bool {
	return sess.Method() == auth.MethodEnrolment
}

// passwordOf checks raw, a password typed for acct, as a sign-in's first
// step checks one, and returns the hash it matched: the throttle judges
// it first, by the browser's own counter at the account when device names
// one there, and else by the name's; then one Verify against the
// account's hash, outside any transaction, so that argon2id never runs
// under the write lock. A password the throttle holds back is *Throttled,
// with its wait, and costs no hash; a wrong one counts a failure on the
// counter that judged it, in a write transaction of its own, and is
// *WrongCredentials, or *Throttled when that counter no longer admits it.
// Either is told to the operator's log as at's step, and the hash is then
// the zero Hash. A wrong one sent once another submit has given sess, the
// session the password is typed in, a new ID, as the first of a form sent
// twice does, counts nothing, and is *AlreadyDone. An account gone
// meanwhile is *UnauthenticatedError.
func (s *SignIn) passwordOf(ctx context.Context, at *attempt, sess Session, raw string, device DeviceCookie) (auth.Hash,
	Result, error,
) {
	if err := s.Made(); err != nil {
		return auth.Hash{}, nil, err
	}
	acct := sess.Account()
	who := AccountName(acct)
	wait, admitted, err := s.throttle.Check(ctx, who, device)
	if err != nil {
		return auth.Hash{}, nil, err
	}
	if !admitted {
		if err := s.note(ctx, s.store.Queries(), at, who, device); err != nil {
			return auth.Hash{}, nil, err
		}
		r := &Throttled{RetryAfter: wait}
		s.tell(ctx, at, r)
		return auth.Hash{}, r, nil
	}
	_, hash, found, err := s.lookUp(ctx, acct.Username.String())
	switch {
	case err != nil:
		return auth.Hash{}, nil, err
	case !found:
		return auth.Hash{}, nil, &UnauthenticatedError{}
	}
	verdict, err := s.hasher.Verify(ctx, typed(raw), hash)
	if err != nil {
		return auth.Hash{}, nil, err
	}
	if _, right := verdict.(auth.Match); right && hash.PHC() != "" {
		return hash, nil, nil
	}
	var r Result
	err = s.store.InTx(ctx, func(q *storedb.Queries) error {
		if held, err := heldBy(ctx, q, sess); err != nil {
			return err
		} else if !held {
			// The same form sent twice: the first changed the password, or
			// signed sess in again, and this one is no guess.
			r = &AlreadyDone{}
			return nil
		}
		var err error
		r, err = s.refuse(ctx, q, at, who, device)
		return err
	})
	if err != nil && !errors.Is(err, errThrottled) {
		return auth.Hash{}, nil, err
	}
	s.tell(ctx, at, r)
	return auth.Hash{}, r, nil
}

// checkCurrent checks raw, the current password typed on a form that
// changes the factors of acct, as passwordOf checks a password, and
// returns the hash it matched, which the caller's transaction then holds
// the account to with passCurrent. A password the throttle holds back is
// a *RateLimitedError, with its wait; a wrong one, its failure counted, is
// *InvalidError of FieldCurrentPassword with Wrong; an account gone meanwhile,
// and a wrong one sent once another submit has given sess, the session it
// is typed in, a new ID, are *UnauthenticatedError, the latter counted nowhere. Each refused or held back is logged as a sign-in's
// step is.
func (s *SignIn) checkCurrent(ctx context.Context, sess Session, raw string, device DeviceCookie) (auth.Hash,
	error,
) {
	acct := sess.Account()
	at := &attempt{step: stepCurrent, account: acct.PublicID, known: true}
	hash, r, err := s.passwordOf(ctx, at, sess, raw, device)
	if err != nil {
		return auth.Hash{}, err
	}
	switch r := r.(type) {
	case nil:
		return hash, nil
	case *Throttled:
		return auth.Hash{}, &RateLimitedError{RetryAfter: r.RetryAfter}
	case *WrongCredentials:
		return auth.Hash{}, &InvalidError{Field: FieldCurrentPassword, Reason: Wrong}
	case *AlreadyDone:
		// The ID sess was loaded by names no session now.
		return auth.Hash{}, &UnauthenticatedError{}
	case *SignedIn, *NeedSecondFactor, *NeedPasskey, *WrongCode, *StartOver, *Continue, *Waiting,
		*SignInNext, *GoToProvider, *ProviderUnreachable, *ProviderFailed, *ProviderInUse,
		*ChooseUsername, *SignupRefused, *Linked,
		*SetUpInRecovery:
		return auth.Hash{}, fmt.Errorf("app.SignIn.passwordOf gave %T, which it never gives, %s", r, bug)
	default:
		return auth.Hash{}, fmt.Errorf("app.SignIn.passwordOf gave %T, which app does not know, %s", r, bug)
	}
}

// errPasswordChanged is a current password that was right when it was
// checked, of an account whose password has been changed since, inside
// the transaction that would have made the change it guards.
var errPasswordChanged = errors.New("the password was changed after it was checked")

// heldHash reports whether acct, as the transaction q runs in reads it,
// still holds checked, the hash a password was checked against, compared
// in constant time: false once its password was changed or cleared, or
// the account has gone. It reads the hash alone, so the sign-in methods
// the row counts, at no issuer, are not read.
func heldHash(ctx context.Context, q *storedb.Queries, acct account.Account, checked auth.Hash) (bool, error) {
	row, err := q.AccountForSignIn(ctx, storedb.AccountForSignInParams{Username: acct.Username.String()})
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("the account's password cannot be read from the database: %w", err)
	}
	held := checked.PHC()
	return held != "" && row.ID == int64(acct.ID) && row.PasswordHash.Valid &&
		subtle.ConstantTimeCompare([]byte(row.PasswordHash.String), []byte(held)) == 1, nil
}

// passCurrent ends checkCurrent's check inside the transaction q runs in,
// the one that makes the change it guards: the account acct must still
// hold checked, the hash the password matched, and the throttle records
// the right password as passed, judging it again, as a sign-in's right
// password is. A password changed meanwhile is *InvalidError of
// FieldCurrentPassword with Wrong, wrapping errPasswordChanged, whose
// failure countChanged counts once the transaction has rolled back; one
// the throttle no longer admits a *RateLimitedError. Either way the caller's
// transaction rolls back.
func (s *SignIn) passCurrent(ctx context.Context, q *storedb.Queries, acct account.Account, checked auth.Hash,
	device DeviceCookie,
) error {
	held, err := heldHash(ctx, q, acct, checked)
	if err != nil {
		return err
	}
	if !held {
		return fmt.Errorf("%w: %w", &InvalidError{Field: FieldCurrentPassword, Reason: Wrong}, errPasswordChanged)
	}
	wait, admitted, err := s.throttle.record(ctx, q, AccountName(acct), device, throttle.Passed)
	if err != nil {
		return err
	}
	if !admitted {
		return &RateLimitedError{RetryAfter: wait}
	}
	return nil
}

// countChanged returns err, the error of a transaction that passCurrent
// guarded, once it has counted the failure of a password changed since it
// was checked, which rolled that transaction back: in a write transaction
// of its own, on the counter that judged it, telling the operator's log,
// as a wrong password is. The answer is then *InvalidError of
// FieldCurrentPassword with Wrong, or *RateLimitedError when that counter no
// longer admits it. Any other err, nil among them, it returns as it is.
func (s *SignIn) countChanged(ctx context.Context, acct account.Account, device DeviceCookie, err error) error {
	if !errors.Is(err, errPasswordChanged) {
		return err
	}
	at := &attempt{step: stepCurrent, account: acct.PublicID, known: true}
	var r Result
	if err := s.store.InTx(ctx, func(q *storedb.Queries) error {
		var err error
		r, err = s.refuse(ctx, q, at, AccountName(acct), device)
		return err
	}); err != nil && !errors.Is(err, errThrottled) {
		return err
	}
	s.tell(ctx, at, r)
	if held, ok := r.(*Throttled); ok {
		return &RateLimitedError{RetryAfter: held.RetryAfter}
	}
	return &InvalidError{Field: FieldCurrentPassword, Reason: Wrong}
}

// proof is what a check of the current credential found before the
// change it guards, which holdCurrent ends inside the change's
// transaction: *passwordProof, *codeProof or *passkeyProof; or, for a
// change that asks for the second factor alone (checkSecondFactor),
// *factorCodeProof, a passkeyProof, or *stepUpProof. Each is a pointer
// type, so a value of the struct alone is no proof.
//
//sumtype:decl
type proof interface {
	proof()
}

// passwordProof is a current password that was right: hash is the hash
// it matched.
type passwordProof struct {
	hash auth.Hash
}

// codeProof is a code of the account's app, as it parsed, the zero Code
// for one of no form, which matches nothing: only the change's
// transaction checks it, as it takes it.
type codeProof struct {
	code auth.Code
}

// passkeyProof is an assertion of one of the account's passkeys, for an
// account with neither a password nor an app, which only the change's
// transaction checks, with check, as it takes the ceremony's flow: check
// reports whether it proves the account, as that transaction reads it,
// and holds what the operator's log tells of a refusal in ops. A passkey
// is never guessed, so no counter of the throttle's judges it.
type passkeyProof struct {
	check func(ctx context.Context, q *storedb.Queries, ops *opLog, acct account.Account) (bool, error)
}

// factorCodeProof is a code typed as the account's second factor alone:
// a code of its app or one of its recovery codes, as it parsed, a zero
// TOTPCode for one of neither form, which matches nothing. Only the
// change's transaction checks it, as it takes it, under the throttle, as
// a codeProof is.
type factorCodeProof struct {
	code SecondCode
}

// stepUpProof is no credential at all: the proof of an account whose
// sign-in proves its second factor elsewhere, at its OIDC provider, for
// which the session's recent step-up stands, as sensitive asks for it.
type stepUpProof struct{}

func (*passwordProof) proof()   {}
func (*codeProof) proof()       {}
func (*passkeyProof) proof()    {}
func (*factorCodeProof) proof() {}
func (*stepUpProof) proof()     {}

// Each variant is a proof as a pointer, and only as one.
var (
	_ proof = (*passwordProof)(nil)
	_ proof = (*codeProof)(nil)
	_ proof = (*passkeyProof)(nil)
	_ proof = (*factorCodeProof)(nil)
	_ proof = (*stepUpProof)(nil)
)

// wrongField returns the field whose answer is Wrong when pr, a proof
// holdCurrent did not hold, was not right: the app's code's, or the
// passkey's. A password changed since it was checked is answered by
// countChanged, as the password's.
func wrongField(pr proof) Field {
	switch pr.(type) {
	case *passkeyProof:
		return FieldPasskey
	case *passwordProof:
		return FieldCurrentPassword
	case *codeProof, *factorCodeProof, *stepUpProof:
		return FieldCurrentCode
	}
	return FieldCurrentCode
}

// proveCurrent checks current, the current credential a form gave for
// acct, as it was typed, before the change it guards, as what Asks says
// acct asks for. A password is checked as checkCurrent checks it,
// outside any transaction; a code is judged by the throttle alone here,
// and checked inside the change's transaction, which takes it, by
// holdCurrent: a code of no form is the zero Code, which matches
// nothing, and is answered and counted as a wrong one. A code the
// throttle holds back is a *RateLimitedError, logged as held back. A passkey
// is no typed credential: for an account that asks for one, it is
// *ForbiddenError here, and Passkeys checks it as a passkeyProof, through
// proofOf, for each form that takes one.
func (s *SignIn) proveCurrent(ctx context.Context, sess Session, current string, device DeviceCookie) (proof,
	error,
) {
	if err := s.Made(); err != nil {
		return nil, err
	}
	acct := sess.Account()
	switch ask := Asks(acct); ask {
	case AskPassword:
		h, err := s.checkCurrent(ctx, sess, current, device)
		if err != nil {
			return nil, err
		}
		return &passwordProof{hash: h}, nil
	case AskCode:
		at := &attempt{step: stepCurrentCode, account: acct.PublicID, known: true}
		who := AccountName(acct)
		wait, admitted, err := s.throttle.Check(ctx, who, device)
		if err != nil {
			return nil, err
		}
		if !admitted {
			if err := s.note(ctx, s.store.Queries(), at, who, device); err != nil {
				return nil, err
			}
			s.tell(ctx, at, &Throttled{RetryAfter: wait})
			return nil, &RateLimitedError{RetryAfter: wait}
		}
		code, err := auth.ParseCode(current)
		if err != nil {
			code = auth.Code{}
		}
		return &codeProof{code: code}, nil
	case AskPasskey:
		return nil, &ForbiddenError{}
	default:
		return nil, fmt.Errorf("app.Asks gave %d, which app.SignIn does not know, %s", ask, bug)
	}
}

// holdCurrent ends proveCurrent's check of pr inside the transaction q
// runs in, the one that makes the change it guards, with acct as that
// transaction reads it, and reports whether the change may go on; never
// true beside an error. A password is held to the hash it matched, by
// passCurrent. A code is judged by the throttle again, then checked
// against the account's app, which takes it when it is right, and its
// outcome recorded: a right one passed, a wrong one a failure, whose
// refusal ops holds for the operator's log, written once the transaction
// commits; then it returns false, and the caller commits that failure
// alone. A code the throttle no longer admits is a *RateLimitedError, which
// rolls the transaction back. A nil pr, or one of no variant, is a bug,
// and an error.
func (s *SignIn) holdCurrent(ctx context.Context, q *storedb.Queries, ops *opLog, acct account.Account, pr proof,
	device DeviceCookie,
) (bool, error) {
	switch pr := pr.(type) {
	case *passwordProof:
		if pr == nil {
			break
		}
		if err := s.passCurrent(ctx, q, acct, pr.hash, device); err != nil {
			return false, err
		}
		return true, nil
	case *codeProof:
		if pr == nil {
			break
		}
		return s.holdCurrentCode(ctx, q, ops, acct, pr.code, device)
	case *passkeyProof:
		if pr == nil || pr.check == nil {
			break
		}
		return pr.check(ctx, q, ops, acct)
	case *factorCodeProof:
		if pr == nil || pr.code == nil {
			break
		}
		return s.holdFactorCode(ctx, q, ops, acct, pr.code, device)
	case *stepUpProof:
		if pr == nil {
			break
		}
		return true, nil
	}
	return false, fmt.Errorf("a current credential's proof of the type %T is none that app.SignIn knows, %s", pr, bug)
}

// holdCurrentCode is holdCurrent for code, the current credential's code,
// through q: the throttle judges it again at acct and device, the
// account's app checks it, taking it when it is right, and its outcome is
// recorded: a right one passed, a wrong one a failure, whose refusal ops
// holds for the operator's log. A code the throttle no longer admits is a
// *RateLimitedError.
func (s *SignIn) holdCurrentCode(ctx context.Context, q *storedb.Queries, ops *opLog, acct account.Account,
	code auth.Code, device DeviceCookie,
) (bool, error) {
	at := &attempt{step: stepCurrentCode, account: acct.PublicID, known: true}
	who := AccountName(acct)
	wait, admitted, err := s.throttle.check(ctx, q, who, device)
	if err != nil {
		return false, err
	}
	if !admitted {
		return false, &RateLimitedError{RetryAfter: wait}
	}
	right, err := s.creds.CheckTOTP(ctx, q, acct.ID, code)
	if err != nil {
		return false, err
	}
	o := throttle.Passed
	if !right {
		o = throttle.Failed
	}
	wait, admitted, err = s.record(ctx, q, at, who, device, o)
	switch {
	case err != nil:
		return false, err
	case !admitted:
		return false, &RateLimitedError{RetryAfter: wait}
	case !right:
		ops.add(func(ctx context.Context) { s.refusedLog(ctx, at, acct.PublicID.String()) })
	}
	return right, nil
}

// stepUp steps sess up, as StepUp.Password describes, through the
// checks of a sign-in: passwordOf for the password, which the throttle
// judges first; then, in one write transaction, the throttle's judgement
// again, the account held to the hash the password matched, the code
// checked after a password, as a second step checks a TOTP code, taking
// it when it is right, and the outcome recorded: for a code that is not
// right, a failure, as refuse records one; for the right one, a success,
// the browser's new device cookie and sess's new ID. Each refused or held
// back is told to the operator's log as the step-up's step.
func (s *SignIn) stepUp(ctx context.Context, sess Session, password, code string, device DeviceCookie) (Result, error) {
	if err := s.Made(); err != nil {
		return nil, err
	}
	acct := sess.Account()
	at := &attempt{step: stepStepUp, account: acct.PublicID, known: true}
	checked, r, err := s.passwordOf(ctx, at, sess, password, device)
	if err != nil || r != nil {
		return r, err
	}
	c, err := auth.ParseCode(code)
	if err != nil {
		// Of no form, as a recovery code is: the zero Code, which matches
		// nothing, answered and counted as a wrong code.
		c = auth.Code{}
	}
	err = s.store.InTx(ctx, func(q *storedb.Queries) error {
		if held, err := heldBy(ctx, q, sess); err != nil {
			return err
		} else if !held {
			// The same form sent twice: the first stepped sess up.
			r = &AlreadyDone{}
			return nil
		}
		var err error
		r, err = s.stepUpIn(ctx, q, at, sess, checked, c, device)
		return err
	})
	switch {
	case errors.Is(err, errThrottled):
	case err != nil:
		return nil, err
	default:
		at.ops.write(ctx)
	}
	s.tell(ctx, at, r)
	return r, nil
}

// stepUpIn is stepUp's transaction, through q, once heldBy has found
// sess still held: the throttle judges the step-up again, the account is
// held to checked, the hash its password matched, and c, the code, is
// checked after the password, as a second step checks a TOTP code. A
// wrong password or code is refused, as refuse records it; a right code
// of an app set up in a recovery too recently is *SetUpInRecovery; and
// the right one steps sess up, as stepUpSignIn does. One held back is
// *Throttled, with errThrottled.
func (s *SignIn) stepUpIn(ctx context.Context, q *storedb.Queries, at *attempt, sess Session, checked auth.Hash,
	c auth.Code, device DeviceCookie,
) (Result, error) {
	now, ok, err := accountIn(ctx, q, s.accounts.ways, sess.Account().ID)
	switch {
	case err != nil:
		return nil, err
	case !ok:
		return nil, &UnauthenticatedError{}
	}
	who := AccountName(now)
	wait, admitted, err := s.throttle.check(ctx, q, who, device)
	if err != nil {
		return nil, err
	}
	if !admitted {
		if err := s.note(ctx, q, at, who, device); err != nil {
			return nil, err
		}
		return &Throttled{RetryAfter: wait}, errThrottled
	}
	if held, err := heldHash(ctx, q, now, checked); err != nil {
		return nil, err
	} else if !held {
		// Changed since it was checked: a wrong password.
		return s.refuse(ctx, q, at, who, device)
	}
	m, right, err := s.checkIfAdmitted(ctx, q, now, FirstPassword, &TOTPCode{Code: c})
	if err != nil {
		return nil, err
	}
	if !right {
		return s.refuse(ctx, q, at, who, device)
	}
	recovered, err := totpRecoveredAt(ctx, q, now.ID)
	if err != nil {
		return nil, err
	}
	if from, waiting := countsFrom(recovered, s.log.clock()); waiting {
		// Right, and taken, but too new to step up: nothing is counted,
		// and the session is left as it was.
		return &SetUpInRecovery{CountsFrom: from}, nil
	}
	return s.stepUpSignIn(ctx, q, at, sess, now, m, device)
}

// stepUpSignIn ends stepUp for the right code, which proves m for now,
// sess's account as the transaction reads it, through q: it records the
// success, gives the browser a new device cookie and sess a new ID,
// stepped up now. A success the throttle no longer admits is *Throttled,
// with errThrottled.
func (s *SignIn) stepUpSignIn(ctx context.Context, q *storedb.Queries, at *attempt, sess Session, now account.Account,
	m auth.Method, device DeviceCookie,
) (Result, error) {
	who := AccountName(now)
	wait, admitted, err := s.record(ctx, q, at, who, device, throttle.Succeeded)
	switch {
	case err != nil:
		return nil, err
	case !admitted:
		return &Throttled{RetryAfter: wait}, errThrottled
	}
	fresh, _, err := s.throttle.succeed(ctx, q, now.ID, device)
	if err != nil {
		return nil, err
	}
	cookie, err := s.sessions.rotate(ctx, q, &at.ops, sess, m, StepUpNow)
	if errors.Is(err, ErrSessionGone) {
		return nil, &UnauthenticatedError{}
	}
	if err != nil {
		return nil, err
	}
	return &SignedIn{Session: cookie, Device: fresh, Scope: now.Scope(m)}, nil
}

// lost returns what a submit that lost the claim of flow comes to, read
// through q once the submit that won it has committed: *AlreadyDone when
// that submit signed in, and the flow is kept spent with fewer failures
// than SecondStepTries; *StartOver when the flow is gone, or its tries
// ran out.
func (s *SignIn) lost(ctx context.Context, q *storedb.Queries, flow auth.Token) (Result, error) {
	sf, ok, err := s.flows.read(ctx, q, flow.Digest(), FlowSecondStep)
	switch {
	case err != nil:
		return nil, err
	case ok && sf.flow.Spent && sf.flow.Attempts < SecondStepTries:
		return &AlreadyDone{}, nil
	}
	return &StartOver{}, nil
}

// checkIfAdmitted checks code for acct, whose second step comes after
// first, through q, as check does, when acct's state admits it to a
// session. For an account whose application is waiting, or one turned
// off, it checks nothing and takes nothing, and reports the code as not
// right, whatever it is.
func (s *SignIn) checkIfAdmitted(ctx context.Context, q *storedb.Queries, acct account.Account, first FirstFactor,
	code SecondCode,
) (auth.Method, bool, error) {
	switch admit := acct.Admission(); admit {
	case account.AdmitActive:
		return s.check(ctx, q, acct.ID, first, code)
	case account.AdmitPending, account.AdmitDisabled:
		return 0, false, nil
	default:
		return 0, false, fmt.Errorf("the account %d has the state %d, which app.SignIn does not know, %s", acct.ID,
			acct.State, bug)
	}
}

// check checks code for the account user, whose second step comes after
// first, through q, taking the code when it is right, and returns the
// method a sign-in with it signs in with, and whether it was right.
func (s *SignIn) check(ctx context.Context, q *storedb.Queries, user auth.UserID, first FirstFactor, code SecondCode) (auth.Method, bool, error) {
	switch c := code.(type) {
	case *TOTPCode:
		m, err := withTOTP(first)
		if err != nil {
			return 0, false, err
		}
		right, err := s.creds.CheckTOTP(ctx, q, user, c.Code)
		return m, right, err
	case *RecoveryCode:
		if !first.TakesRecoveryCode() {
			return 0, false, nil
		}
		right, err := s.creds.UseRecoveryCode(ctx, q, user, c.Code)
		return auth.MethodPasswordRecovery, right, err
	}
	return 0, false, fmt.Errorf("app.SignIn was given a code of no kind it knows, %s", bug)
}

// withTOTP returns the method of a sign-in that gave a TOTP code after
// first.
func withTOTP(first FirstFactor) (auth.Method, error) {
	switch first {
	case FirstPassword:
		return auth.MethodPasswordTOTP, nil
	case FirstProvider:
		return auth.MethodProviderTOTP, nil
	}
	return 0, fmt.Errorf("a second step's state has the first factor %d, which app.SignIn does not know, %s", first, bug)
}

// finish ends the sign-in of acct, as the transaction q runs in read it,
// with m, from agent and the browser whose device cookie is device, once
// every factor it asks for is right, inside that transaction, and returns
// what it comes to:
//   - for an account whose application is waiting, or one turned off,
//     exactly the answer to a wrong password, as refuse gives it:
//     *WrongCredentials, a failure counted on the counter that judged the
//     attempt, and no session, so that nothing tells such an account's
//     right password from a wrong guess. Only a password alone brings
//     such an account here: the second step never takes its codes;
//   - for an active account, *SignedIn: old, the session the request came
//     with, ended; a new session, as Sessions.renew starts one, with the
//     scope account.Account.Scope gives m; the browser's new device
//     cookie, as Throttle.succeed gives it; and, through the
//     transaction's one log, recovery-code-used for a recovery code,
//     which the step has spent, then signed-in; and NoticeNewBrowser, for
//     a browser that had no device row at the account and came with no
//     session of it, unless this is the account's first sign-in ever,
//     which it records;
//   - *Throttled, beside errThrottled, so that the transaction rolls back,
//     when the throttle, judging the sign-in again as it records it, no
//     longer admits it, whatever the account's state.
//
// The throttle records an active account's sign-in as a success, which
// resets the browser's own counter when that judged it. at gets what the
// operator's log tells of the step: the session started, and the one
// ended, among its records.
func (s *SignIn) finish(ctx context.Context, q *storedb.Queries, at *attempt, acct account.Account, m auth.Method,
	su StepUpMark, agent auth.Agent, old Session, device DeviceCookie,
) (Result, error) {
	who := AccountName(acct)
	switch admit := acct.Admission(); admit {
	case account.AdmitActive:
	case account.AdmitPending, account.AdmitDisabled:
		return s.refuse(ctx, q, at, who, device)
	default:
		return nil, fmt.Errorf("the account %d has the state %d, which app.SignIn does not know, %s", acct.ID, acct.State,
			bug)
	}
	wait, admitted, err := s.record(ctx, q, at, who, device, throttle.Succeeded)
	switch {
	case err != nil:
		return nil, err
	case !admitted:
		return &Throttled{RetryAfter: wait}, errThrottled
	}
	return s.signedIn(ctx, q, at, acct, m, su, agent, old, device)
}

// markFirstSignIn records, through q, that the account user has signed
// in, at now, unless it has before, and reports whether this was its first
// sign-in ever.
func markFirstSignIn(ctx context.Context, q *storedb.Queries, user auth.UserID, now time.Time) (bool, error) {
	marked, err := q.MarkFirstSignIn(ctx, storedb.MarkFirstSignInParams{Now: now.UnixMilli(), ID: int64(user)})
	if err != nil {
		return false, fmt.Errorf("the account's first sign-in cannot be recorded in the database: %w", err)
	}
	return marked > 0, nil
}

// withdrawnBy withdraws, through q, the notices that flow, the browser's
// flow a sign-in ends, withdraws, as signedInFrom says, when r, what the
// sign-in came to, signed user in.
func withdrawnBy(ctx context.Context, q *storedb.Queries, r Result, flow auth.Token, user auth.UserID) error {
	if _, in := r.(*SignedIn); !in {
		return nil
	}
	return signedInFrom(ctx, q, flow, user)
}

// signedIn signs acct, an active account as the transaction q runs in
// reads it, in with m, from agent and the browser whose device cookie is
// device, inside that transaction, as finish describes for an active
// account, its session's step-up as su says, StepUpNone for a factor a
// recovery set up too recently, as stepUpFor gives it, and consults no
// counter of the throttle's: as a passkey's
// sign-in, which nothing guesses, is signed in, and as finish signs one in
// once the throttle has recorded it.
func (s *SignIn) signedIn(ctx context.Context, q *storedb.Queries, at *attempt, acct account.Account, m auth.Method,
	su StepUpMark, agent auth.Agent, old Session, device DeviceCookie,
) (Result, error) {
	if err := s.sessions.destroyIn(ctx, q, &at.ops, old, endSignedInAgain); err != nil {
		return nil, err
	}
	cookie, err := s.sessions.renew(ctx, q, &at.ops, acct.ID, m, su, agent, startSignIn)
	if err != nil {
		return nil, err
	}
	fresh, known, err := s.throttle.succeed(ctx, q, acct.ID, device)
	if err != nil {
		return nil, err
	}
	log := s.log.in(q, &at.ops)
	if m == auth.MethodPasswordRecovery {
		if err := log.record(ctx, acct.ID, Event{Kind: EventRecoveryCodeUsed, Actor: ActorAccount, Agent: agent}); err != nil {
			return nil, err
		}
		if err := endTokens(ctx, log, acct.ID, ActorAccount, agent); err != nil {
			return nil, err
		}
	}
	if err := log.record(ctx, acct.ID, Event{Kind: EventSignedIn, Method: m, Actor: ActorAccount, Agent: agent}); err != nil {
		return nil, err
	}
	firstEver, err := markFirstSignIn(ctx, q, acct.ID, s.log.clock())
	if err != nil {
		return nil, err
	}
	// A browser new to the account: no device row of it there, and no
	// session of it either. A new account's first sign-in has no browser
	// to tell it apart from, and a browser already signed in to the
	// account, as the one it has just set up how it signs in from, is none.
	if user, signedIn := old.User(); !known && !firstEver && (!signedIn || user != acct.ID) {
		if err := log.notice(ctx, acct.ID, NoticeNewBrowser, time.Time{}, agent); err != nil {
			return nil, err
		}
	}
	return &SignedIn{Session: cookie, Device: fresh, Scope: acct.Scope(m)}, nil
}
