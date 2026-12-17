// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/divbast/pisati/internal/config"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/store"
	"github.com/divbast/pisati/internal/store/storedb"
)

// The fields of the enrolment's forms, beside FieldPassword.
const (
	// FieldPasswordAgain is the new password, typed a second time.
	FieldPasswordAgain Field = "password-again"
	// FieldCode is a code: the authenticator app's, or a recovery code.
	FieldCode Field = "code"
	// FieldCodesSaved is the box ticked to say the recovery codes are
	// saved.
	FieldCodesSaved Field = "saved"
)

// EnrolChoice is one way the enrolment page offers a session to set up
// how its account signs in. The zero EnrolChoice is none.
type EnrolChoice uint8

// The ways to set up how an account signs in.
const (
	// ChoosePasskey is a passkey, whose ceremony the passkey script runs.
	ChoosePasskey EnrolChoice = iota + 1
	// ChoosePasswordTOTP is a new password, then an authenticator app.
	ChoosePasswordTOTP
	// ChoosePassword is a new password alone, for an account that keeps
	// its authenticator app, as a password reset leaves it.
	ChoosePassword
	// ChooseTOTP is an authenticator app, beside the password or the
	// OIDC provider the account signs in with already.
	ChooseTOTP
	// ChooseProve is a code from the account's authenticator app, or one
	// of its recovery codes, for a session whose account has every factor
	// it needs, but that has proved only one.
	ChooseProve
	// ChooseCodeThenPasskey is the current code of the account's
	// authenticator app, then a passkey, while password sign-in is off,
	// for an account that a reset left with no way to sign in but the app
	// it kept: the app's code begins the passkey's add, as
	// Passkeys.BeginAdd says, so that a reset's link alone never gets past
	// the app.
	ChooseCodeThenPasskey
)

// CodeGiven returns v as the page shows it once the app's code has begun
// the passkey's add that ChooseCodeThenPasskey offers: the passkey's
// ceremony in place of the code.
func (v EnrolView) CodeGiven() EnrolView {
	offers := slices.Clone(v.Offers)
	for i, c := range offers {
		if c == ChooseCodeThenPasskey {
			offers[i] = ChoosePasskey
		}
	}
	v.Offers = offers
	return v
}

// EnrolView is what the enrolment page shows a session: what its account
// must still set up, what the session may do, and the ways the page
// offers, in the order it shows them.
type EnrolView struct {
	Missing account.Missing
	Scope   account.Scope
	Offers  []EnrolChoice
}

// CodesSaved is whether the box that says the recovery codes are saved
// was ticked. The zero CodesSaved is not ticked, as a form sends no field
// for a box left unticked.
type CodesSaved uint8

// Whether the box was ticked.
const (
	// CodesSavedNotTicked is the box left as it was.
	CodesSavedNotTicked CodesSaved = iota
	// CodesSavedTicked is the box ticked.
	CodesSavedTicked
)

// TOTPSetup is the set-up of an authenticator app as its page shows it:
// Key, the key as text, and URI, the otpauth URI its QR code holds, and
// whether its form asks for the account's current password. Key and URI
// hold the key, which is a secret, so its fields are unexported: fmt
// shows the key as no more than a function's address.
type TOTPSetup struct {
	key              auth.TOTPKey
	issuer, username string
	asks             bool
}

// AsksPassword reports whether the form that confirms the app also asks
// for the account's current password, as ConfirmTOTP then needs it: for
// an account set up before that has a password, which adding an app
// changes, unless the session set that password itself; a first
// enrolment has nothing to confirm.
func (s TOTPSetup) AsksPassword() bool { return s.asks }

// Key returns the key as an authenticator app takes it typed in: 32
// characters of base32.
func (s TOTPSetup) Key() string { return s.key.Base32() }

// URI returns the otpauth URI the page's QR code holds, which names the
// site's host as the issuer, and the account's username.
func (s TOTPSetup) URI() string { return auth.OTPAuthURI(s.key, s.issuer, s.username) }

// passwordMaker hashes a new password, as Hasher does.
type passwordMaker interface {
	Hash(ctx context.Context, p auth.Password) (auth.Hash, error)
}

// EnrolDeps is what NewEnrolment builds Enrolment from, each required:
// the store its transactions run in; the use cases whose credentials,
// flows, sessions, security log and device cookies it reads and writes;
// SignIn, whose check of a code, and the throttle around it, a session
// proving its second factor goes through, as a sign-in's does; Hasher,
// which hashes a new password, the Hasher in main; Base, the site's base
// URL, whose host names the site in an authenticator app; and Clock.
type EnrolDeps struct {
	Store       *store.Store
	Credentials *Credentials
	Flows       *Flows
	Sessions    *Sessions
	Log         *SecurityLog
	Throttle    *Throttle
	SignIn      *SignIn
	Hasher      passwordMaker
	Base        config.BaseURL
	Clock       func() time.Time
	// Ways is how the site lets an account sign in, as serve builds it
	// from the settings: an account's links to providers count only at
	// its provider's issuer, and an enrolment offers a password only while
	// it lets a password sign in.
	Ways SignInWays
}

// Enrolment sets up how an account signs in: a new account's first
// methods, a second factor beside a password or the OIDC provider, a new
// password after a reset that kept the authenticator app, and a new
// second factor after a sign-in with a recovery code. Its steps are
// those of its page: the password, then the authenticator app, whose key
// a code confirms, then the recovery codes, which the user says are
// saved; nothing is active until that last step, Finish, which also sets
// the account up and gives its session a new ID, proving what the
// account now holds.
//
// Every step asks first what the session may do: a session that may only
// enrol, or only set up a new second factor after a recovery, may take
// the steps its account needs; a full session may take none unless it
// stepped up within auth.StepUpWindow, and then only those of a set-up
// the sign-in and security page began. Its methods are safe for
// concurrent use. The zero Enrolment has no database: its methods return
// an error.
type Enrolment struct {
	store    *store.Store
	creds    *Credentials
	flows    *Flows
	sessions *Sessions
	log      *SecurityLog
	throttle *Throttle
	signIn   *SignIn
	hasher   passwordMaker
	issuer   string
	clock    func() time.Time
	ways     SignInWays
}

// NewEnrolment returns the Enrolment d describes, or an error naming each
// of d's fields that is missing.
func NewEnrolment(d EnrolDeps) (*Enrolment, error) {
	var errs []error
	missing := func(field, what string) {
		errs = append(errs, fmt.Errorf("app.NewEnrolment was given no EnrolDeps.%s: %s, %s", field, what, bug))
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
	if d.Base == (config.BaseURL{}) {
		missing("Base", "the site's base URL (the zero BaseURL)")
	}
	if d.Clock == nil {
		missing("Clock", "a clock")
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &Enrolment{
		store: d.Store, creds: d.Credentials, flows: d.Flows, sessions: d.Sessions, log: d.Log, throttle: d.Throttle,
		signIn: d.SignIn, hasher: d.Hasher, issuer: d.Base.Hostname(), clock: d.Clock, ways: d.Ways,
	}, nil
}

// Made returns nil for an Enrolment that NewEnrolment made, and an error
// for any other, the zero Enrolment and a nil one among them, whose
// methods can do nothing: as a caller wiring it up checks.
func (e *Enrolment) Made() error {
	if e == nil || e.store == nil {
		return errors.New("app.Enrolment was used without app.NewEnrolment, " + bug)
	}
	return nil
}

// gate returns nil when s may take an enrolment step, as every step asks
// first: s is a session, and either it may only enrol, or only set up a
// new second factor after a recovery, or it is a full session that
// stepped up within auth.StepUpWindow, as Session.Fresh says. A full
// session that has not is a *StepUpRequiredError, and the zero Session an
// *UnauthenticatedError.
func (e *Enrolment) gate(s Session) error {
	if err := e.Made(); err != nil {
		return err
	}
	if _, ok := s.User(); !ok {
		return &UnauthenticatedError{}
	}
	switch scope := s.Scope(); scope {
	case account.ScopeFull:
		if !s.Fresh(e.clock()) {
			return &StepUpRequiredError{}
		}
	case account.ScopeEnrol, account.ScopeRecover:
	default:
		return fmt.Errorf("a session has the scope %d, which app.Enrolment does not know, %s", scope, bug)
	}
	return nil
}

// View returns what the enrolment page shows s, once gate admits it. Its
// offers, in order:
//   - after a recovery, a passkey or a new authenticator app, never a
//     password;
//   - for a session that may only enrol, by what its account must still
//     set up: a passkey, or a password and then an app, for an account
//     that holds nothing; a new password alone, for one that keeps its
//     app through a reset; a passkey, or an app, beside the password or
//     the provider it has; and, once it has every factor, proving one:
//     its app's code, or a passkey;
//   - for a full session, none: it adds or changes a factor from the
//     sign-in and security page, which asks for its current one first.
//
// While the operator has turned password sign-in off, no offer sets a
// password, and a new password becomes the app's code and then a passkey
// for an account with no way in but its app, as offers says.
func (e *Enrolment) View(s Session) (EnrolView, error) {
	if err := e.gate(s); err != nil {
		return EnrolView{}, err
	}
	a := s.Account()
	o, err := offers(s.Scope(), a, s.start, e.ways)
	if err != nil {
		return EnrolView{}, err
	}
	return EnrolView{Missing: a.Missing(), Scope: s.Scope(), Offers: o}, nil
}

// offers returns what View offers a session of scope, of the account a,
// that began as how says. A session a one-time link started, of an
// account that lacks nothing but has no password, is offered a new
// password alone: a reset of its password removed it, and the session
// proves nothing else, as a link signs no one in. While pw, password
// sign-in, is off, a password and an app are not offered. A new password
// alone, for an account a reset left with no way to sign in, neither a
// passkey nor a link to the provider, but with the app it kept, becomes
// the app's code and then a passkey, ChooseCodeThenPasskey, as OWASP's
// Forgot Password and MFA cheat sheets ask, so that a reset never gets
// past a second factor kept; for an account with a way in, it is not
// offered at all: the account signs in that way, as Links.Use sends the
// browser to. A link to the provider counts only while ways says the
// site offers one. A scope, or what a misses, that is none of account's is a
// bug, and an error.
func offers(scope account.Scope, a account.Account, how sessionStart, ways SignInWays) ([]EnrolChoice,
	error,
) {
	o, err := offersWithPasswords(scope, a, how)
	if err != nil || ways.Passwords.Allows() {
		return o, err
	}
	var off []EnrolChoice
	for _, c := range o {
		switch c {
		case ChoosePasswordTOTP:
		case ChoosePassword:
			if noWayIn(a) && a.Methods.TOTP {
				off = append(off, ChooseCodeThenPasskey)
			}
		case ChoosePasskey, ChooseTOTP, ChooseProve, ChooseCodeThenPasskey:
			off = append(off, c)
		}
	}
	return off, nil
}

// SignInWays is how the site lets an account sign in: Passwords, whether
// a password signs in, as auth.password_sign_in says; and Provider, the
// issuer of the OIDC provider the site offers, as oidc.issuer names it,
// the zero OptionalIssuer for none. serve and the CLI each build one from
// the settings, once, and give it to every use case that reads an
// account: an account's links to providers count as ways in only at
// Provider's issuer, so that a link to a provider the site no longer
// offers, or offers at another issuer, signs no one in. The zero
// SignInWays lets a password sign in and offers no provider.
type SignInWays struct {
	Passwords config.PasswordSignIn
	Provider  config.OptionalIssuer
}

// linksAt returns the issuer, as a link stores it, of the provider w
// offers, for the account queries, which count an account's links to
// providers at it alone: NULL when w offers none, which no link's issuer
// equals.
func (w SignInWays) linksAt() sql.NullString {
	issuer, set := w.Provider.Get()
	if !set {
		return sql.NullString{}
	}
	// As NewOIDC spells it, which is what a link stores.
	return sql.NullString{String: issuer.String(), Valid: true}
}

// PasswordResetSetsUpNothing reports whether a link that resets the
// password of a alone would set up nothing, while the site lets an account
// sign in as ways says: once the reset has removed the password, the
// enrolment the link starts would offer nothing, as for an account that
// keeps a passkey, or a link to the provider the site offers, while
// password sign-in is off. Links.Use starts no session for such a link.
func PasswordResetSetsUpNothing(a account.Account, ways SignInWays) (bool, error) {
	after := a
	after.Methods.Password = false
	o, err := offers(account.ScopeEnrol, after, startLink, ways)
	return len(o) == 0, err
}

// noWayIn reports whether a, while password sign-in is off, has no way
// to sign in: no passkey, and no link to the provider. An app is a second
// factor alone, and no way in.
func noWayIn(a account.Account) bool {
	return a.Methods.Passkeys == 0 && a.Methods.Providers == 0
}

// codeThenPasskey reports whether the enrolment of a session of scope, of
// the account a, that began as how says, offers ChooseCodeThenPasskey
// while the site lets an account sign in as ways says.
func codeThenPasskey(scope account.Scope, a account.Account, how sessionStart, ways SignInWays) (bool, error) {
	o, err := offers(scope, a, how, ways)
	return slices.Contains(o, ChooseCodeThenPasskey), err
}

// offersWithPasswords returns what offers gives while password sign-in is
// on.
func offersWithPasswords(scope account.Scope, a account.Account, how sessionStart) ([]EnrolChoice, error) {
	switch scope {
	case account.ScopeRecover:
		return []EnrolChoice{ChoosePasskey, ChooseTOTP}, nil
	case account.ScopeFull:
		return nil, nil
	case account.ScopeEnrol:
		switch missing := a.Missing(); missing {
		case account.MissingFirstMethod:
			return []EnrolChoice{ChoosePasskey, ChoosePasswordTOTP}, nil
		case account.MissingPassword:
			return []EnrolChoice{ChoosePassword}, nil
		case account.MissingSecondFactor:
			return []EnrolChoice{ChoosePasskey, ChooseTOTP}, nil
		case account.MissingNothing:
			if how == startLink {
				if a.Methods.Password {
					return nil, nil
				}
				return []EnrolChoice{ChoosePassword}, nil
			}
			var proofs []EnrolChoice
			if a.Methods.Passkeys > 0 {
				proofs = append(proofs, ChoosePasskey)
			}
			if a.Methods.TOTP {
				proofs = append(proofs, ChooseProve)
			}
			return proofs, nil
		default:
			return nil, fmt.Errorf("account.Account.Missing gave %d, which app.Enrolment does not know, %s", missing, bug)
		}
	default:
		return nil, fmt.Errorf("a session has the scope %d, which app.Enrolment does not know, %s", scope, bug)
	}
}

// offered reports whether the page offers s any of choices while the site
// lets an account sign in as ways says.
func offered(s Session, ways SignInWays, choices ...EnrolChoice) (bool, error) {
	o, err := offers(s.Scope(), s.Account(), s.start, ways)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(o, func(c EnrolChoice) bool { return slices.Contains(choices, c) }), nil
}

// errSetUpAlready is a step of an app's set-up by a session that may only
// enrol, of an account that holds a second factor since the set-up
// began, as another of its sessions set one up: the step would replace
// that factor, and its recovery codes, without proving them.
var errSetUpAlready = errors.New("the account has set up a second factor since this set-up began, so the set-up " +
	"cannot go on")

// setUpAlready returns errSetUpAlready as the *ConflictError it is.
func setUpAlready() error {
	return fmt.Errorf("%w: %w", &ConflictError{}, errSetUpAlready)
}

// totpAllowed returns nil when s may take a step of an app's set-up: a
// session after a recovery, which replaces its app; a full session, which
// finishes a set-up its account's security page began; and a session that
// may only enrol while its account, as s loaded it, lacks a second
// factor, as View then offers the app. A session that may only enrol, of
// an account that has one, gets setUpAlready's *ConflictError.
func (e *Enrolment) totpAllowed(s Session) error {
	switch scope := s.Scope(); scope {
	case account.ScopeRecover, account.ScopeFull:
		return nil
	case account.ScopeEnrol:
		ok, err := offered(s, e.ways, ChooseTOTP)
		switch {
		case err != nil:
			return err
		case !ok:
			return setUpAlready()
		}
		return nil
	default:
		return fmt.Errorf("a session has the scope %d, which app.Enrolment does not know, %s", scope, bug)
	}
}

// stillLacks returns setUpAlready's *ConflictError when s may only enrol and
// a, its account as a step's transaction reads it, holds a second factor
// already: a TOTP key or a passkey, which another of its sessions set up
// since s loaded it.
func stillLacks(s Session, a account.Account) error {
	if s.Scope() == account.ScopeEnrol && (a.Methods.TOTP || a.Methods.Passkeys > 0) {
		return setUpAlready()
	}
	return nil
}

// asksPassword reports whether the form that confirms an app for s asks
// for its account's current password, as asksCurrentPassword says.
func (e *Enrolment) asksPassword(ctx context.Context, s Session) (bool, error) {
	return asksCurrentPassword(ctx, e.store.Queries(), s)
}

// AsksPassword reports whether the enrolment page's forms that set up a
// factor for s, an app's and a passkey's alike, ask for its account's
// current password, as asksCurrentPassword says. It returns the gate's
// errors.
func (e *Enrolment) AsksPassword(ctx context.Context, s Session) (bool, error) {
	if err := e.gate(s); err != nil {
		return false, err
	}
	return e.asksPassword(ctx, s)
}

// asksCurrentPassword reports whether a form that sets up a factor for s
// at enrolment, an app or a passkey, asks for its account's current
// password, read through q: for a session that may only enrol, or one
// after a recovery, of an account set up before that has a password,
// unless s set that password itself, as setOwnPassword says, and so has
// just proved it. A full session confirmed its current credential on its
// security page, which began the set-up.
func asksCurrentPassword(ctx context.Context, q *storedb.Queries, s Session) (bool, error) {
	user, _ := s.User()
	if s.Scope() == account.ScopeFull || !s.Account().Methods.Password || setOwnPassword(s) {
		return false, nil
	}
	enrolled, err := q.UserEnrolled(ctx, int64(user))
	if errors.Is(err, sql.ErrNoRows) {
		return false, &UnauthenticatedError{}
	}
	if err != nil {
		return false, fmt.Errorf("whether the account has set up how it signs in cannot be read from the database: %w", err)
	}
	return enrolled, nil
}

// SetPassword sets raw, exactly as it was typed, never trimmed, as the
// password of s's account, when View offers s a password, and again is
// raw typed a second time, and returns *Continue. It hashes the password
// before its transaction, which stores the hash and records
// method-added for the password, from the browser s signed in from. An
// account set up before, as one reset is, is told of the change once:
// here, when the password ends the change, beside the app, the passkey or
// the provider the account kept; or by Finish, when the app's set-up
// follows, for an account that held nothing. When the password ends the
// change for a session that a one-time link started, as after a reset of
// the password, the account is set up again, and the session ends with
// the transaction: the result is *SignInNext, and the browser signs in
// with the new password, as OWASP's Forgot Password cheat sheet asks.
// It returns:
//   - *NotFoundError while the operator has turned password sign-in off, as
//     no page then offers or takes a password;
//   - the gate's errors, and *ForbiddenError when View offers s no password:
//     a full session, whose password changes on the sign-in and security
//     page, a session after a recovery, and an account that has a
//     password already, also one that another submit has just set;
//   - *InvalidError of FieldPasswordAgain with Mismatch when again is not raw,
//     compared in constant time, before any other rule;
//   - *InvalidError of FieldPassword for a password the rules refuse, as
//     Credentials says.
func (e *Enrolment) SetPassword(ctx context.Context, s Session, raw, again string) (Result, error) {
	if err := e.setPasswordOffered(s); err != nil {
		return nil, err
	}
	if subtle.ConstantTimeCompare([]byte(raw), []byte(again)) != 1 {
		return nil, &InvalidError{Field: FieldPasswordAgain, Reason: Mismatch}
	}
	a := s.Account()
	p, err := e.creds.checkPassword(raw, a.Username)
	if err != nil {
		return nil, err
	}
	h, err := e.hasher.Hash(ctx, p)
	if err != nil {
		return nil, err
	}
	var r Result = &Continue{}
	err = inTx(ctx, e.store, func(q *storedb.Queries, ops *opLog) error {
		now, ok, err := accountIn(ctx, q, e.ways, a.ID)
		switch {
		case err != nil:
			return err
		case !ok:
			return &UnauthenticatedError{}
		case now.Methods.Password:
			return &ForbiddenError{}
		}
		if err := e.creds.setPassword(ctx, q, a.ID, h); err != nil {
			return err
		}
		log := e.log.in(q, ops)
		ev := Event{Kind: EventMethodAdded, Factor: auth.FactorPassword, Actor: ActorAccount, Agent: s.Agent()}
		if now.Missing() == account.MissingFirstMethod {
			// The app's set-up follows, and its Finish raises the change's
			// one notice.
			return log.recordWithoutNotice(ctx, a.ID, ev)
		}
		if err := log.record(ctx, a.ID, ev); err != nil {
			return err
		}
		if !s.fromLink() {
			return nil
		}
		if err := e.sessions.destroyIn(ctx, q, ops, s, endSetUpFromLink); err != nil {
			return err
		}
		r = &SignInNext{Session: e.sessions.Clear()}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return r, nil
}

// setPasswordOffered returns SetPassword's refusal of s before it reads
// the password: *NotFoundError while password sign-in is off, the gate's
// errors, and *ForbiddenError when s may not enrol, or View offers it no
// password; nil when s may set one.
func (e *Enrolment) setPasswordOffered(s Session) error {
	if !e.ways.Passwords.Allows() {
		return &NotFoundError{}
	}
	if err := e.gate(s); err != nil {
		return err
	}
	if s.Scope() != account.ScopeEnrol {
		return &ForbiddenError{}
	}
	if ok, err := offered(s, e.ways, ChoosePasswordTOTP, ChoosePassword); err != nil {
		return err
	} else if !ok {
		return &ForbiddenError{}
	}
	return nil
}

// StartTOTP returns the set-up of an authenticator app for s's account,
// when s may take its steps, as totpAllowed says: the set-up the
// browser's live flow, prev, holds for it, its key the same however often
// the page is shown, with the zero http.Cookie, as the browser keeps its
// flow cookie; or, when prev names none that is live, unspent and of the
// account, a new key, in a new flow that replaces the browser's, and that
// flow's cookie, unless prev names a passkey's ceremony of the account
// under way, which it never replaces: that is *ForbiddenError. A full session resumes only a set-up the sign-in and
// security page began, after its current credential, as resumable says,
// and starts none. Any other session, a full one with nothing
// to resume among them, and one that may only enrol, of an account that
// has a second factor already, is *ForbiddenError: the enrolment page has
// another step for it. The set-up says whether its form asks for the
// current password, as AsksPassword does. It returns the gate's errors
// too.
func (e *Enrolment) StartTOTP(ctx context.Context, s Session, prev auth.Token) (TOTPSetup, http.Cookie, error) {
	if err := e.gate(s); err != nil {
		return TOTPSetup{}, http.Cookie{}, err
	}
	if err := e.totpAllowed(s); errors.Is(err, errSetUpAlready) {
		return TOTPSetup{}, http.Cookie{}, &ForbiddenError{}
	} else if err != nil {
		return TOTPSetup{}, http.Cookie{}, err
	}
	asks, err := e.asksPassword(ctx, s)
	if err != nil {
		return TOTPSetup{}, http.Cookie{}, err
	}
	a := s.Account()
	setup := func(k auth.TOTPKey) TOTPSetup {
		return TOTPSetup{key: k, issuer: e.issuer, username: a.Username.String(), asks: asks}
	}
	f, live, err := e.flows.Load(ctx, prev, FlowTOTPSetup)
	if err != nil {
		return TOTPSetup{}, http.Cookie{}, err
	}
	if st, ok := setupOf(f, a.ID); live && !f.Spent && ok && resumable(s, st) {
		return setup(st.Key), http.Cookie{}, nil
	}
	if s.Scope() == account.ScopeFull {
		return TOTPSetup{}, http.Cookie{}, &ForbiddenError{}
	}
	// A plain link shows this page, so showing it never ends a passkey's
	// ceremony the browser has under way for the account: the enrolment
	// page, where the ceremony runs, is where the browser goes instead.
	if under, err := e.ceremonyUnderWay(ctx, prev, a.ID); err != nil {
		return TOTPSetup{}, http.Cookie{}, err
	} else if under {
		return TOTPSetup{}, http.Cookie{}, &ForbiddenError{}
	}
	k, c, err := e.startTOTPFlow(ctx, s, prev)
	if err != nil {
		return TOTPSetup{}, http.Cookie{}, err
	}
	return setup(k), c, nil
}

// startTOTPFlow makes a new key for the app of s's account, and starts
// the flow of its set-up in place of prev, the browser's flow; it returns
// the key and the new flow's cookie, and *UnauthenticatedError when the
// account is gone.
func (e *Enrolment) startTOTPFlow(ctx context.Context, s Session, prev auth.Token) (auth.TOTPKey, http.Cookie,
	error,
) {
	k, err := e.creds.NewTOTPKey()
	if err != nil {
		return auth.TOTPKey{}, http.Cookie{}, err
	}
	c, err := e.flows.Start(ctx, prev, FlowTOTPSetup, ForUser(s.Account().ID), s.Agent(), &TOTPSetupState{Key: k})
	if errors.Is(err, ErrAccountGone) {
		return auth.TOTPKey{}, http.Cookie{}, &UnauthenticatedError{}
	}
	if err != nil {
		return auth.TOTPKey{}, http.Cookie{}, err
	}
	return k, c, nil
}

// ceremonyUnderWay reports whether prev, the browser's flow, names a
// passkey's ceremony of the account user that is live and unspent.
func (e *Enrolment) ceremonyUnderWay(ctx context.Context, prev auth.Token, user auth.UserID) (bool, error) {
	f, live, err := e.flows.Load(ctx, prev, FlowPasskey)
	if err != nil || !live || f.Spent {
		return false, err
	}
	owner, mine := f.User()
	return mine && owner == user, nil
}

// resumable reports whether s may take up st, a set-up of its account's
// app: a full session only one that the sign-in and security page began,
// after the account's current credential, so that a session that began a
// set-up before it proved its second factor never takes it up once it
// has, without that credential; any other session, whatever began it.
func resumable(s Session, st *TOTPSetupState) bool {
	return s.Scope() != account.ScopeFull || st.CredentialChecked
}

// setupOf returns f's state as the set-up of an app for user, or false
// when f is of another account, or none.
func setupOf(f Flow, user auth.UserID) (*TOTPSetupState, bool) {
	st, ok := f.State.(*TOTPSetupState)
	owner, mine := f.User()
	return st, ok && st != nil && mine && owner == user
}

// ConfirmTOTP confirms the set-up that flow names, of s's account, with
// code: when it is the key's code for the step now is in, or the one
// before, as auth.CheckTOTP says, it keeps that code's step and drift in
// the set-up, so that Finish makes the key active with them and the code
// never signs in, and, for an account that has a password, makes the set
// of recovery codes the set-up shows until Finish. Nothing is active
// yet. A wrong code is *InvalidError of FieldCode with Wrong, which changes
// nothing and counts no failure: its user has the key on the page.
//
// It claims the flow first, in the transaction that decides and saves,
// so that of two confirmations at once the second finds the first's, and
// a confirmed set-up is confirmed again with no change.
//
// When the set-up asks for it, as TOTPSetup.AsksPassword says, current is
// the account's current password, as it was typed, from the browser whose
// device cookie is device: SignIn's throttle judges it, and it is checked
// outside the transaction, as a sign-in's password is; a wrong one counts
// a failure and is *InvalidError of FieldCurrentPassword with Wrong, one held
// back a *RateLimitedError, and the transaction then holds the account to the
// password checked: one changed since is answered as a wrong one, its
// failure counted. Otherwise current is not read.
//
// It returns ErrFlowGone when flow names no live set-up of the account;
// setUpAlready's *ConflictError, before the transaction and again inside it,
// when s may only enrol and its account holds a second factor already,
// which another of its sessions set up; and the gate's errors.
func (e *Enrolment) ConfirmTOTP(ctx context.Context, s Session, flow auth.Token, code auth.Code, current string,
	device DeviceCookie,
) error {
	if err := e.gate(s); err != nil {
		return err
	}
	if err := e.totpAllowed(s); err != nil {
		return err
	}
	asks, err := e.asksPassword(ctx, s)
	if err != nil {
		return err
	}
	var checked auth.Hash
	if asks {
		if checked, err = e.signIn.checkCurrent(ctx, s, current, device); err != nil {
			return err
		}
	}
	user, _ := s.User()
	err = inTx(ctx, e.store, func(q *storedb.Queries, _ *opLog) error {
		claim, st, err := e.claimSetup(ctx, q, flow, user)
		if err != nil {
			return err
		}
		if !resumable(s, st) {
			return ErrFlowGone
		}
		a, found, err := accountIn(ctx, q, e.ways, user)
		switch {
		case err != nil:
			return err
		case !found:
			return ErrFlowGone
		}
		if err := stillLacks(s, a); err != nil {
			return err
		}
		if asks {
			if err := e.signIn.passCurrent(ctx, q, a, checked, device); err != nil {
				return err
			}
		}
		return e.confirmTOTPSave(ctx, q, claim, st, a, code)
	})
	return e.signIn.countChanged(ctx, s.Account(), device, err)
}

// confirmTOTPSave saves, through q, the claimed set-up st of a's app as
// code confirms it: as it is when it is confirmed already; with code's
// step and drift, and, for an account that has a password, a new set of
// recovery codes, when code is right; and *InvalidError of FieldCode with
// Wrong, saving nothing, when it is not.
func (e *Enrolment) confirmTOTPSave(ctx context.Context, q *storedb.Queries, claim Claimed, st *TOTPSetupState,
	a account.Account, code auth.Code,
) error {
	if st.Confirmed {
		return e.flows.SaveClaimed(ctx, q, claim, st)
	}
	step, drift, ok := auth.CheckTOTP(st.Key, code, e.clock(), 0)
	if !ok {
		return &InvalidError{Field: FieldCode, Reason: Wrong}
	}
	confirmed := &TOTPSetupState{
		Key: st.Key, Confirmed: true, Used: step, Drift: drift, CredentialChecked: st.CredentialChecked,
	}
	if a.Methods.Password {
		var err error
		if confirmed.Codes, err = e.creds.NewRecoverySet(); err != nil {
			return err
		}
	}
	return e.flows.SaveClaimed(ctx, q, claim, confirmed)
}

// claimSetup claims the set-up of an app that flow names, of the account
// user, through q, and returns the claim and its state; ErrFlowGone when
// flow names none that is live and unspent, or names another account's.
func (e *Enrolment) claimSetup(ctx context.Context, q *storedb.Queries, flow auth.Token, user auth.UserID) (Claimed,
	*TOTPSetupState, error,
) {
	claim, won, err := e.flows.Claim(ctx, q, flow, FlowTOTPSetup)
	if err != nil {
		return Claimed{}, nil, err
	}
	if !won {
		return Claimed{}, nil, ErrFlowGone
	}
	sf, ok, err := e.flows.read(ctx, q, flow.Digest(), FlowTOTPSetup)
	if err != nil {
		return Claimed{}, nil, err
	}
	st, mine := setupOf(sf.flow, user)
	if !ok || !mine {
		return Claimed{}, nil, ErrFlowGone
	}
	return claim, st, nil
}

// Codes returns the recovery codes of the set-up that flow names, of s's
// account, once a code has confirmed it: the same set each time, until
// Finish makes them active, and none for an account with no password.
// It returns ErrFlowGone when flow names no such set-up that is live,
// confirmed and unfinished; setUpAlready's *ConflictError when s may only
// enrol and its account holds a second factor already; and the gate's
// errors.
func (e *Enrolment) Codes(ctx context.Context, s Session, flow auth.Token) ([]auth.RecoveryCode, error) {
	if err := e.gate(s); err != nil {
		return nil, err
	}
	if err := e.totpAllowed(s); err != nil {
		return nil, err
	}
	user, _ := s.User()
	f, live, err := e.flows.Load(ctx, flow, FlowTOTPSetup)
	if err != nil {
		return nil, err
	}
	st, mine := setupOf(f, user)
	if !live || f.Spent || !mine || !st.Confirmed || !resumable(s, st) {
		return nil, ErrFlowGone
	}
	return slices.Clone(st.Codes), nil
}

// Finish ends the set-up that flow names, of s's account, once a code
// has confirmed it, and saved says the codes are saved, when there are
// any: in one transaction, it makes the key active, with the step and
// drift of the code that confirmed it, and the codes, in place of any
// the account had; records method-added for the app, recovery-codes-made
// for the codes, and recovery-completed after a recovery; then marks the
// account as set up, so that a first enrolment raises no notice, and one
// by an account set up before raises one; gives the browser, whose device
// cookie is device, a new device cookie for the account, and marks the
// account's first sign-in, if it had none, so that a later sign-in from
// another browser is told of; and spends the flow. Then:
//   - for an account whose application is waiting, s ends, and the result
//     is *Waiting;
//   - for a session that a one-time link started, s ends too, and the
//     result is *SignInNext, with the device cookie: the browser signs in
//     with what it has just set up, as OWASP's Forgot Password cheat
//     sheet asks that a link sign no one in;
//   - for an active account, s gets a new ID, in place, proving what the
//     account now holds: a session that may only enrol, as a password,
//     then a code, or the provider, then a code, with a step-up now when
//     its first factor is fresh too, as stepUpOf says, and its step-up
//     kept otherwise; a session after a recovery, as recovered, with no
//     step-up, so that
//     what else needs one needs the new factor; and a full session as it
//     was; the result is *SignedIn, with the new cookie and the device
//     cookie.
//
// It returns:
//   - *AlreadyDone for a flow that another submit of Finish has spent;
//   - *InvalidError of FieldCodesSaved with Required when the set-up holds
//     codes and saved is not CodesSavedTicked, which changes nothing, so
//     that the page shows the same codes again;
//   - ErrFlowGone when flow names no such set-up, live and confirmed;
//   - setUpAlready's *ConflictError, before the transaction and again inside
//     it, when s may only enrol and its account holds a second factor
//     already, which another of its sessions set up;
//   - *UnauthenticatedError when the account was turned off, or s ended,
//     meanwhile;
//   - and the gate's errors.
func (e *Enrolment) Finish(ctx context.Context, s Session, flow auth.Token, saved CodesSaved, device DeviceCookie) (Result,
	error,
) {
	if err := e.gate(s); err != nil {
		return nil, err
	}
	if err := e.totpAllowed(s); err != nil {
		return nil, err
	}
	user, _ := s.User()
	var r Result
	err := inTx(ctx, e.store, func(q *storedb.Queries, ops *opLog) error {
		claim, st, err := e.claimSetup(ctx, q, flow, user)
		if errors.Is(err, ErrFlowGone) {
			// A finish sent twice: the first spent the flow.
			sf, ok, rerr := e.flows.read(ctx, q, flow.Digest(), FlowTOTPSetup)
			if _, mine := setupOf(sf.flow, user); rerr == nil && ok && mine && sf.flow.Spent {
				r = &AlreadyDone{}
				return nil
			}
			return errors.Join(err, rerr)
		}
		switch {
		case err != nil:
			return err
		case !st.Confirmed, !resumable(s, st):
			return ErrFlowGone
		case len(st.Codes) > 0 && saved != CodesSavedTicked:
			return &InvalidError{Field: FieldCodesSaved, Reason: Required}
		}
		if r, err = e.finish(ctx, q, ops, s, st, device); err != nil {
			return err
		}
		return e.flows.Spend(ctx, q, claim)
	})
	if err != nil {
		return nil, err
	}
	return r, nil
}

// finish is Finish's change, inside the transaction q runs in, for s,
// with the confirmed set-up st.
func (e *Enrolment) finish(ctx context.Context, q *storedb.Queries, ops *opLog, s Session, st *TOTPSetupState,
	device DeviceCookie,
) (Result, error) {
	user, _ := s.User()
	a, ok, err := accountIn(ctx, q, e.ways, user)
	switch {
	case err != nil:
		return nil, err
	case !ok:
		return nil, &UnauthenticatedError{}
	}
	switch admit := a.Admission(); admit {
	case account.AdmitActive, account.AdmitPending:
	case account.AdmitDisabled:
		return nil, &UnauthenticatedError{}
	default:
		return nil, fmt.Errorf("the account %d has the state %d, which app.Enrolment does not know, %s", a.ID, a.State, bug)
	}
	if err := stillLacks(s, a); err != nil {
		return nil, err
	}
	m, su, err := provenBy(s, a, e.clock())
	if err != nil {
		return nil, err
	}
	if err := e.creds.activateTOTP(ctx, q, a.ID, st.Key, st.Used, st.Drift); err != nil {
		return nil, err
	}
	return enrolEnd{creds: e.creds, log: e.log, throttle: e.throttle, sessions: e.sessions}.enrolled(ctx, q, ops, s, a,
		enrolledWith{factor: auth.FactorTOTP, codes: st.Codes, method: m, stepUp: su, now: e.clock()}, device)
}

// enrolEnd is what the end of an enrolment writes through: the
// credentials, the security log, the throttle and the sessions.
type enrolEnd struct {
	creds    *Credentials
	log      *SecurityLog
	throttle *Throttle
	sessions *Sessions
}

// enrolledWith is how an enrolment ends: the factor it set up, the
// recovery codes it keeps, none for a set it does not replace, the method
// its session is signed in with after it and its step-up, and the time.
type enrolledWith struct {
	factor auth.Factor
	codes  []auth.RecoveryCode
	method auth.Method
	stepUp StepUpMark
	now    time.Time
}

// enrolled ends the enrolment of s, a session of a, as the transaction q
// runs in reads it, whose factor w names is set up already, as w says: it
// keeps w's codes as the account's recovery codes, when there are any, and
// deletes those an account with no password keeps, which serve nothing;
// records the factor added, the codes made and, after a recovery, the
// recovery completed, before it marks the account set up, so that a first
// enrolment is no change to warn of; gives an active account its first
// blog, when it has none (giveFirstBlog); records that the browser, as device
// names it, has signed in to the account; and answers *Waiting for a
// pending account, whose session ends, *SignInNext for a session a link
// began, which ends too, and otherwise *SignedIn, s given a new ID, signed
// in with w's method.
func (e enrolEnd) enrolled(ctx context.Context, q *storedb.Queries, ops *opLog, s Session, a account.Account,
	w enrolledWith, device DeviceCookie,
) (Result, error) {
	events, err := e.enrolledEvents(ctx, q, s, a, w)
	if err != nil {
		return nil, err
	}
	log := e.log.in(q, ops)
	for _, ev := range events {
		ev.Actor, ev.Agent = ActorAccount, s.Agent()
		if err := log.record(ctx, a.ID, ev); err != nil {
			return nil, err
		}
	}
	if _, err := q.MarkEnrolled(ctx, storedb.MarkEnrolledParams{Now: w.now.UnixMilli(), ID: int64(a.ID)}); err != nil {
		return nil, fmt.Errorf("the account cannot be marked as set up in the database: %w", err)
	}
	// An active account is set up now, if it was not before: its first
	// blog comes with it. A pending one gets its blog when it is approved.
	if err := giveFirstBlog(ctx, q, e.sessions.rnd, a, w.now); err != nil {
		return nil, err
	}
	fresh, _, err := e.throttle.succeed(ctx, q, a.ID, device)
	if err != nil {
		return nil, err
	}
	// The browser that set the account up has signed in to it, as its
	// device row says: a later sign-in from another is told of.
	if _, err := markFirstSignIn(ctx, q, a.ID, w.now); err != nil {
		return nil, err
	}
	if a.Admission() == account.AdmitPending {
		if err := e.sessions.destroyIn(ctx, q, ops, s, endAwaitingApproval); err != nil {
			return nil, err
		}
		return &Waiting{Session: e.sessions.Clear(), Device: fresh}, nil
	}
	if s.fromLink() {
		if err := e.sessions.destroyIn(ctx, q, ops, s, endSetUpFromLink); err != nil {
			return nil, err
		}
		return &SignInNext{Session: e.sessions.Clear(), Device: fresh}, nil
	}
	c, err := e.sessions.rotate(ctx, q, ops, s, w.method, w.stepUp)
	if errors.Is(err, ErrSessionGone) {
		return nil, &UnauthenticatedError{}
	}
	if err != nil {
		return nil, err
	}
	return &SignedIn{Session: c, Device: fresh, Scope: a.Scope(w.method)}, nil
}

// enrolledEvents keeps, through q, what the factor w set up changes beside
// it: the recovery codes w made, in place of the account's, or, for an
// account with no password, none; and a recovery's end, for a session
// that recovers. It returns the events enrolled records, in order, before
// their actor and agent.
func (e enrolEnd) enrolledEvents(ctx context.Context, q *storedb.Queries, s Session, a account.Account,
	w enrolledWith,
) ([]Event, error) {
	events := []Event{{Kind: EventMethodAdded, Factor: w.factor}}
	switch {
	case len(w.codes) > 0:
		if err := e.creds.replaceRecoveryCodes(ctx, q, a.ID, w.codes); err != nil {
			return nil, err
		}
		events = append(events, Event{Kind: EventRecoveryCodesMade})
	case !a.Methods.Password:
		// A recovery code stands in for the code beside a password: with
		// none, as after a reset that took it, the codes kept are of no use.
		if err := q.DeleteRecoveryCodes(ctx, int64(a.ID)); err != nil {
			return nil, fmt.Errorf("the account's recovery codes cannot be deleted from the database: %w", err)
		}
	}
	if s.Scope() == account.ScopeRecover {
		events = append(events, Event{Kind: EventRecoveryCompleted})
		// A passkey records its own when it is stored.
		if w.factor == auth.FactorTOTP {
			if err := markTOTPRecovered(ctx, q, a.ID, w.now); err != nil {
				return nil, err
			}
		}
	}
	return events, nil
}

// provenBy returns the method s proves once a, as it is now, has set up
// its app, at now, and what becomes of its step-up: for a session that
// may only enrol, a password then a code, or the provider then a code,
// with the step-up stepUpOf gives; for a session after a recovery,
// recovered, with no step-up; and for a full session, its own method and
// step-up. An account that may only enrol and has neither a password nor
// a provider has nothing for the app to stand beside: a *ConflictError.
func provenBy(s Session, a account.Account, now time.Time) (auth.Method, StepUpMark, error) {
	switch scope := s.Scope(); scope {
	case account.ScopeEnrol:
		switch {
		case a.Methods.Password:
			return auth.MethodPasswordTOTP, stepUpOf(s, now), nil
		case a.Methods.Providers > 0:
			return auth.MethodProviderTOTP, stepUpOf(s, now), nil
		}
		return 0, 0, fmt.Errorf("the account %d has neither a password nor a provider for its app to stand beside: %w",
			a.ID, &ConflictError{})
	case account.ScopeRecover:
		return auth.MethodRecovered, StepUpNone, nil
	case account.ScopeFull:
		return s.Method(), StepUpKept, nil
	default:
		return 0, 0, fmt.Errorf("a session has the scope %d, which app.Enrolment does not know, %s", scope, bug)
	}
}

// ProveTOTP proves the second factor of s, a session that may only enrol,
// whose account has every factor it needs, as View offers ChooseProve
// for: code, a code from its app or one of its recovery codes, as web
// parsed it. It goes through SignIn's throttle and check of a code, as a
// sign-in's second step does, and returns what that comes to:
//   - *Throttled when the failures before it hold it back;
//   - *InvalidError of FieldCode with Wrong for a code that is not right, a
//     failure counted on the throttle's counter that judged it;
//   - for the right code, *SignedIn: s gets a new ID, in place, signed
//     in with a password and the code, stepped up now, or, for a
//     recovery code, which the step spends, with the password and the
//     recovery code, a session that may only set up a new second factor,
//     telling every session of the account; the browser, whose device
//     cookie is device, a new device cookie; and the browser's set-up,
//     flow, its flow cookie's, ended, as Flows.endSetUp says.
//
// It returns *ForbiddenError for any other session, and for a session that a
// one-time link started, which signs no one in; and the gate's errors.
func (e *Enrolment) ProveTOTP(ctx context.Context, s Session, code SecondCode, device DeviceCookie, flow auth.Token) (Result,
	error,
) {
	if err := e.gate(s); err != nil {
		return nil, err
	}
	if s.Scope() != account.ScopeEnrol || s.fromLink() {
		return nil, &ForbiddenError{}
	}
	if ok, err := offered(s, e.ways, ChooseProve); err != nil {
		return nil, err
	} else if !ok {
		return nil, &ForbiddenError{}
	}
	return e.signIn.prove(ctx, s, code, device, flow)
}
