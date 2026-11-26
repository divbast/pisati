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
	"time"

	"github.com/divbast/pisati/internal/config"
	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/crypto"
	"github.com/divbast/pisati/internal/store"
	"github.com/divbast/pisati/internal/store/storedb"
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
)

// ErrFlowGone is a flow that a token no longer names for what was asked:
// there is none, it was replaced by the browser's next one, it has
// expired, it is of another kind, or, for Save, it is spent.
var ErrFlowGone = errors.New("the flow has ended, or another has replaced it")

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
// *SecondStepState or *TOTPSetupState. Each is a pointer type, so a value
// of the struct alone is no FlowState. Flows seals it with the keyring,
// with each secret whole, and Load gives it back as it was saved.
//
//sumtype:decl
type FlowState interface {
	flowState()
}

// SecondStepState is the state of a FlowSecondStep: what the sign-in has
// proved so far.
type SecondStepState struct {
	First FirstFactor
}

// TOTPSetupState is the state of a FlowTOTPSetup: the key being set up,
// and, once a code has confirmed it, Confirmed and the set of recovery
// codes made for it, which nothing makes active until the user says they
// are saved. Codes is empty, or a whole set of auth.RecoveryCodesPerSet,
// and is empty until Confirmed: a confirmed set-up may have none, as an
// account with no password gets no recovery codes.
type TOTPSetupState struct {
	Key       auth.TOTPKey
	Codes     []auth.RecoveryCode
	Confirmed bool
}

func (*SecondStepState) flowState() {}
func (*TOTPSetupState) flowState()  {}

// Each variant is a FlowState as a pointer, and only as one.
var (
	_ FlowState = (*SecondStepState)(nil)
	_ FlowState = (*TOTPSetupState)(nil)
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
// The zero FlowFor says neither, and Start refuses it.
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

// Flow is a flow as Load finds it: its state, how many failed attempts
// Fail has counted on it, and whether it is spent, by a submit that
// claimed it or by the success it was for. A spent flow is kept until it
// expires, so that a second submit is told apart from a stale one.
type Flow struct {
	State    FlowState
	Attempts int
	Spent    bool
	// user is the flow's account, 0 for none.
	user auth.UserID
}

// User returns the account the flow is for, or false for a flow with none
// yet.
func (f Flow) User() (auth.UserID, bool) {
	return f.user, f.user > 0
}

// Flows keeps each browser's flow: the state of a sign-in or a set-up
// between the requests of its steps, in the database, named by a cookie
// that holds its token. The token is an auth.Token, 256 bits from the
// random source, and only its SHA-256 is stored, with the flow's kind,
// its account, its state sealed with the keyring for FlowField in its
// row, the failed attempts on it, and when it was spent. A browser has
// one flow at a time: Start replaces the one before.
//
// The cookie is set as every cookie of Pisati's is (HttpOnly,
// SameSite=Lax, Path=/, no Domain): __Host-pisati-flow and Secure over
// https, and pisati-flow over plain http on localhost, for development.
// It lives as long as its flow.
//
// Its methods are safe for concurrent use. The zero Flows has no
// database: its methods return an error.
type Flows struct {
	store  *store.Store
	keys   *crypto.Keyring
	cookie cookieSpec
	clock  func() time.Time
	rnd    io.Reader
}

// NewFlows returns the Flows kept in s, sealing their states with k,
// reading the time from clock, and drawing tokens from rnd, which must be
// safe for concurrent use, as crypto/rand's Reader is. Its cookie is
// named, and Secure or not, as Flows describes for base's scheme. It
// returns an error for a store Open did not return, a nil keyring, clock
// or rnd, or the zero base.
func NewFlows(s *store.Store, k *crypto.Keyring, base config.BaseURL, clock func() time.Time, rnd io.Reader) (*Flows, error) {
	var errs []error
	if s.DB() == nil {
		errs = append(errs, errors.New("app.NewFlows was given a store that store.Open did not return, "+bug))
	}
	if k == nil {
		errs = append(errs, errors.New("app.NewFlows was given no keyring, "+bug))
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
	return &Flows{store: s, keys: k, cookie: newCookieSpec(base, flowStem), clock: clock, rnd: rnd}, nil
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

// CookieName returns the name of the flow cookie: __Host-pisati-flow over
// https, and pisati-flow over plain http on localhost. It is "" for the
// zero Flows.
func (f *Flows) CookieName() string {
	if f == nil {
		return ""
	}
	return f.cookie.name
}

// Clear returns a cookie that expires the flow cookie at once: of the same
// name and attributes, empty and with Max-Age=0. It touches no database.
func (f *Flows) Clear() http.Cookie {
	if f == nil {
		return cookieSpec{}.cookie("", -1)
	}
	return f.cookie.cookie("", -1)
}

// Start starts a flow of kind k for who, holding st, and returns its
// cookie, with Max-Age the kind's lifetime. It replaces this browser's
// flow: prev is the token of the flow cookie the request came with, whose
// flow it deletes, of whatever kind, in the same transaction; the zero
// Token, for a request with no flow cookie, deletes none. The state is
// sealed for the new row, which is inserted and sealed in one transaction.
//
// A st that is not of kind k, or that breaks its variant's rules, the zero
// FlowFor, and a ForUser of a user that is not positive or has no
// account, are each a bug, and an error; so is a random source that
// fails.
func (f *Flows) Start(ctx context.Context, prev auth.Token, k FlowKind, who FlowFor, st FlowState) (http.Cookie, error) {
	if err := f.Made(); err != nil {
		return http.Cookie{}, err
	}
	var errs []error
	kind, plain, err := encodeFlowState(st)
	defer clear(plain)
	switch {
	case err != nil:
		errs = append(errs, err)
	case kind != k:
		errs = append(errs, fmt.Errorf("the state is a flow of %s, but the flow asked for is of the kind %d %q", kind, k,
			k.String()))
	}
	user := sql.NullInt64{}
	switch who.owner {
	case ownedByUser:
		if who.user <= 0 {
			errs = append(errs, fmt.Errorf("the flow is for the user ID %d, which is not above 0", who.user))
		}
		user = sql.NullInt64{Int64: int64(who.user), Valid: true}
	case ownedByNoUser:
	default:
		errs = append(errs, errors.New("the flow is for no one: it was given the zero FlowFor"))
	}
	if err := errors.Join(errs...); err != nil {
		return http.Cookie{}, fmt.Errorf("app.Flows.Start cannot start the flow asked for, %s: %w", bug, err)
	}
	tok, err := drawToken(f.rnd, "a new flow's token")
	if err != nil {
		return http.Cookie{}, err
	}
	digest := tok.Digest()
	now := f.clock()
	if err := f.store.InTx(ctx, func(q *storedb.Queries) error {
		if old := prev.Digest(); old != (auth.Digest{}) {
			if err := q.DeleteFlow(ctx, old[:]); err != nil {
				return fmt.Errorf("the browser's flow before this one cannot be deleted from the database: %w", err)
			}
		}
		id, err := q.InsertFlow(ctx, storedb.InsertFlowParams{
			IDHash: digest[:], Kind: k.String(), UserID: user,
			CreatedAt: now.UnixMilli(), ExpiresAt: now.Add(k.Lifetime()).UnixMilli(),
		})
		if err != nil {
			return fmt.Errorf("the new flow cannot be saved in the database: %w", err)
		}
		return f.seal(ctx, q, id, plain)
	}); err != nil {
		return http.Cookie{}, err
	}
	return f.cookie.cookie(tok.Reveal(), int(k.Lifetime()/time.Second)), nil
}

// seal stores plain, a state as encodeFlowState writes it, sealed for the
// row id, as that flow's state, through q.
func (f *Flows) seal(ctx context.Context, q *storedb.Queries, id int64, plain []byte) error {
	sealed, err := f.keys.Seal(plain, FlowField().Assoc(id))
	if err != nil {
		return fmt.Errorf("the flow's state cannot be encrypted: %w", err)
	}
	n, err := q.SetFlowPayload(ctx, storedb.SetFlowPayloadParams{Payload: sealed, ID: id})
	if err != nil {
		return fmt.Errorf("the flow's state cannot be saved in the database: %w", err)
	}
	if n != 1 {
		return fmt.Errorf("the flow %d, whose state was to be saved, is not in the database, %s", id, bug)
	}
	return nil
}

// Load returns the flow of kind k that t names, or false when it names
// none: the zero Token, which reads no database, a token with no flow, a
// flow replaced or expired, and a flow of another kind. A spent flow
// loads, with Spent, until it expires. A flow whose state does not open
// or decode, as no flow this Pisati writes, is an error, never taken for
// none; so is a kind that is not one of the constants.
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
	row, err := f.store.Queries().GetFlow(ctx, storedb.GetFlowParams{
		IDHash: digest[:], Kind: k.String(), Now: f.clock().UnixMilli(),
	})
	if errors.Is(err, sql.ErrNoRows) {
		return Flow{}, false, nil
	}
	if err != nil {
		return Flow{}, false, fmt.Errorf("the flow cannot be read from the database: %w", err)
	}
	plain, err := f.keys.Open(row.Payload, FlowField().Assoc(row.ID))
	if err != nil {
		return Flow{}, false, fmt.Errorf("the state of a flow of %s cannot be decrypted: %w", k, err)
	}
	st, err := decodeFlowState(k, plain)
	clear(plain)
	if err != nil {
		return Flow{}, false, err
	}
	flow := Flow{State: st, Attempts: int(row.Attempts), Spent: row.SpentAt.Valid}
	if row.UserID.Valid {
		flow.user = auth.UserID(row.UserID.Int64)
	}
	return flow, true, nil
}

// Save stores st as the state of the flow t names, sealed for its row, in
// place of the state it held. It returns ErrFlowGone, changing nothing,
// unless t names an unspent flow of st's kind that has not expired. A st
// that breaks its variant's rules is a bug, and an error.
func (f *Flows) Save(ctx context.Context, t auth.Token, st FlowState) error {
	if err := f.Made(); err != nil {
		return err
	}
	k, plain, err := encodeFlowState(st)
	defer clear(plain)
	if err != nil {
		return fmt.Errorf("app.Flows.Save cannot save the state it was given, %s: %w", bug, err)
	}
	digest := t.Digest()
	if digest == (auth.Digest{}) {
		return ErrFlowGone
	}
	return f.store.InTx(ctx, func(q *storedb.Queries) error {
		id, err := q.UnspentFlowID(ctx, storedb.UnspentFlowIDParams{
			IDHash: digest[:], Kind: k.String(), Now: f.clock().UnixMilli(),
		})
		if errors.Is(err, sql.ErrNoRows) {
			return ErrFlowGone
		}
		if err != nil {
			return fmt.Errorf("the flow cannot be read from the database: %w", err)
		}
		return f.seal(ctx, q, id, plain)
	})
}

// Claim marks the flow t names spent, through q, as Spend does, and
// reports whether this call did: false when the flow was spent already,
// by another submit's claim or by its success, or when there is no such
// flow, or it has expired. Of claims of one flow at once, exactly one
// wins. A submit that checks a code on a flow claims it first, in a
// transaction of its own that commits at once, and only the winner checks
// the code: so a second submit of the same code, or one that overlaps it,
// finds the flow spent, and counts no failure. The winner then either
// keeps the flow spent, as its success, or gives it back with Fail.
// CheckTOTP and UseRecoveryCode run outside any transaction, so they come
// after the claim's transaction, never inside it.
func (f *Flows) Claim(ctx context.Context, q *storedb.Queries, t auth.Token) (bool, error) {
	if err := f.Made(); err != nil {
		return false, err
	}
	digest := t.Digest()
	if digest == (auth.Digest{}) {
		return false, nil
	}
	n, err := q.ClaimFlow(ctx, storedb.ClaimFlowParams{Now: f.clock().UnixMilli(), IDHash: digest[:]})
	if err != nil {
		return false, fmt.Errorf("the flow cannot be claimed in the database: %w", err)
	}
	return n == 1, nil
}

// Fail counts a failed attempt on the flow t names, which this submit
// claimed with Claim before its check failed, and returns how many
// attempts are left before limit: limit less the attempts counted. While
// some are left, it gives the flow back, unspent, for the browser's next
// try; at the limit, it leaves the flow spent, and the browser starts
// again. It returns ErrFlowGone when t names no flow, or one that has
// expired. A flow that no submit has claimed, and a limit that is not
// positive, are each a bug, and an error, and change nothing.
func (f *Flows) Fail(ctx context.Context, t auth.Token, limit int) (int, error) {
	if err := f.Made(); err != nil {
		return 0, err
	}
	if limit <= 0 {
		return 0, fmt.Errorf("app.Flows.Fail was given the limit %d, but a limit is above 0, %s", limit, bug)
	}
	digest := t.Digest()
	if digest == (auth.Digest{}) {
		return 0, ErrFlowGone
	}
	var left int
	err := f.store.InTx(ctx, func(q *storedb.Queries) error {
		row, err := q.FlowAttempts(ctx, storedb.FlowAttemptsParams{IDHash: digest[:], Now: f.clock().UnixMilli()})
		if errors.Is(err, sql.ErrNoRows) {
			return ErrFlowGone
		}
		if err != nil {
			return fmt.Errorf("the flow cannot be read from the database: %w", err)
		}
		if !row.SpentAt.Valid {
			return fmt.Errorf("app.Flows.Fail was called for a flow that no submit claimed, but a submit claims its "+
				"flow before it checks a code, %s", bug)
		}
		attempts := row.Attempts + 1
		spent := row.SpentAt
		if attempts < int64(limit) {
			spent = sql.NullInt64{}
		}
		if _, err := q.SetFlowAttempts(ctx, storedb.SetFlowAttemptsParams{
			Attempts: attempts, SpentAt: spent, IDHash: digest[:],
		}); err != nil {
			return fmt.Errorf("the failed attempt cannot be counted in the database: %w", err)
		}
		left = max(limit-int(attempts), 0)
		return nil
	})
	if err != nil {
		return 0, err
	}
	return left, nil
}

// Spend marks the flow t names spent, through q, so that a use case
// spends it in the transaction that does what it was for. A flow spent
// already, as by the submit's own claim, keeps the time it was spent at.
// A spent flow is kept until it expires. It returns ErrFlowGone when t
// names no flow, or one that has expired.
func (f *Flows) Spend(ctx context.Context, q *storedb.Queries, t auth.Token) error {
	if err := f.Made(); err != nil {
		return err
	}
	digest := t.Digest()
	if digest == (auth.Digest{}) {
		return ErrFlowGone
	}
	n, err := q.SpendFlow(ctx, storedb.SpendFlowParams{Now: f.clock().UnixMilli(), IDHash: digest[:]})
	if err != nil {
		return fmt.Errorf("the flow cannot be marked spent in the database: %w", err)
	}
	if n == 0 {
		return ErrFlowGone
	}
	return nil
}

// Sweep deletes every flow that has expired by now, spent or not, and
// returns how many it deleted, those that expired first first, at most
// 500 in each write transaction. With none expired, it writes nothing. On
// an error it returns the error and how many it had deleted before it.
func (f *Flows) Sweep(ctx context.Context) (int, error) {
	if err := f.Made(); err != nil {
		return 0, err
	}
	now := f.clock().UnixMilli()
	n, err := sweepInBatches(ctx, f.store, func(ctx context.Context, q *storedb.Queries) (int64, error) {
		return q.SweepFlows(ctx, storedb.SweepFlowsParams{Now: now, Batch: rowBatch})
	})
	if err != nil {
		return n, fmt.Errorf("the expired flows cannot be deleted from the database: %w", err)
	}
	return n, nil
}

// secondStepWire is a SecondStepState as a flow's payload spells it.
type secondStepWire struct {
	First string `json:"first"`
}

// totpSetupWire is a TOTPSetupState as a flow's payload spells it: the
// key's bytes, through Raw, and each code's display form, through Reveal,
// each whole. Never through their MarshalText, which writes [redacted] in
// their place.
type totpSetupWire struct {
	Key       []byte   `json:"key"`
	Codes     []string `json:"codes"`
	Confirmed bool     `json:"confirmed"`
}

// check returns an error for a TOTPSetupState that breaks its rules: no
// key, codes other than none or a whole set, a zero code, or codes before
// it is confirmed.
func (s *TOTPSetupState) check() error {
	var errs []error
	if s.Key.Raw() == nil {
		errs = append(errs, errors.New("it holds no key"))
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

// encodeFlowState returns the kind of st and st as a flow's payload holds
// it, before it is sealed: JSON of its variant's wire form. A nil st, or
// one that breaks its variant's rules, is an error.
func encodeFlowState(st FlowState) (FlowKind, []byte, error) {
	switch s := st.(type) {
	case *SecondStepState:
		if s == nil || s.First.String() == "" {
			return 0, nil, errors.New("the second step's state has no first factor")
		}
		b, err := json.Marshal(secondStepWire{First: s.First.String()})
		return FlowSecondStep, b, err
	case *TOTPSetupState:
		if s == nil {
			return 0, nil, errors.New("the TOTP set-up's state is nil")
		}
		if err := s.check(); err != nil {
			return 0, nil, fmt.Errorf("the TOTP set-up's state breaks its rules: %w", err)
		}
		w := totpSetupWire{Key: s.Key.Raw(), Codes: make([]string, 0, len(s.Codes)), Confirmed: s.Confirmed}
		defer clear(w.Key)
		for _, c := range s.Codes {
			w.Codes = append(w.Codes, c.Reveal())
		}
		b, err := json.Marshal(w)
		return FlowTOTPSetup, b, err
	default:
		// No state, or a type outside app that embeds a variant: a bug.
		return 0, nil, fmt.Errorf("a flow's state of the type %T is none that app knows", st)
	}
}

// decodeFlowState returns the state of a flow of kind k that b, a payload
// opened, holds, as encodeFlowState wrote it. It refuses, with an error
// that does not repeat b, what this Pisati never writes: anything but one
// JSON object of the kind's wire form, a field it does not hold, a value
// its rules refuse, and a kind whose state this version does not hold.
func decodeFlowState(k FlowKind, b []byte) (FlowState, error) {
	switch k {
	case FlowSecondStep:
		var w secondStepWire
		if err := decodeStrict(b, &w); err != nil {
			return nil, flowDamaged(k, err)
		}
		first, err := parseSpelt(w.First, FirstPassword, "a first factor")
		if err != nil {
			return nil, flowDamaged(k, err)
		}
		return &SecondStepState{First: first}, nil
	case FlowTOTPSetup:
		var w totpSetupWire
		err := decodeStrict(b, &w)
		defer clear(w.Key)
		if err != nil {
			return nil, flowDamaged(k, err)
		}
		key, err := auth.ParseTOTPKey(w.Key)
		if err != nil {
			return nil, flowDamaged(k, err)
		}
		st := &TOTPSetupState{Key: key, Confirmed: w.Confirmed}
		for _, shown := range w.Codes {
			c, err := auth.ParseRecoveryCode(shown)
			if err != nil {
				return nil, flowDamaged(k, err)
			}
			st.Codes = append(st.Codes, c)
		}
		if err := st.check(); err != nil {
			return nil, flowDamaged(k, err)
		}
		return st, nil
	case FlowPasskey, FlowProvider:
		return nil, flowDamaged(k, errors.New("this version of Pisati holds no state for it"))
	}
	return nil, fmt.Errorf("a flow's state was read as the kind %d, which is none, %s", k, bug)
}

// decodeStrict decodes b, one JSON object and nothing after it, into v,
// refusing any field v does not have.
func decodeStrict(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return errors.New("it is not one JSON object of the fields a flow's state has")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("it holds more after its JSON object")
	}
	return nil
}

// flowDamaged returns the error for the state of a flow of kind k that
// does not decode, as cause says.
func flowDamaged(k FlowKind, cause error) error {
	return fmt.Errorf("the state of a flow of %s holds what this Pisati never writes: %w", k, cause)
}
