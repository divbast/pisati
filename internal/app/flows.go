// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
	"unicode/utf8"

	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// The lifetimes of the flows, from their start: past it, a flow loads as
// none, and Sweep deletes it.
const (
	// SecondStepLifetime is how long the second step of a sign-in waits
	// for its code: 5 minutes.
	SecondStepLifetime = 5 * time.Minute
	// TOTPSetupLifetime is how long the set-up of an authenticator app
	// waits to be finished: 30 minutes, time to find a phone and an app.
	TOTPSetupLifetime = 30 * time.Minute
	// PasskeyLifetime is how long a passkey ceremony waits for the
	// browser: 5 minutes, which is the ceremony's WebAuthn timeout too.
	PasskeyLifetime = 5 * time.Minute
	// ProviderLifetime is how long a sign-in with the OIDC provider waits
	// for the provider's answer: 10 minutes.
	ProviderLifetime = 10 * time.Minute
	// NewCodesLifetime is how long a new set of recovery codes waits to be
	// saved: 30 minutes, as long as an app's set-up waits for its last
	// step, the same codes page.
	NewCodesLifetime = TOTPSetupLifetime
	// InviteStepLifetime is how long the invites page's step holds a new
	// invite's link for the page to show it once: 30 minutes, as long as
	// a new set of recovery codes waits to be saved.
	InviteStepLifetime = 30 * time.Minute
)

// ErrFlowGone is a flow that a token no longer names for what was asked:
// there is none, it was replaced by the browser's next one, it has
// expired, it is of another kind, or, for Save, it is spent; or, for Fail
// and Spend, a claim that no longer holds.
var ErrFlowGone = errors.New("the flow has ended, or another has replaced it")

// ErrAccountGone is a flow asked for an account that no longer exists, as
// one deleted while its sign-in was under way: Start starts none.
var ErrAccountGone = errors.New("the account has gone")

// FlowKind is what a flow is for, which sets its lifetime and the state it
// holds. String spells each as the database holds it. The zero FlowKind
// is none, which no flow has.
type FlowKind uint8

// The kinds of flow.
const (
	// FlowSecondStep is the second step of a sign-in: the TOTP or recovery
	// code after the first factor, held in a SecondStepState.
	FlowSecondStep FlowKind = iota + 1
	// FlowTOTPSetup is the set-up of an authenticator app, held in a
	// TOTPSetupState until the user confirms the codes are saved.
	FlowTOTPSetup
	// FlowPasskey is a passkey ceremony.
	FlowPasskey
	// FlowProvider is a sign-in with the OIDC provider.
	FlowProvider
	// FlowNewCodes is a new set of recovery codes, made from the sign-in
	// and security page, held in a NewCodesState until the user confirms
	// they are saved.
	FlowNewCodes
	// FlowProviderAccount is a first sign-in with the OIDC provider that
	// the provider proved, waiting for its visitor to choose a username,
	// held in a ProviderAccountState.
	FlowProviderAccount
	// FlowInvite is the step of the invites page: the page's form, from
	// the page that shows it, then the invite the form made, held in an
	// InviteState until the page shows its link, once.
	FlowInvite
)

// String returns k as the database spells it, as in second-step; "" for
// the zero FlowKind and any value that is not one of the constants.
func (k FlowKind) String() string {
	switch k {
	case FlowSecondStep:
		return "second-step"
	case FlowTOTPSetup:
		return "totp-setup"
	case FlowPasskey:
		return "passkey"
	case FlowProvider:
		return "provider"
	case FlowNewCodes:
		return "new-codes"
	case FlowProviderAccount:
		return "provider-account"
	case FlowInvite:
		return "invite"
	}
	return ""
}

// Lifetime returns how long a flow of kind k lives from its start; 0 for
// the zero FlowKind and any value that is not one of the constants.
func (k FlowKind) Lifetime() time.Duration {
	switch k {
	case FlowSecondStep:
		return SecondStepLifetime
	case FlowTOTPSetup:
		return TOTPSetupLifetime
	case FlowPasskey:
		return PasskeyLifetime
	case FlowProvider:
		return ProviderLifetime
	case FlowNewCodes:
		return NewCodesLifetime
	case FlowProviderAccount:
		return ProviderLifetime
	case FlowInvite:
		return InviteStepLifetime
	}
	return 0
}

// FirstFactor is what a sign-in proved before its second step. String
// spells each as a flow's state holds it. The zero FirstFactor is none.
type FirstFactor uint8

// The first factors.
const (
	// FirstPassword is the account's password.
	FirstPassword FirstFactor = iota + 1
	// FirstProvider is a sign-in with the OIDC provider.
	FirstProvider
)

// String returns f as a flow's state spells it, as in password; "" for
// the zero FirstFactor and any value that is not one of the constants.
func (f FirstFactor) String() string {
	switch f {
	case FirstPassword:
		return "password"
	case FirstProvider:
		return "provider"
	}
	return ""
}

// TakesRecoveryCode reports whether a second step after f takes a
// recovery code in place of the TOTP code: only after FirstPassword, as
// a recovery code stands in for the second factor of a password, never
// for anything else.
func (f FirstFactor) TakesRecoveryCode() bool {
	return f == FirstPassword
}

// FlowState is what a flow holds between the requests of its steps:
// *SecondStepState, *TOTPSetupState, *NewCodesState, *PasskeyState,
// *ProviderState, *ProviderAccountState or *InviteState.
// Each is a pointer type, so a value of the struct alone is no FlowState.
// Flows seals it with the keyring, with each secret whole, and Load gives
// it back as it was saved.
//
//sumtype:decl
type FlowState interface {
	flowState()
}

// SecondStepState is the state of a FlowSecondStep: what the sign-in has
// proved so far, and, once the browser has asked to give a passkey of the
// account in place of a code, that ceremony's data, its challenge among
// it; the zero SessionData before. Data with no challenge is none, and is
// not kept.
type SecondStepState struct {
	First   FirstFactor
	Passkey webauthn.SessionData
}

// TOTPSetupState is the state of a FlowTOTPSetup: the key being set up,
// and, once a code has confirmed it, Confirmed, Used and Drift, the step
// and the drift of that code, as auth.CheckTOTP found them, which the key
// is made active with, so that the code never signs in, and the set of
// recovery codes made for it, which nothing makes active until the user
// says they are saved. Codes is empty, or a whole set of
// auth.RecoveryCodesPerSet, and is empty until Confirmed: a confirmed
// set-up may have none, as an account with no password gets no recovery
// codes. Used is above 0 once Confirmed and 0 before, and Drift is
// auth.DriftBehind or auth.DriftNone, and DriftNone before.
// CredentialChecked is whether the set-up began on the sign-in and
// security page, after the account's current credential was checked
// there: a full session takes up no other set-up.
type TOTPSetupState struct {
	Key               auth.TOTPKey
	Codes             []auth.RecoveryCode
	Confirmed         bool
	Used              auth.Step
	Drift             auth.Drift
	CredentialChecked bool
}

// NewCodesState is the state of a FlowNewCodes: a whole set of
// auth.RecoveryCodesPerSet recovery codes, which nothing makes active
// until the user says they are saved, so that the account's old codes
// work until then.
type NewCodesState struct {
	Codes []auth.RecoveryCode
}

// PasskeyPurpose is what a passkey ceremony is for. String spells each
// as a flow's state holds it. The zero PasskeyPurpose is none, which no
// ceremony has.
type PasskeyPurpose uint8

// The purposes of a passkey ceremony.
const (
	// PasskeySignIn is a sign-in with a passkey alone, by a browser that
	// names no account: the passkey it gives says which.
	PasskeySignIn PasskeyPurpose = iota + 1
	// PasskeyAdd is a new passkey for the account of the session that
	// asked for it.
	PasskeyAdd
	// PasskeyStepUp is a passkey of the account of the session that asked
	// for it: a step-up, the proof a session that may only enrol gives of
	// its account's passkey, or the current credential that a change of
	// an account with neither a password nor an app asks for.
	PasskeyStepUp
)

// String returns p as a flow's state spells it, as in sign-in; "" for
// the zero PasskeyPurpose and any value that is not one of the
// constants.
func (p PasskeyPurpose) String() string {
	switch p {
	case PasskeySignIn:
		return "sign-in"
	case PasskeyAdd:
		return "add"
	case PasskeyStepUp:
		return "step-up"
	}
	return ""
}

// PasskeyState is the state of a FlowPasskey: what the ceremony is for,
// and its data, as go-webauthn keeps it between the options it sends the
// browser and the response it checks, its challenge among it. An add may
// also be:
//   - CredentialChecked, begun on the sign-in and security page after the
//     account's current credential, which a full session takes up no
//     other add for; its Data is the zero SessionData until the browser
//     asks for the ceremony's options;
//   - waiting on its codes: after a sign-in with a recovery code, the
//     passkey made, Made, with its Name, kept until the user says the new
//     set of recovery codes Codes is saved, which then makes both active.
//
// Codes is empty, or a whole set of auth.RecoveryCodesPerSet, exactly
// when Made holds a credential.
type PasskeyState struct {
	Data              webauthn.SessionData
	Purpose           PasskeyPurpose
	CredentialChecked bool
	Made              webauthn.Credential
	Name              account.PasskeyName
	Codes             []auth.RecoveryCode
}

// waiting reports whether s holds a passkey made that waits on its
// codes.
func (s *PasskeyState) waiting() bool {
	return len(s.Made.ID) > 0
}

// ProviderState is the state of a FlowProvider: what the flow is for;
// the state, the nonce and the PKCE verifier the authorize request was
// made with, each 43 characters of base64url; when it began, which a
// step-up's auth_time is judged by; the invite it began with, the zero
// Token for none, which a sign-in alone may hold; Next, the page the
// browser goes to once it is done, "" for none, which the caller gave
// and reads back as it gave it; and CredentialChecked, whether a link
// began after the account's current credential was checked, as a link
// alone may and must.
type ProviderState struct {
	Purpose                ProviderPurpose
	State, Nonce, Verifier string
	Started                time.Time
	Invite                 auth.Token
	Next                   string
	CredentialChecked      bool
}

// ProviderAccountState is the state of a FlowProviderAccount: a first
// sign-in with the provider that the provider proved, waiting for its
// visitor to choose a username, and, where the site's sign-up needs it,
// to write its application's note: the issuer and the subject the
// provider named, whether its token asserted a second factor, the invite
// the sign-in began with, the zero Token for none, the username the
// provider suggested, as it parsed, the zero Username for none, and Next,
// as a ProviderState holds it.
type ProviderAccountState struct {
	Issuer, Subject string
	MFA             account.ProviderMFA
	Invite          auth.Token
	Suggested       account.Username
	Next            string
}

// InviteState is the state of a FlowInvite: Made, the token of the
// invite the page's form made, the zero Token until it has made one. The
// token is held, sealed, only until the page shows the invite's link.
type InviteState struct {
	Made auth.Token
}

func (*SecondStepState) flowState()      {}
func (*TOTPSetupState) flowState()       {}
func (*NewCodesState) flowState()        {}
func (*PasskeyState) flowState()         {}
func (*ProviderState) flowState()        {}
func (*ProviderAccountState) flowState() {}
func (*InviteState) flowState()          {}

// Each variant is a FlowState as a pointer, and only as one.
var (
	_ FlowState = (*SecondStepState)(nil)
	_ FlowState = (*TOTPSetupState)(nil)
	_ FlowState = (*NewCodesState)(nil)
	_ FlowState = (*PasskeyState)(nil)
	_ FlowState = (*ProviderState)(nil)
	_ FlowState = (*ProviderAccountState)(nil)
	_ FlowState = (*InviteState)(nil)
)

// flowOwner is whether a FlowFor names an account. The zero flowOwner is
// unspecified.
type flowOwner uint8

const (
	// ownedByUser is a flow of an account.
	ownedByUser flowOwner = iota + 1
	// ownedByNoUser is a flow with no account yet.
	ownedByNoUser
)

// FlowFor is whom a flow is for: an account, ForUser, or none yet,
// ForNoUser, as a sign-in with a passkey or the OIDC provider begins.
// The zero FlowFor says neither, and Start refuses it. FlowFors compare
// with ==.
type FlowFor struct {
	user  auth.UserID
	owner flowOwner
}

// ForUser returns the FlowFor of the account user, which Start takes only
// for a positive user of an account that exists.
func ForUser(user auth.UserID) FlowFor {
	return FlowFor{user: user, owner: ownedByUser}
}

// ForNoUser returns the FlowFor of a flow with no account yet.
func ForNoUser() FlowFor {
	return FlowFor{owner: ownedByNoUser}
}

// User returns the account w names, or false when it names none: for
// ForNoUser and the zero FlowFor.
func (w FlowFor) User() (auth.UserID, bool) {
	if w.owner != ownedByUser {
		return 0, false
	}
	return w.user, true
}

// check returns an error for the zero FlowFor, and for a ForUser of a
// user that is not positive.
func (w FlowFor) check() error {
	switch w.owner {
	case ownedByUser:
		if w.user <= 0 {
			return fmt.Errorf("the flow is for the user ID %d, which is not above 0", w.user)
		}
		return nil
	case ownedByNoUser:
		return nil
	}
	return errors.New("the flow is for no one: it was given the zero FlowFor")
}

// column returns w as the flows table's user_id holds it: NULL for no
// account.
func (w FlowFor) column() sql.NullInt64 {
	user, ok := w.User()
	return sql.NullInt64{Int64: int64(user), Valid: ok}
}

// Flow is a flow as Load finds it: its state, how many failed attempts
// Fail has counted on it, and whether it is spent, by a submit that
// claimed it or by the success it was for. A spent flow is kept until it
// expires, so that a second submit is told apart from a stale one.
type Flow struct {
	State    FlowState
	Attempts int
	Spent    bool
	// who is whom the flow is for, as its sealed state says, which Load
	// has checked against the row.
	who FlowFor
}

// User returns the account the flow is for, or false for a flow with none
// yet.
func (f Flow) User() (auth.UserID, bool) {
	return f.who.User()
}

// Claimed is a flow that one submit claimed with Claim, and holds still:
// the proof Fail, Spend and SaveClaimed ask for, so that only the winner
// of a claim counts a failure, spends the flow or changes its state. Its
// fields are unexported, so a Claimed comes from Claim alone. The zero
// Claimed is no claim: Fail, Spend and SaveClaimed refuse it. A Claimed
// is used once, within the transaction whose Claim won it: it is never
// kept past that transaction, and never given to Fail after Spend.
type Claimed struct {
	// id is the flow's row, and at the time the claim marked it spent at,
	// which the row keeps while the claim holds.
	id, at int64
	// digest is the SHA-256 of the flow's token, and kind its kind, as
	// its sealed state names them.
	digest auth.Digest
	kind   FlowKind
}

// Flows keeps each browser's flow: the state of a sign-in or a set-up
// between the requests of its steps, in the database, named by a cookie
// that holds its token. The token is an auth.Token, 256 bits from the
// random source, and only its SHA-256 is stored, with the flow's kind,
// its account, the failed attempts on it, when it was spent, and its
// state, sealed with the keyring for FlowField in its row. The sealed
// state names the flow's kind, account and token's SHA-256 too, and a
// flow whose row disagrees with them is refused: a row moved to another
// account or another token opens as no flow of theirs. A browser has one
// flow at a time: Start replaces the one before.
//
// A submit that checks a code, or ends a ceremony, does it in one write
// transaction, through the Queries it runs: it claims the flow first,
// with Claim; only the winner checks the credential, with
// Credentials.CheckTOTP or UseRecoveryCode in the same transaction; and
// the same transaction then holds the outcome. On success, the session,
// the events and Spend; on failure, Fail, which gives the claim back
// until the limit. The transaction holds the database's write lock from
// its start, so a second submit of the same code waits for it, then finds
// the flow spent, and counts no failure.
//
// The cookie is set as every cookie of Pisati's is (HttpOnly,
// SameSite=Lax, Path=/, no Domain): __Host-flow and Secure over
// https, and pisati-flow over plain http on localhost, for development.
// It lives as long as its flow.
//
// Its methods are safe for concurrent use. The zero Flows has no
// database: its methods return an error.
type Flows struct {
	store  *store.Store
	keys   *crypto.Keyring
	log    *SecurityLog
	cookie cookieSpec
	clock  func() time.Time
	rnd    io.Reader
}

// NewFlows returns the Flows kept in s, sealing their states with k,
// raising in log the notices their sweep calls for, reading the time from
// clock, and drawing tokens from rnd, which must be safe for concurrent
// use, as crypto/rand's Reader is. Its cookie is named, and Secure or not,
// as Flows describes for base's scheme. It returns an error for a store
// Open did not return, a nil keyring, clock or rnd, a SecurityLog that
// NewSecurityLog did not make, or the zero base.
func NewFlows(s *store.Store, k *crypto.Keyring, log *SecurityLog, base config.BaseURL, clock func() time.Time,
	rnd io.Reader,
) (*Flows, error) {
	var errs []error
	if s.DB() == nil {
		errs = append(errs, errors.New("app.NewFlows was given a store that store.Open did not return, "+bug))
	}
	if k == nil {
		errs = append(errs, errors.New("app.NewFlows was given no keyring, "+bug))
	}
	if log.Made() != nil {
		errs = append(errs, errors.New("app.NewFlows was given no SecurityLog that app.NewSecurityLog made, "+bug))
	}
	if base == (config.BaseURL{}) {
		errs = append(errs, errors.New("app.NewFlows was given no base URL (the zero BaseURL), "+bug))
	}
	if clock == nil {
		errs = append(errs, errors.New("app.NewFlows was given no clock, "+bug))
	}
	if rnd == nil {
		errs = append(errs, errors.New("app.NewFlows was given no random source, "+bug))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &Flows{store: s, keys: k, log: log, cookie: newCookieSpec(base, flowStem), clock: clock, rnd: rnd}, nil
}

// Made returns nil for Flows that NewFlows made, and an error for any
// other, the zero Flows and a nil one among them, whose methods can do
// nothing: as a caller wiring it up checks.
func (f *Flows) Made() error {
	if f == nil || f.store == nil {
		return errors.New("app.Flows was used without app.NewFlows, " + bug)
	}
	return nil
}

// CookieName returns the name of the flow cookie: __Host-flow over
// https, and pisati-flow over plain http on localhost. It is "" for the
// zero Flows.
func (f *Flows) CookieName() string {
	if f == nil {
		return ""
	}
	return f.cookie.name
}

// Clear returns a cookie that expires the flow cookie at once: of the same
// name and attributes, empty and with a Max-Age below 0. It touches no
// database.
func (f *Flows) Clear() http.Cookie {
	if f == nil {
		return cookieSpec{}.cookie("", -1)
	}
	return f.cookie.cookie("", -1)
}

// Start starts a flow of kind k for who, from the browser and system
// agent, holding st, and returns its cookie, with Max-Age the kind's
// lifetime. When the flow it replaces was a second step after a right
// password that never came to its code, and this one is not a second
// step for the same account, it raises NoticeSecondStepFailed for that
// step's account, as Sweep would have, in the same transaction. It
// replaces this browser's
// flow: prev is the token of the flow cookie the request came with, whose
// flow it deletes, of whatever kind, in the same transaction; the zero
// Token, for a request with no flow cookie, deletes none. The state is
// sealed for the new row, with the kind, who and the token's SHA-256,
// and the row is inserted and sealed in one transaction.
//
// A ForUser of an account that no longer exists, as one deleted while its
// sign-in was under way, is ErrAccountGone, and starts nothing. A st that
// is not of kind k, or that breaks its variant's rules, the zero FlowFor,
// and a ForUser of a user that is not positive, are each a bug, and an
// error; so is an agent whose browser or system is not one of auth's,
// and a random source that fails.
func (f *Flows) Start(ctx context.Context, prev auth.Token, k FlowKind, who FlowFor, agent auth.Agent, st FlowState) (http.Cookie,
	error,
) {
	if err := f.Made(); err != nil {
		return http.Cookie{}, err
	}
	var c http.Cookie
	if err := inTx(ctx, f.store, func(q *storedb.Queries, ops *opLog) error {
		var err error
		c, err = f.start(ctx, q, ops, prev, k, who, agent, st)
		return err
	}); err != nil {
		return http.Cookie{}, err
	}
	return c, nil
}

// start is Start inside the transaction q runs in, whose operator's
// records ops holds, so that a caller starts a flow together with what
// goes with it.
func (f *Flows) start(ctx context.Context, q *storedb.Queries, ops *opLog, prev auth.Token, k FlowKind, who FlowFor,
	agent auth.Agent, st FlowState,
) (http.Cookie, error) {
	return f.startIn(ctx, q, ops, prev, k, who, sql.NullInt64{}, agent, st)
}

// startBy is start for a flow that the signed-in session by begins, as a
// change on the sign-in and security page does once its current
// credential is checked: the flow records by's row, so that begunBy finds
// it when the same session sends the same form again. A by with no row,
// as the zero Session, is a bug, and an error.
func (f *Flows) startBy(ctx context.Context, q *storedb.Queries, ops *opLog, prev auth.Token, k FlowKind, by Session,
	agent auth.Agent, st FlowState,
) (http.Cookie, error) {
	user, ok := by.User()
	if by.id <= 0 || !ok {
		return http.Cookie{}, fmt.Errorf("app.Flows was asked to start a flow of %s for a session with no row, %s", k, bug)
	}
	return f.startIn(ctx, q, ops, prev, k, ForUser(user), sql.NullInt64{Int64: by.id, Valid: true}, agent, st)
}

// startIn is start, for the flow of who that the session whose row is
// session began, NULL for none.
func (f *Flows) startIn(ctx context.Context, q *storedb.Queries, ops *opLog, prev auth.Token, k FlowKind, who FlowFor,
	session sql.NullInt64, agent auth.Agent, st FlowState,
) (http.Cookie, error) {
	if err := flowStartRequestError(k, who, agent, st); err != nil {
		return http.Cookie{}, err
	}
	tok, err := drawToken(f.rnd, "a new flow's token")
	if err != nil {
		return http.Cookie{}, err
	}
	digest := tok.Digest()
	plain, err := encodeFlow(sealedFlow{kind: k, who: who, digest: digest, state: st})
	defer clear(plain)
	if err != nil {
		return http.Cookie{}, fmt.Errorf("app.Flows.Start cannot start the flow asked for, %s: %w", bug, err)
	}
	now := f.clock()
	if user, mine := who.User(); mine {
		switch found, err := accountExists(ctx, q, user); {
		case err != nil:
			return http.Cookie{}, err
		case !found:
			return http.Cookie{}, ErrAccountGone
		}
	}
	// This flow withdraws, by a sign-in, the notices of the flow it
	// replaces.
	w := withdrawal{by: digest, until: now.Add(k.Lifetime())}
	var prevHash []byte
	if old := prev.Digest(); old != (auth.Digest{}) {
		prevHash = old[:]
		if err := f.replacePrevFlow(ctx, q, ops, old, k, who, w); err != nil {
			return http.Cookie{}, err
		}
	}
	first := firstFactorColumn(st)
	id, err := q.InsertFlow(ctx, storedb.InsertFlowParams{
		IDHash: digest[:], Kind: k.String(), UserID: who.column(), FirstFactor: first, AgentBrowser: agent.Browser.String(),
		AgentSystem: agent.System.String(), PrevHash: prevHash, SessionID: session, CreatedAt: now.UnixMilli(),
		ExpiresAt: w.until.UnixMilli(),
	})
	if err != nil {
		return http.Cookie{}, fmt.Errorf("the new flow cannot be saved in the database: %w", err)
	}
	if err := f.seal(ctx, q, id, plain, first); err != nil {
		return http.Cookie{}, err
	}
	return f.cookie.cookie(tok.Reveal(), int(k.Lifetime()/time.Second)), nil
}

// flowStartRequestError returns startIn's error for a request that is a
// bug, naming every fault: an agent whose browser or system is not one of
// auth's, a state that is not of the kind k, or a who that is none; nil
// for a request startIn may start.
func flowStartRequestError(k FlowKind, who FlowFor, agent auth.Agent, st FlowState) error {
	var errs []error
	if agent.Browser.String() == "" || agent.System.String() == "" {
		errs = append(errs, fmt.Errorf("the browser %d or the system %d is not one of auth's", agent.Browser, agent.System))
	}
	if kind, err := kindOf(st); err != nil {
		errs = append(errs, err)
	} else if kind != k {
		errs = append(errs, fmt.Errorf("the state is a flow of %s, but the flow asked for is of the kind %d %q", kind, k,
			k.String()))
	}
	if err := who.check(); err != nil {
		errs = append(errs, err)
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("app.Flows.Start cannot start the flow asked for, %s: %w", bug, err)
	}
	return nil
}

// replacePrevFlow deletes, through q, old, the digest of the browser's
// flow before the new one of the kind k, of who, that w names, and passes
// on what old withdraws: the notices it would have withdrawn by a sign-in,
// whose messages wait for the new flow to expire. A password that a
// replaced flow left unfinished is told of, and a second step begun twice
// from old leaves the one begun last.
func (f *Flows) replacePrevFlow(ctx context.Context, q *storedb.Queries, ops *opLog, old auth.Digest, k FlowKind,
	who FlowFor, w withdrawal,
) error {
	replaced, err := q.DeleteFlow(ctx, old[:])
	if err != nil {
		return fmt.Errorf("the browser's flow before this one cannot be deleted from the database: %w", err)
	}
	// A notice the browser's flow would have withdrawn by a sign-in, the
	// new flow withdraws by one in its place, and its message waits for
	// the new flow to expire.
	if err := q.PassNoticeWithdrawal(ctx, storedb.PassNoticeWithdrawalParams{NewHash: w.by[:], OldHash: old[:]}); err != nil {
		return fmt.Errorf("the notices the browser's flow before this one names cannot be passed on in "+
			"the database: %w", err)
	}
	if _, err := q.HoldNoticeMail(ctx, storedb.HoldNoticeMailParams{
		NextAt: w.until.UnixMilli(), WithdrawnBy: w.by[:],
	}); err != nil {
		return fmt.Errorf("the messages of the notices passed on cannot be held back in the database: %w", err)
	}
	log := f.log.in(q, ops)
	for _, r := range replaced {
		// A new second step for the same account is the browser giving
		// that password again: the step it replaces tells of nothing.
		// Any other flow tells of it, until it signs the account in.
		if user, ok := passwordUnfinished(storedb.SweepFlowsRow(r)); ok && (k != FlowSecondStep || who != ForUser(user)) {
			if err := noticeUnfinished(ctx, log, user, storedb.SweepFlowsRow(r), w); err != nil {
				return err
			}
		}
	}
	// A second step begun twice at once from the same flow, as by a
	// form sent twice, leaves the one begun last: the other's password
	// was the same browser's, and tells of nothing.
	if user, mine := who.User(); mine && k == FlowSecondStep {
		if _, err := q.DeleteTwinSecondSteps(ctx, storedb.DeleteTwinSecondStepsParams{
			PrevHash: old[:], UserID: sql.NullInt64{Int64: int64(user), Valid: true},
		}); err != nil {
			return fmt.Errorf("the account's second steps begun from the browser's flow cannot be deleted "+
				"from the database: %w", err)
		}
	}
	return nil
}

// firstFactorColumn returns the first factor st names, as the flows
// table's first_factor holds it: a second step's, and NULL for any other
// state.
func firstFactorColumn(st FlowState) sql.NullString {
	if s, ok := st.(*SecondStepState); ok && s != nil {
		return nullable(s.First.String())
	}
	return sql.NullString{}
}

// passwordUnfinished returns the account of g, a flow deleted, and true,
// when g was a second step that followed a right password and never came
// to its right code: unspent, of an account, its first factor the
// password; and false for any other flow.
func passwordUnfinished(g storedb.SweepFlowsRow) (auth.UserID, bool) {
	if g.Kind != FlowSecondStep.String() || g.SpentAt.Valid || !g.UserID.Valid ||
		g.FirstFactor.String != FirstPassword.String() {
		return 0, false
	}
	return auth.UserID(g.UserID.Int64), true
}

// noticeUnfinished raises NoticeSecondStepFailed for user, through log,
// for g, a second step after its right password that will never come to
// its code, naming when the step began and the browser it began in. w,
// when it is not the zero withdrawal, is the flow that replaced g in its
// browser, whose sign-in to user withdraws the notice, as signedInFrom
// does, and until whose expiry the notice's message waits.
func noticeUnfinished(ctx context.Context, log *logTx, user auth.UserID, g storedb.SweepFlowsRow, w withdrawal) error {
	agent, err := agentOf(g.AgentBrowser, g.AgentSystem)
	if err != nil {
		return fmt.Errorf("a flow in the database cannot be read: %w", err)
	}
	return log.raise(ctx, user, NoticeSecondStepFailed, time.UnixMilli(g.CreatedAt).UTC(), agent, w)
}

// signedInFrom withdraws, through q, the notices that the browser's flow,
// whose token is flow, withdraws now that it has signed user in: those
// that tell of a second step of user's that the flow replaced, in the
// same browser, which a sign-in by the same person in another way leaves
// unfinished.
func signedInFrom(ctx context.Context, q *storedb.Queries, flow auth.Token, user auth.UserID) error {
	d := flow.Digest()
	if d == (auth.Digest{}) {
		return nil
	}
	if _, err := q.WithdrawNotices(ctx, storedb.WithdrawNoticesParams{WithdrawnBy: d[:], UserID: int64(user)}); err != nil {
		return fmt.Errorf("the notices the sign-in withdraws cannot be deleted from the database: %w", err)
	}
	return nil
}

// seal stores plain, a flow as encodeFlow writes it, sealed for the row
// id, as that flow's payload, and first, the first factor it names, if
// any, through q.
func (f *Flows) seal(ctx context.Context, q *storedb.Queries, id int64, plain []byte, first sql.NullString) error {
	sealed, err := f.keys.Seal(plain, FlowField().Assoc(id))
	if err != nil {
		return fmt.Errorf("the flow's state cannot be encrypted: %w", err)
	}
	n, err := q.SetFlowPayload(ctx, storedb.SetFlowPayloadParams{Payload: sealed, FirstFactor: first, ID: id})
	if err != nil {
		return fmt.Errorf("the flow's state cannot be saved in the database: %w", err)
	}
	if n != 1 {
		return fmt.Errorf("the flow %d, whose state was to be saved, is not in the database, %s", id, bug)
	}
	return nil
}

// storedFlow is a flow's row, as read reads it, its sealed payload
// opened and checked against the row: with the browser and system it was
// started from, and when.
type storedFlow struct {
	id      int64
	flow    Flow
	agent   auth.Agent
	started time.Time
}

// read returns the flow of kind k whose token hashes to digest, through
// q, unless it has expired: its payload opened and decoded, and refused,
// as no flow this Pisati writes, unless the kind, the account and the
// token's SHA-256 it names are the row's.
func (f *Flows) read(ctx context.Context, q *storedb.Queries, digest auth.Digest, k FlowKind) (storedFlow, bool, error) {
	row, err := q.GetFlow(ctx, storedb.GetFlowParams{IDHash: digest[:], Kind: k.String(), Now: f.clock().UnixMilli()})
	if errors.Is(err, sql.ErrNoRows) {
		return storedFlow{}, false, nil
	}
	if err != nil {
		return storedFlow{}, false, fmt.Errorf("the flow cannot be read from the database: %w", err)
	}
	plain, err := f.keys.Open(row.Payload, FlowField().Assoc(row.ID))
	if err != nil {
		return storedFlow{}, false, fmt.Errorf("the state of a flow of %s cannot be decrypted: %w", k, err)
	}
	sf, err := decodeFlow(plain)
	clear(plain)
	if err != nil {
		return storedFlow{}, false, err
	}
	if sf.kind != k || sf.who.column() != row.UserID || !sf.digest.Equal(digest) || firstFactorColumn(sf.state) != row.FirstFactor {
		return storedFlow{}, false, fmt.Errorf("a flow's row in the database is not the one its sealed state names: its "+
			"kind, account, token or first factor was changed outside Pisati. The flow is not used; %s", restoreAdvice)
	}
	agent, err := agentOf(row.AgentBrowser, row.AgentSystem)
	if err != nil {
		return storedFlow{}, false, fmt.Errorf("a flow in the database cannot be read: %w", err)
	}
	return storedFlow{id: row.ID, flow: Flow{
		State: sf.state, Attempts: int(row.Attempts), Spent: row.SpentAt.Valid, who: sf.who,
	}, agent: agent, started: time.UnixMilli(row.CreatedAt).UTC()}, true, nil
}

// begunBy returns the state of the flow of kind k that the signed-in
// session s began for its account just now, as the first of a form sent
// twice began it, and true, when match holds of it; false otherwise. It
// looks, through q, first at prev, the browser's flow, which a browser
// that kept the first's cookie, or went back to the form, sends again:
// the flow is that one when it is live, unspent and the account's. Then
// at the newest live, unspent flow of kind that s began, while the code
// the first submit took could still be the one the second brings: begun
// in the TOTP step now is in, or the one before, the steps
// auth.CheckTOTP takes a code of. A later submit is a new one, judged on
// its own credential, so that a set-up left half done never stops the
// account beginning another.
func (f *Flows) begunBy(ctx context.Context, q *storedb.Queries, s Session, prev auth.Token, k FlowKind,
	match func(FlowState) bool,
) (FlowState, bool, error) {
	user, ok := s.User()
	if !ok || s.id <= 0 {
		return nil, false, nil
	}
	if st, ok, err := f.begunByPrev(ctx, q, prev, k, user, match); err != nil || ok {
		return st, ok, err
	}
	now := f.clock()
	row, err := q.FlowBegunBy(ctx, storedb.FlowBegunByParams{
		SessionID: sql.NullInt64{Int64: s.id, Valid: true}, UserID: ForUser(user).column(), Kind: k.String(),
		Now: now.UnixMilli(),
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("the flows the session began cannot be read from the database: %w", err)
	}
	if auth.StepOf(time.UnixMilli(row.CreatedAt)) < auth.StepOf(now)-1 {
		return nil, false, nil
	}
	if len(row.IDHash) != len(auth.Digest{}) {
		return nil, false, fmt.Errorf("a flow in the database has an ID hash of %d bytes, not %d: %s", len(row.IDHash),
			len(auth.Digest{}), restoreAdvice)
	}
	sf, found, err := f.read(ctx, q, auth.Digest(row.IDHash), k)
	if err != nil || !found || sf.flow.Spent || !match(sf.flow.State) {
		return nil, false, err
	}
	return sf.flow.State, true, nil
}

// begunByPrev returns, through q, the state of prev, the browser's flow,
// when it is a live, unspent flow of the kind k, of user, whose state
// match accepts; false otherwise, as for the zero Token.
func (f *Flows) begunByPrev(ctx context.Context, q *storedb.Queries, prev auth.Token, k FlowKind, user auth.UserID,
	match func(FlowState) bool,
) (FlowState, bool, error) {
	digest := prev.Digest()
	if digest == (auth.Digest{}) {
		return nil, false, nil
	}
	sf, found, err := f.read(ctx, q, digest, k)
	if err != nil {
		return nil, false, err
	}
	if owner, mine := sf.flow.User(); found && !sf.flow.Spent && mine && owner == user && match(sf.flow.State) {
		return sf.flow.State, true, nil
	}
	return nil, false, nil
}

// agentOf returns the browser and system that two columns spell.
func agentOf(browser, system string) (auth.Agent, error) {
	var errs []error
	b, err := auth.ParseBrowser(browser)
	if err != nil {
		errs = append(errs, err)
	}
	sys, err := auth.ParseSystem(system)
	if err != nil {
		errs = append(errs, err)
	}
	return auth.Agent{Browser: b, System: sys}, errors.Join(errs...)
}

// restoreAdvice ends the message of a row that this Pisati never writes.
const restoreAdvice = "if the database was changed by hand, restore a backup with pisati restore"

// Load returns the flow of kind k that t names, or false when it names
// none: the zero Token, which reads no database, a token with no flow, a
// flow replaced or expired, and a flow of another kind. A spent flow
// loads, with Spent, until it expires. It reads outside any transaction.
// A flow whose state does not open or decode, or whose row disagrees with
// the kind, account or token its sealed state names, is an error, never
// taken for none; so is a kind that is not one of the constants.
func (f *Flows) Load(ctx context.Context, t auth.Token, k FlowKind) (Flow, bool, error) {
	if err := f.Made(); err != nil {
		return Flow{}, false, err
	}
	if k.String() == "" {
		return Flow{}, false, fmt.Errorf("app.Flows.Load was asked for a flow of the kind %d, which is none, %s", k, bug)
	}
	digest := t.Digest()
	if digest == (auth.Digest{}) {
		return Flow{}, false, nil
	}
	sf, ok, err := f.read(ctx, f.store.Queries(), digest, k)
	if err != nil || !ok {
		return Flow{}, false, err
	}
	return sf.flow, true, nil
}

// Save stores st as the state of the flow t names, sealed for its row,
// in place of the state it held, in a transaction of its own. It returns
// ErrFlowGone, changing nothing, unless t names an unspent flow of st's
// kind that has not expired. A st that breaks its variant's rules is a
// bug, and an error, and so is a row that disagrees with its sealed
// state, as Load says.
//
// Save is last-writer-wins: of two Saves of one flow at once, each
// succeeds, and the state kept is the one that commits last. A step whose
// saves must not race claims the flow first: Save refuses a claimed flow,
// as it refuses any spent one, so while a step holds the claim no other
// request's Save lands.
func (f *Flows) Save(ctx context.Context, t auth.Token, st FlowState) error {
	if err := f.Made(); err != nil {
		return err
	}
	k, err := kindOf(st)
	if err == nil {
		// The state's own rules first, so that a bug is never taken for a
		// flow that is gone.
		var state []byte
		state, err = encodeState(st)
		clear(state)
	}
	if err != nil {
		return fmt.Errorf("app.Flows.Save cannot save the state it was given, %s: %w", bug, err)
	}
	digest := t.Digest()
	if digest == (auth.Digest{}) {
		return ErrFlowGone
	}
	return f.store.InTx(ctx, func(q *storedb.Queries) error {
		sf, ok, err := f.read(ctx, q, digest, k)
		switch {
		case err != nil:
			return err
		case !ok, sf.flow.Spent:
			return ErrFlowGone
		}
		plain, err := encodeFlow(sealedFlow{kind: k, who: sf.flow.who, digest: digest, state: st})
		defer clear(plain)
		if err != nil {
			return fmt.Errorf("app.Flows.Save cannot save the state it was given, %s: %w", bug, err)
		}
		return f.seal(ctx, q, sf.id, plain, firstFactorColumn(st))
	})
}

// Claim claims the flow of kind k that t names, through q, by marking it
// spent, and returns the claim, and whether this call won it: false when
// the flow was spent already, by another submit's claim or by its
// success, or when there is no such flow of kind k, or it has expired. Of
// claims of one flow at once, exactly one wins. A submit claims its flow
// first, in the write transaction that then checks the credential and
// holds the outcome, as Flows describes: the winner then keeps the flow
// spent with Spend, or gives it back with Fail.
func (f *Flows) Claim(ctx context.Context, q *storedb.Queries, t auth.Token, k FlowKind) (Claimed, bool, error) {
	if err := f.Made(); err != nil {
		return Claimed{}, false, err
	}
	if q == nil || k.String() == "" {
		return Claimed{}, false, fmt.Errorf("app.Flows.Claim was given no Queries, or the kind %d, which is none, %s", k,
			bug)
	}
	digest := t.Digest()
	if digest == (auth.Digest{}) {
		return Claimed{}, false, nil
	}
	now := f.clock().UnixMilli()
	id, err := q.ClaimFlow(ctx, storedb.ClaimFlowParams{Now: now, IDHash: digest[:], Kind: k.String()})
	if errors.Is(err, sql.ErrNoRows) {
		return Claimed{}, false, nil
	}
	if err != nil {
		return Claimed{}, false, fmt.Errorf("the flow cannot be claimed in the database: %w", err)
	}
	return Claimed{id: id, at: now, digest: digest, kind: k}, true, nil
}

// SaveClaimed stores st as the state of the flow c claimed, sealed for its
// row, in place of the state it held, through q, the transaction whose
// Claim won c, and gives the flow back, unspent, so that the browser's
// next step claims it again. So a step that changes a flow's state, and
// must not race another submit of it, claims the flow, decides, and saves
// its state, all in one transaction: of two such submits, the second
// claims the flow only once the first has committed, and finds its
// state. It returns ErrFlowGone, changing nothing, when c's claim no
// longer holds: given back already, or the flow gone. The zero Claimed, a
// nil q, a st that is not of c's flow's kind, or that breaks its
// variant's rules, are each a bug, and an error; so is a row that
// disagrees with its sealed state, as Load says.
func (f *Flows) SaveClaimed(ctx context.Context, q *storedb.Queries, c Claimed, st FlowState) error {
	if err := f.Made(); err != nil {
		return err
	}
	k, err := kindOf(st)
	if err == nil && k != c.kind {
		err = fmt.Errorf("the state is of %s, but the flow claimed is of the kind %d", k, c.kind)
	}
	if q == nil || c.id <= 0 {
		err = errors.Join(err, errors.New("it was given no Queries, or the zero Claimed"))
	}
	if err != nil {
		return fmt.Errorf("app.Flows.SaveClaimed cannot save the state it was given, %s: %w", bug, err)
	}
	sf, ok, err := f.read(ctx, q, c.digest, c.kind)
	switch {
	case err != nil:
		return err
	case !ok, sf.id != c.id:
		return ErrFlowGone
	}
	plain, err := encodeFlow(sealedFlow{kind: c.kind, who: sf.flow.who, digest: c.digest, state: st})
	defer clear(plain)
	if err != nil {
		return fmt.Errorf("app.Flows.SaveClaimed cannot save the state it was given, %s: %w", bug, err)
	}
	sealed, err := f.keys.Seal(plain, FlowField().Assoc(c.id))
	if err != nil {
		return fmt.Errorf("the flow's state cannot be encrypted: %w", err)
	}
	n, err := q.SaveClaimedFlow(ctx, storedb.SaveClaimedFlowParams{
		Payload: sealed, FirstFactor: firstFactorColumn(st), ID: c.id, ClaimedAt: c.at,
	})
	if err != nil {
		return fmt.Errorf("the flow's state cannot be saved in the database: %w", err)
	}
	if n != 1 {
		return ErrFlowGone
	}
	return nil
}

// Fail counts a failed attempt on the flow c claimed, through q, and
// returns how many attempts are left before limit: limit less the
// attempts counted. While some are left, it gives the flow back, unspent,
// for the browser's next try; at the limit, it leaves the flow spent, and
// the browser starts again. It returns ErrFlowGone, counting nothing,
// when c's claim no longer holds: given back already, or the flow gone.
// The zero Claimed, a nil q and a limit that is not positive are each a
// bug, and an error.
func (f *Flows) Fail(ctx context.Context, q *storedb.Queries, c Claimed, limit int) (int, error) {
	if err := f.Made(); err != nil {
		return 0, err
	}
	if q == nil || c.id <= 0 || limit <= 0 {
		return 0, fmt.Errorf("app.Flows.Fail was given no Queries, the zero Claimed or the limit %d, but it takes a claim "+
			"that Claim won and a limit above 0, %s", limit, bug)
	}
	attempts, err := q.FailClaimedFlow(ctx, storedb.FailClaimedFlowParams{Tries: int64(limit), ID: c.id, ClaimedAt: c.at})
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrFlowGone
	}
	if err != nil {
		return 0, fmt.Errorf("the failed attempt cannot be counted in the database: %w", err)
	}
	return max(limit-int(attempts), 0), nil
}

// FailWith counts a failed attempt on the flow c claimed, through q, as
// Fail does, and stores st as its state in the same statement, sealed for
// its row, so that what the flow holds after the failure keeps nothing
// the attempt used, as a passkey's challenge, which is used once. A st
// that is not of c's flow's kind, or that breaks its variant's rules, is
// a bug, and an error; so is anything Fail refuses.
func (f *Flows) FailWith(ctx context.Context, q *storedb.Queries, c Claimed, limit int, st FlowState) (int, error) {
	if err := f.Made(); err != nil {
		return 0, err
	}
	k, err := kindOf(st)
	if err == nil && k != c.kind {
		err = fmt.Errorf("the state is of %s, but the flow claimed is of the kind %d", k, c.kind)
	}
	if q == nil || c.id <= 0 || limit <= 0 {
		err = errors.Join(err, fmt.Errorf("it was given no Queries, the zero Claimed or the limit %d", limit))
	}
	if err != nil {
		return 0, fmt.Errorf("app.Flows.FailWith cannot count the failure, %s: %w", bug, err)
	}
	sf, ok, err := f.read(ctx, q, c.digest, c.kind)
	switch {
	case err != nil:
		return 0, err
	case !ok, sf.id != c.id:
		return 0, ErrFlowGone
	}
	plain, err := encodeFlow(sealedFlow{kind: c.kind, who: sf.flow.who, digest: c.digest, state: st})
	defer clear(plain)
	if err != nil {
		return 0, fmt.Errorf("app.Flows.FailWith cannot save the state it was given, %s: %w", bug, err)
	}
	sealed, err := f.keys.Seal(plain, FlowField().Assoc(c.id))
	if err != nil {
		return 0, fmt.Errorf("the flow's state cannot be encrypted: %w", err)
	}
	attempts, err := q.FailClaimedFlowSaving(ctx, storedb.FailClaimedFlowSavingParams{
		Tries: int64(limit), Payload: sealed, FirstFactor: firstFactorColumn(st), ID: c.id, ClaimedAt: c.at,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrFlowGone
	}
	if err != nil {
		return 0, fmt.Errorf("the failed attempt cannot be counted in the database: %w", err)
	}
	return max(limit-int(attempts), 0), nil
}

// LiveKind returns the kind of the flow t names, and true, while it is
// live: not spent, and not expired; false for the zero Token, which reads
// no database, a token with no such flow, and a flow spent or expired.
// It reads outside any transaction, and opens no sealed state: as a page
// asks what its browser is in the middle of.
func (f *Flows) LiveKind(ctx context.Context, t auth.Token) (FlowKind, bool, error) {
	if err := f.Made(); err != nil {
		return 0, false, err
	}
	digest := t.Digest()
	if digest == (auth.Digest{}) {
		return 0, false, nil
	}
	spelt, err := f.store.Queries().LiveFlowKind(ctx, storedb.LiveFlowKindParams{IDHash: digest[:], Now: f.clock().UnixMilli()})
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("the flow cannot be read from the database: %w", err)
	}
	k, err := parseSpelt(spelt, FlowSecondStep, "a kind of flow")
	if err != nil {
		return 0, false, err
	}
	return k, true, nil
}

// Spend keeps the flow c claimed spent, through q, as the success its
// claim was for: a spent flow is kept until it expires, so that a second
// submit finds it spent. It returns ErrFlowGone when c's claim no longer
// holds. The zero Claimed and a nil q are each a bug, and an error.
func (f *Flows) Spend(ctx context.Context, q *storedb.Queries, c Claimed) error {
	if err := f.Made(); err != nil {
		return err
	}
	if q == nil || c.id <= 0 {
		return fmt.Errorf("app.Flows.Spend was given no Queries, or the zero Claimed, but it takes a claim that Claim "+
			"won, %s", bug)
	}
	held, err := q.FlowClaimHeld(ctx, storedb.FlowClaimHeldParams{ID: c.id, ClaimedAt: c.at})
	if err != nil {
		return fmt.Errorf("the flow's claim cannot be read from the database: %w", err)
	}
	if !held {
		return ErrFlowGone
	}
	return nil
}

// endSetUp deletes the flow t names when it sets something up, an
// authenticator app or a new set of recovery codes, through q, inside the
// caller's transaction: a sign-in, or a proof of a second factor, ends
// the browser's set-up, on the server and not only in its cookie, so that
// a session never takes up a set-up begun before it proved more. A flow
// of any other kind, and the zero Token, are left as they are.
func (f *Flows) endSetUp(ctx context.Context, q *storedb.Queries, t auth.Token) error {
	if err := f.Made(); err != nil {
		return err
	}
	digest := t.Digest()
	if digest == (auth.Digest{}) {
		return nil
	}
	if err := q.DeleteSetUpFlow(ctx, digest[:]); err != nil {
		return fmt.Errorf("the browser's set-up cannot be deleted from the database: %w", err)
	}
	return nil
}

// stepsEnded is which of an account's second steps a change ends. The
// zero stepsEnded is none, which endSecondSteps refuses.
type stepsEnded uint8

const (
	// passwordSteps are the second steps after the account's password,
	// which a change or a removal of the password, or of a factor beside
	// it, ends: the password they proved may no longer be the account's.
	passwordSteps stepsEnded = iota + 1
	// allSteps are every second step of the account, as signing out
	// everywhere else ends them.
	allSteps
)

// endSecondSteps deletes the account user's second steps that which
// names, through log's transaction, so that no sign-in whose first
// factor passed before the change that ends them finishes after it. For
// each one deleted unspent after a right password, whose code will never
// come, it raises NoticeSecondStepFailed through log, as Sweep would
// have once it expired. It needs no Flows, as it reads no flow's sealed
// state, so the command line, which has no keyring, ends them too. A which
// of no constant is a bug, and an error.
func endSecondSteps(ctx context.Context, log *logTx, user auth.UserID, which stepsEnded) error {
	var ended []storedb.SweepFlowsRow
	switch which {
	case passwordSteps:
		rows, err := log.q.DeletePasswordSecondSteps(ctx, sql.NullInt64{Int64: int64(user), Valid: true})
		if err != nil {
			return fmt.Errorf("the account's second steps cannot be deleted from the database: %w", err)
		}
		for _, r := range rows {
			ended = append(ended, storedb.SweepFlowsRow(r))
		}
	case allSteps:
		rows, err := log.q.DeleteUserSecondSteps(ctx, sql.NullInt64{Int64: int64(user), Valid: true})
		if err != nil {
			return fmt.Errorf("the account's second steps cannot be deleted from the database: %w", err)
		}
		for _, r := range rows {
			ended = append(ended, storedb.SweepFlowsRow(r))
		}
	default:
		return fmt.Errorf("app cannot end the second steps %d, which are none, %s", which, bug)
	}
	for _, g := range ended {
		if owner, ok := passwordUnfinished(g); ok {
			if err := noticeUnfinished(ctx, log, owner, g, withdrawal{}); err != nil {
				return err
			}
		}
	}
	return nil
}

// Sweep deletes every flow that has expired by now, spent or not, and
// returns how many it deleted, those that expired first first, at most
// 500 in each write transaction. With none expired, it writes nothing.
// For each second step it deletes unspent after a right password, whose
// code never came, it raises NoticeSecondStepFailed for its account in
// the same transaction, naming when the step began and the browser it
// began in, as the security log raises notices: at most one for an
// account in each transaction. A second step after the OIDC provider
// tells of no password, and raises none. On an error it returns the error and how many it had
// deleted before it.
func (f *Flows) Sweep(ctx context.Context) (int, error) {
	if err := f.Made(); err != nil {
		return 0, err
	}
	now := f.clock().UnixMilli()
	n, err := sweepInBatches(ctx, f.store, func(ctx context.Context, q *storedb.Queries, ops *opLog) (int64, error) {
		gone, err := q.SweepFlows(ctx, storedb.SweepFlowsParams{Now: now, Batch: rowBatch})
		if err != nil {
			return 0, err
		}
		log := f.log.in(q, ops)
		for _, g := range gone {
			if user, ok := passwordUnfinished(g); ok {
				if err := noticeUnfinished(ctx, log, user, g, withdrawal{}); err != nil {
					return 0, err
				}
			}
		}
		return int64(len(gone)), nil
	})
	if err != nil {
		return n, fmt.Errorf("the expired flows cannot be deleted from the database: %w", err)
	}
	return n, nil
}

// sealedFlow is what a flow's payload holds, sealed: its kind, whom it is
// for, the SHA-256 of its token, and its state.
type sealedFlow struct {
	kind   FlowKind
	who    FlowFor
	digest auth.Digest
	state  FlowState
}

// flowWire is a flow's payload as it is spelt before it is sealed: the
// kind as its column spells it, the account's ID or null for none, the
// token's SHA-256, and the state in its variant's wire form.
type flowWire struct {
	Kind   string          `json:"kind"`
	User   *int64          `json:"user"`
	IDHash []byte          `json:"id_hash"`
	State  json.RawMessage `json:"state"`
}

// secondStepWire is a SecondStepState as a flow's payload spells it: the
// first factor, and a passkey ceremony's data, when there is one, as
// go-webauthn spells it.
type secondStepWire struct {
	First   string                `json:"first"`
	Passkey *webauthn.SessionData `json:"passkey,omitempty"`
}

// passkeyWire is a PasskeyState as a flow's payload spells it: the
// ceremony's data as go-webauthn spells it, its purpose, whether it began
// after the current credential, and a passkey made that waits on its
// codes, as go-webauthn spells a credential, with its name and the codes'
// display forms, each whole.
type passkeyWire struct {
	Data              webauthn.SessionData `json:"data"`
	Purpose           string               `json:"purpose"`
	CredentialChecked bool                 `json:"credential_checked"`
	Made              *webauthn.Credential `json:"made,omitempty"`
	Name              string               `json:"name"`
	Codes             []string             `json:"codes"`
}

// totpSetupWire is a TOTPSetupState as a flow's payload spells it: the
// key's bytes, through Raw, and each code's display form, through Reveal,
// each whole, never through their MarshalText, which writes [redacted] in
// their place; the step and drift of the code that confirmed it; and
// whether it began after the current credential.
type totpSetupWire struct {
	Key               []byte   `json:"key"`
	Codes             []string `json:"codes"`
	Confirmed         bool     `json:"confirmed"`
	Used              int64    `json:"used"`
	Drift             int8     `json:"drift"`
	CredentialChecked bool     `json:"credential_checked"`
}

// newCodesWire is a NewCodesState as a flow's payload spells it: each
// code's display form, whole, as totpSetupWire spells its codes.
type newCodesWire struct {
	Codes []string `json:"codes"`
}

// inviteWire is an InviteState as a flow's payload spells it: the
// invite's token, whole, "" for none.
type inviteWire struct {
	Made string `json:"made"`
}

// check returns an error for a PasskeyState that breaks its rules: no
// purpose; no challenge, but in an add begun after the current
// credential; a mark of that but on an add; a passkey made, or codes, but
// on an add, and the one without the other; codes other than a whole set,
// or a zero code among them; or a passkey made with no name.
func (s *PasskeyState) check() error {
	var errs []error
	if s.Purpose.String() == "" {
		errs = append(errs, fmt.Errorf("its purpose is %d, which is none", s.Purpose))
	}
	if s.CredentialChecked && s.Purpose != PasskeyAdd {
		errs = append(errs, fmt.Errorf("a ceremony of %s is marked as begun after the current credential, as only an "+
			"add is", s.Purpose))
	}
	if s.Data.Challenge == "" && (s.Purpose != PasskeyAdd || !s.CredentialChecked) {
		errs = append(errs, errors.New("it holds no challenge"))
	}
	if (s.waiting() || len(s.Codes) > 0) && s.Purpose != PasskeyAdd {
		errs = append(errs, fmt.Errorf("a ceremony of %s holds a passkey made or recovery codes, as only an add does",
			s.Purpose))
	}
	if s.waiting() != (len(s.Codes) > 0) {
		errs = append(errs, errors.New("it holds a passkey made without the codes it waits on, or codes without one"))
	}
	errs = append(errs, s.checkCodes()...)
	if s.waiting() && s.Name == (account.PasskeyName{}) {
		errs = append(errs, errors.New("its passkey made has no name"))
	}
	return errors.Join(errs...)
}

// checkCodes returns check's refusals of s's recovery codes: other than
// none or a whole set, or a zero code among them.
func (s *PasskeyState) checkCodes() []error {
	var errs []error
	if n := len(s.Codes); n != 0 && n != auth.RecoveryCodesPerSet {
		errs = append(errs, fmt.Errorf("it holds %d recovery codes, but a set holds %d", n, auth.RecoveryCodesPerSet))
	}
	for i, c := range s.Codes {
		if c.Reveal() == "" {
			errs = append(errs, fmt.Errorf("its recovery code number %d is the zero RecoveryCode", i+1))
		}
	}
	return errs
}

// check returns an error for a NewCodesState that breaks its rules: other
// than a whole set of codes, or a zero code among them.
func (s *NewCodesState) check() error {
	var errs []error
	if n := len(s.Codes); n != auth.RecoveryCodesPerSet {
		errs = append(errs, fmt.Errorf("it holds %d recovery codes, but a set holds %d", n, auth.RecoveryCodesPerSet))
	}
	for i, c := range s.Codes {
		if c.Reveal() == "" {
			errs = append(errs, fmt.Errorf("its recovery code number %d is the zero RecoveryCode", i+1))
		}
	}
	return errors.Join(errs...)
}

// check returns an error for a TOTPSetupState that breaks its rules: no
// key, codes other than none or a whole set, a zero code, or codes before
// it is confirmed; a step of the code that confirmed it that is not above
// 0 once it is confirmed, or a step or a drift before; or a drift that is
// not auth.DriftBehind or auth.DriftNone.
func (s *TOTPSetupState) check() error {
	var errs []error
	if s.Key.Raw() == nil {
		errs = append(errs, errors.New("it holds no key"))
	}
	switch {
	case s.Confirmed && s.Used <= 0:
		errs = append(errs, fmt.Errorf("it is confirmed by a code of the step %d, which is not above 0", s.Used))
	case !s.Confirmed && (s.Used != 0 || s.Drift != auth.DriftNone):
		errs = append(errs, errors.New("it holds the step or the drift of a code before a code has confirmed its key"))
	}
	if s.Drift != auth.DriftBehind && s.Drift != auth.DriftNone {
		errs = append(errs, fmt.Errorf("its code's drift is %d, which is neither -1 nor 0", s.Drift))
	}
	if n := len(s.Codes); n != 0 && n != auth.RecoveryCodesPerSet {
		errs = append(errs, fmt.Errorf("it holds %d recovery codes, but a set holds %d", n, auth.RecoveryCodesPerSet))
	}
	if len(s.Codes) > 0 && !s.Confirmed {
		errs = append(errs, errors.New("it holds recovery codes before a code has confirmed its key"))
	}
	for i, c := range s.Codes {
		if c.Reveal() == "" {
			errs = append(errs, fmt.Errorf("its recovery code number %d is the zero RecoveryCode", i+1))
		}
	}
	return errors.Join(errs...)
}

// kindOf returns the kind of flow st is the state of, or an error for no
// state, a nil one, or a type outside app.
func kindOf(st FlowState) (FlowKind, error) {
	switch s := st.(type) {
	case *SecondStepState:
		if s == nil {
			return 0, errors.New("the second step's state is nil")
		}
		return FlowSecondStep, nil
	case *TOTPSetupState:
		if s == nil {
			return 0, errors.New("the TOTP set-up's state is nil")
		}
		return FlowTOTPSetup, nil
	case *NewCodesState:
		if s == nil {
			return 0, errors.New("the new recovery codes' state is nil")
		}
		return FlowNewCodes, nil
	case *PasskeyState:
		if s == nil {
			return 0, errors.New("the passkey ceremony's state is nil")
		}
		return FlowPasskey, nil
	case *ProviderState:
		if s == nil {
			return 0, errors.New("the provider flow's state is nil")
		}
		return FlowProvider, nil
	case *ProviderAccountState:
		if s == nil {
			return 0, errors.New("the provider account flow's state is nil")
		}
		return FlowProviderAccount, nil
	case *InviteState:
		if s == nil {
			return 0, errors.New("the invite step's state is nil")
		}
		return FlowInvite, nil
	default:
		return 0, fmt.Errorf("a flow's state of the type %T is none that app knows", st)
	}
}

// encodeFlow returns sf as a flow's payload holds it, before it is sealed:
// JSON of flowWire, with the state in its variant's wire form. A state
// not of sf's kind, or that breaks its variant's rules, the zero FlowFor,
// and the zero Digest are each an error.
func encodeFlow(sf sealedFlow) ([]byte, error) {
	var errs []error
	k, err := kindOf(sf.state)
	if err != nil {
		errs = append(errs, err)
	} else if k != sf.kind {
		errs = append(errs, fmt.Errorf("the state is of %s, but the flow is of the kind %d", k, sf.kind))
	}
	if err := sf.who.check(); err != nil {
		errs = append(errs, err)
	}
	if sf.digest == (auth.Digest{}) {
		errs = append(errs, errors.New("the flow's token has the zero Digest"))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	state, err := encodeState(sf.state)
	defer clear(state)
	if err != nil {
		return nil, err
	}
	w := flowWire{Kind: k.String(), IDHash: sf.digest[:], State: state}
	if user, ok := sf.who.User(); ok {
		id := int64(user)
		w.User = &id
	}
	return json.Marshal(w)
}

// encodeState returns st in its variant's wire form, as JSON. A state
// that breaks its variant's rules is an error.
func encodeState(st FlowState) ([]byte, error) {
	switch s := st.(type) {
	case *SecondStepState:
		if s == nil || s.First.String() == "" {
			return nil, errors.New("the second step's state has no first factor")
		}
		w := secondStepWire{First: s.First.String()}
		if s.Passkey.Challenge != "" {
			w.Passkey = &s.Passkey
		}
		return json.Marshal(w)
	case *TOTPSetupState:
		return encodeTOTPSetup(s)
	case *NewCodesState:
		if s == nil {
			return nil, errors.New("the new recovery codes' state is nil")
		}
		if err := s.check(); err != nil {
			return nil, fmt.Errorf("the new recovery codes' state breaks its rules: %w", err)
		}
		return json.Marshal(newCodesWire{Codes: reveal(s.Codes)})
	case *PasskeyState:
		return encodePasskey(s)
	case *ProviderState, *ProviderAccountState:
		return encodeProvider(st)
	case *InviteState:
		if s == nil {
			return nil, errors.New("the invite step's state is nil")
		}
		return json.Marshal(inviteWire{Made: revealToken(s.Made)})
	default:
		// No state, or a type outside app that embeds a variant: a bug.
		return nil, fmt.Errorf("a flow's state of the type %T is none that app knows", st)
	}
}

// encodeTOTPSetup returns s in its wire form, as JSON, as encodeState
// does.
func encodeTOTPSetup(s *TOTPSetupState) ([]byte, error) {
	if s == nil {
		return nil, errors.New("the TOTP set-up's state is nil")
	}
	if err := s.check(); err != nil {
		return nil, fmt.Errorf("the TOTP set-up's state breaks its rules: %w", err)
	}
	w := totpSetupWire{
		Key: s.Key.Raw(), Codes: reveal(s.Codes), Confirmed: s.Confirmed, Used: int64(s.Used),
		Drift: int8(s.Drift), CredentialChecked: s.CredentialChecked,
	}
	defer clear(w.Key)
	return json.Marshal(w)
}

// encodePasskey returns s in its wire form, as JSON, as encodeState
// does.
func encodePasskey(s *PasskeyState) ([]byte, error) {
	if s == nil {
		return nil, errors.New("the passkey ceremony's state is nil")
	}
	if err := s.check(); err != nil {
		return nil, fmt.Errorf("the passkey ceremony's state breaks its rules: %w", err)
	}
	w := passkeyWire{
		Data: s.Data, Purpose: s.Purpose.String(), CredentialChecked: s.CredentialChecked, Name: s.Name.String(),
		Codes: reveal(s.Codes),
	}
	if s.waiting() {
		w.Made = &s.Made
	}
	return json.Marshal(w)
}

// decodeFlow returns the flow that b, a payload opened, holds, as
// encodeFlow wrote it. It refuses, with an error that does not repeat b,
// what it checks this Pisati never writes:
//   - anything but one JSON object, with nothing after it, of flowWire and,
//     inside it, of the kind's wire form;
//   - a key that names no field of the form: keys match the fields' names
//     in any case, as encoding/json matches them, and of a key given
//     twice, the last counts;
//   - a kind that is not one of the constants, or one whose state this
//     version does not hold;
//   - an account ID that is not positive, a token's SHA-256 of other than
//     32 bytes or all zero, and a state its constructors or its rules
//     refuse.
func decodeFlow(b []byte) (sealedFlow, error) {
	var w flowWire
	if err := decodeStrict(b, &w); err != nil {
		return sealedFlow{}, fmt.Errorf("a flow's sealed state holds what this Pisati never writes: %w", err)
	}
	k, err := parseSpelt(w.Kind, FlowSecondStep, "a kind of flow")
	if err != nil {
		return sealedFlow{}, fmt.Errorf("a flow's sealed state holds what this Pisati never writes: %w", err)
	}
	sf := sealedFlow{kind: k, who: ForNoUser()}
	if w.User != nil {
		if *w.User <= 0 {
			return sealedFlow{}, flowDamaged(k, errors.New("its account ID is not above 0"))
		}
		sf.who = ForUser(auth.UserID(*w.User))
	}
	if len(w.IDHash) != len(sf.digest) {
		return sealedFlow{}, flowDamaged(k, errors.New("its token's SHA-256 is not 32 bytes"))
	}
	copy(sf.digest[:], w.IDHash)
	if sf.digest == (auth.Digest{}) {
		return sealedFlow{}, flowDamaged(k, errors.New("its token's SHA-256 is all zero"))
	}
	if sf.state, err = decodeState(k, w.State); err != nil {
		return sealedFlow{}, err
	}
	return sf, nil
}

// decodeState returns the state of a flow of kind k that b holds in its
// variant's wire form, as decodeFlow says.
func decodeState(k FlowKind, b []byte) (FlowState, error) {
	switch k {
	case FlowSecondStep:
		return decodeSecondStep(b)
	case FlowTOTPSetup:
		return decodeTOTPSetup(b)
	case FlowNewCodes:
		var w newCodesWire
		if err := decodeStrict(b, &w); err != nil {
			return nil, flowDamaged(k, err)
		}
		codes, err := parseCodes(w.Codes)
		if err != nil {
			return nil, flowDamaged(k, err)
		}
		st := &NewCodesState{Codes: codes}
		if err := st.check(); err != nil {
			return nil, flowDamaged(k, err)
		}
		return st, nil
	case FlowPasskey:
		return decodePasskey(b)
	case FlowProvider, FlowProviderAccount:
		return decodeProvider(k, b)
	case FlowInvite:
		var w inviteWire
		if err := decodeStrict(b, &w); err != nil {
			return nil, flowDamaged(k, err)
		}
		made, err := tokenOf(w.Made)
		if err != nil {
			return nil, flowDamaged(k, err)
		}
		return &InviteState{Made: made}, nil
	}
	return nil, fmt.Errorf("a flow's state was read as the kind %d, which is none, %s", k, bug)
}

// decodeSecondStep returns the state of a second step that b holds in its
// wire form, as decodeFlow says.
func decodeSecondStep(b []byte) (FlowState, error) {
	var w secondStepWire
	if err := decodeStrict(b, &w); err != nil {
		return nil, flowDamaged(FlowSecondStep, err)
	}
	first, err := parseSpelt(w.First, FirstPassword, "a first factor")
	if err != nil {
		return nil, flowDamaged(FlowSecondStep, err)
	}
	st := &SecondStepState{First: first}
	if w.Passkey != nil {
		if w.Passkey.Challenge == "" {
			return nil, flowDamaged(FlowSecondStep, errors.New("its passkey ceremony holds no challenge"))
		}
		st.Passkey = *w.Passkey
	}
	return st, nil
}

// decodeTOTPSetup returns the state of an app's set-up that b holds in
// its wire form, as decodeFlow says.
func decodeTOTPSetup(b []byte) (FlowState, error) {
	var w totpSetupWire
	err := decodeStrict(b, &w)
	defer clear(w.Key)
	if err != nil {
		return nil, flowDamaged(FlowTOTPSetup, err)
	}
	key, err := auth.ParseTOTPKey(w.Key)
	if err != nil {
		return nil, flowDamaged(FlowTOTPSetup, err)
	}
	st := &TOTPSetupState{
		Key: key, Confirmed: w.Confirmed, Used: auth.Step(w.Used), Drift: auth.Drift(w.Drift),
		CredentialChecked: w.CredentialChecked,
	}
	if st.Codes, err = parseCodes(w.Codes); err != nil {
		return nil, flowDamaged(FlowTOTPSetup, err)
	}
	if err := st.check(); err != nil {
		return nil, flowDamaged(FlowTOTPSetup, err)
	}
	return st, nil
}

// decodePasskey returns the state of a passkey ceremony that b holds in
// its wire form, as decodeFlow says.
func decodePasskey(b []byte) (FlowState, error) {
	var w passkeyWire
	if err := decodeStrict(b, &w); err != nil {
		return nil, flowDamaged(FlowPasskey, err)
	}
	purpose, err := parseSpelt(w.Purpose, PasskeySignIn, "a passkey ceremony's purpose")
	if err != nil {
		return nil, flowDamaged(FlowPasskey, err)
	}
	st := &PasskeyState{Data: w.Data, Purpose: purpose, CredentialChecked: w.CredentialChecked}
	if w.Made != nil {
		if len(w.Made.ID) == 0 {
			return nil, flowDamaged(FlowPasskey, errors.New("its passkey made has no credential ID"))
		}
		st.Made = *w.Made
	}
	if w.Name != "" {
		if st.Name, err = account.ParsePasskeyName(w.Name); err != nil {
			return nil, flowDamaged(FlowPasskey, err)
		}
	}
	if st.Codes, err = parseCodes(w.Codes); err != nil {
		return nil, flowDamaged(FlowPasskey, err)
	}
	if err := st.check(); err != nil {
		return nil, flowDamaged(FlowPasskey, err)
	}
	return st, nil
}

// reveal returns each of codes in its display form, whole, as a flow's
// payload spells them.
func reveal(codes []auth.RecoveryCode) []string {
	shown := make([]string, 0, len(codes))
	for _, c := range codes {
		shown = append(shown, c.Reveal())
	}
	return shown
}

// parseCodes returns the recovery codes a flow's payload spells as shown,
// or the error of the first that auth.ParseRecoveryCode refuses.
func parseCodes(shown []string) ([]auth.RecoveryCode, error) {
	var codes []auth.RecoveryCode
	for _, s := range shown {
		c, err := auth.ParseRecoveryCode(s)
		if err != nil {
			return nil, err
		}
		codes = append(codes, c)
	}
	return codes, nil
}

// decodeStrict decodes b, one JSON object and nothing after it, into v,
// refusing a key that names no field of v. encoding/json matches a key to
// a field's name in any case, and of a key given twice keeps the last.
func decodeStrict(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return errors.New("it is not one JSON object of the fields its form has")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("it holds more after its JSON object")
	}
	return nil
}

// flowDamaged returns the error for the sealed state of a flow of kind k
// that does not decode, as cause says.
func flowDamaged(k FlowKind, cause error) error {
	return fmt.Errorf("the sealed state of a flow of %s holds what this Pisati never writes: %w", k, cause)
}

// providerWire is a ProviderState as a flow's payload spells it: its
// purpose, the state, the nonce and the verifier, when it began, in Unix
// milliseconds, the invite's token, "" for none, and Next.
type providerWire struct {
	Purpose  string `json:"purpose"`
	State    string `json:"state"`
	Nonce    string `json:"nonce"`
	Verifier string `json:"verifier"`
	Started  int64  `json:"started"`
	Invite   string `json:"invite"`
	Next     string `json:"next"`
	// CredentialChecked is ProviderState's.
	CredentialChecked bool `json:"credential_checked"`
}

// providerAccountWire is a ProviderAccountState as a flow's payload
// spells it: the issuer, the subject, whether the token asserted a second
// factor, the invite's token, "" for none, the username suggested, ""
// for none, and Next.
type providerAccountWire struct {
	Issuer    string `json:"issuer"`
	Subject   string `json:"subject"`
	MFA       bool   `json:"mfa"`
	Invite    string `json:"invite"`
	Suggested string `json:"suggested"`
	Next      string `json:"next"`
}

// maxNext bounds a provider flow's Next: a page's path and query.
const maxNext = 2048

// check returns an error for a ProviderState that breaks its rules: no
// purpose; a state, a nonce or a verifier that is not 43 characters of
// base64url, as 32 random bytes are; no start, or one before 1970; an
// invite on a flow that
// is no sign-in; or a Next longer than maxNext, or not UTF-8.
func (s *ProviderState) check() error {
	var errs []error
	if s.Purpose.String() == "" {
		errs = append(errs, fmt.Errorf("its purpose is %d, which is none", s.Purpose))
	}
	for _, v := range []struct{ name, value string }{{"state", s.State}, {"nonce", s.Nonce}, {"verifier", s.Verifier}} {
		if b, err := base64.RawURLEncoding.Strict().DecodeString(v.value); err != nil || len(b) != randomBytes {
			errs = append(errs, fmt.Errorf("its %s is not %d bytes in base64url", v.name, randomBytes))
		}
	}
	if s.Started.UnixMilli() <= 0 {
		errs = append(errs, errors.New("it has no start, or one before 1970"))
	}
	if s.Invite.Digest() != (auth.Digest{}) && s.Purpose != PurposeSignIn {
		errs = append(errs, fmt.Errorf("a flow of %s holds an invite, as only a sign-in does", s.Purpose))
	}
	if s.CredentialChecked && s.Purpose != PurposeLink {
		errs = append(errs, fmt.Errorf("a flow of %s is marked as begun after the current credential, as only a "+
			"link is", s.Purpose))
	}
	if len(s.Next) > maxNext || !utf8.ValidString(s.Next) {
		errs = append(errs, fmt.Errorf("its next page is longer than %d bytes, or not text in UTF-8", maxNext))
	}
	return errors.Join(errs...)
}

// check returns an error for a ProviderAccountState that breaks its
// rules: no issuer; a subject that is empty, longer than maxSubject or
// not printable ASCII; an MFA that is not one of the constants; or a
// Next longer than maxNext, or not UTF-8.
func (s *ProviderAccountState) check() error {
	var errs []error
	if s.Issuer == "" {
		errs = append(errs, errors.New("it has no issuer"))
	}
	if len(s.Subject) > maxSubject || !printable(s.Subject) {
		errs = append(errs, errors.New("its subject is empty, too long or not printable ASCII"))
	}
	if s.MFA != account.ProviderMFAAbsent && s.MFA != account.ProviderMFAAsserted {
		errs = append(errs, fmt.Errorf("its MFA is %d, which is none", s.MFA))
	}
	if len(s.Next) > maxNext || !utf8.ValidString(s.Next) {
		errs = append(errs, fmt.Errorf("its next page is longer than %d bytes, or not text in UTF-8", maxNext))
	}
	return errors.Join(errs...)
}

// encodeProvider returns st, a FlowProvider's or a FlowProviderAccount's
// state, in its wire form, as JSON. A state that breaks its rules is an
// error.
func encodeProvider(st FlowState) ([]byte, error) {
	switch s := st.(type) {
	case *ProviderState:
		if s == nil {
			return nil, errors.New("the provider flow's state is nil")
		}
		if err := s.check(); err != nil {
			return nil, fmt.Errorf("the provider flow's state breaks its rules: %w", err)
		}
		return json.Marshal(providerWire{
			Purpose: s.Purpose.String(), State: s.State, Nonce: s.Nonce, Verifier: s.Verifier,
			Started: s.Started.UnixMilli(), Invite: revealToken(s.Invite), Next: s.Next,
			CredentialChecked: s.CredentialChecked,
		})
	case *ProviderAccountState:
		if s == nil {
			return nil, errors.New("the provider account flow's state is nil")
		}
		if err := s.check(); err != nil {
			return nil, fmt.Errorf("the provider account flow's state breaks its rules: %w", err)
		}
		return json.Marshal(providerAccountWire{
			Issuer: s.Issuer, Subject: s.Subject, MFA: s.MFA == account.ProviderMFAAsserted, Invite: revealToken(s.Invite),
			Suggested: s.Suggested.String(), Next: s.Next,
		})
	case *SecondStepState, *TOTPSetupState, *NewCodesState, *PasskeyState, *InviteState:
	}
	return nil, fmt.Errorf("a flow's state of the type %T is no provider flow's", st)
}

// revealToken returns t as a flow's payload spells it: its text, or ""
// for the zero Token.
func revealToken(t auth.Token) string {
	if t.Digest() == (auth.Digest{}) {
		return ""
	}
	return t.Reveal()
}

// tokenOf returns the token a flow's payload spells, the zero Token for
// "", or an error for anything else that is no token.
func tokenOf(s string) (auth.Token, error) {
	if s == "" {
		return auth.Token{}, nil
	}
	t, ok := auth.ParseToken(s)
	if !ok {
		return auth.Token{}, errors.New("its invite is no token")
	}
	return t, nil
}

// decodeProvider returns the state of a flow of kind k, FlowProvider or
// FlowProviderAccount, that b holds in its wire form, as decodeFlow
// says.
func decodeProvider(k FlowKind, b []byte) (FlowState, error) {
	switch k {
	case FlowProvider:
		var w providerWire
		if err := decodeStrict(b, &w); err != nil {
			return nil, flowDamaged(k, err)
		}
		purpose, err := parseSpelt(w.Purpose, PurposeSignIn, "a provider flow's purpose")
		if err != nil {
			return nil, flowDamaged(k, err)
		}
		invite, err := tokenOf(w.Invite)
		if err != nil {
			return nil, flowDamaged(k, err)
		}
		st := &ProviderState{
			Purpose: purpose, State: w.State, Nonce: w.Nonce, Verifier: w.Verifier,
			Started: time.UnixMilli(w.Started).UTC(), Invite: invite, Next: w.Next,
			CredentialChecked: w.CredentialChecked,
		}
		if w.Started <= 0 {
			st.Started = time.Time{}
		}
		if err := st.check(); err != nil {
			return nil, flowDamaged(k, err)
		}
		return st, nil
	case FlowProviderAccount:
		var w providerAccountWire
		if err := decodeStrict(b, &w); err != nil {
			return nil, flowDamaged(k, err)
		}
		invite, err := tokenOf(w.Invite)
		if err != nil {
			return nil, flowDamaged(k, err)
		}
		st := &ProviderAccountState{Issuer: w.Issuer, Subject: w.Subject, Invite: invite, Next: w.Next}
		if w.MFA {
			st.MFA = account.ProviderMFAAsserted
		}
		if w.Suggested != "" {
			if st.Suggested, err = account.ParseUsername(w.Suggested); err != nil {
				return nil, flowDamaged(k, err)
			}
		}
		if err := st.check(); err != nil {
			return nil, flowDamaged(k, err)
		}
		return st, nil
	case FlowSecondStep, FlowTOTPSetup, FlowPasskey, FlowNewCodes, FlowInvite:
	}
	return nil, fmt.Errorf("a flow's state was read as the kind %d, which is no provider flow's, %s", k, bug)
}
