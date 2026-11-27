// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/store"
	"github.com/divbast/pisati/internal/store/storedb"
	"github.com/divbast/pisati/internal/throttle"
)

// SecondStepTries is how many wrong codes a sign-in's second step takes:
// at the fifth, the browser starts again from its password.
const SecondStepTries = 5

// errThrottled rolls back the transaction of a step that the throttle
// holds back: at the second step, the flow's claim goes back with it, and
// no try is counted anywhere, as no code was judged; at the first, the
// flow or the session it would have made.
var errThrottled = errors.New("the throttle holds the attempt back")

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
// hashes them again, the Hasher in main; and Logger, which takes what a
// sign-in does not return: a password it could not hash again.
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
	var errs []error
	missing := func(field, what string) {
		errs = append(errs, fmt.Errorf("app.NewSignIn was given no SignInDeps.%s: %s, %s", field, what, bug))
	}
	if d.Store.DB() == nil {
		missing("Store", "a store that store.Open returned")
	}
	if d.Accounts.Made() != nil {
		missing("Accounts", "Accounts that NewAccounts made")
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
	if d.Hasher == nil {
		missing("Hasher", "the password hasher, a Hasher")
	}
	if d.Logger == nil {
		missing("Logger", "a logger")
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &SignIn{
		store: d.Store, accounts: d.Accounts, creds: d.Credentials, flows: d.Flows, sessions: d.Sessions, log: d.Log,
		throttle: d.Throttle, hasher: d.Hasher, logger: d.Logger,
	}, nil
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
	if found {
		who = AccountName(acct)
	}
	wait, admitted, err := s.throttle.Check(ctx, who, a.Device)
	if err != nil {
		return nil, err
	}
	if !admitted {
		return &Throttled{RetryAfter: wait}, nil
	}
	p := typed(a.Password)
	verdict, err := s.hasher.Verify(ctx, p, hash)
	if err != nil {
		return nil, err
	}
	match, ok := verdict.(auth.Match)
	if !ok || !found {
		wait, admitted, err := s.throttle.Record(ctx, who, a.Device, throttle.Failed)
		switch {
		case err != nil:
			return nil, err
		case !admitted:
			return &Throttled{RetryAfter: wait}, nil
		}
		return &WrongCredentials{}, nil
	}
	var r Result
	err = s.store.InTx(ctx, func(q *storedb.Queries) error {
		var err error
		r, err = s.rightPassword(ctx, q, who, acct.ID, a)
		return err
	})
	if errors.Is(err, errThrottled) {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	if match.NeedsRehash && passwordTaken(r) {
		if err := s.rehash(ctx, acct.ID, hash, p); err != nil {
			// The sign-in has committed: its answer stands, and the next
			// one hashes the password again.
			s.logger.WarnContext(ctx, "password not hashed again, so the account keeps its older hash until it next "+
				"signs in", "account", acct.PublicID.String(), "error", err)
		}
	}
	return r, nil
}

// passwordTaken reports whether r, what a right password came to, says
// that the password was right: a session, a second step or a passkey to
// prove, and not the answer to a wrong password, nor a held-back one.
func passwordTaken(r Result) bool {
	switch r.(type) {
	case *SignedIn, *NeedSecondFactor, *NeedPasskey:
		return true
	case *WrongCredentials, *Throttled, *WrongCode, *StartOver, *AlreadyDone, *Continue:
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
// account user, judged as who's, inside the transaction q runs in, which
// reads the account again, so that what it asks for next follows the
// account as it is now: one that has gone, or has no password now, as a
// reset leaves it, is answered as a wrong password, as the password it
// was checked against is no longer the account's. It returns errThrottled,
// beside *Throttled, for an attempt the throttle no longer admits, so
// that the transaction rolls back.
func (s *SignIn) rightPassword(ctx context.Context, q *storedb.Queries, who Who, user auth.UserID, a PasswordAttempt) (Result,
	error,
) {
	acct, ok, err := accountIn(ctx, q, user)
	switch {
	case err != nil:
		return nil, err
	case !ok, !acct.Methods.Password:
		// Deleted, or reset, since its password was checked: a wrong
		// password.
		return s.refuse(ctx, q, who, a.Device)
	}
	switch next := acct.AfterPassword(); next {
	case account.NextSecondFactor, account.NextPasskey:
		// A right password that another factor follows: judged again,
		// counted nowhere.
		wait, admitted, err := s.throttle.record(ctx, q, who, a.Device, throttle.Passed)
		switch {
		case err != nil:
			return nil, err
		case !admitted:
			return &Throttled{RetryAfter: wait}, errThrottled
		case next == account.NextPasskey:
			return &NeedPasskey{}, nil
		}
		c, err := s.flows.start(ctx, q, a.Flow, FlowSecondStep, ForUser(acct.ID), &SecondStepState{First: FirstPassword})
		if err != nil {
			return nil, err
		}
		return &NeedSecondFactor{Flow: c}, nil
	case account.NextSignIn:
		return s.finish(ctx, q, acct, auth.MethodPassword, a.Agent, a.Session, a.Device)
	default:
		return nil, fmt.Errorf("account.Account.AfterPassword gave %d, which app.SignIn does not know, %s", next, bug)
	}
}

// refuse answers an attempt for w, from the browser whose device cookie
// is device, exactly as a wrong password is answered, inside the
// transaction q runs in: a failure recorded on the counter that judges
// the attempt, and *WrongCredentials; or, when that counter no longer
// admits the attempt, *Throttled, beside errThrottled, so that the
// transaction rolls back.
func (s *SignIn) refuse(ctx context.Context, q *storedb.Queries, w Who, device DeviceCookie) (Result, error) {
	wait, admitted, err := s.throttle.record(ctx, q, w, device, throttle.Failed)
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
//     *StartOver for the SecondStepTries-th; either counts a failure on
//     the throttle's counter that judged it too. A recovery code is never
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
// again, and the answer shows nothing of its state. A nil code, or a code
// of no variant, is a bug, and an error.
func (s *SignIn) SecondFactor(ctx context.Context, c CodeAttempt) (Result, error) {
	if err := s.Made(); err != nil {
		return nil, err
	}
	if !given(c.Code) {
		return nil, fmt.Errorf("app.SignIn.SecondFactor was given no code, %s", bug)
	}
	var r Result
	err := s.store.InTx(ctx, func(q *storedb.Queries) error {
		var err error
		r, err = s.secondFactor(ctx, q, c)
		return err
	})
	if errors.Is(err, errThrottled) {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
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

// secondFactor is SecondFactor's step, inside the transaction q runs in.
// It returns errThrottled, beside the result, for a code the throttle
// holds back, so that the transaction rolls back.
func (s *SignIn) secondFactor(ctx context.Context, q *storedb.Queries, c CodeAttempt) (Result, error) {
	claim, won, err := s.flows.Claim(ctx, q, c.Flow, FlowSecondStep)
	if err != nil {
		return nil, err
	}
	if !won {
		return s.lost(ctx, q, c.Flow)
	}
	sf, ok, err := s.flows.read(ctx, q, c.Flow.Digest(), FlowSecondStep)
	switch {
	case err != nil:
		return nil, err
	case !ok:
		// It expired between the claim and the read.
		return &StartOver{}, nil
	}
	user, mine := sf.flow.User()
	st, isStep := sf.flow.State.(*SecondStepState)
	if !mine || !isStep {
		return nil, fmt.Errorf("a second step's flow names no account, or holds no second step's state, %s", bug)
	}
	acct, ok, err := accountIn(ctx, q, user)
	switch {
	case err != nil:
		return nil, err
	case !ok:
		// The account and, with it, its flow went between the claim and
		// the read.
		return &StartOver{}, nil
	}
	who := AccountName(acct)
	wait, admitted, err := s.throttle.check(ctx, q, who, c.Device)
	if err != nil {
		return nil, err
	}
	if !admitted {
		return &Throttled{RetryAfter: wait}, errThrottled
	}
	m, right, err := s.checkIfAdmitted(ctx, q, acct, st.First, c.Code)
	if err != nil {
		return nil, err
	}
	if !right {
		// The check above ran in this transaction, so the record admits
		// the code still, and counts it; were it to refuse it, the step is
		// held back, as for the check.
		held, admitted, err := s.throttle.record(ctx, q, who, c.Device, throttle.Failed)
		switch {
		case err != nil:
			return nil, err
		case !admitted:
			return &Throttled{RetryAfter: held}, errThrottled
		}
		left, err := s.flows.Fail(ctx, q, claim, SecondStepTries)
		if err != nil {
			return nil, err
		}
		if left == 0 {
			return &StartOver{}, nil
		}
		return &WrongCode{Left: left}, nil
	}
	r, err := s.finish(ctx, q, acct, m, c.Agent, c.Session, c.Device)
	if err != nil {
		return r, err
	}
	return r, s.flows.Spend(ctx, q, claim)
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
//     which the step has spent, then signed-in;
//   - *Throttled, beside errThrottled, so that the transaction rolls back,
//     when the throttle, judging the sign-in again as it records it, no
//     longer admits it, whatever the account's state.
//
// The throttle records an active account's sign-in as a success, which
// resets the browser's own counter when that judged it.
func (s *SignIn) finish(ctx context.Context, q *storedb.Queries, acct account.Account, m auth.Method, agent auth.Agent,
	old Session, device DeviceCookie,
) (Result, error) {
	who := AccountName(acct)
	switch admit := acct.Admission(); admit {
	case account.AdmitActive:
	case account.AdmitPending, account.AdmitDisabled:
		return s.refuse(ctx, q, who, device)
	default:
		return nil, fmt.Errorf("the account %d has the state %d, which app.SignIn does not know, %s", acct.ID, acct.State,
			bug)
	}
	wait, admitted, err := s.throttle.record(ctx, q, who, device, throttle.Succeeded)
	switch {
	case err != nil:
		return nil, err
	case !admitted:
		return &Throttled{RetryAfter: wait}, errThrottled
	}
	if err := s.sessions.destroyIn(ctx, q, old); err != nil {
		return nil, err
	}
	cookie, err := s.sessions.renew(ctx, q, acct.ID, m, agent)
	if err != nil {
		return nil, err
	}
	fresh, err := s.throttle.succeed(ctx, q, acct.ID, device)
	if err != nil {
		return nil, err
	}
	log := s.log.in(q)
	if m == auth.MethodPasswordRecovery {
		if err := log.record(ctx, acct.ID, Event{Kind: EventRecoveryCodeUsed, Actor: ActorAccount, Agent: agent}); err != nil {
			return nil, err
		}
	}
	if err := log.record(ctx, acct.ID, Event{Kind: EventSignedIn, Method: m, Actor: ActorAccount, Agent: agent}); err != nil {
		return nil, err
	}
	return &SignedIn{Session: cookie, Device: fresh, Scope: acct.Scope(m)}, nil
}
