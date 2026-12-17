// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/divbast/pisati/internal/config"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/store"
	"github.com/divbast/pisati/internal/store/storedb"
)

// The fields of the passkeys' forms.
const (
	// FieldPasskey is a passkey ceremony's response, the JSON of the
	// browser's PublicKeyCredential, as the passkey script posts it.
	FieldPasskey Field = "credential"
	// FieldPasskeyName is a passkey's name.
	FieldPasskeyName Field = "name"
)

// The steps of a sign-in that a passkey takes, as the operator's log
// names them.
const (
	// stepPasskey is a sign-in with a passkey alone.
	stepPasskey signInStep = "passkey"
	// stepSecondPasskey is a passkey given at a sign-in's second step, in
	// place of a code.
	stepSecondPasskey signInStep = "second-step-passkey"
	// stepStepUpPasskey is a step-up with a passkey.
	stepStepUpPasskey signInStep = "step-up-passkey"
	// stepCurrentPasskey is the passkey a form that changes the factors
	// of an account with neither a password nor an app asks for.
	stepCurrentPasskey signInStep = "current-passkey"
)

// passkeyRefused is the message a refused passkey is logged with, at warn
// level, as every refused sign-in is: with the step and the account's
// public ID or unknownName, and nothing of the ceremony. A passkey is
// never guessed, so nothing is counted against the name or the browser.
const passkeyRefused = "passkey refused, and counted nowhere, as a passkey cannot be guessed"

// ErrPasskeysNeedDomain is a site whose base URL's host is an IP address:
// WebAuthn names a site by its domain, and a browser refuses a passkey
// ceremony on an address, so such a site offers no passkeys.
var ErrPasskeysNeedDomain = errors.New("passkeys need the site to be served at a domain name, not an IP address")

// PasskeyDeps is what NewPasskeys builds Passkeys from, each required:
// the store its transactions run in; the use cases whose credentials,
// flows, sessions, security log and device cookies it reads and writes;
// SignIn, whose end of a sign-in and checks of a current credential its
// ceremonies go through; Base, the site's base URL, whose host is the
// relying party's ID and name, and whose origin is the one origin a
// ceremony's response may name; Clock; and Rand, the random source of the
// passkeys' public IDs, which must be safe for concurrent use, as
// crypto/rand's Reader is. Passwords, whether a password signs in, is on
// unless the operator turned it off: then an enrolment that would set a
// new password sets up a passkey instead, as the enrolment page offers.
type PasskeyDeps struct {
	Store       *store.Store
	Credentials *Credentials
	Flows       *Flows
	Sessions    *Sessions
	Log         *SecurityLog
	Throttle    *Throttle
	SignIn      *SignIn
	Base        config.BaseURL
	Clock       func() time.Time
	Rand        io.Reader
	// Ways is how the site lets an account sign in, as serve builds it
	// from the settings: an account's links to providers count only at
	// its provider's issuer, and an enrolment offers a password only while
	// it lets a password sign in.
	Ways SignInWays
}

// Passkeys runs the passkey ceremonies, through go-webauthn: a sign-in
// with a passkey alone, by the button or the browser's autofill; a
// passkey at a sign-in's second step, in place of a code; a new passkey,
// at enrolment and from the sign-in and security page; a step-up, which
// a session that may only enrol, and whose account holds every factor it
// needs, gives as its proof too; and it renames and removes an account's
// passkeys.
//
// Each ceremony is two requests: the options, which start a FlowPasskey
// that replaces the browser's flow and holds the ceremony's data, and its
// challenge, sealed; then the browser's response, which claims that flow
// first, in the write transaction that checks the response and holds what
// it comes to, so that a challenge is used once. A second step's passkey
// keeps its ceremony in the second step's own flow instead, which its
// response claims as a code does.
//
// Every ceremony asks for a discoverable credential, the user verified
// and no attestation, as WebAuthn Level 3 and FIDO's passkey guidance
// recommend, and waits PasskeyLifetime for the browser. A passkey cannot
// be guessed, so no counter of the throttle's judges or counts a passkey
// sign-in, but at a second step, which a password began. A site whose
// base URL's host is an IP address offers no passkeys, as Offered says,
// and every ceremony there is *NotFoundError.
//
// Its methods are safe for concurrent use. The zero Passkeys has no
// database: its methods return an error.
type Passkeys struct {
	store    *store.Store
	creds    *Credentials
	flows    *Flows
	sessions *Sessions
	log      *SecurityLog
	throttle *Throttle
	signIn   *SignIn
	// wa is go-webauthn's relying party, nil when the site offers no
	// passkeys.
	wa    *webauthn.WebAuthn
	clock func() time.Time
	rnd   io.Reader
	ways  SignInWays
}

// NewPasskeys returns the Passkeys d describes, or an error naming each
// of d's fields that is missing. Its relying party's ID and name are the
// base URL's host, and its one origin the base URL's own. For a base URL
// whose host is an IP address, the Passkeys it returns offers none, and
// is no error: the site serves all else.
func NewPasskeys(d PasskeyDeps) (*Passkeys, error) {
	var errs []error
	missing := func(field, what string) {
		errs = append(errs, fmt.Errorf("app.NewPasskeys was given no PasskeyDeps.%s: %s, %s", field, what, bug))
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
	if d.Base == (config.BaseURL{}) {
		missing("Base", "the site's base URL (the zero BaseURL)")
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
	p := &Passkeys{
		store: d.Store, creds: d.Credentials, flows: d.Flows, sessions: d.Sessions, log: d.Log, throttle: d.Throttle,
		signIn: d.SignIn, clock: d.Clock, rnd: d.Rand, ways: d.Ways,
	}
	host := d.Base.Hostname()
	if _, err := netip.ParseAddr(host); err == nil {
		return p, nil
	}
	ceremony := webauthn.TimeoutConfig{Enforce: true, Timeout: PasskeyLifetime, TimeoutUVD: PasskeyLifetime}
	wa, err := webauthn.New(&webauthn.Config{
		RPID:                  host,
		RPDisplayName:         host,
		RPOrigins:             []string{d.Base.String()},
		AttestationPreference: protocol.PreferNoAttestation,
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			RequireResidentKey: protocol.ResidentKeyRequired(),
			ResidentKey:        protocol.ResidentKeyRequirementRequired,
			UserVerification:   protocol.VerificationRequired,
		},
		Timeouts: webauthn.TimeoutsConfig{Login: ceremony, Registration: ceremony},
	})
	if err != nil {
		return nil, fmt.Errorf("the passkeys' relying party cannot be set up for the base URL's host: %w", err)
	}
	p.wa = wa
	return p, nil
}

// Made returns nil for Passkeys that NewPasskeys made, and an error for
// any other, the zero Passkeys and a nil one among them, whose methods
// can do nothing: as a caller wiring it up checks.
func (p *Passkeys) Made() error {
	if p == nil || p.store == nil {
		return errors.New("app.Passkeys was used without app.NewPasskeys, " + bug)
	}
	return nil
}

// Offered reports whether the site offers passkeys: false for one whose
// base URL's host is an IP address, which WebAuthn cannot name, and for
// Passkeys that NewPasskeys did not make.
func (p *Passkeys) Offered() bool {
	return p.Made() == nil && p.wa != nil
}

// ready returns nil when p can run a ceremony: *NotFoundError when the site
// offers no passkeys, as for a page it does not have.
func (p *Passkeys) ready() error {
	if err := p.Made(); err != nil {
		return err
	}
	if p.wa == nil {
		return fmt.Errorf("%w: %w", &NotFoundError{}, ErrPasskeysNeedDomain)
	}
	return nil
}

// PasskeyAttempt is a passkey ceremony's response as the browser sent
// it: Flow, the token of its flow cookie, which names the ceremony;
// Response, the JSON of its PublicKeyCredential, which go-webauthn parses
// at the edge of the use case, once; and, as for a PasswordAttempt,
// Agent, Device and Session.
type PasskeyAttempt struct {
	Flow     auth.Token
	Response io.Reader
	Agent    auth.Agent
	Device   DeviceCookie
	Session  Session
}

// NewPasskey is the response of a ceremony that makes a passkey: Flow and
// Response as for a PasskeyAttempt; Name, the name its form gave, as it
// was typed; Current, the account's current password, as it was typed,
// which the add asks for as Enrolment.AsksPassword says, and is not read
// otherwise; and Device, the browser's device cookie.
type NewPasskey struct {
	Flow     auth.Token
	Response io.Reader
	Name     string
	Current  string
	Device   DeviceCookie
}

// Current is the current credential a form of the sign-in and security
// page gives before a change of a passkey: *TypedCurrent or
// *PasskeyCurrent, as Asks says the account asks for. Each is a pointer
// type, so a value of the struct alone is no Current.
//
//sumtype:decl
type Current interface {
	current()
}

// TypedCurrent is the account's password, or its app's code, exactly as
// it was typed.
type TypedCurrent struct {
	Value string
}

// PasskeyCurrent is an assertion of one of the account's passkeys, for an
// account that TakesPasskey says takes one: Flow, the token of the
// browser's flow cookie, which names the step-up ceremony StepUpOptions
// began, and Response, the JSON of its PublicKeyCredential.
type PasskeyCurrent struct {
	Flow     auth.Token
	Response string
}

func (*TypedCurrent) current()   {}
func (*PasskeyCurrent) current() {}

// Each variant is a Current as a pointer, and only as one.
var (
	_ Current = (*TypedCurrent)(nil)
	_ Current = (*PasskeyCurrent)(nil)
)

// PasskeyInfo is a passkey as its account's sign-in and security page
// lists it: its public ID, its name, and when it was added, in UTC.
type PasskeyInfo struct {
	ID    account.PublicID
	Name  account.PasskeyName
	Added time.Time
	// lastUsed is when it last signed a ceremony, the zero time for never.
	lastUsed time.Time
}

// LastUsed returns when the passkey last signed a ceremony, in UTC, or
// false when it never has.
func (i PasskeyInfo) LastUsed() (time.Time, bool) {
	return i.lastUsed, !i.lastUsed.IsZero()
}

// storedPasskey is a passkey's row, its credential decoded.
type storedPasskey struct {
	id   int64
	info PasskeyInfo
	cred webauthn.Credential
	// recovered is when a recovery added it, the zero time for none.
	recovered time.Time
}

// webauthnUser is an account as go-webauthn sees one: its user handle,
// the random bytes that name it to its passkeys and nothing else, never
// its username or public ID, as WebAuthn Level 3 §14.6.1 asks; its
// username, which an authenticator shows; and its passkeys'
// credentials.
type webauthnUser struct {
	handle []byte
	name   string
	creds  []webauthn.Credential
}

func (u *webauthnUser) WebAuthnID() []byte                         { return u.handle }
func (u *webauthnUser) WebAuthnName() string                       { return u.name }
func (u *webauthnUser) WebAuthnDisplayName() string                { return u.name }
func (u *webauthnUser) WebAuthnCredentials() []webauthn.Credential { return u.creds }

var _ webauthn.User = (*webauthnUser)(nil)

// userOf returns acct as go-webauthn sees it, through q, with its stored
// passkeys.
func (p *Passkeys) userOf(ctx context.Context, q *storedb.Queries, acct account.Account) (*webauthnUser, []storedPasskey,
	error,
) {
	handle, err := q.UserHandle(ctx, int64(acct.ID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, &UnauthenticatedError{}
	}
	if err != nil {
		return nil, nil, fmt.Errorf("the account's WebAuthn user handle cannot be read from the database: %w", err)
	}
	keys, err := passkeysOf(ctx, q, acct.ID)
	if err != nil {
		return nil, nil, err
	}
	u := &webauthnUser{handle: handle, name: acct.Username.String()}
	for _, k := range keys {
		u.creds = append(u.creds, k.cred)
	}
	return u, keys, nil
}

// passkeysOf returns the passkeys of the account user, through q, the
// oldest first. A row that holds what this Pisati never writes is an
// error.
func passkeysOf(ctx context.Context, q *storedb.Queries, user auth.UserID) ([]storedPasskey, error) {
	rows, err := q.UserPasskeys(ctx, int64(user))
	if err != nil {
		return nil, fmt.Errorf("the account's passkeys cannot be read from the database: %w", err)
	}
	keys := make([]storedPasskey, 0, len(rows))
	for _, r := range rows {
		var errs []error
		id, err := parsePublicID(r.PublicID)
		if err != nil {
			errs = append(errs, err)
		}
		name, err := account.ParsePasskeyName(r.Name)
		if err != nil {
			errs = append(errs, err)
		}
		var cred webauthn.Credential
		if err := json.Unmarshal(r.Credential, &cred); err != nil {
			errs = append(errs, errors.New("its credential is not one go-webauthn wrote"))
		} else if !bytes.Equal(cred.ID, r.CredentialID) {
			errs = append(errs, errors.New("its credential's ID is not the one its row names"))
		}
		if err := errors.Join(errs...); err != nil {
			return nil, fmt.Errorf("a passkey in the database cannot be read, %s: %w", restoreAdvice, err)
		}
		k := storedPasskey{id: r.ID, cred: cred, info: PasskeyInfo{
			ID: id, Name: name, Added: time.UnixMilli(r.CreatedAt).UTC(),
		}}
		if r.LastUsedAt.Valid {
			k.info.lastUsed = time.UnixMilli(r.LastUsedAt.Int64).UTC()
		}
		if r.RecoveredAt.Valid {
			k.recovered = time.UnixMilli(r.RecoveredAt.Int64).UTC()
		}
		keys = append(keys, k)
	}
	return keys, nil
}

// List returns the passkeys of the account user, the oldest first, as
// its sign-in and security page lists them: PasskeysPerAccount at most,
// as an account holds no more.
func (p *Passkeys) List(ctx context.Context, user auth.UserID) ([]PasskeyInfo, error) {
	if err := p.Made(); err != nil {
		return nil, err
	}
	var infos []PasskeyInfo
	err := p.store.InReadTx(ctx, func(q *storedb.Queries) error {
		keys, err := passkeysOf(ctx, q, user)
		for _, k := range keys {
			infos = append(infos, k.info)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return infos, nil
}

// optionsJSON returns v, a ceremony's options as go-webauthn makes them,
// as the JSON PublicKeyCredential's parseRequestOptionsFromJSON and
// parseCreationOptionsFromJSON take.
func optionsJSON(v any) (json.RawMessage, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("a passkey ceremony's options cannot be written as JSON: %w", err)
	}
	return b, nil
}

// parseAssertion reads r, a ceremony's response that asserts a passkey,
// once, as go-webauthn parses it: anything that is not one is *InvalidError of
// FieldPasskey with Malformed, whose error names no part of it.
func parseAssertion(r io.Reader) (*protocol.ParsedCredentialAssertionData, error) {
	if r == nil {
		return nil, &InvalidError{Field: FieldPasskey, Reason: Required}
	}
	parsed, err := protocol.ParseCredentialRequestResponseBody(r)
	if err != nil {
		return nil, &InvalidError{Field: FieldPasskey, Reason: Malformed}
	}
	return parsed, nil
}

// parseCreation reads r, a ceremony's response that makes a passkey, as
// parseAssertion reads an assertion.
func parseCreation(r io.Reader) (*protocol.ParsedCredentialCreationData, error) {
	if r == nil {
		return nil, &InvalidError{Field: FieldPasskey, Reason: Required}
	}
	parsed, err := protocol.ParseCredentialCreationResponseBody(r)
	if err != nil {
		return nil, &InvalidError{Field: FieldPasskey, Reason: Malformed}
	}
	return parsed, nil
}

// ceremonyOf claims the passkey ceremony flow names, through q, and
// returns the claim and its state, when it is live, unspent, for
// purpose, and of who: false, beside the claim when it won one, for any
// other, which the caller refuses. A claim lost is the zero Claimed.
func (p *Passkeys) ceremonyOf(ctx context.Context, q *storedb.Queries, flow auth.Token, purpose PasskeyPurpose,
	who FlowFor,
) (Claimed, *PasskeyState, bool, error) {
	claim, won, err := p.flows.Claim(ctx, q, flow, FlowPasskey)
	if err != nil || !won {
		return Claimed{}, nil, false, err
	}
	sf, ok, err := p.flows.read(ctx, q, flow.Digest(), FlowPasskey)
	if err != nil {
		return Claimed{}, nil, false, err
	}
	st, isPasskey := sf.flow.State.(*PasskeyState)
	if !ok || !isPasskey || st == nil || st.Purpose != purpose || sf.flow.who != who {
		return claim, nil, false, nil
	}
	return claim, st, true, nil
}

// lostCeremony returns what the response to a ceremony whose claim it
// lost comes to, read through q once the response that won it has
// committed: *AlreadyDone when that one succeeded, and the flow is kept
// spent with no failure; *StartOver when the flow is gone, or failed.
func (p *Passkeys) lostCeremony(ctx context.Context, q *storedb.Queries, flow auth.Token) (Result, error) {
	sf, ok, err := p.flows.read(ctx, q, flow.Digest(), FlowPasskey)
	switch {
	case err != nil:
		return nil, err
	case ok && sf.flow.Spent && sf.flow.Attempts == 0:
		return &AlreadyDone{}, nil
	}
	return &StartOver{}, nil
}

// used stores k's credential as cred, a ceremony it signed left it, with
// its counter and flags moved on, and now as when it was last used,
// through q.
func (p *Passkeys) used(ctx context.Context, q *storedb.Queries, user auth.UserID, k storedPasskey, cred *webauthn.Credential) error {
	b, err := json.Marshal(cred)
	if err != nil {
		return fmt.Errorf("a passkey's credential cannot be written as JSON: %w", err)
	}
	n, err := q.UsePasskey(ctx, storedb.UsePasskeyParams{
		Credential: b, LastUsedAt: sql.NullInt64{Int64: p.clock().UnixMilli(), Valid: true}, ID: k.id, UserID: int64(user),
	})
	if err != nil {
		return fmt.Errorf("the passkey's last use cannot be saved in the database: %w", err)
	}
	if n != 1 {
		return fmt.Errorf("the passkey %d, whose last use was to be saved, is not the account's in the database, %s", k.id,
			bug)
	}
	return nil
}

// storedOf returns the passkey of keys that cred, a credential a ceremony
// checked, is.
func storedOf(keys []storedPasskey, cred *webauthn.Credential) (storedPasskey, bool) {
	i := slices.IndexFunc(keys, func(k storedPasskey) bool { return bytes.Equal(k.cred.ID, cred.ID) })
	if i < 0 {
		return storedPasskey{}, false
	}
	return keys[i], true
}

// assertion is a passkey a ceremony's response proved, as check gives
// it: the account it belongs to, the passkey, and its credential as the
// ceremony left it.
type assertion struct {
	acct account.Account
	key  storedPasskey
	cred *webauthn.Credential
}

// discover checks parsed, an assertion of a discoverable credential,
// against data, the ceremony's, through q: go-webauthn finds the account
// by the credential's ID, among every account's passkeys, and checks that
// the user handle the authenticator gives is that account's, the origin,
// the relying party, the challenge, the user's presence and verification,
// and the signature. It returns the passkey proved, and true; false when
// it proves none, beside the account the credential ID names, if any, so
// that the operator's log names it. A credential whose counter went back,
// as a copied authenticator's would, proves none. Only a failure to read
// the database is an error.
func (p *Passkeys) discover(ctx context.Context, q *storedb.Queries, data webauthn.SessionData,
	parsed *protocol.ParsedCredentialAssertionData,
) (assertion, account.Account, bool, error) {
	var (
		found account.Account
		keys  []storedPasskey
		dbErr error
	)
	handler := func(rawID, _ []byte) (webauthn.User, error) {
		owner, err := q.PasskeyOwner(ctx, rawID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errors.New("no account holds the credential")
		}
		if err != nil {
			dbErr = fmt.Errorf("a passkey's account cannot be read from the database: %w", err)
			return nil, dbErr
		}
		acct, ok, err := accountIn(ctx, q, p.ways, auth.UserID(owner))
		if err != nil || !ok {
			dbErr = err
			return nil, errors.New("the credential's account cannot be read")
		}
		found = acct
		var u *webauthnUser
		u, keys, err = p.userOf(ctx, q, acct)
		if err != nil {
			dbErr = err
			return nil, err
		}
		return u, nil
	}
	_, cred, err := p.wa.ValidatePasskeyLogin(handler, data, parsed)
	if dbErr != nil {
		return assertion{}, account.Account{}, false, dbErr
	}
	if !proves(cred, err) {
		return assertion{}, found, false, nil
	}
	k, ok := storedOf(keys, cred)
	if !ok {
		return assertion{}, found, false, nil
	}
	return assertion{acct: found, key: k, cred: cred}, found, true, nil
}

// check checks parsed, an assertion, against data, the ceremony's, for
// acct, as the transaction q runs in reads it, as discover does for a
// credential of acct's: false when it proves none of acct's passkeys.
func (p *Passkeys) check(ctx context.Context, q *storedb.Queries, acct account.Account, data webauthn.SessionData,
	parsed *protocol.ParsedCredentialAssertionData,
) (assertion, bool, error) {
	u, keys, err := p.userOf(ctx, q, acct)
	if err != nil {
		return assertion{}, false, err
	}
	if len(keys) == 0 {
		return assertion{}, false, nil
	}
	if cred, err := p.wa.ValidateLogin(u, data, parsed); proves(cred, err) {
		k, ok := storedOf(keys, cred)
		return assertion{acct: acct, key: k, cred: cred}, ok, nil
	}
	return assertion{}, false, nil
}

// proves reports whether go-webauthn's check of an assertion, which gave
// cred and refused, the error of a response it does not take, proves the
// credential: no refusal, and a credential whose counter did not go back,
// as a copied authenticator's would. A refusal is the answer to the
// response, never a failure of the server's.
func proves(cred *webauthn.Credential, refused error) bool {
	return refused == nil && cred != nil && !cred.Authenticator.CloneWarning
}

// refused logs at's step as a passkey refused, at warn level, naming the
// account or unknownName.
func (p *Passkeys) refused(ctx context.Context, at *attempt) {
	acct := unknownName
	if at.known {
		acct = at.account.String()
	}
	p.signIn.logger.WarnContext(ctx, passkeyRefused, "step", string(at.step), "account", acct)
}

// SignInOptions begins a sign-in with a passkey alone, by a browser that
// names no account, from agent: a new ceremony, in a flow that replaces
// the browser's, prev, whose cookie it returns, with the ceremony's
// options, as PublicKeyCredential.parseRequestOptionsFromJSON takes
// them: no credentials listed, as the passkey names its account, and the
// user verified. The same options serve the button and the browser's
// autofill. It is *NotFoundError when the site offers no passkeys.
func (p *Passkeys) SignInOptions(ctx context.Context, prev auth.Token, agent auth.Agent) (json.RawMessage, http.Cookie,
	error,
) {
	if err := p.ready(); err != nil {
		return nil, http.Cookie{}, err
	}
	a, data, err := p.wa.BeginDiscoverableLogin()
	if err != nil {
		return nil, http.Cookie{}, fmt.Errorf("a passkey sign-in's options cannot be made: %w", err)
	}
	opts, err := optionsJSON(a.Response)
	if err != nil {
		return nil, http.Cookie{}, err
	}
	c, err := p.flows.Start(ctx, prev, FlowPasskey, ForNoUser(), agent, &PasskeyState{Purpose: PasskeySignIn, Data: *data})
	if err != nil {
		return nil, http.Cookie{}, err
	}
	return opts, c, nil
}

// Autofill reports whether the sign-in page of the browser whose flow
// cookie names flow starts the browser's autofill of passkeys, which asks
// for a ceremony of its own as the page loads: only when the browser is
// in the middle of no flow of another kind, which that ceremony would
// replace, and the site offers passkeys.
func (p *Passkeys) Autofill(ctx context.Context, flow auth.Token) (bool, error) {
	if !p.Offered() {
		return false, nil
	}
	k, live, err := p.flows.LiveKind(ctx, flow)
	if err != nil {
		return false, err
	}
	return !live || k == FlowPasskey, nil
}

// SignInFinish ends a sign-in with a passkey alone: a's response to the
// ceremony a.Flow names, which SignInOptions began. It returns what that
// comes to:
//   - *InvalidError of FieldPasskey with Malformed for a response that is none,
//     which touches no flow;
//   - *StartOver for a ceremony that is no live one: none, expired,
//     replaced, of another purpose, or one whose response was refused;
//   - *AlreadyDone for a ceremony another response has signed in with;
//   - *WrongCredentials for a passkey that proves no account, as discover
//     checks it, and, so that nothing tells its state, for one that
//     proves an account that is not active; the ceremony is then spent,
//     as its challenge is used once, and the refusal is logged as a
//     warning, naming the account its credential ID names, or none, and
//     nothing of the ceremony;
//   - for the passkey of an active account, the end of the sign-in, with
//     auth.MethodPasskey, as SignIn ends one once the throttle has
//     recorded it: a.Session ended, a new session, the browser's new
//     device cookie, signed-in recorded, and NoticeNewBrowser for a
//     browser new to the account; and the passkey's last use.
//
// No counter of the throttle's judges or counts it. It runs in one write
// transaction, which claims the ceremony first.
func (p *Passkeys) SignInFinish(ctx context.Context, a PasskeyAttempt) (Result, error) {
	if err := p.ready(); err != nil {
		return nil, err
	}
	parsed, err := parseAssertion(a.Response)
	if err != nil {
		return nil, err
	}
	at := &attempt{step: stepPasskey}
	var r Result
	refused := false
	err = p.store.InTx(ctx, func(q *storedb.Queries) error {
		claim, st, ok, err := p.ceremonyOf(ctx, q, a.Flow, PasskeySignIn, ForNoUser())
		switch {
		case err != nil:
			return err
		case claim == (Claimed{}):
			r, err = p.lostCeremony(ctx, q, a.Flow)
			return err
		case !ok:
			r = &StartOver{}
			_, err = p.flows.Fail(ctx, q, claim, 1)
			return err
		}
		proved, named, right, err := p.discover(ctx, q, st.Data, parsed)
		if err != nil {
			return err
		}
		if named.ID > 0 {
			at.account, at.known = named.PublicID, true
		}
		if !right || proved.acct.Admission() != account.AdmitActive {
			refused, r = true, &WrongCredentials{}
			_, err = p.flows.Fail(ctx, q, claim, 1)
			return err
		}
		su := stepUpFor(proved.key.recovered, p.clock())
		if r, err = p.signIn.signedIn(ctx, q, at, proved.acct, auth.MethodPasskey, su, a.Agent, a.Session,
			a.Device); err != nil {
			return err
		}
		if err := withdrawnBy(ctx, q, r, a.Flow, proved.acct.ID); err != nil {
			return err
		}
		if err := p.used(ctx, q, proved.acct.ID, proved.key, proved.cred); err != nil {
			return err
		}
		return p.flows.Spend(ctx, q, claim)
	})
	if err != nil {
		return nil, err
	}
	at.ops.write(ctx)
	if refused {
		p.refused(ctx, at)
	}
	return r, nil
}

// SecondStepOptions begins the ceremony of a passkey given at the second
// step that flow names, in place of a code: a ceremony for the step's
// account alone, its passkeys listed, whose data the step's flow keeps,
// in place of any earlier one's, and its options, as SignInOptions gives
// them. The browser keeps its flow cookie. It returns ErrFlowGone when
// flow names no second step that is live and unspent, *NotFoundError when the
// step's account holds no passkey, or the site offers none.
func (p *Passkeys) SecondStepOptions(ctx context.Context, flow auth.Token) (json.RawMessage, error) {
	if err := p.ready(); err != nil {
		return nil, err
	}
	var opts json.RawMessage
	err := p.store.InTx(ctx, func(q *storedb.Queries) error {
		claim, st, user, err := p.claimSecondStepFlow(ctx, q, flow)
		if err != nil {
			return err
		}
		acct, ok, err := accountIn(ctx, q, p.ways, user)
		switch {
		case err != nil:
			return err
		case !ok:
			return ErrFlowGone
		}
		u, keys, err := p.userOf(ctx, q, acct)
		if err != nil {
			return err
		}
		if len(keys) == 0 {
			return &NotFoundError{}
		}
		a, data, err := p.wa.BeginLogin(u)
		if err != nil {
			return fmt.Errorf("a passkey's options at a second step cannot be made: %w", err)
		}
		if opts, err = optionsJSON(a.Response); err != nil {
			return err
		}
		return p.flows.SaveClaimed(ctx, q, claim, &SecondStepState{First: st.First, Passkey: *data})
	})
	if err != nil {
		return nil, err
	}
	return opts, nil
}

// claimSecondStepFlow claims, through q, the second step that flow names,
// and returns the claim, its state and its account; ErrFlowGone when flow
// names no live, unspent second step of an account.
func (p *Passkeys) claimSecondStepFlow(ctx context.Context, q *storedb.Queries, flow auth.Token) (Claimed,
	*SecondStepState, auth.UserID, error,
) {
	claim, won, err := p.flows.Claim(ctx, q, flow, FlowSecondStep)
	if err != nil {
		return Claimed{}, nil, 0, err
	}
	if !won {
		return Claimed{}, nil, 0, ErrFlowGone
	}
	sf, ok, err := p.flows.read(ctx, q, flow.Digest(), FlowSecondStep)
	if err != nil {
		return Claimed{}, nil, 0, err
	}
	st, isStep := sf.flow.State.(*SecondStepState)
	user, mine := sf.flow.User()
	if !ok || !isStep || st == nil || !mine {
		return Claimed{}, nil, 0, ErrFlowGone
	}
	return claim, st, user, nil
}

// SecondStepFinish ends the second step a.Flow names with a passkey of
// its account, a's response to the ceremony SecondStepOptions began
// there, as SignIn.SecondFactor ends one with a code: in one write
// transaction that claims the step first, then judges it by the
// throttle, as the step a password began is judged, then checks the
// passkey, and holds the outcome. A passkey that proves none of the
// step's account's passkeys, a step with no ceremony begun, and every
// passkey of an account that is not active, are each answered exactly as
// a wrong code is: a failure counted on the throttle's counter and on the
// step, *WrongCode with the tries left, or *StartOver for the last; the
// ceremony is used once, so the step then holds none. The right passkey
// ends the sign-in, with auth.MethodPasskey, as the right code does, and
// is recorded as used. A response that is none is *InvalidError of
// FieldPasskey with Malformed, and counts no try.
func (p *Passkeys) SecondStepFinish(ctx context.Context, a PasskeyAttempt) (Result, error) {
	if err := p.ready(); err != nil {
		return nil, err
	}
	parsed, err := parseAssertion(a.Response)
	if err != nil {
		return nil, err
	}
	s := p.signIn
	at := &attempt{step: stepSecondPasskey}
	var r Result
	err = s.store.InTx(ctx, func(q *storedb.Queries) error {
		var err error
		r, err = p.secondStep(ctx, q, at, a, parsed)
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

// secondStep is SecondStepFinish's step, inside the transaction q runs
// in, as SignIn.secondFactor is a code's.
func (p *Passkeys) secondStep(ctx context.Context, q *storedb.Queries, at *attempt, a PasskeyAttempt,
	parsed *protocol.ParsedCredentialAssertionData,
) (Result, error) {
	var proved assertion
	return p.signIn.secondStepOutcome(ctx, q, at, secondStepRun{
		judged: byTriesAlone, flow: a.Flow, device: a.Device, agent: a.Agent, session: a.Session,
		check: func(ctx context.Context, q *storedb.Queries, acct account.Account, st *SecondStepState) (auth.Method,
			bool, error,
		) {
			if st.Passkey.Challenge == "" || acct.Admission() != account.AdmitActive {
				return auth.MethodPasskey, false, nil
			}
			var right bool
			var err error
			proved, right, err = p.check(ctx, q, acct, st.Passkey, parsed)
			return auth.MethodPasskey, right, err
		},
		// A passkey that proves nothing spends the step's ceremony: the
		// next one asks for new options.
		failed: func(ctx context.Context, q *storedb.Queries, claim Claimed, st *SecondStepState) (int, error) {
			return p.flows.FailWith(ctx, q, claim, SecondStepTries, &SecondStepState{First: st.First})
		},
		recovered: func(context.Context, *storedb.Queries, account.Account, auth.Method) (time.Time, error) {
			return proved.key.recovered, nil
		},
		signedIn: func(ctx context.Context, q *storedb.Queries, acct account.Account) error {
			return p.used(ctx, q, acct.ID, proved.key, proved.cred)
		},
	})
}

// addGate returns nil when s may make a passkey: a session after a
// recovery; a session that may only enrol, of an account that still
// lacks a second factor, as the enrolment page then offers a passkey; or
// a full session that stepped up within auth.StepUpWindow, which then
// takes up only an add the sign-in and security page began. A full
// session that has not stepped up is *StepUpRequiredError, the zero Session
// *UnauthenticatedError, and a session that may only enrol, of an account
// that lacks nothing a passkey gives, *ForbiddenError.
func (p *Passkeys) addGate(s Session) error {
	if err := p.ready(); err != nil {
		return err
	}
	if _, ok := s.User(); !ok {
		return &UnauthenticatedError{}
	}
	switch scope := s.Scope(); scope {
	case account.ScopeFull:
		if !s.Fresh(p.clock()) {
			return &StepUpRequiredError{}
		}
	case account.ScopeRecover:
	case account.ScopeEnrol:
		after, err := p.afterCode(s)
		if err != nil {
			return err
		}
		if !after && !lacksPasskey(s, p.ways) {
			return &ForbiddenError{}
		}
	default:
		return fmt.Errorf("a session has the scope %d, which app.Passkeys does not know, %s", scope, bug)
	}
	return nil
}

// afterCode reports whether s, a session that may only enrol, makes its
// passkey only after its app's current code: its enrolment offers
// ChooseCodeThenPasskey, while password sign-in is off, for an account a
// reset left with no way in but the app it kept. Such an add is begun by
// BeginAdd alone, with the code, and AddOptions and AddFinish take up no
// other.
func (p *Passkeys) afterCode(s Session) (bool, error) {
	if s.Scope() != account.ScopeEnrol {
		return false, nil
	}
	return codeThenPasskey(s.Scope(), s.Account(), s.start, p.ways)
}

// lacksPasskey reports whether s, a session that may only enrol, may make
// its account's first second factor a passkey, with nothing before it:
// its account holds no method, or a password or a provider with nothing
// beside it, as the enrolment page then offers a passkey while the site
// lets an account sign in as ways says.
func lacksPasskey(s Session, ways SignInWays) bool {
	switch s.Account().Missing() {
	case account.MissingFirstMethod, account.MissingSecondFactor:
		ok, err := offered(s, ways, ChoosePasskey)
		return ok && err == nil
	case account.MissingNothing, account.MissingPassword:
	}
	return false
}

// BeginAdd begins a new passkey for s's account from its sign-in and
// security page, when current is its current credential, as Asks says it
// asks for one: the password or the app's code, typed, checked as
// Manage's changes check it, or, for an account with neither, an
// assertion of one of its passkeys, which the step-up ceremony in the
// browser's flow asked for, checked in the transaction that takes it, and
// counted nowhere. The add is a new flow, which replaces the browser's,
// prev, marked as begun after the current credential, so that
// AddOptions takes it up for a full session, which it takes up no other
// add for; it returns the flow's cookie. Nothing changes until AddFinish.
// The same form sent again by s, once the first submit has begun its add,
// as Flows.begunBy finds it, begins none and checks no credential, so the
// code the first took counts no failure: it returns the zero http.Cookie,
// so the browser keeps the cookie the first gave it, and nil. The
// throttle still judges a code first: one it holds back is a
// *RateLimitedError.
// A session that may only enrol begins its add here too when it makes its
// passkey after its app's code, as afterCode says: current is that code,
// checked the same way, so that a reset's link alone adds no passkey to
// an account that kept its app.
// It returns the gate's errors, as Manage's changes do; a *ConflictError for
// an account that holds PasskeysPerAccount passkeys already; *ForbiddenError
// for a current credential of another kind than Asks names; and the
// current credential's answers: a wrong passkey is *InvalidError of
// FieldPasskey with Wrong.
func (p *Passkeys) BeginAdd(ctx context.Context, s Session, current Current, prev auth.Token, device DeviceCookie) (http.Cookie,
	error,
) {
	if err := p.ready(); err != nil {
		return http.Cookie{}, err
	}
	after, err := p.afterCode(s)
	if err != nil {
		return http.Cookie{}, err
	}
	if !after {
		if err := sensitive(s, p.clock()); err != nil {
			return http.Cookie{}, err
		}
	}
	a := s.Account()
	if a.Methods.Passkeys >= account.PasskeysPerAccount {
		return http.Cookie{}, &ConflictError{}
	}
	pr, err := p.proofOf(ctx, s, current, device)
	if err != nil {
		return http.Cookie{}, err
	}
	var c http.Cookie
	full := func(now account.Account) error {
		if now.Methods.Passkeys >= account.PasskeysPerAccount {
			return &ConflictError{}
		}
		// The account, as the transaction reads it, must still make its
		// passkey after its app's code: else another session has set up a
		// way in since.
		if still, err := codeThenPasskey(s.Scope(), now, s.start, p.ways); err != nil {
			return err
		} else if after && !still {
			return setUpAlready()
		}
		return nil
	}
	begun := func(q *storedb.Queries) (bool, error) {
		_, found, err := p.flows.begunBy(ctx, q, s, prev, FlowPasskey, func(st FlowState) bool {
			add, ok := st.(*PasskeyState)
			return ok && add != nil && add.Purpose == PasskeyAdd && add.CredentialChecked
		})
		return found, err
	}
	err = changeOnce(ctx, p.store, p.signIn, s, pr, device, full, begun,
		func(q *storedb.Queries, ops *opLog, _ account.Account) error {
			var err error
			c, err = p.flows.startBy(ctx, q, ops, prev, FlowPasskey, s, s.Agent(),
				&PasskeyState{Purpose: PasskeyAdd, CredentialChecked: true})
			return err
		})
	if err != nil {
		return http.Cookie{}, err
	}
	return c, nil
}

// SetUpTOTP begins the set-up of an authenticator app for s's account
// from its sign-in and security page, as Manage.SetUpTOTP does, for an
// account with neither a password nor an app, whose current credential
// is one of its passkeys, as Asks says: current is the assertion the
// step-up ceremony in the browser's flow asked for, checked in the
// transaction that begins the set-up, and counted nowhere. The set-up is
// a new flow, which replaces the browser's, prev, marked as begun after
// the current credential, so that the enrolment's steps take it up for a
// full session; it returns the flow's cookie, and nothing changes until
// the enrolment's Finish. It returns the gate's errors, as Manage's
// changes do; *ForbiddenError for a typed credential, which Manage.SetUpTOTP
// takes; and the passkey's answers: a response that is none is
// *InvalidError of FieldPasskey with Malformed, and a passkey that proves
// nothing *InvalidError of FieldPasskey with Wrong.
func (p *Passkeys) SetUpTOTP(ctx context.Context, s Session, current Current, prev auth.Token, device DeviceCookie) (
	http.Cookie, error,
) {
	if err := p.ready(); err != nil {
		return http.Cookie{}, err
	}
	if err := sensitive(s, p.clock()); err != nil {
		return http.Cookie{}, err
	}
	if _, typed := current.(*TypedCurrent); typed {
		return http.Cookie{}, &ForbiddenError{}
	}
	pr, err := p.proofOf(ctx, s, current, device)
	if err != nil {
		return http.Cookie{}, err
	}
	k, err := p.creds.NewTOTPKey()
	if err != nil {
		return http.Cookie{}, err
	}
	var c http.Cookie
	err = changeWith(ctx, p.store, p.signIn, s, pr, device, nil, func(q *storedb.Queries, ops *opLog, now account.Account) error {
		var err error
		c, err = p.flows.start(ctx, q, ops, prev, FlowTOTPSetup, ForUser(now.ID), s.Agent(),
			&TOTPSetupState{Key: k, CredentialChecked: true})
		return err
	})
	if err != nil {
		return http.Cookie{}, err
	}
	return c, nil
}

// RemoveTOTP removes the authenticator app of s's account, and its
// recovery codes, as Manage.RemoveTOTP does, when current is one of the
// account's passkeys, which an account with no password, an app and a
// passkey gives in place of the app's code: the assertion the step-up
// ceremony in the browser's flow asked for, checked in the transaction
// that removes the app, and counted nowhere. It returns the gate's
// errors, as Manage's changes do; the removal's, as Manage.RemoveTOTP
// returns them; *ForbiddenError for a typed credential, which
// Manage.RemoveTOTP takes, and for an account that takes no passkey; and
// the passkey's answers: a response that is none is *InvalidError of
// FieldPasskey with Malformed, and a passkey that proves nothing *InvalidError
// of FieldPasskey with Wrong.
func (p *Passkeys) RemoveTOTP(ctx context.Context, s Session, current Current, device DeviceCookie) (http.Cookie, error) {
	if err := p.ready(); err != nil {
		return http.Cookie{}, err
	}
	if err := sensitive(s, p.clock()); err != nil {
		return http.Cookie{}, err
	}
	if _, typed := current.(*TypedCurrent); typed || !TakesPasskey(s.Account()) {
		return http.Cookie{}, &ForbiddenError{}
	}
	if err := removal(s.Account(), account.RemoveTOTP); err != nil {
		return http.Cookie{}, err
	}
	pr, err := p.proofOf(ctx, s, current, device)
	if err != nil {
		return http.Cookie{}, err
	}
	return remover{store: p.store, signIn: p.signIn, log: p.log, sessions: p.sessions}.remove(ctx, s, pr, device,
		account.RemoveTOTP, auth.FactorTOTP, func(q *storedb.Queries, user auth.UserID) error {
			return p.creds.clearTOTP(ctx, q, user)
		})
}

// proofOf returns the proof of current, the current credential a form
// gave for s's account, as Asks and TakesPasskey say it takes one: a typed one through
// SignIn's proveCurrent; a passkey's assertion as a proof its change's
// transaction checks against the step-up ceremony its flow names. A
// credential of another kind is *ForbiddenError.
func (p *Passkeys) proofOf(ctx context.Context, s Session, current Current, device DeviceCookie) (proof, error) {
	a := s.Account()
	switch c := current.(type) {
	case *TypedCurrent:
		if c == nil || Asks(a) == AskPasskey {
			return nil, &ForbiddenError{}
		}
		return p.signIn.proveCurrent(ctx, s, c.Value, device)
	case *PasskeyCurrent:
		if c == nil || !TakesPasskey(a) {
			return nil, &ForbiddenError{}
		}
		return p.passkeyProofOf(c)
	}
	return nil, fmt.Errorf("a current credential of the type %T is none that app.Passkeys knows, %s", current, bug)
}

// passkeyProofOf returns c, a passkey's assertion given as a credential,
// as a proof its change's transaction checks against the step-up ceremony
// c's flow names, whatever the account asks for otherwise: its caller
// judges first whether the account takes a passkey there. An assertion
// that is none is *InvalidError of FieldPasskey with Malformed.
func (p *Passkeys) passkeyProofOf(c *PasskeyCurrent) (proof, error) {
	parsed, err := parseAssertion(strings.NewReader(c.Response))
	if err != nil {
		return nil, err
	}
	return &passkeyProof{check: func(ctx context.Context, q *storedb.Queries, ops *opLog, acct account.Account) (bool,
		error,
	) {
		return p.current(ctx, q, ops, acct, c.Flow, parsed)
	}}, nil
}

// current checks parsed, an assertion given as the current credential of
// acct, through q, against the step-up ceremony flow names, which it
// claims, and reports whether it proves one of acct's passkeys, as
// StepUpFinish checks one: a passkey proved is recorded as used; a
// refusal spends the ceremony, and holds its record for the operator's
// log in ops.
func (p *Passkeys) current(ctx context.Context, q *storedb.Queries, ops *opLog, acct account.Account, flow auth.Token,
	parsed *protocol.ParsedCredentialAssertionData,
) (bool, error) {
	claim, st, ok, err := p.ceremonyOf(ctx, q, flow, PasskeyStepUp, ForUser(acct.ID))
	if err != nil {
		return false, err
	}
	at := &attempt{step: stepCurrentPasskey, account: acct.PublicID, known: true}
	if ok {
		proved, right, err := p.check(ctx, q, acct, st.Data, parsed)
		if err != nil {
			return false, err
		}
		if right {
			if err := p.used(ctx, q, acct.ID, proved.key, proved.cred); err != nil {
				return false, err
			}
			return true, p.flows.Spend(ctx, q, claim)
		}
	}
	if claim != (Claimed{}) {
		if _, err := p.flows.Fail(ctx, q, claim, 1); err != nil {
			return false, err
		}
	}
	ops.add(func(ctx context.Context) { p.refused(ctx, at) })
	return false, nil
}

// AddOptions begins the ceremony that makes a passkey for s's account,
// when s may make one, as addGate says, and returns its options, as
// PublicKeyCredential.parseCreationOptionsFromJSON takes them: the
// account's user handle and username, a discoverable credential with the
// user verified, no attestation, the algorithms WebAuthn Level 3
// recommends, EdDSA, ES256 and RS256, and the account's passkeys
// excluded, so that an authenticator holding one is not asked for a
// second. For a session that may only enrol, or one after a recovery, the
// ceremony is a new flow, which replaces the browser's, prev, and whose
// cookie it returns. A full session, and one that may only enrol that
// makes its passkey after its app's code, as afterCode says, takes up
// instead the add that prev names, which BeginAdd began after the current
// credential, in place, and returns the zero http.Cookie, as the browser
// keeps its flow cookie. It returns addGate's errors; *ForbiddenError for a
// session that takes up an add and has none; and a *ConflictError for an
// account that holds PasskeysPerAccount passkeys already.
func (p *Passkeys) AddOptions(ctx context.Context, s Session, prev auth.Token) (json.RawMessage, http.Cookie, error) {
	if err := p.addGate(s); err != nil {
		return nil, http.Cookie{}, err
	}
	after, err := p.afterCode(s)
	if err != nil {
		return nil, http.Cookie{}, err
	}
	user, _ := s.User()
	var opts json.RawMessage
	var c http.Cookie
	err = inTx(ctx, p.store, func(q *storedb.Queries, ops *opLog) error {
		acct, ok, err := accountIn(ctx, q, p.ways, user)
		switch {
		case err != nil:
			return err
		case !ok:
			return &UnauthenticatedError{}
		case acct.Methods.Passkeys >= account.PasskeysPerAccount:
			return &ConflictError{}
		}
		var data *webauthn.SessionData
		if opts, data, err = p.addCreationOptions(ctx, q, acct); err != nil {
			return err
		}
		st := &PasskeyState{Purpose: PasskeyAdd, Data: *data}
		if s.Scope() != account.ScopeFull && !after {
			c, err = p.flows.start(ctx, q, ops, prev, FlowPasskey, ForUser(user), s.Agent(), st)
			return err
		}
		claim, begun, ok, err := p.ceremonyOf(ctx, q, prev, PasskeyAdd, ForUser(user))
		if err != nil {
			return err
		}
		if !ok || !begun.CredentialChecked || begun.waiting() {
			return &ForbiddenError{}
		}
		st.CredentialChecked = true
		return p.flows.SaveClaimed(ctx, q, claim, st)
	})
	if err != nil {
		return nil, http.Cookie{}, err
	}
	return opts, c, nil
}

// addCreationOptions begins, through q, the registration of a new passkey
// of acct, which excludes every passkey it has, and returns the options
// the browser is given and the ceremony's data.
func (p *Passkeys) addCreationOptions(ctx context.Context, q *storedb.Queries, acct account.Account) (json.RawMessage,
	*webauthn.SessionData, error,
) {
	u, keys, err := p.userOf(ctx, q, acct)
	if err != nil {
		return nil, nil, err
	}
	exclude := make([]protocol.CredentialDescriptor, 0, len(keys))
	for _, k := range keys {
		exclude = append(exclude, k.cred.Descriptor())
	}
	creation, data, err := p.wa.BeginRegistration(u,
		webauthn.WithCredentialParameters(webauthn.CredentialParametersRecommendedL3()), webauthn.WithExclusions(exclude))
	if err != nil {
		return nil, nil, fmt.Errorf("a new passkey's options cannot be made: %w", err)
	}
	opts, err := optionsJSON(creation.Response)
	if err != nil {
		return nil, nil, err
	}
	return opts, data, nil
}

// Adding reports whether flow names an add of a passkey that a full
// session may take up, s's: one the sign-in and security page began
// after the current credential, live and unspent, for the page that then
// runs its ceremony. A session of any other scope, and the zero Session,
// takes up none.
func (p *Passkeys) Adding(ctx context.Context, s Session, flow auth.Token) (bool, error) {
	if err := p.ready(); err != nil {
		return false, err
	}
	user, ok := s.User()
	after, err := p.afterCode(s)
	if err != nil {
		return false, err
	}
	if !ok || (s.Scope() != account.ScopeFull && !after) {
		return false, nil
	}
	f, live, err := p.flows.Load(ctx, flow, FlowPasskey)
	if err != nil || !live || f.Spent {
		return false, err
	}
	st, isPasskey := f.State.(*PasskeyState)
	owner, mine := f.User()
	return isPasskey && st != nil && mine && owner == user && st.Purpose == PasskeyAdd && st.CredentialChecked &&
		!st.waiting(), nil
}

// AddFinish ends the ceremony that makes a passkey for s's account: n's
// response to the ceremony n.Flow names, which AddOptions began, as
// go-webauthn checks one: the origin, the relying party, the challenge,
// the user's presence and verification, the algorithm, and attestation
// none. In one write transaction, which claims the ceremony first, it
// stores the passkey, named n.Name, or DefaultPasskeyName when that is
// empty once trimmed; records method-added for it, then, after a
// recovery, recovery-completed, raising the change's one notice for an
// account set up before; marks the account as set up; gives the browser,
// whose device cookie is n.Device, a new device cookie for the account,
// and marks its first sign-in, if it had none; and spends the ceremony.
// Then, as Enrolment.Finish ends an app's set-up:
//   - for an account whose application is waiting, s ends: *Waiting;
//   - for a session that a one-time link started, s ends: *SignInNext;
//   - for a session that may only enrol, s gets a new ID, in place,
//     signed in with the passkey, with the step-up stepUpOf gives: its
//     first passkey ends the account's enrolment;
//   - after a recovery, s gets a new ID, as recovered, with no step-up;
//   - for a full session, s gets a new ID, its method and step-up kept;
//     and the result is then *SignedIn.
//
// After a recovery, an account with a password and an app gets a new set
// of recovery codes beside the passkey: nothing is stored yet, the
// ceremony keeps the passkey and the codes, the result is *Continue, and
// FinishCodes ends it once the codes are saved.
//
// When the add asks for it, as Enrolment.AsksPassword says, as the set-up
// of an app asks for it, n.Current is the account's current password:
// SignIn's throttle judges it, and it is checked before the transaction,
// which then holds the account to the password checked, as
// Enrolment.ConfirmTOTP checks it. A wrong one counts a failure, is
// *InvalidError of FieldCurrentPassword with Wrong, and leaves the ceremony as
// it was; one held back is a *RateLimitedError.
//
// It returns addGate's errors; *InvalidError of FieldPasskeyName for a name
// ParsePasskeyName refuses, and of FieldPasskey with Malformed for a
// response that is none, each before anything is read; *AlreadyDone for
// a ceremony another response has ended; ErrFlowGone for a ceremony that
// is no live add of s's account, or, for a full session, none its
// sign-in and security page began; *InvalidError of FieldPasskey with Wrong
// for a response go-webauthn refuses, or a passkey some account holds
// already, which spends the ceremony; setUpAlready's *ConflictError when s may
// only enrol and its account has set up a second factor since; a
// *ConflictError for an account that holds PasskeysPerAccount passkeys
// already; and *UnauthenticatedError when the account has gone, or was turned
// off, or s ended, meanwhile.
func (p *Passkeys) AddFinish(ctx context.Context, s Session, n NewPasskey) (Result, error) {
	if err := p.addGate(s); err != nil {
		return nil, err
	}
	in, err := p.addFinishInput(ctx, s, n)
	if err != nil {
		return nil, err
	}
	user, _ := s.User()
	var r Result
	wrong := false
	err = inTx(ctx, p.store, func(q *storedb.Queries, ops *opLog) error {
		claim, st, ok, err := p.ceremonyOf(ctx, q, n.Flow, PasskeyAdd, ForUser(user))
		switch {
		case err != nil:
			return err
		case claim == (Claimed{}):
			r, err = p.addLostCeremony(ctx, q, n.Flow)
			return err
		case !ok || addCeremonyGone(s, st, in.after):
			return ErrFlowGone
		}
		acct, err := p.addable(ctx, q, s)
		if err != nil {
			return err
		}
		if in.asks {
			if err := p.signIn.passCurrent(ctx, q, acct, in.checked, n.Device); err != nil {
				return err
			}
		}
		var cred *webauthn.Credential
		if cred, wrong, err = p.addCredential(ctx, q, claim, acct, st, in.parsed); err != nil || wrong {
			return err
		}
		r, err = p.addStore(ctx, q, ops, s, acct, claim, st, *cred, in.name, n.Device)
		return err
	})
	if err := p.signIn.countChanged(ctx, s.Account(), n.Device, err); err != nil {
		return nil, err
	}
	if wrong {
		return nil, &InvalidError{Field: FieldPasskey, Reason: Wrong}
	}
	return r, nil
}

// addFinishInput is what AddFinish reads from its request before its
// transaction: the passkey's name, the browser's parsed answer, whether
// the session follows a code, as afterCode says, and whether its form
// asks for the current password, with the hash checked when it does.
type addFinishInput struct {
	name    account.PasskeyName
	parsed  *protocol.ParsedCredentialCreationData
	after   bool
	asks    bool
	checked auth.Hash
}

// addFinishInput reads n, AddFinish's request in s, in AddFinish's order:
// the name, the answer, whether s follows a code, and the current
// password, which it checks when s's form asks for it.
func (p *Passkeys) addFinishInput(ctx context.Context, s Session, n NewPasskey) (addFinishInput, error) {
	var in addFinishInput
	var err error
	if in.name, err = passkeyNameOr(n.Name); err != nil {
		return addFinishInput{}, err
	}
	if in.parsed, err = parseCreation(n.Response); err != nil {
		return addFinishInput{}, err
	}
	if in.after, err = p.afterCode(s); err != nil {
		return addFinishInput{}, err
	}
	if in.asks, in.checked, err = p.addCurrentChecked(ctx, s, n); err != nil {
		return addFinishInput{}, err
	}
	return in, nil
}

// addStore keeps cred, the passkey named name that s has just made for
// acct, through q: in a session that recovers an account with a password
// and an app, it waits in claim's ceremony beside a new set of recovery
// codes for the page to show, and the result is *Continue; otherwise it
// is added, as added says, and the ceremony is spent.
func (p *Passkeys) addStore(ctx context.Context, q *storedb.Queries, ops *opLog, s Session, acct account.Account,
	claim Claimed, st *PasskeyState, cred webauthn.Credential, name account.PasskeyName, device DeviceCookie,
) (Result, error) {
	if addHeldForRecovery(s, acct) {
		codes, err := p.creds.NewRecoverySet()
		if err != nil {
			return nil, err
		}
		return &Continue{}, p.flows.SaveClaimed(ctx, q, claim, &PasskeyState{
			Purpose: PasskeyAdd, Data: st.Data, Made: cred, Name: name, Codes: codes,
		})
	}
	r, err := p.added(ctx, q, ops, s, acct, cred, name, nil, device)
	if err != nil {
		return nil, err
	}
	return r, p.flows.Spend(ctx, q, claim)
}

// addCurrentChecked checks the current password that n holds, from n's
// browser, when s's form asks for it, as AddFinish describes, and returns
// whether it asks and the hash checked; false and the zero Hash when it
// does not.
func (p *Passkeys) addCurrentChecked(ctx context.Context, s Session, n NewPasskey) (bool, auth.Hash, error) {
	asks, err := asksCurrentPassword(ctx, p.store.Queries(), s)
	if err != nil || !asks {
		return false, auth.Hash{}, err
	}
	checked, err := p.signIn.checkCurrent(ctx, s, n.Current, n.Device)
	if err != nil {
		return false, auth.Hash{}, err
	}
	return true, checked, nil
}

// addLostCeremony answers an add whose ceremony flow no longer names,
// through q: *AlreadyDone when the passkey it made is stored already,
// and ErrFlowGone otherwise.
func (p *Passkeys) addLostCeremony(ctx context.Context, q *storedb.Queries, flow auth.Token) (Result, error) {
	r, err := p.lostCeremony(ctx, q, flow)
	if err != nil {
		return nil, err
	}
	if _, done := r.(*AlreadyDone); done {
		return r, nil
	}
	return nil, ErrFlowGone
}

// addCeremonyGone reports whether st, the add's ceremony, can no longer
// finish for s: it waits for its name or codes, has no challenge, or, for
// a full session or one after a code, has not checked the current
// credential.
func addCeremonyGone(s Session, st *PasskeyState, after bool) bool {
	return st.waiting() || st.Data.Challenge == "" ||
		(s.Scope() == account.ScopeFull || after) && !st.CredentialChecked
}

// addCredential returns, through q, the credential that parsed, the
// browser's answer to st's ceremony, makes for acct. An answer that does
// not verify, or whose credential is another passkey's already, counts a
// failure against claim, the ceremony, and returns true: it is wrong.
func (p *Passkeys) addCredential(ctx context.Context, q *storedb.Queries, claim Claimed, acct account.Account,
	st *PasskeyState, parsed *protocol.ParsedCredentialCreationData,
) (*webauthn.Credential, bool, error) {
	u, _, err := p.userOf(ctx, q, acct)
	if err != nil {
		return nil, false, err
	}
	cred, err := p.wa.CreateCredential(u, st.Data, parsed)
	taken := false
	if err == nil {
		if taken, err = credentialTaken(ctx, q, cred.ID); err != nil {
			return nil, false, err
		}
	}
	if err != nil || taken {
		_, err := p.flows.Fail(ctx, q, claim, 1)
		return nil, true, err
	}
	return cred, false, nil
}

// addHeldForRecovery reports whether the passkey s adds to acct waits in
// its ceremony for the recovery codes to show: in a session that
// recovers an account with a password and an app.
func addHeldForRecovery(s Session, acct account.Account) bool {
	return s.Scope() == account.ScopeRecover && acct.Methods.Password && acct.Methods.TOTP
}

// passkeyNameOr returns raw, a passkey's name as a form gave it, trimmed,
// as a PasskeyName, or DefaultPasskeyName when nothing is left: *InvalidError
// of FieldPasskeyName, with TooLong or Malformed, for one
// ParsePasskeyName refuses.
func passkeyNameOr(raw string) (account.PasskeyName, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return account.DefaultPasskeyName(), nil
	}
	return parsePasskeyName(trimmed)
}

// parsePasskeyName returns s as a PasskeyName, or the *InvalidError of
// FieldPasskeyName that ParsePasskeyName's refusal comes to: Required,
// TooLong or Malformed.
func parsePasskeyName(s string) (account.PasskeyName, error) {
	name, err := account.ParsePasskeyName(s)
	switch {
	case err == nil:
		return name, nil
	case errors.Is(err, account.ErrPasskeyNameEmpty):
		return account.PasskeyName{}, &InvalidError{Field: FieldPasskeyName, Reason: Required}
	case errors.Is(err, account.ErrPasskeyNameLong):
		return account.PasskeyName{}, &InvalidError{Field: FieldPasskeyName, Reason: TooLong}
	}
	return account.PasskeyName{}, &InvalidError{Field: FieldPasskeyName, Reason: Malformed}
}

// credentialTaken reports whether a passkey of some account has the
// credential ID id already, through q.
func credentialTaken(ctx context.Context, q *storedb.Queries, id []byte) (bool, error) {
	_, err := q.PasskeyOwner(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("whether a passkey is held already cannot be read from the database: %w", err)
	}
	return true, nil
}

// addable returns s's account as the transaction q runs in reads it, when
// a passkey may still be added to it there: *UnauthenticatedError when it has
// gone, or is turned off; setUpAlready's *ConflictError when s may only enrol
// and the account holds a second factor already, which another of its
// sessions set up since s was loaded; and a *ConflictError when it holds
// PasskeysPerAccount passkeys.
func (p *Passkeys) addable(ctx context.Context, q *storedb.Queries, s Session) (account.Account, error) {
	user, _ := s.User()
	acct, ok, err := accountIn(ctx, q, p.ways, user)
	switch {
	case err != nil:
		return account.Account{}, err
	case !ok, acct.Admission() == account.AdmitDisabled:
		return account.Account{}, &UnauthenticatedError{}
	case acct.Methods.Passkeys >= account.PasskeysPerAccount:
		return account.Account{}, &ConflictError{}
	}
	// A passkey after the app's code is still one while acct, as the
	// transaction reads it, still has no way in but its app; else, as for
	// any other enrolment, acct must still lack a second factor.
	after, err := codeThenPasskey(s.Scope(), acct, s.start, p.ways)
	if err != nil {
		return account.Account{}, err
	}
	if after {
		return acct, nil
	}
	if err := stillLacks(s, acct); err != nil {
		return account.Account{}, err
	}
	return acct, nil
}

// added stores cred, named name, as a passkey of acct, s's account as
// the transaction q runs in reads it, with codes, when there are any, in
// place of its recovery codes, and ends what AddFinish describes, from
// the browser whose device cookie is device; ops gets the operator's
// records.
func (p *Passkeys) added(ctx context.Context, q *storedb.Queries, ops *opLog, s Session, acct account.Account,
	cred webauthn.Credential, name account.PasskeyName, codes []auth.RecoveryCode, device DeviceCookie,
) (Result, error) {
	m, su, err := passkeyProvenBy(s, p.clock())
	if err != nil {
		return nil, err
	}
	var b [16]byte
	if _, err := io.ReadFull(p.rnd, b[:]); err != nil {
		return nil, fmt.Errorf("the %d random bytes of a new passkey's public ID cannot be read: %w", len(b), err)
	}
	public, err := account.NewPublicID(b)
	if err != nil {
		return nil, fmt.Errorf("a new passkey's public ID cannot be made: %w", err)
	}
	raw, err := json.Marshal(cred)
	if err != nil {
		return nil, fmt.Errorf("a passkey's credential cannot be written as JSON: %w", err)
	}
	now := p.clock()
	var recovered sql.NullInt64
	if s.Scope() == account.ScopeRecover {
		recovered = sql.NullInt64{Int64: now.UnixMilli(), Valid: true}
	}
	if err := q.InsertPasskey(ctx, storedb.InsertPasskeyParams{
		PublicID: public.String(), UserID: int64(acct.ID), CredentialID: cred.ID, Credential: raw, Name: name.String(),
		CreatedAt: now.UnixMilli(), RecoveredAt: recovered,
	}); err != nil {
		return nil, fmt.Errorf("the new passkey cannot be saved in the database: %w", err)
	}
	return enrolEnd{creds: p.creds, log: p.log, throttle: p.throttle, sessions: p.sessions}.enrolled(ctx, q, ops, s,
		acct, enrolledWith{factor: auth.FactorPasskey, codes: codes, method: m, stepUp: su, now: now}, device)
}

// passkeyProvenBy returns the method s proves once its account holds a
// new passkey, at now, and what becomes of its step-up: for a session
// that may only enrol, the passkey, with the step-up stepUpOf gives; for
// a session after a recovery, recovered, with no step-up; for a full
// session, its own method and step-up.
func passkeyProvenBy(s Session, now time.Time) (auth.Method, StepUpMark, error) {
	switch scope := s.Scope(); scope {
	case account.ScopeEnrol:
		return auth.MethodPasskey, stepUpOf(s, now), nil
	case account.ScopeRecover:
		return auth.MethodRecovered, StepUpNone, nil
	case account.ScopeFull:
		return s.Method(), StepUpKept, nil
	default:
		return 0, 0, fmt.Errorf("a session has the scope %d, which app.Passkeys does not know, %s", scope, bug)
	}
}

// Codes returns the new set of recovery codes of the passkey that flow
// names, made after a recovery, which waits on them: the same set each
// time, until FinishCodes makes them active. It returns ErrFlowGone when
// flow names no such passkey of s's account, live and unspent, and
// addGate's errors.
func (p *Passkeys) Codes(ctx context.Context, s Session, flow auth.Token) ([]auth.RecoveryCode, error) {
	if err := p.addGate(s); err != nil {
		return nil, err
	}
	user, _ := s.User()
	f, live, err := p.flows.Load(ctx, flow, FlowPasskey)
	if err != nil {
		return nil, err
	}
	st, isPasskey := f.State.(*PasskeyState)
	owner, mine := f.User()
	if !live || f.Spent || !isPasskey || st == nil || !mine || owner != user || !st.waiting() {
		return nil, ErrFlowGone
	}
	return slices.Clone(st.Codes), nil
}

// FinishCodes ends the add that flow names, of a passkey made after a
// recovery that waits on its codes, once saved says they are saved: in
// one transaction, which claims the ceremony first, it stores the
// passkey and makes the codes the account's, in place of its old ones,
// records method-added, recovery-codes-made and recovery-completed,
// raising the change's one notice, and ends it as AddFinish describes.
// It returns *AlreadyDone for an add another submit has ended;
// *InvalidError of FieldCodesSaved with Required when saved is not
// CodesSavedTicked, which changes nothing, so that the page shows the
// same codes again; ErrFlowGone when flow names no such add of s's
// account; *InvalidError of FieldPasskey with Wrong for a passkey some
// account holds already; AddFinish's refusals of the account as it is
// now; and addGate's errors.
func (p *Passkeys) FinishCodes(ctx context.Context, s Session, flow auth.Token, saved CodesSaved, device DeviceCookie) (Result,
	error,
) {
	if err := p.addGate(s); err != nil {
		return nil, err
	}
	user, _ := s.User()
	var r Result
	wrong := false
	err := inTx(ctx, p.store, func(q *storedb.Queries, ops *opLog) error {
		claim, st, ok, err := p.ceremonyOf(ctx, q, flow, PasskeyAdd, ForUser(user))
		switch {
		case err != nil:
			return err
		case claim == (Claimed{}):
			if r, err = p.lostCeremony(ctx, q, flow); err != nil {
				return err
			}
			if _, done := r.(*AlreadyDone); done {
				return nil
			}
			return ErrFlowGone
		case !ok, !st.waiting():
			return ErrFlowGone
		case saved != CodesSavedTicked:
			return &InvalidError{Field: FieldCodesSaved, Reason: Required}
		}
		acct, err := p.addable(ctx, q, s)
		if err != nil {
			return err
		}
		if taken, err := credentialTaken(ctx, q, st.Made.ID); err != nil {
			return err
		} else if taken {
			wrong = true
			_, err := p.flows.Fail(ctx, q, claim, 1)
			return err
		}
		if r, err = p.added(ctx, q, ops, s, acct, st.Made, st.Name, st.Codes, device); err != nil {
			return err
		}
		return p.flows.Spend(ctx, q, claim)
	})
	if err != nil {
		return nil, err
	}
	if wrong {
		return nil, &InvalidError{Field: FieldPasskey, Reason: Wrong}
	}
	return r, nil
}

// stepUpGate returns nil when s may ask for a step-up's ceremony: a full
// session, whatever its step-up; or a session that may only enrol, whose
// account holds every factor it needs and a passkey, which it proves the
// account's passkey with, as the enrolment page offers it, but a
// session a one-time link started, which signs no one in. A session after
// a recovery sets up a new second factor first: *ForbiddenError, as is any
// other session that may only enrol, and the zero Session is
// *UnauthenticatedError.
func (p *Passkeys) stepUpGate(s Session) error {
	if err := p.ready(); err != nil {
		return err
	}
	if _, ok := s.User(); !ok {
		return &UnauthenticatedError{}
	}
	switch scope := s.Scope(); scope {
	case account.ScopeFull:
		return nil
	case account.ScopeEnrol:
		if s.fromLink() || s.Account().Missing() != account.MissingNothing {
			return &ForbiddenError{}
		}
		if ok, err := offered(s, p.ways, ChoosePasskey); err != nil {
			return err
		} else if !ok {
			return &ForbiddenError{}
		}
		return nil
	case account.ScopeRecover:
		return &ForbiddenError{}
	default:
		return fmt.Errorf("a session has the scope %d, which app.Passkeys does not know, %s", scope, bug)
	}
}

// StepUpOptions begins a ceremony for one of the passkeys of s's
// account, when s may ask for one, as stepUpGate says: a step-up, the
// proof of a session that may only enrol, or the current credential that
// a change of an account with neither a password nor an app asks for. It
// is a new flow, which replaces the browser's, prev, and whose cookie it
// returns, with the ceremony's options: the account's passkeys listed,
// and the user verified. It returns stepUpGate's errors, and *ForbiddenError
// for an account with no passkey.
func (p *Passkeys) StepUpOptions(ctx context.Context, s Session, prev auth.Token) (json.RawMessage, http.Cookie, error) {
	if err := p.stepUpGate(s); err != nil {
		return nil, http.Cookie{}, err
	}
	user, _ := s.User()
	var opts json.RawMessage
	var c http.Cookie
	err := inTx(ctx, p.store, func(q *storedb.Queries, ops *opLog) error {
		acct, ok, err := accountIn(ctx, q, p.ways, user)
		switch {
		case err != nil:
			return err
		case !ok:
			return &UnauthenticatedError{}
		}
		opts, c, err = p.beginStepUp(ctx, q, ops, acct, prev, s.Agent())
		return err
	})
	if err != nil {
		return nil, http.Cookie{}, err
	}
	return opts, c, nil
}

// beginStepUp begins, through q, a ceremony for one of acct's passkeys,
// from agent, as StepUpOptions describes it: a new flow, of acct, which
// replaces the browser's, prev, and whose cookie it returns, with the
// ceremony's options, acct's passkeys listed. The flow's ceremony is
// what passkeyProofOf checks a current credential against. It is
// *ForbiddenError for an account with no passkey.
func (p *Passkeys) beginStepUp(ctx context.Context, q *storedb.Queries, ops *opLog, acct account.Account, prev auth.Token,
	agent auth.Agent,
) (json.RawMessage, http.Cookie, error) {
	u, keys, err := p.userOf(ctx, q, acct)
	if err != nil {
		return nil, http.Cookie{}, err
	}
	if len(keys) == 0 {
		return nil, http.Cookie{}, &ForbiddenError{}
	}
	a, data, err := p.wa.BeginLogin(u)
	if err != nil {
		return nil, http.Cookie{}, fmt.Errorf("a passkey step-up's options cannot be made: %w", err)
	}
	opts, err := optionsJSON(a.Response)
	if err != nil {
		return nil, http.Cookie{}, err
	}
	c, err := p.flows.start(ctx, q, ops, prev, FlowPasskey, ForUser(acct.ID), agent,
		&PasskeyState{Purpose: PasskeyStepUp, Data: *data})
	if err != nil {
		return nil, http.Cookie{}, err
	}
	return opts, c, nil
}

// StepUpFinish ends the ceremony a.Flow names, which StepUpOptions began
// for s, with a's response, a.Session being ignored for s. It returns:
//   - *InvalidError of FieldPasskey with Malformed for a response that is none;
//   - *StartOver for a ceremony that is no live one of s's account, and
//     *AlreadyDone for one another response has ended;
//   - *WrongCredentials for a passkey that proves none of the account's,
//     which spends the ceremony, and is logged as a warning, as a refused
//     passkey is;
//   - for the right passkey, *SignedIn: s gets a new ID, in place, signed
//     in with the passkey and stepped up now; a session that may only
//     enrol, which proves its account's passkey so, records signed-in
//     too, and marks the account's first sign-in, if it had none; the
//     browser gets a new device cookie; the passkey's last use is
//     recorded.
//
// No counter of the throttle's judges or counts it. It returns
// stepUpGate's errors, and *UnauthenticatedError when s has ended meanwhile.
func (p *Passkeys) StepUpFinish(ctx context.Context, s Session, a PasskeyAttempt) (Result, error) {
	if err := p.stepUpGate(s); err != nil {
		return nil, err
	}
	parsed, err := parseAssertion(a.Response)
	if err != nil {
		return nil, err
	}
	user, _ := s.User()
	at := &attempt{step: stepStepUpPasskey, account: s.Account().PublicID, known: true}
	var r Result
	refused := false
	err = p.store.InTx(ctx, func(q *storedb.Queries) error {
		claim, st, ok, err := p.ceremonyOf(ctx, q, a.Flow, PasskeyStepUp, ForUser(user))
		switch {
		case err != nil:
			return err
		case claim == (Claimed{}):
			r, err = p.lostCeremony(ctx, q, a.Flow)
			return err
		case !ok:
			r = &StartOver{}
			_, err = p.flows.Fail(ctx, q, claim, 1)
			return err
		}
		acct, ok, err := accountIn(ctx, q, p.ways, user)
		switch {
		case err != nil:
			return err
		case !ok:
			return &UnauthenticatedError{}
		}
		proved, right, err := p.check(ctx, q, acct, st.Data, parsed)
		if err != nil {
			return err
		}
		if !right {
			refused, r = true, &WrongCredentials{}
			_, err = p.flows.Fail(ctx, q, claim, 1)
			return err
		}
		if r, err = p.stepUpOrWait(ctx, q, &at.ops, s, acct, proved, a.Device); err != nil {
			return err
		}
		if err := p.used(ctx, q, acct.ID, proved.key, proved.cred); err != nil {
			return err
		}
		return p.flows.Spend(ctx, q, claim)
	})
	if err != nil {
		return nil, err
	}
	at.ops.write(ctx)
	if refused {
		p.refused(ctx, at)
	}
	return r, nil
}

// stepUpOrWait steps s up with proved, a passkey of acct that has just
// verified, through q, as steppedUp does; or, for a full session and a
// passkey set up in a recovery too recently to step up, leaves s as it
// was, and the result is *SetUpInRecovery.
func (p *Passkeys) stepUpOrWait(ctx context.Context, q *storedb.Queries, ops *opLog, s Session, acct account.Account,
	proved assertion, device DeviceCookie,
) (Result, error) {
	from, waiting := countsFrom(proved.key.recovered, p.clock())
	if waiting && s.Scope() == account.ScopeFull {
		// Right, but too new to step up: the session is left as it was.
		return &SetUpInRecovery{CountsFrom: from}, nil
	}
	return p.steppedUp(ctx, q, ops, s, acct, stepUpFor(proved.key.recovered, p.clock()), device)
}

// steppedUp ends StepUpFinish for the right passkey of acct, s's account
// as the transaction q runs in reads it, from the browser whose device
// cookie is device, as StepUpFinish describes, doing with s's step-up what
// su says: StepUpNone for a passkey a recovery added too recently, which
// proves a session that may only enrol but steps up none.
func (p *Passkeys) steppedUp(ctx context.Context, q *storedb.Queries, ops *opLog, s Session, acct account.Account,
	su StepUpMark, device DeviceCookie,
) (Result, error) {
	fresh, _, err := p.throttle.succeed(ctx, q, acct.ID, device)
	if err != nil {
		return nil, err
	}
	if s.Scope() == account.ScopeEnrol {
		ev := Event{Kind: EventSignedIn, Method: auth.MethodPasskey, Actor: ActorAccount, Agent: s.Agent()}
		if err := p.log.in(q, ops).record(ctx, acct.ID, ev); err != nil {
			return nil, err
		}
		if _, err := markFirstSignIn(ctx, q, acct.ID, p.clock()); err != nil {
			return nil, err
		}
	}
	c, err := p.sessions.rotate(ctx, q, ops, s, auth.MethodPasskey, su)
	if errors.Is(err, ErrSessionGone) {
		return nil, &UnauthenticatedError{}
	}
	if err != nil {
		return nil, err
	}
	return &SignedIn{Session: c, Device: fresh, Scope: acct.Scope(auth.MethodPasskey)}, nil
}

// Rename names the passkey of s's account whose public ID is id raw, as
// it was typed, trimmed, when s is a full session that stepped up within
// auth.StepUpWindow. It returns the gate's errors, as Manage's changes
// do; *InvalidError of FieldPasskeyName, with Required, TooLong or Malformed,
// for a name ParsePasskeyName refuses; and *NotFoundError when the account
// holds no such passkey.
func (p *Passkeys) Rename(ctx context.Context, s Session, id account.PublicID, raw string) error {
	if err := p.Made(); err != nil {
		return err
	}
	if err := sensitive(s, p.clock()); err != nil {
		return err
	}
	name, err := parsePasskeyName(strings.TrimSpace(raw))
	if err != nil {
		return err
	}
	user, _ := s.User()
	return p.store.InTx(ctx, func(q *storedb.Queries) error {
		n, err := q.RenamePasskey(ctx, storedb.RenamePasskeyParams{Name: name.String(), PublicID: id.String(), UserID: int64(user)})
		if err != nil {
			return fmt.Errorf("the passkey cannot be renamed in the database: %w", err)
		}
		if n == 0 {
			return &NotFoundError{}
		}
		return nil
	})
}

// Remove removes the passkey of s's account whose public ID is id, when
// current is its current credential, as BeginAdd checks it, and what is
// left meets the rules, as account.Account.CanRemove says: judged first,
// and again inside the transaction, as the account is then, before the
// current credential, so that two removals at once never both go, and
// the one overtaken is refused by the rules. The transaction records
// method-removed for the passkey, raising the change's notice, ends the
// account's second steps after a password, and gives s a new ID, its
// step-up kept; it returns the new session cookie. A removal the rules
// refuse is a *ConflictError that wraps account.ErrLastMethod or
// account.ErrBelowRule; one of a passkey the account does not hold
// *NotFoundError. It returns the gate's errors, and the current credential's
// answers, as BeginAdd does.
func (p *Passkeys) Remove(ctx context.Context, s Session, id account.PublicID, current Current, device DeviceCookie) (http.Cookie,
	error,
) {
	if err := p.Made(); err != nil {
		return http.Cookie{}, err
	}
	if err := sensitive(s, p.clock()); err != nil {
		return http.Cookie{}, err
	}
	if err := removal(s.Account(), account.RemovePasskey); err != nil {
		return http.Cookie{}, err
	}
	pr, err := p.proofOf(ctx, s, current, device)
	if err != nil {
		return http.Cookie{}, err
	}
	var c http.Cookie
	// Judged again as the account is now, before the current credential:
	// another removal may have committed since s was loaded.
	left := func(now account.Account) error { return removal(now, account.RemovePasskey) }
	err = changeWith(ctx, p.store, p.signIn, s, pr, device, left, func(q *storedb.Queries, ops *opLog, now account.Account) error {
		n, err := q.DeletePasskey(ctx, storedb.DeletePasskeyParams{PublicID: id.String(), UserID: int64(now.ID)})
		if err != nil {
			return fmt.Errorf("the passkey cannot be deleted from the database: %w", err)
		}
		if n == 0 {
			return &NotFoundError{}
		}
		log := p.log.in(q, ops)
		ev := Event{Kind: EventMethodRemoved, Factor: auth.FactorPasskey, Actor: ActorAccount, Agent: s.Agent()}
		if err := log.record(ctx, now.ID, ev); err != nil {
			return err
		}
		if err := endSecondSteps(ctx, log, now.ID, passwordSteps); err != nil {
			return err
		}
		c, err = p.sessions.rotate(ctx, q, ops, s, s.Method(), StepUpKept)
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
