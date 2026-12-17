// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/config"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/crypto"
	"github.com/divbast/pisati/internal/store"
	"github.com/divbast/pisati/internal/store/storedb"
)

// flowKinds is every kind of flow, with its lifetime and its column's
// spelling.
var flowKinds = []struct {
	kind     app.FlowKind
	lifetime time.Duration
	spelt    string
}{
	{app.FlowSecondStep, 5 * time.Minute, "second-step"},
	{app.FlowTOTPSetup, 30 * time.Minute, "totp-setup"},
	{app.FlowPasskey, 5 * time.Minute, "passkey"},
	{app.FlowProvider, 10 * time.Minute, "provider"},
	{app.FlowNewCodes, 30 * time.Minute, "new-codes"},
	{app.FlowProviderAccount, 10 * time.Minute, "provider-account"},
	{app.FlowInvite, 30 * time.Minute, "invite"},
}

// stateOf returns a state of kind k, for an account.
func stateOf(t testing.TB, k app.FlowKind) app.FlowState {
	t.Helper()
	switch k {
	case app.FlowProvider:
		return providerState(t, app.PurposeLink)
	case app.FlowProviderAccount:
		return &app.ProviderAccountState{Issuer: "https://id.example", Subject: "subject-1"}
	case app.FlowTOTPSetup:
		return confirmedSetup(t)
	case app.FlowNewCodes:
		return &app.NewCodesState{Codes: confirmedSetup(t).Codes}
	case app.FlowPasskey:
		return &app.PasskeyState{Purpose: app.PasskeyStepUp, Data: ceremonyData(t)}
	case app.FlowInvite:
		return &app.InviteState{Made: randomToken(t)}
	case app.FlowSecondStep:
	}
	return &app.SecondStepState{First: app.FirstPassword}
}

// providerState returns a provider flow's state of purpose p, its state,
// nonce and verifier each 32 random bytes, begun now.
func providerState(t testing.TB, p app.ProviderPurpose) *app.ProviderState {
	t.Helper()
	draw := func() string {
		var b [32]byte
		if _, err := rand.Read(b[:]); err != nil {
			t.Fatal(err)
		}
		return base64URL(b[:])
	}
	return &app.ProviderState{Purpose: p, State: draw(), Nonce: draw(), Verifier: draw(), Started: time.Now().UTC()}
}

// base64URL returns b as WebAuthn spells bytes: base64url, without
// padding.
func base64URL(b []byte) string {
	return base64.RawURLEncoding.EncodeToString(b)
}

// ceremonyData returns what a passkey ceremony keeps between its options
// and its finish: a new challenge, the relying party, and user
// verification required.
func ceremonyData(t testing.TB) webauthn.SessionData {
	t.Helper()
	var c [32]byte
	if _, err := rand.Read(c[:]); err != nil {
		t.Fatal(err)
	}
	return webauthn.SessionData{
		Challenge: base64URL(c[:]), RelyingPartyID: "blog.example", UserID: c[:], UserVerification: "required",
		Expires: at.Add(app.PasskeyLifetime),
	}
}

// totpSetup returns the state of a TOTP set-up with a new key, not yet
// confirmed.
func totpSetup(t testing.TB) *app.TOTPSetupState {
	t.Helper()
	var b [20]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	key, err := auth.NewTOTPKey(b)
	if err != nil {
		t.Fatal(err)
	}
	return &app.TOTPSetupState{Key: key}
}

// confirmedSetup returns the state of a TOTP set-up with a new key,
// confirmed by a code of the step before at's, and a set of recovery
// codes.
func confirmedSetup(t testing.TB) *app.TOTPSetupState {
	t.Helper()
	st := totpSetup(t)
	st.Confirmed, st.Used, st.Drift = true, auth.StepOf(at)-1, auth.DriftBehind
	for range auth.RecoveryCodesPerSet {
		var c [15]byte
		if _, err := rand.Read(c[:]); err != nil {
			t.Fatal(err)
		}
		code, err := auth.NewRecoveryCode(c)
		if err != nil {
			t.Fatal(err)
		}
		st.Codes = append(st.Codes, code)
	}
	return st
}

// flowWorld is a store with an account, user 1, and Flows on it, served
// from https://blog.example, with a clock the test sets.
type flowWorld struct {
	s     *store.Store
	dir   string
	k     *crypto.Keyring
	clock *fakeClock
	flows *app.Flows
}

func newFlowWorld(t *testing.T) *flowWorld {
	t.Helper()
	s, dir := newStore(t)
	k, _ := newKeyring(t, s)
	clock := newFakeClock(at)
	addUsers(t, s, 1, 2)
	return &flowWorld{s: s, dir: dir, k: k, clock: clock, flows: newFlows(t, s, k, clock.now, httpsBase)}
}

// start starts a flow of kind k for user 1 with st, replacing prev's, and
// returns its cookie and token.
func (w *flowWorld) start(t *testing.T, prev auth.Token, k app.FlowKind, st app.FlowState) (http.Cookie, auth.Token) {
	t.Helper()
	c, err := w.flows.Start(t.Context(), prev, k, app.ForUser(1), firefoxOnMac, st)
	if err != nil {
		t.Fatalf("Start(%s): %v", k, err)
	}
	return c, token(t, c.Value)
}

// load loads t's flow of kind k, failing the test on an error.
func (w *flowWorld) load(t *testing.T, tok auth.Token, k app.FlowKind) (app.Flow, bool) {
	t.Helper()
	f, ok, err := w.flows.Load(t.Context(), tok, k)
	if err != nil {
		t.Fatalf("Load(%s): %v", k, err)
	}
	return f, ok
}

// claim claims t's flow of kind k in a transaction of its own, and runs
// then in it with the claim when it wins, as a submit does, failing the
// test on an error; it reports whether the claim won.
func (w *flowWorld) claim(t *testing.T, tok auth.Token, k app.FlowKind, then func(*storedb.Queries, app.Claimed) error) bool {
	t.Helper()
	var won bool
	if err := w.s.InTx(t.Context(), func(q *storedb.Queries) error {
		c, ok, err := w.flows.Claim(t.Context(), q, tok, k)
		if err != nil || !ok {
			return err
		}
		won = true
		if then == nil {
			return nil
		}
		return then(q, c)
	}); err != nil {
		t.Fatalf("Claim: %v", err)
	}
	return won
}

// flowRows returns how many rows the flows table holds.
func flowRows(t *testing.T, s *store.Store) int {
	t.Helper()
	var n int
	if err := s.DB().QueryRowContext(t.Context(), `SELECT count(*) FROM flows`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// randomToken returns a new token, as another browser holds.
func randomToken(t testing.TB) auth.Token {
	t.Helper()
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	tok, err := auth.NewToken(b)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func TestFlowKinds(t *testing.T) {
	t.Parallel()
	for _, k := range flowKinds {
		if got := k.kind.String(); got != k.spelt {
			t.Errorf("%d.String() = %q, want %q", k.kind, got, k.spelt)
		}
		if got := k.kind.Lifetime(); got != k.lifetime {
			t.Errorf("%s.Lifetime() = %v, want %v", k.kind, got, k.lifetime)
		}
	}
	for _, none := range []app.FlowKind{0, app.FlowInvite + 1} {
		if none.String() != "" || none.Lifetime() != 0 {
			t.Errorf("FlowKind(%d) = %q, %v; want no spelling and no lifetime", none, none.String(), none.Lifetime())
		}
	}
	for f, want := range map[app.FirstFactor]struct {
		spelt    string
		recovery bool
	}{
		app.FirstPassword: {"password", true},
		app.FirstProvider: {"provider", false},
		0:                 {"", false},
		3:                 {"", false},
	} {
		if f.String() != want.spelt || f.TakesRecoveryCode() != want.recovery {
			t.Errorf("FirstFactor(%d) = %q, TakesRecoveryCode %t; want %q, %t", f, f.String(), f.TakesRecoveryCode(),
				want.spelt, want.recovery)
		}
	}
}

func TestFlowCookie(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		base, name string
		secure     bool
	}{
		{httpsBase, "__Host-flow", true},
		{localBase, "pisati-flow", false},
	} {
		t.Run(tc.base, func(t *testing.T) {
			s, _ := newStore(t)
			k, _ := newKeyring(t, s)
			addUsers(t, s, 1)
			flows := newFlows(t, s, k, time.Now, tc.base)
			if got := flows.CookieName(); got != tc.name {
				t.Errorf("CookieName = %q, want %q", got, tc.name)
			}
			for _, kind := range flowKinds {
				c, err := flows.Start(t.Context(), auth.Token{}, kind.kind, app.ForUser(1), firefoxOnMac, stateOf(t, kind.kind))
				if err != nil {
					t.Fatalf("Start(%s): %v", kind.kind, err)
				}
				maxAge := int(kind.lifetime / time.Second)
				want := fmt.Sprintf("%s=%s; Path=/; Max-Age=%d; HttpOnly; SameSite=Lax", tc.name, c.Value, maxAge)
				if tc.secure {
					want = fmt.Sprintf("%s=%s; Path=/; Max-Age=%d; HttpOnly; Secure; SameSite=Lax", tc.name, c.Value, maxAge)
				}
				if got := c.String(); got != want || c.Domain != "" {
					t.Errorf("Start(%s)'s cookie %s, want %s", kind.kind, got, want)
				}
				token(t, c.Value)
			}
			cleared := flows.Clear()
			want := tc.name + "=; Path=/; Max-Age=0; HttpOnly; SameSite=Lax"
			if tc.secure {
				want = tc.name + "=; Path=/; Max-Age=0; HttpOnly; Secure; SameSite=Lax"
			}
			if got := cleared.String(); got != want {
				t.Errorf("Clear's cookie %s, want %s", got, want)
			}
		})
	}
}

func TestFlowBoundToBrowser(t *testing.T) {
	t.Parallel()
	w := newFlowWorld(t)
	_, tok := w.start(t, auth.Token{}, app.FlowSecondStep, &app.SecondStepState{First: app.FirstPassword})
	if f, ok := w.load(t, tok, app.FlowSecondStep); !ok {
		t.Fatal("the browser's own token loads no flow")
	} else if st, isSecond := f.State.(*app.SecondStepState); !isSecond || st.First != app.FirstPassword {
		t.Errorf("the flow's state is %#v, want the second step after a password", f.State)
	}
	if _, ok := w.load(t, randomToken(t), app.FlowSecondStep); ok {
		t.Error("another browser's token loads the flow")
	}
	if _, ok := w.load(t, auth.Token{}, app.FlowSecondStep); ok {
		t.Error("the zero Token loads a flow")
	}
	for _, other := range []app.FlowKind{
		app.FlowTOTPSetup, app.FlowPasskey, app.FlowProvider, app.FlowNewCodes,
		app.FlowProviderAccount, app.FlowInvite,
	} {
		if _, ok := w.load(t, tok, other); ok {
			t.Errorf("the second step's token loads a flow of %s", other)
		}
	}
	for _, other := range []app.FlowKind{0, app.FlowInvite + 1} {
		if _, ok, err := w.flows.Load(t.Context(), tok, other); ok || err == nil {
			t.Errorf("Load of the kind %d = %t, %v; want none and an error", other, ok, err)
		}
	}
}

func TestFlowExpires(t *testing.T) {
	t.Parallel()
	for _, kind := range flowKinds {
		t.Run(kind.spelt, func(t *testing.T) {
			inBubble(t, func(t *testing.T, s *store.Store) {
				k, _ := newKeyring(t, s)
				addUsers(t, s, 1)
				flows := newFlows(t, s, k, time.Now, httpsBase)
				c, err := flows.Start(t.Context(), auth.Token{}, kind.kind, app.ForUser(1), firefoxOnMac, stateOf(t, kind.kind))
				if err != nil {
					t.Fatal(err)
				}
				tok := token(t, c.Value)
				time.Sleep(kind.lifetime - time.Millisecond)
				if _, ok, err := flows.Load(t.Context(), tok, kind.kind); err != nil || !ok {
					t.Errorf("a millisecond before its lifetime: Load = %t, %v; want the flow", ok, err)
				}
				time.Sleep(time.Millisecond)
				if _, ok, err := flows.Load(t.Context(), tok, kind.kind); err != nil || ok {
					t.Errorf("at its lifetime: Load = %t, %v; want none", ok, err)
				}
				if err := flows.Save(t.Context(), tok, stateOf(t, kind.kind)); !errors.Is(err, app.ErrFlowGone) {
					t.Errorf("Save of an expired flow: %v, want ErrFlowGone", err)
				}
				var won bool
				if err := s.InTx(t.Context(), func(q *storedb.Queries) error {
					var err error
					_, won, err = flows.Claim(t.Context(), q, tok, kind.kind)
					return err
				}); err != nil || won {
					t.Errorf("Claim of an expired flow = %t, %v; want false", won, err)
				}
			})
		})
	}
}

func TestFlowSealed(t *testing.T) {
	t.Parallel()
	w := newFlowWorld(t)
	st := confirmedSetup(t)
	_, tok := w.start(t, auth.Token{}, app.FlowTOTPSetup, st)
	var id int64
	var payload []byte
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT id, payload FROM flows`).Scan(&id, &payload); err != nil {
		t.Fatal(err)
	}
	plain, err := w.k.Open(payload, app.FlowField().Assoc(id))
	if err != nil {
		t.Fatalf("Open with FlowField().Assoc(%d): %v", id, err)
	}
	want, err := app.EncodeFlow(app.FlowTOTPSetup, app.ForUser(1), tok.Digest(), st)
	if err != nil {
		t.Fatal(err)
	}
	if string(plain) != string(want) {
		t.Error("the payload opens to something other than the flow's encoding: its kind, account, token and state")
	}
	for name, assoc := range map[string][]byte{
		"another flow's row":    app.FlowField().Assoc(id + 1),
		"an account's TOTP key": app.TOTPField().Assoc(id),
	} {
		if _, err := w.k.Open(payload, assoc); !errors.Is(err, crypto.ErrNotAuthentic) {
			t.Errorf("Open for %s: %v, want ErrNotAuthentic", name, err)
		}
	}
	secrets := [][]byte{st.Key.Raw(), []byte(st.Key.Base32())}
	for _, c := range st.Codes {
		secrets = append(secrets, []byte(c.Reveal()), []byte(strings.ReplaceAll(c.Reveal(), "-", "")))
	}
	wantNowhere(t, w.dir, "the flow's secrets", secrets...)
	wantNowhere(t, w.dir, "the flow's token", []byte(tok.Reveal()))
}

func TestFlowRoundTripKeepsSecrets(t *testing.T) {
	t.Parallel()
	w := newFlowWorld(t)
	st := totpSetup(t)
	_, tok := w.start(t, auth.Token{}, app.FlowTOTPSetup, st)
	f, ok := w.load(t, tok, app.FlowTOTPSetup)
	if !ok {
		t.Fatal("no flow")
	}
	got, isSetup := f.State.(*app.TOTPSetupState)
	if !isSetup || string(got.Key.Raw()) != string(st.Key.Raw()) || len(got.Codes) != 0 || got.Confirmed {
		t.Fatalf("the state loaded is %+v, want the key alone, unconfirmed", f.State)
	}

	confirmed := &app.TOTPSetupState{Key: st.Key, Codes: confirmedSetup(t).Codes, Confirmed: true, Used: auth.StepOf(at)}
	if err := w.flows.Save(t.Context(), tok, confirmed); err != nil {
		t.Fatalf("Save: %v", err)
	}
	f, ok = w.load(t, tok, app.FlowTOTPSetup)
	if !ok {
		t.Fatal("no flow after Save")
	}
	got, isSetup = f.State.(*app.TOTPSetupState)
	if !isSetup || string(got.Key.Raw()) != string(st.Key.Raw()) || !got.Confirmed || got.Used != auth.StepOf(at) ||
		got.Drift != auth.DriftNone {
		t.Fatalf("the state saved is %+v, want the key, confirmed by a code of at's step", f.State)
	}
	if len(got.Codes) != len(confirmed.Codes) {
		t.Fatalf("%d codes came back, want %d", len(got.Codes), len(confirmed.Codes))
	}
	for i := range got.Codes {
		if got.Codes[i].Reveal() != confirmed.Codes[i].Reveal() {
			t.Errorf("code %d came back as another", i+1)
		}
	}
	if f.Spent || f.Attempts != 0 {
		t.Errorf("Save left the flow spent %t, with %d attempts; want neither", f.Spent, f.Attempts)
	}
	// A refresh within the flow finds the same codes again.
	again, _ := w.load(t, tok, app.FlowTOTPSetup)
	if st, ok := again.State.(*app.TOTPSetupState); !ok || st.Codes[0].Reveal() != confirmed.Codes[0].Reveal() {
		t.Error("a second load gave other codes")
	}
}

// TestFlowPasskeyRoundTrip: a passkey ceremony's state, a sign-in's for
// no account and an add's for one, and a second step that holds a
// passkey's challenge beside its first factor, each come back from the
// database as they were saved.
func TestFlowPasskeyRoundTrip(t *testing.T) {
	t.Parallel()
	w := newFlowWorld(t)
	signIn := &app.PasskeyState{Purpose: app.PasskeySignIn, Data: ceremonyData(t)}
	signIn.Data.UserID = nil
	c, err := w.flows.Start(t.Context(), auth.Token{}, app.FlowPasskey, app.ForNoUser(), firefoxOnMac, signIn)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	tok := token(t, c.Value)
	f, ok := w.load(t, tok, app.FlowPasskey)
	if !ok || !sameState(f.State, signIn) {
		t.Fatalf("the sign-in's ceremony loaded as %+v, %t; want %+v", f.State, ok, signIn)
	}
	if _, mine := f.User(); mine {
		t.Error("the sign-in's ceremony names an account")
	}
	pending := pendingPasskey(t)
	if err := w.flows.Save(t.Context(), tok, pending); err != nil {
		t.Fatalf("Save of a passkey waiting on its codes: %v", err)
	}
	if f, ok = w.load(t, tok, app.FlowPasskey); !ok || !sameState(f.State, pending) {
		t.Fatalf("the passkey waiting on its codes loaded as %+v, %t", f.State, ok)
	}
	begun := &app.PasskeyState{Purpose: app.PasskeyAdd, CredentialChecked: true}
	_, tok = w.start(t, tok, app.FlowPasskey, begun)
	if f, ok = w.load(t, tok, app.FlowPasskey); !ok || !sameState(f.State, begun) {
		t.Fatalf("an add begun after the current credential loaded as %+v, %t", f.State, ok)
	}
	second := &app.SecondStepState{First: app.FirstPassword, Passkey: ceremonyData(t)}
	_, tok = w.start(t, tok, app.FlowSecondStep, &app.SecondStepState{First: app.FirstPassword})
	if err := w.flows.Save(t.Context(), tok, second); err != nil {
		t.Fatalf("Save of a second step's passkey challenge: %v", err)
	}
	if f, ok = w.load(t, tok, app.FlowSecondStep); !ok || !sameState(f.State, second) {
		t.Fatalf("the second step loaded as %+v, %t; want its passkey's challenge kept", f.State, ok)
	}
}

// TestFlowFailWith: a failure counted with a new state leaves the flow
// holding that state, given back while tries are left and kept spent at
// the last; a claim that no longer holds counts nothing; a state of
// another kind is refused.
func TestFlowFailWith(t *testing.T) {
	t.Parallel()
	w := newFlowWorld(t)
	_, tok := w.start(t, auth.Token{}, app.FlowSecondStep,
		&app.SecondStepState{First: app.FirstPassword, Passkey: ceremonyData(t)})
	cleared := &app.SecondStepState{First: app.FirstPassword}
	for want := 1; want >= 0; want-- {
		var left int
		w.claim(t, tok, app.FlowSecondStep, func(q *storedb.Queries, c app.Claimed) error {
			var err error
			left, err = w.flows.FailWith(t.Context(), q, c, 2, cleared)
			return err
		})
		f, ok := w.load(t, tok, app.FlowSecondStep)
		if !ok || left != want || f.Spent != (want == 0) || !sameState(f.State, cleared) {
			t.Errorf("FailWith left %d tries, the flow spent %t, holding %+v; want %d, spent at the last, the state given",
				left, f.Spent, f.State, want)
		}
	}
	if err := w.s.InTx(t.Context(), func(q *storedb.Queries) error {
		_, err := w.flows.FailWith(t.Context(), q, app.Claimed{}, 2, cleared)
		return err
	}); err == nil {
		t.Error("FailWith of the zero Claimed: no error")
	}
	_, other := w.start(t, auth.Token{}, app.FlowSecondStep, &app.SecondStepState{First: app.FirstPassword})
	w.claim(t, other, app.FlowSecondStep, func(q *storedb.Queries, c app.Claimed) error {
		if _, err := w.flows.FailWith(t.Context(), q, c, 2, totpSetup(t)); err == nil {
			t.Error("FailWith with a state of another kind: no error")
		}
		return nil
	})
}

// TestFlowLiveKind: a flow's kind is read while it is live, and not once
// it is spent or has expired, nor for a token with no flow.
func TestFlowLiveKind(t *testing.T) {
	t.Parallel()
	w := newFlowWorld(t)
	_, tok := w.start(t, auth.Token{}, app.FlowTOTPSetup, totpSetup(t))
	if k, live, err := w.flows.LiveKind(t.Context(), tok); err != nil || !live || k != app.FlowTOTPSetup {
		t.Errorf("LiveKind = %s, %t, %v; want totp-setup", k, live, err)
	}
	for name, none := range map[string]auth.Token{"no token": {}, "a token with no flow": randomToken(t)} {
		if _, live, err := w.flows.LiveKind(t.Context(), none); err != nil || live {
			t.Errorf("LiveKind of %s = %t, %v; want none", name, live, err)
		}
	}
	w.claim(t, tok, app.FlowTOTPSetup, func(*storedb.Queries, app.Claimed) error { return nil })
	if _, live, err := w.flows.LiveKind(t.Context(), tok); err != nil || live {
		t.Errorf("LiveKind of a spent flow = %t, %v; want none", live, err)
	}
	_, tok = w.start(t, tok, app.FlowSecondStep, &app.SecondStepState{First: app.FirstPassword})
	w.clock.set(at.Add(app.SecondStepLifetime))
	if _, live, err := w.flows.LiveKind(t.Context(), tok); err != nil || live {
		t.Errorf("LiveKind of an expired flow = %t, %v; want none", live, err)
	}
}

func TestFlowSave(t *testing.T) {
	t.Parallel()
	w := newFlowWorld(t)
	_, tok := w.start(t, auth.Token{}, app.FlowTOTPSetup, totpSetup(t))
	if err := w.flows.Save(t.Context(), tok, &app.SecondStepState{First: app.FirstPassword}); !errors.Is(err, app.ErrFlowGone) {
		t.Errorf("Save of another kind's state: %v, want ErrFlowGone", err)
	}
	if err := w.flows.Save(t.Context(), randomToken(t), totpSetup(t)); !errors.Is(err, app.ErrFlowGone) {
		t.Errorf("Save under another token: %v, want ErrFlowGone", err)
	}
	for name, st := range map[string]app.FlowState{
		"no state":                             nil,
		"a nil state":                          (*app.TOTPSetupState)(nil),
		"the zero key":                         &app.TOTPSetupState{},
		"codes before it is confirmed":         &app.TOTPSetupState{Key: totpSetup(t).Key, Codes: confirmedSetup(t).Codes},
		"a set of fewer codes":                 &app.TOTPSetupState{Key: totpSetup(t).Key, Codes: confirmedSetup(t).Codes[:3], Confirmed: true, Used: 1},
		"a zero code":                          &app.TOTPSetupState{Key: totpSetup(t).Key, Codes: make([]auth.RecoveryCode, auth.RecoveryCodesPerSet), Confirmed: true, Used: 1},
		"confirmed by no code's step":          &app.TOTPSetupState{Key: totpSetup(t).Key, Confirmed: true},
		"confirmed by a negative step":         &app.TOTPSetupState{Key: totpSetup(t).Key, Confirmed: true, Used: -1},
		"a code's step before it is confirmed": &app.TOTPSetupState{Key: totpSetup(t).Key, Used: 1},
		"a drift before it is confirmed":       &app.TOTPSetupState{Key: totpSetup(t).Key, Drift: auth.DriftBehind},
		"a drift ahead":                        &app.TOTPSetupState{Key: totpSetup(t).Key, Confirmed: true, Used: 1, Drift: 1},
		"a drift of two steps":                 &app.TOTPSetupState{Key: totpSetup(t).Key, Confirmed: true, Used: 1, Drift: -2},
		"a second step of no factor":           &app.SecondStepState{},
		"a second step of no known factor":     &app.SecondStepState{First: 3},
	} {
		if err := w.flows.Save(t.Context(), tok, st); err == nil || errors.Is(err, app.ErrFlowGone) {
			t.Errorf("Save of %s: %v, want an error that is not ErrFlowGone", name, err)
		}
	}
	if !w.claim(t, tok, app.FlowTOTPSetup, nil) {
		t.Fatal("the claim was lost")
	}
	if err := w.flows.Save(t.Context(), tok, totpSetup(t)); !errors.Is(err, app.ErrFlowGone) {
		t.Errorf("Save of a claimed flow: %v, want ErrFlowGone", err)
	}
}

func TestFlowAttempts(t *testing.T) {
	t.Parallel()
	w := newFlowWorld(t)
	_, tok := w.start(t, auth.Token{}, app.FlowSecondStep, &app.SecondStepState{First: app.FirstPassword})
	const limit = 5
	for n := 1; n <= limit; n++ {
		// The claim commits first here, so that the flow loads as spent
		// while it holds; a Claimed counts in a later transaction too.
		var c app.Claimed
		if !w.claim(t, tok, app.FlowSecondStep, func(_ *storedb.Queries, claimed app.Claimed) error {
			c = claimed
			return nil
		}) {
			t.Fatalf("attempt %d: the claim was lost", n)
		}
		if f, _ := w.load(t, tok, app.FlowSecondStep); !f.Spent {
			t.Errorf("attempt %d: the claimed flow loads as not spent", n)
		}
		var left int
		if err := w.s.InTx(t.Context(), func(q *storedb.Queries) error {
			var err error
			left, err = w.flows.Fail(t.Context(), q, c, limit)
			return err
		}); err != nil {
			t.Fatalf("attempt %d: Fail: %v", n, err)
		}
		if left != limit-n {
			t.Errorf("attempt %d: %d left, want %d", n, left, limit-n)
		}
		f, ok := w.load(t, tok, app.FlowSecondStep)
		if !ok || f.Attempts != n {
			t.Fatalf("attempt %d: Load = %+v, %t; want the flow with %d attempts", n, f, ok, n)
		}
		if spent := n == limit; f.Spent != spent {
			t.Errorf("attempt %d: spent %t, want %t", n, f.Spent, spent)
		}
	}
	if w.claim(t, tok, app.FlowSecondStep, nil) {
		t.Error("a flow at its limit was claimed again")
	}

	_, other := w.start(t, auth.Token{}, app.FlowSecondStep, &app.SecondStepState{First: app.FirstPassword})
	if w.claim(t, other, app.FlowTOTPSetup, nil) {
		t.Error("a second step was claimed as a flow of another kind")
	}
	var stale app.Claimed
	w.claim(t, other, app.FlowSecondStep, func(q *storedb.Queries, c app.Claimed) error {
		stale = c
		for _, bad := range []int{0, -1} {
			if _, err := w.flows.Fail(t.Context(), q, c, bad); err == nil || errors.Is(err, app.ErrFlowGone) {
				t.Errorf("Fail with the limit %d: %v, want a bug's error", bad, err)
			}
		}
		if _, err := w.flows.Fail(t.Context(), q, app.Claimed{}, limit); err == nil || errors.Is(err, app.ErrFlowGone) {
			t.Errorf("Fail of the zero Claimed: %v, want a bug's error", err)
		}
		if err := w.flows.Spend(t.Context(), q, app.Claimed{}); err == nil || errors.Is(err, app.ErrFlowGone) {
			t.Errorf("Spend of the zero Claimed: %v, want a bug's error", err)
		}
		if _, err := w.flows.Fail(t.Context(), nil, c, limit); err == nil {
			t.Error("Fail with no Queries: no error")
		}
		left, err := w.flows.Fail(t.Context(), q, c, limit)
		if err != nil || left != limit-1 {
			t.Errorf("Fail = %d, %v; want %d left", left, err, limit-1)
		}
		return nil
	})
	// The claim was given back: it counts and spends nothing any more.
	if err := w.s.InTx(t.Context(), func(q *storedb.Queries) error {
		if _, err := w.flows.Fail(t.Context(), q, stale, limit); !errors.Is(err, app.ErrFlowGone) {
			t.Errorf("Fail of a claim given back: %v, want ErrFlowGone", err)
		}
		if err := w.flows.Spend(t.Context(), q, stale); !errors.Is(err, app.ErrFlowGone) {
			t.Errorf("Spend of a claim given back: %v, want ErrFlowGone", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if f, _ := w.load(t, other, app.FlowSecondStep); f.Attempts != 1 || f.Spent {
		t.Errorf("after a stale Fail and Spend: %d attempts, spent %t; want 1 and not spent", f.Attempts, f.Spent)
	}

	_, third := w.start(t, auth.Token{}, app.FlowSecondStep, &app.SecondStepState{First: app.FirstPassword})
	w.claim(t, third, app.FlowSecondStep, func(q *storedb.Queries, c app.Claimed) error {
		left, err := w.flows.Fail(t.Context(), q, c, 1)
		if err != nil || left != 0 {
			t.Errorf("Fail with the limit 1 = %d, %v; want 0 left", left, err)
		}
		return nil
	})
	if f, _ := w.load(t, third, app.FlowSecondStep); !f.Spent {
		t.Error("the flow past a limit of 1 is not spent")
	}
}

// TestFlowClaimOnce: of submits that claim one flow at once, each in the
// write transaction that holds its outcome, one wins; every other waits
// for the lock, then finds the flow spent, and counts no failure.
func TestFlowClaimOnce(t *testing.T) {
	t.Parallel()
	w := newFlowWorld(t)
	_, tok := w.start(t, auth.Token{}, app.FlowSecondStep, &app.SecondStepState{First: app.FirstPassword})
	const submits = 8
	var winners atomic.Int64
	together(t, submits, func() {
		if err := w.s.InTx(t.Context(), func(q *storedb.Queries) error {
			c, won, err := w.flows.Claim(t.Context(), q, tok, app.FlowSecondStep)
			if err != nil || !won {
				return err
			}
			winners.Add(1)
			return w.flows.Spend(t.Context(), q, c)
		}); err != nil {
			t.Errorf("a submit's transaction: %v", err)
		}
	})
	if n := winners.Load(); n != 1 {
		t.Fatalf("%d of %d claims at once won, want exactly 1", n, submits)
	}
	if f, _ := w.load(t, tok, app.FlowSecondStep); !f.Spent || f.Attempts != 0 {
		t.Errorf("after the claims: spent %t, %d attempts; want spent, and no failure counted", f.Spent, f.Attempts)
	}
}

func TestFlowSpentKept(t *testing.T) {
	t.Parallel()
	inBubble(t, func(t *testing.T, s *store.Store) {
		k, _ := newKeyring(t, s)
		addUsers(t, s, 1)
		flows := newFlows(t, s, k, time.Now, httpsBase)
		c, err := flows.Start(t.Context(), auth.Token{}, app.FlowSecondStep, app.ForUser(1), firefoxOnMac,
			&app.SecondStepState{First: app.FirstProvider})
		if err != nil {
			t.Fatal(err)
		}
		tok := token(t, c.Value)
		time.Sleep(time.Minute)
		if err := s.InTx(t.Context(), func(q *storedb.Queries) error {
			claim, won, err := flows.Claim(t.Context(), q, tok, app.FlowSecondStep)
			if err != nil || !won {
				return errors.Join(err, errors.New("the claim was lost"))
			}
			return flows.Spend(t.Context(), q, claim)
		}); err != nil {
			t.Fatalf("Claim and Spend: %v", err)
		}
		time.Sleep(app.SecondStepLifetime - time.Minute - time.Millisecond)
		f, ok, err := flows.Load(t.Context(), tok, app.FlowSecondStep)
		if err != nil || !ok || !f.Spent {
			t.Fatalf("just before its lifetime: Load = %+v, %t, %v; want the flow, spent", f, ok, err)
		}
		if st, isSecond := f.State.(*app.SecondStepState); !isSecond || st.First != app.FirstProvider {
			t.Errorf("the spent flow's state is %#v, want the second step after a provider", f.State)
		}
		time.Sleep(time.Millisecond)
		if _, ok, err := flows.Load(t.Context(), tok, app.FlowSecondStep); err != nil || ok {
			t.Errorf("at its lifetime: Load = %t, %v; want none", ok, err)
		}
	})
}

func TestFlowReplaced(t *testing.T) {
	t.Parallel()
	w := newFlowWorld(t)
	_, first := w.start(t, auth.Token{}, app.FlowSecondStep, &app.SecondStepState{First: app.FirstPassword})
	_, second := w.start(t, first, app.FlowTOTPSetup, totpSetup(t))
	if _, ok := w.load(t, first, app.FlowSecondStep); ok {
		t.Error("the first flow still loads after the second replaced it")
	}
	if _, ok := w.load(t, second, app.FlowTOTPSetup); !ok {
		t.Error("the second flow does not load")
	}
	if n := flowRows(t, w.s); n != 1 {
		t.Errorf("%d flows stored, want the one", n)
	}
	// A prev that names no flow, as one swept, replaces nothing.
	_, third := w.start(t, randomToken(t), app.FlowSecondStep, &app.SecondStepState{First: app.FirstPassword})
	if _, ok := w.load(t, second, app.FlowTOTPSetup); !ok {
		t.Error("a Start with another browser's token ended this browser's flow")
	}
	if _, ok := w.load(t, third, app.FlowSecondStep); !ok {
		t.Error("the third flow does not load")
	}
	if first.Reveal() == second.Reveal() || second.Reveal() == third.Reveal() {
		t.Error("two flows have the same token")
	}
}

func TestFlowUser(t *testing.T) {
	t.Parallel()
	w := newFlowWorld(t)
	c, err := w.flows.Start(t.Context(), auth.Token{}, app.FlowSecondStep, app.ForUser(2), firefoxOnMac,
		&app.SecondStepState{First: app.FirstPassword})
	if err != nil {
		t.Fatal(err)
	}
	f, _ := w.load(t, token(t, c.Value), app.FlowSecondStep)
	if user, ok := f.User(); !ok || user != 2 {
		t.Errorf("User() = %d, %t; want 2, true", user, ok)
	}
	c, err = w.flows.Start(t.Context(), auth.Token{}, app.FlowSecondStep, app.ForNoUser(), firefoxOnMac,
		&app.SecondStepState{First: app.FirstProvider})
	if err != nil {
		t.Fatal(err)
	}
	f, _ = w.load(t, token(t, c.Value), app.FlowSecondStep)
	if user, ok := f.User(); ok || user != 0 {
		t.Errorf("User() of a flow for no account = %d, %t; want none", user, ok)
	}
	if user, ok := (app.Flow{}).User(); ok || user != 0 {
		t.Errorf("User() of the zero Flow = %d, %t; want none", user, ok)
	}
}

func TestStartRefuses(t *testing.T) {
	t.Parallel()
	w := newFlowWorld(t)
	second := &app.SecondStepState{First: app.FirstPassword}
	for name, call := range map[string]func() (http.Cookie, error){
		"the zero FlowFor": func() (http.Cookie, error) {
			return w.flows.Start(t.Context(), auth.Token{}, app.FlowSecondStep, app.FlowFor{}, firefoxOnMac, second)
		},
		"the user 0": func() (http.Cookie, error) {
			return w.flows.Start(t.Context(), auth.Token{}, app.FlowSecondStep, app.ForUser(0), firefoxOnMac, second)
		},
		"a user that does not exist": func() (http.Cookie, error) {
			return w.flows.Start(t.Context(), auth.Token{}, app.FlowSecondStep, app.ForUser(99), firefoxOnMac, second)
		},
		"no state": func() (http.Cookie, error) {
			return w.flows.Start(t.Context(), auth.Token{}, app.FlowSecondStep, app.ForUser(1), firefoxOnMac, nil)
		},
		"a state of another kind": func() (http.Cookie, error) {
			return w.flows.Start(t.Context(), auth.Token{}, app.FlowTOTPSetup, app.ForUser(1), firefoxOnMac, second)
		},
		"the zero kind": func() (http.Cookie, error) {
			return w.flows.Start(t.Context(), auth.Token{}, 0, app.ForUser(1), firefoxOnMac, second)
		},
		"a provider flow with an invite, which only a sign-in holds": func() (http.Cookie, error) {
			st := providerState(t, app.PurposeLink)
			st.Invite = randomToken(t)
			return w.flows.Start(t.Context(), auth.Token{}, app.FlowProvider, app.ForUser(1), firefoxOnMac, st)
		},
		"a provider flow with a short state": func() (http.Cookie, error) {
			st := providerState(t, app.PurposeSignIn)
			st.State = st.State[:42]
			return w.flows.Start(t.Context(), auth.Token{}, app.FlowProvider, app.ForNoUser(), firefoxOnMac, st)
		},
		"a provider flow of no purpose": func() (http.Cookie, error) {
			st := providerState(t, app.PurposeSignIn)
			st.Purpose = 0
			return w.flows.Start(t.Context(), auth.Token{}, app.FlowProvider, app.ForNoUser(), firefoxOnMac, st)
		},
		"a provider account with no subject": func() (http.Cookie, error) {
			return w.flows.Start(t.Context(), auth.Token{}, app.FlowProviderAccount, app.ForNoUser(), firefoxOnMac,
				&app.ProviderAccountState{Issuer: "https://id.example"})
		},
		"a passkey ceremony of no purpose": func() (http.Cookie, error) {
			return w.flows.Start(t.Context(), auth.Token{}, app.FlowPasskey, app.ForNoUser(), firefoxOnMac,
				&app.PasskeyState{Data: ceremonyData(t)})
		},
		"a passkey ceremony with no challenge": func() (http.Cookie, error) {
			return w.flows.Start(t.Context(), auth.Token{}, app.FlowPasskey, app.ForNoUser(), firefoxOnMac,
				&app.PasskeyState{Purpose: app.PasskeySignIn})
		},
		"a step-up's ceremony marked as begun after the current credential": func() (http.Cookie, error) {
			return w.flows.Start(t.Context(), auth.Token{}, app.FlowPasskey, app.ForUser(1), firefoxOnMac,
				&app.PasskeyState{Purpose: app.PasskeyStepUp, Data: ceremonyData(t), CredentialChecked: true})
		},
		"a passkey waiting on codes short of a set": func() (http.Cookie, error) {
			st := pendingPasskey(t)
			st.Codes = st.Codes[1:]
			return w.flows.Start(t.Context(), auth.Token{}, app.FlowPasskey, app.ForUser(1), firefoxOnMac, st)
		},
		"codes with no passkey waiting on them": func() (http.Cookie, error) {
			st := pendingPasskey(t)
			st.Made = webauthn.Credential{}
			return w.flows.Start(t.Context(), auth.Token{}, app.FlowPasskey, app.ForUser(1), firefoxOnMac, st)
		},
		"a passkey waiting on its codes in a sign-in": func() (http.Cookie, error) {
			st := pendingPasskey(t)
			st.Purpose = app.PasskeySignIn
			return w.flows.Start(t.Context(), auth.Token{}, app.FlowPasskey, app.ForNoUser(), firefoxOnMac, st)
		},
		"new codes short of a set": func() (http.Cookie, error) {
			codes := confirmedSetup(t).Codes
			return w.flows.Start(t.Context(), auth.Token{}, app.FlowNewCodes, app.ForUser(1), firefoxOnMac,
				&app.NewCodesState{Codes: codes[:len(codes)-1]})
		},
		"new codes with a zero code": func() (http.Cookie, error) {
			codes := confirmedSetup(t).Codes
			codes[3] = auth.RecoveryCode{}
			return w.flows.Start(t.Context(), auth.Token{}, app.FlowNewCodes, app.ForUser(1), firefoxOnMac,
				&app.NewCodesState{Codes: codes})
		},
		"no new codes": func() (http.Cookie, error) {
			return w.flows.Start(t.Context(), auth.Token{}, app.FlowNewCodes, app.ForUser(1), firefoxOnMac,
				&app.NewCodesState{})
		},
	} {
		if c, err := call(); err == nil || c.Value != "" {
			t.Errorf("Start with %s = %v, %v; want no cookie and an error", name, c.String(), err)
		}
	}
	if n := flowRows(t, w.s); n != 0 {
		t.Errorf("refused Starts stored %d flows", n)
	}
	for name, rnd := range map[string]io.Reader{
		"fails": failingRand{}, "gives zeros": zeroRand{},
	} {
		log, _ := newSecurityLog(t, w.s, newLogKey(t), w.clock.now)
		broken, err := app.NewFlows(w.s, w.k, log, baseURL(t, httpsBase), w.clock.now, rnd)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := broken.Start(t.Context(), auth.Token{}, app.FlowSecondStep, app.ForUser(1), firefoxOnMac, second); err == nil {
			t.Errorf("Start with a random source that %s: no error", name)
		}
	}
}

func TestFlowLoadRefusesDamage(t *testing.T) {
	t.Parallel()
	w := newFlowWorld(t)
	_, tok := w.start(t, auth.Token{}, app.FlowSecondStep, &app.SecondStepState{First: app.FirstPassword})
	var id int64
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT id FROM flows`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	set := func(payload []byte) {
		t.Helper()
		exec(t, w.s, `UPDATE flows SET payload = ? WHERE id = ?`, payload, id)
	}
	sealed := func(plain string) []byte {
		t.Helper()
		b, err := w.k.Seal([]byte(plain), app.FlowField().Assoc(id))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	other, err := w.k.Seal([]byte(`{"first":"password"}`), app.FlowField().Assoc(id+1))
	if err != nil {
		t.Fatal(err)
	}
	for name, payload := range map[string][]byte{
		"a payload sealed for another row": other,
		"a payload that is not sealed":     []byte(`{"first":"password"}`),
		"a state that is no JSON":          sealed("first=password"),
		"a factor this Pisati never wrote": sealed(`{"first":"magic"}`),
		"a field this Pisati never wrote":  sealed(`{"first":"password","admin":true}`),
		"a second object after the first":  sealed(`{"first":"password"}{"first":"provider"}`),
		"JSON's null":                      sealed(`null`),
	} {
		set(payload)
		if f, ok, err := w.flows.Load(t.Context(), tok, app.FlowSecondStep); err == nil || ok {
			t.Errorf("Load of %s = %+v, %t, %v; want an error", name, f, ok, err)
		}
	}
}

// TestFlowRowBoundToItsState: a flow's row moved by hand to another
// account, kind or token no longer agrees with its sealed state, and is
// refused, never served as a flow of theirs.
func TestFlowRowBoundToItsState(t *testing.T) {
	t.Parallel()
	idOf := func(t *testing.T, w *flowWorld, tok auth.Token) int64 {
		t.Helper()
		d := tok.Digest()
		var id int64
		if err := w.s.DB().QueryRowContext(t.Context(), `SELECT id FROM flows WHERE id_hash = ?`, d[:]).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	for name, change := range map[string]string{
		"moved to another account":   `UPDATE flows SET user_id = 2 WHERE id = ?`,
		"moved to no account":        `UPDATE flows SET user_id = NULL WHERE id = ?`,
		"given another kind":         `UPDATE flows SET kind = 'totp-setup', first_factor = NULL WHERE id = ?`,
		"given another first factor": `UPDATE flows SET first_factor = 'provider' WHERE id = ?`,
	} {
		t.Run(name, func(t *testing.T) {
			w := newFlowWorld(t)
			_, tok := w.start(t, auth.Token{}, app.FlowSecondStep, &app.SecondStepState{First: app.FirstPassword})
			exec(t, w.s, change, idOf(t, w, tok))
			for _, k := range []app.FlowKind{app.FlowSecondStep, app.FlowTOTPSetup} {
				if f, ok, err := w.flows.Load(t.Context(), tok, k); ok {
					t.Errorf("Load(%s) of the changed row = %+v, %v; want it refused", k, f, err)
				}
			}
			if _, _, err := w.flows.Load(t.Context(), tok, app.FlowSecondStep); name != "given another kind" && err == nil {
				t.Error("Load of the changed row gave no error")
			}
			if _, _, err := w.flows.Load(t.Context(), tok, app.FlowTOTPSetup); name == "given another kind" && err == nil {
				t.Error("Load of the row as its new kind gave no error")
			}
			if err := w.flows.Save(t.Context(), tok, totpSetup(t)); name == "given another kind" &&
				(err == nil || errors.Is(err, app.ErrFlowGone)) {
				t.Errorf("Save into the changed row: %v, want an error that is not ErrFlowGone", err)
			}
		})
	}

	t.Run("tokens swapped between rows", func(t *testing.T) {
		w := newFlowWorld(t)
		_, a := w.start(t, auth.Token{}, app.FlowSecondStep, &app.SecondStepState{First: app.FirstPassword})
		_, b := w.start(t, auth.Token{}, app.FlowSecondStep, &app.SecondStepState{First: app.FirstProvider})
		ida, idb := idOf(t, w, a), idOf(t, w, b)
		da, db := a.Digest(), b.Digest()
		exec(t, w.s, `UPDATE flows SET id_hash = x'00' WHERE id = ?`, ida)
		exec(t, w.s, `UPDATE flows SET id_hash = ? WHERE id = ?`, da[:], idb)
		exec(t, w.s, `UPDATE flows SET id_hash = ? WHERE id = ?`, db[:], ida)
		for name, tok := range map[string]auth.Token{"the first": a, "the second": b} {
			if f, ok, err := w.flows.Load(t.Context(), tok, app.FlowSecondStep); ok || err == nil {
				t.Errorf("Load by %s token of the other's row = %+v, %t, %v; want an error", name, f, ok, err)
			}
		}
	})
}

func TestFlowSweep(t *testing.T) {
	t.Parallel()
	w := newFlowWorld(t)
	// 501 that expire at once, past one batch of 500, and one that lives.
	exec(t, w.s, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 501)
		INSERT INTO flows (id_hash, kind, user_id, payload, first_factor, agent_browser, agent_system, created_at, expires_at)
		SELECT randomblob(32), 'second-step', 1, x'00', 'password', 'other', 'other', ?, ? FROM n`, ms(at), ms(at.Add(time.Minute)))
	_, live := w.start(t, auth.Token{}, app.FlowTOTPSetup, totpSetup(t))
	if n, err := w.flows.Sweep(t.Context()); err != nil || n != 0 {
		t.Errorf("Sweep before any expired = %d, %v; want 0", n, err)
	}
	w.clock.set(at.Add(time.Minute))
	n, err := w.flows.Sweep(t.Context())
	if err != nil || n != 501 {
		t.Errorf("Sweep = %d, %v; want the 501 expired", n, err)
	}
	if rows := flowRows(t, w.s); rows != 1 {
		t.Errorf("%d flows left, want the live one", rows)
	}
	if _, ok := w.load(t, live, app.FlowTOTPSetup); !ok {
		t.Error("the sweep deleted the live flow")
	}
	if n, err := w.flows.Sweep(t.Context()); err != nil || n != 0 {
		t.Errorf("a second Sweep = %d, %v; want 0", n, err)
	}
}

func TestNewFlowsRefuses(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	k, _ := newKeyring(t, s)
	base := baseURL(t, httpsBase)
	log, _ := newSecurityLog(t, s, newLogKey(t), time.Now)
	for name, build := range map[string]func() (*app.Flows, error){
		"no store":      func() (*app.Flows, error) { return app.NewFlows(new(store.Store), k, log, base, time.Now, rand.Reader) },
		"no keyring":    func() (*app.Flows, error) { return app.NewFlows(s, nil, log, base, time.Now, rand.Reader) },
		"no log":        func() (*app.Flows, error) { return app.NewFlows(s, k, nil, base, time.Now, rand.Reader) },
		"no base URL":   func() (*app.Flows, error) { return app.NewFlows(s, k, log, config.BaseURL{}, time.Now, rand.Reader) },
		"no clock":      func() (*app.Flows, error) { return app.NewFlows(s, k, log, base, nil, rand.Reader) },
		"no randomness": func() (*app.Flows, error) { return app.NewFlows(s, k, log, base, time.Now, nil) },
	} {
		if f, err := build(); err == nil || f != nil {
			t.Errorf("NewFlows with %s = %v, %v; want nil and an error", name, f, err)
		}
	}
	tok := randomToken(t)
	for name, f := range map[string]*app.Flows{"the zero Flows": new(app.Flows), "nil": nil} {
		if err := f.Made(); err == nil {
			t.Errorf("Made of %s: nil", name)
		}
		if f.CookieName() != "" {
			t.Errorf("%s has a cookie name", name)
		}
		if _, err := f.Start(t.Context(), tok, app.FlowSecondStep, app.ForNoUser(), firefoxOnMac, &app.SecondStepState{First: 1}); err == nil {
			t.Errorf("Start of %s: no error", name)
		}
		if _, _, err := f.Load(t.Context(), tok, app.FlowSecondStep); err == nil {
			t.Errorf("Load of %s: no error", name)
		}
		if err := f.Save(t.Context(), tok, &app.SecondStepState{First: 1}); err == nil {
			t.Errorf("Save of %s: no error", name)
		}
		if _, err := f.Sweep(t.Context()); err == nil {
			t.Errorf("Sweep of %s: no error", name)
		}
		if err := s.InTx(t.Context(), func(q *storedb.Queries) error {
			_, _, err := f.Claim(t.Context(), q, tok, app.FlowSecondStep)
			if err == nil {
				t.Errorf("Claim of %s: no error", name)
			}
			if _, err := f.Fail(t.Context(), q, app.Claimed{}, 5); err == nil {
				t.Errorf("Fail of %s: no error", name)
			}
			if err := f.Spend(t.Context(), q, app.Claimed{}); err == nil {
				t.Errorf("Spend of %s: no error", name)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	made := newFlows(t, s, k, time.Now, httpsBase)
	if err := made.Made(); err != nil {
		t.Errorf("Made of Flows NewFlows made: %v", err)
	}
	if _, _, err := made.Claim(t.Context(), nil, tok, app.FlowSecondStep); err == nil {
		t.Error("Claim with no Queries: no error")
	}
	if err := s.InTx(t.Context(), func(q *storedb.Queries) error {
		if _, _, err := made.Claim(t.Context(), q, tok, 0); err == nil {
			t.Error("Claim of the zero kind: no error")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// sameState reports whether a and b hold the same state, secrets
// compared by what their readers give.
func sameState(a, b app.FlowState) bool {
	switch x := a.(type) {
	case *app.SecondStepState:
		y, ok := b.(*app.SecondStepState)
		return ok && x.First == y.First && sameCeremony(x.Passkey, y.Passkey)
	case *app.PasskeyState:
		y, ok := b.(*app.PasskeyState)
		return ok && samePasskeyState(x, y)
	case *app.TOTPSetupState:
		y, ok := b.(*app.TOTPSetupState)
		return ok && sameTOTPSetupState(x, y)
	case *app.NewCodesState:
		y, ok := b.(*app.NewCodesState)
		return ok && sameCodes(x.Codes, y.Codes)
	case *app.ProviderState:
		y, ok := b.(*app.ProviderState)
		return ok && sameProviderState(x, y)
	case *app.ProviderAccountState:
		y, ok := b.(*app.ProviderAccountState)
		return ok && sameProviderAccountState(x, y)
	case *app.InviteState:
		y, ok := b.(*app.InviteState)
		return ok && x.Made.Digest() == y.Made.Digest()
	default:
		return false
	}
}

// samePasskeyState reports whether x and y are the same passkey ceremony.
func samePasskeyState(x, y *app.PasskeyState) bool {
	return x.Purpose == y.Purpose && x.CredentialChecked == y.CredentialChecked && sameCeremony(x.Data, y.Data) &&
		string(x.Made.ID) == string(y.Made.ID) && string(x.Made.PublicKey) == string(y.Made.PublicKey) &&
		x.Name == y.Name && sameCodes(x.Codes, y.Codes)
}

// sameTOTPSetupState reports whether x and y are the same set-up of an
// app.
func sameTOTPSetupState(x, y *app.TOTPSetupState) bool {
	if string(x.Key.Raw()) != string(y.Key.Raw()) || x.Confirmed != y.Confirmed || x.Used != y.Used ||
		x.Drift != y.Drift || x.CredentialChecked != y.CredentialChecked {
		return false
	}
	return sameCodes(x.Codes, y.Codes)
}

// sameProviderState reports whether x and y are the same provider flow.
func sameProviderState(x, y *app.ProviderState) bool {
	return x.Purpose == y.Purpose && x.State == y.State && x.Nonce == y.Nonce && x.Verifier == y.Verifier &&
		x.Started.Equal(y.Started) && x.Invite.Digest() == y.Invite.Digest() && x.Next == y.Next
}

// sameProviderAccountState reports whether x and y are the same provider
// account waiting for its username.
func sameProviderAccountState(x, y *app.ProviderAccountState) bool {
	return x.Issuer == y.Issuer && x.Subject == y.Subject && x.MFA == y.MFA &&
		x.Invite.Digest() == y.Invite.Digest() && x.Suggested == y.Suggested && x.Next == y.Next
}

// sameCeremony reports whether a and b are the same ceremony's data: its
// challenge, relying party, user, credentials allowed, user verification
// and expiry.
func sameCeremony(a, b webauthn.SessionData) bool {
	if len(a.AllowedCredentialIDs) != len(b.AllowedCredentialIDs) {
		return false
	}
	for i := range a.AllowedCredentialIDs {
		if string(a.AllowedCredentialIDs[i]) != string(b.AllowedCredentialIDs[i]) {
			return false
		}
	}
	return a.Challenge == b.Challenge && a.RelyingPartyID == b.RelyingPartyID && string(a.UserID) == string(b.UserID) &&
		a.UserVerification == b.UserVerification && a.Expires.Equal(b.Expires)
}

// pendingPasskey returns the state of a passkey an add has made, which
// waits on the new set of recovery codes it holds.
func pendingPasskey(t testing.TB) *app.PasskeyState {
	t.Helper()
	var id [32]byte
	if _, err := rand.Read(id[:]); err != nil {
		t.Fatal(err)
	}
	name, err := account.ParsePasskeyName("Laptop")
	if err != nil {
		t.Fatal(err)
	}
	return &app.PasskeyState{
		Purpose: app.PasskeyAdd, Data: ceremonyData(t), Made: webauthn.Credential{ID: id[:], PublicKey: id[:]}, Name: name,
		Codes: confirmedSetup(t).Codes,
	}
}

// sameCodes reports whether a and b are the same codes, in order.
func sameCodes(a, b []auth.RecoveryCode) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Reveal() != b[i].Reveal() {
			return false
		}
	}
	return true
}

// FuzzFlowState: a payload decodes to a flow, of a kind, an account or
// none, a token's SHA-256 and a state, that encodes and decodes back to
// itself, or not at all, whatever the bytes; and every variant, for an
// account or none, comes back whole from its encoding.
func FuzzFlowState(f *testing.F) {
	addFlowStateSeeds(f)
	f.Fuzz(func(t *testing.T, payload []byte, user int64, digestIn []byte, first uint8, key, codes []byte, confirmed bool,
		used int64, drift int8,
	) {
		if k, who, d, st, err := app.DecodeFlow(payload); err == nil {
			again, err := app.EncodeFlow(k, who, d, st)
			if err != nil {
				t.Fatalf("a decoded flow of %s does not encode: %v", k, err)
			}
			k2, who2, d2, back, err := app.DecodeFlow(again)
			if err != nil || k2 != k || who2 != who || d2 != d || !sameState(st, back) {
				t.Fatalf("a decoded flow of %s does not come back from its encoding: %v", k, err)
			}
		}

		// Every variant, built from the input, round trips.
		who := app.ForNoUser()
		if user > 0 {
			who = app.ForUser(auth.UserID(user))
		}
		var d auth.Digest
		copy(d[:], digestIn)
		// The fourth bit of first says whether the set-up began after the
		// current credential, as the sign-in and security page begins one.
		setup := &app.TOTPSetupState{
			Confirmed: confirmed, Used: auth.Step(used), Drift: auth.Drift(drift), CredentialChecked: first&4 != 0,
		}
		if len(key) >= 20 {
			if tk, err := auth.NewTOTPKey([20]byte(key[:20])); err == nil {
				setup.Key = tk
			}
		}
		for i := 0; i+15 <= len(codes) && len(setup.Codes) < auth.RecoveryCodesPerSet; i += 15 {
			if c, err := auth.NewRecoveryCode([15]byte(codes[i : i+15])); err == nil {
				setup.Codes = append(setup.Codes, c)
			}
		}
		// A passkey's ceremony, its challenge the key's bytes, its purpose
		// the low bits of first, and, when the set-up holds codes, a
		// passkey made with the digest's bytes as its ID, waiting on them.
		ceremony := webauthn.SessionData{
			Challenge: base64URL(key), RelyingPartyID: "blog.example", UserID: digestIn, UserVerification: "required",
		}
		passkey := &app.PasskeyState{
			Purpose: app.PasskeyPurpose(first % 4), Data: ceremony, CredentialChecked: first&4 != 0, Codes: setup.Codes,
		}
		if len(setup.Codes) > 0 {
			passkey.Made = webauthn.Credential{ID: digestIn, PublicKey: key}
			passkey.Name = account.DefaultPasskeyName()
		}
		// A second step holds a passkey's ceremony only with its challenge.
		second := &app.SecondStepState{First: app.FirstFactor(first % 4)}
		if confirmed && ceremony.Challenge != "" {
			second.Passkey = ceremony
		}
		// A provider flow, its state, nonce and verifier from the digest's
		// and the key's bytes, begun at used, carrying the key as its next
		// page; and a provider account, its subject the key's bytes.
		padded := func(b []byte) string {
			var p [32]byte
			copy(p[:], b)
			return base64URL(p[:])
		}
		provider := &app.ProviderState{
			Purpose: app.ProviderPurpose(first % 4), State: padded(digestIn), Nonce: padded(key), Verifier: padded(codes),
			Started: time.UnixMilli(used).UTC(), Next: string(key),
		}
		providerAccount := &app.ProviderAccountState{
			Issuer: "https://id.example", Subject: string(key), Next: string(digestIn),
		}
		if confirmed {
			providerAccount.MFA = account.ProviderMFAAsserted
		}
		// An invite step, its invite the digest's bytes as a token, when
		// they make one, and none when confirmed is false.
		invite := &app.InviteState{}
		if confirmed {
			if tok, ok := auth.ParseToken(base64URL(d[:])); ok {
				invite.Made = tok
			}
		}
		for k, st := range map[app.FlowKind]app.FlowState{
			app.FlowSecondStep:      second,
			app.FlowTOTPSetup:       setup,
			app.FlowNewCodes:        &app.NewCodesState{Codes: setup.Codes},
			app.FlowPasskey:         passkey,
			app.FlowProvider:        provider,
			app.FlowProviderAccount: providerAccount,
			app.FlowInvite:          invite,
		} {
			b, err := app.EncodeFlow(k, who, d, st)
			if err != nil {
				continue
			}
			k2, who2, d2, back, err := app.DecodeFlow(b)
			if err != nil || k2 != k || who2 != who || d2 != d || !sameState(st, back) {
				t.Fatalf("a flow of %s does not come back from its encoding: %v", k, err)
			}
		}
	})
}

// addFlowStateSeeds adds FuzzFlowState's seeds: a flow of every kind, as
// EncodeFlow writes it, and payloads its rules refuse.
func addFlowStateSeeds(f *testing.F) {
	f.Helper()
	// The seeds' keys, codes and digest are counted bytes, and their
	// payloads are encoded as the test runs, so that no key is spelt in
	// the source.
	keyBytes := make([]byte, 20)
	digestBytes := make([]byte, 32)
	codeBytes := make([]byte, 15*auth.RecoveryCodesPerSet)
	for i := range codeBytes {
		codeBytes[i] = byte(i + 1)
		if i < len(digestBytes) {
			digestBytes[i] = byte(i + 1)
		}
		if i < len(keyBytes) {
			keyBytes[i] = byte(i + 1)
		}
	}
	seedKey, err := auth.NewTOTPKey([20]byte(keyBytes))
	if err != nil {
		f.Fatal(err)
	}
	seedCode, err := auth.NewRecoveryCode([15]byte(codeBytes[:15]))
	if err != nil {
		f.Fatal(err)
	}
	digest := auth.Digest(digestBytes)
	second, err := app.EncodeFlow(app.FlowSecondStep, app.ForUser(7), digest, &app.SecondStepState{First: app.FirstPassword})
	if err != nil {
		f.Fatal(err)
	}
	unconfirmed, err := app.EncodeFlow(app.FlowTOTPSetup, app.ForNoUser(), digest, &app.TOTPSetupState{Key: seedKey})
	if err != nil {
		f.Fatal(err)
	}
	codeSet := make([]auth.RecoveryCode, 0, auth.RecoveryCodesPerSet)
	for i := 0; i < len(codeBytes); i += 15 {
		c, err := auth.NewRecoveryCode([15]byte(codeBytes[i : i+15]))
		if err != nil {
			f.Fatal(err)
		}
		codeSet = append(codeSet, c)
	}
	newCodes, err := app.EncodeFlow(app.FlowNewCodes, app.ForUser(3), digest, &app.NewCodesState{Codes: codeSet})
	if err != nil {
		f.Fatal(err)
	}
	checked, err := app.EncodeFlow(app.FlowTOTPSetup, app.ForUser(3), digest,
		&app.TOTPSetupState{Key: seedKey, CredentialChecked: true})
	if err != nil {
		f.Fatal(err)
	}
	ceremony, err := app.EncodeFlow(app.FlowPasskey, app.ForNoUser(), digest, &app.PasskeyState{
		Purpose: app.PasskeySignIn, Data: webauthn.SessionData{
			Challenge: base64URL(digestBytes), RelyingPartyID: "blog.example", UserVerification: "required",
		},
	})
	if err != nil {
		f.Fatal(err)
	}
	providerSeed, err := app.EncodeFlow(app.FlowProvider, app.ForNoUser(), digest, &app.ProviderState{
		Purpose: app.PurposeSignIn, State: base64URL(digestBytes), Nonce: base64URL(digestBytes),
		Verifier: base64URL(digestBytes), Started: time.UnixMilli(1_000).UTC(), Next: "/account",
	})
	if err != nil {
		f.Fatal(err)
	}
	accountSeed, err := app.EncodeFlow(app.FlowProviderAccount, app.ForNoUser(), digest, &app.ProviderAccountState{
		Issuer: "https://id.example", Subject: "subject-1", MFA: account.ProviderMFAAsserted,
	})
	if err != nil {
		f.Fatal(err)
	}
	seedToken, err := auth.NewToken([32]byte(digestBytes))
	if err != nil {
		f.Fatal(err)
	}
	invite, err := app.EncodeFlow(app.FlowInvite, app.ForUser(3), digest, &app.InviteState{Made: seedToken})
	if err != nil {
		f.Fatal(err)
	}
	inviteForm, err := app.EncodeFlow(app.FlowInvite, app.ForUser(3), digest, &app.InviteState{})
	if err != nil {
		f.Fatal(err)
	}
	f.Add(invite, int64(3), digestBytes, uint8(0), keyBytes, []byte{}, false, int64(0), int8(0))
	f.Add(inviteForm, int64(3), digestBytes, uint8(0), keyBytes, []byte{}, true, int64(0), int8(0))
	// An invite step whose invite is no token, which it refuses.
	f.Add([]byte(strings.Replace(string(inviteForm), `"made":""`, `"made":"short"`, 1)), int64(3), digestBytes,
		uint8(0), keyBytes, []byte{}, false, int64(0), int8(0))
	f.Add(providerSeed, int64(0), digestBytes, uint8(1), keyBytes, []byte{}, false, int64(1_000), int8(0))
	f.Add(accountSeed, int64(0), digestBytes, uint8(2), keyBytes, []byte{}, true, int64(0), int8(0))
	// A provider flow whose next page is not UTF-8, which its rules refuse.
	f.Add([]byte("0"), int64(3), []byte("0"), uint8('\n'), []byte("\xd2"), []byte("0"), true, int64(48), int8(0))
	f.Add(ceremony, int64(0), digestBytes, uint8(1), keyBytes, []byte{}, false, int64(0), int8(0))
	f.Add(second, int64(7), digestBytes, uint8(1), keyBytes, []byte{}, false, int64(0), int8(0))
	f.Add(newCodes, int64(3), digestBytes, uint8(5), keyBytes, codeBytes, false, int64(0), int8(0))
	f.Add(checked, int64(3), digestBytes, uint8(6), keyBytes, codeBytes[:30], false, int64(0), int8(0))
	// A set of new codes short of a whole set, which its rules refuse.
	f.Add([]byte(strings.Replace(string(newCodes), `"codes":["`+codeSet[0].Reveal()+`",`, `"codes":[`, 1)), int64(3),
		digestBytes, uint8(5), keyBytes, codeBytes[:15], false, int64(0), int8(0))
	f.Add(unconfirmed, int64(0), digestBytes, uint8(2), keyBytes, codeBytes, true, int64(59_000_000), int8(-1))
	// A confirmed set-up of one code, which its rules refuse.
	oneCode := strings.Replace(string(unconfirmed), `"codes":[]`, `"codes":["`+seedCode.Reveal()+`"]`, 1)
	oneCode = strings.Replace(oneCode, `"confirmed":false`, `"confirmed":true`, 1)
	f.Add([]byte(oneCode), int64(-3), digestBytes[:31], uint8(1), keyBytes, codeBytes[:15], true, int64(1), int8(1))
	f.Add([]byte(strings.Replace(string(second), `"user":7`, `"user":0`, 1)), int64(1), []byte{}, uint8(0), []byte{},
		[]byte{1}, true, int64(-1), int8(0))
	f.Add(append(append([]byte{}, second...), "{}"...), int64(2), digestBytes, uint8(9), []byte{}, []byte{}, false,
		int64(1), int8(-1))
	f.Add([]byte(`null`), int64(1), make([]byte, 32), uint8(2), []byte{}, []byte{}, false, int64(0), int8(-2))
}

// TestFlowFirstFactorKept: a second step's row keeps its first factor
// beside its sealed state, and a Save keeps the two alike.
func TestFlowFirstFactorKept(t *testing.T) {
	t.Parallel()
	w := newFlowWorld(t)
	_, tok := w.start(t, auth.Token{}, app.FlowSecondStep, &app.SecondStepState{First: app.FirstPassword})
	d := tok.Digest()
	column := func() string {
		t.Helper()
		var first string
		if err := w.s.DB().QueryRowContext(t.Context(), `SELECT coalesce(first_factor, '') FROM flows WHERE id_hash = ?`,
			d[:]).Scan(&first); err != nil {
			t.Fatal(err)
		}
		return first
	}
	if got := column(); got != "password" {
		t.Errorf("a password's second step has the first factor %q, want password", got)
	}
	if err := w.flows.Save(t.Context(), tok, &app.SecondStepState{First: app.FirstProvider}); err != nil {
		t.Fatal(err)
	}
	if got := column(); got != "provider" {
		t.Errorf("after a Save of the provider's state, the first factor is %q, want provider", got)
	}
	f, ok, err := w.flows.Load(t.Context(), tok, app.FlowSecondStep)
	if st, isStep := f.State.(*app.SecondStepState); err != nil || !ok || !isStep || st.First != app.FirstProvider {
		t.Errorf("Load after the Save = %+v, %t, %v; want the provider's step", f, ok, err)
	}
	_, setup := w.start(t, auth.Token{}, app.FlowTOTPSetup, totpSetup(t))
	ds := setup.Digest()
	if n := count(t, w.s, `SELECT count(*) FROM flows WHERE id_hash = ? AND first_factor IS NULL`, ds[:]); n != 1 {
		t.Error("a TOTP set-up names a first factor")
	}
}

// TestFlowSaveClaimed: SaveClaimed stores a state in the flow a claim
// holds, in the claim's transaction, and gives the flow back, unspent, so
// that the next step claims it again; it refuses a claim that no longer
// holds, and a state of another kind, and changes nothing then.
func TestFlowSaveClaimed(t *testing.T) {
	t.Parallel()
	w := newFlowWorld(t)
	st := totpSetup(t)
	_, tok := w.start(t, auth.Token{}, app.FlowTOTPSetup, st)
	confirmed := confirmedSetup(t)
	confirmed.Key = st.Key
	if !w.claim(t, tok, app.FlowTOTPSetup, func(q *storedb.Queries, c app.Claimed) error {
		return w.flows.SaveClaimed(t.Context(), q, c, confirmed)
	}) {
		t.Fatal("the claim was lost")
	}
	f, ok := w.load(t, tok, app.FlowTOTPSetup)
	if !ok || f.Spent || f.Attempts != 0 {
		t.Fatalf("after SaveClaimed the flow loads %t, spent %t, with %d attempts; want it live, unspent, with none", ok,
			f.Spent, f.Attempts)
	}
	if !sameState(f.State, confirmed) {
		t.Errorf("the flow holds %+v, want the state saved", f.State)
	}
	if user, mine := f.User(); !mine || user != 1 {
		t.Errorf("the flow is of %d, %t; want the account 1's still", user, mine)
	}

	// A claim given back, or of a flow gone, is no claim to save in.
	var stale app.Claimed
	if !w.claim(t, tok, app.FlowTOTPSetup, func(q *storedb.Queries, c app.Claimed) error {
		stale = c
		_, err := w.flows.Fail(t.Context(), q, c, 5)
		return err
	}) {
		t.Fatal("the second claim was lost")
	}
	if err := w.s.InTx(t.Context(), func(q *storedb.Queries) error {
		return w.flows.SaveClaimed(t.Context(), q, stale, totpSetup(t))
	}); !errors.Is(err, app.ErrFlowGone) {
		t.Errorf("SaveClaimed with a claim given back: %v, want ErrFlowGone", err)
	}
	if f, _ := w.load(t, tok, app.FlowTOTPSetup); !sameState(f.State, confirmed) {
		t.Error("a refused SaveClaimed changed the state")
	}

	// A state of another kind, one that breaks its rules, and no claim at
	// all are bugs.
	for name, save := range map[string]func(*storedb.Queries, app.Claimed) error{
		"another kind's state": func(q *storedb.Queries, c app.Claimed) error {
			return w.flows.SaveClaimed(t.Context(), q, c, &app.SecondStepState{First: app.FirstPassword})
		},
		"a state its rules refuse": func(q *storedb.Queries, c app.Claimed) error {
			return w.flows.SaveClaimed(t.Context(), q, c, &app.TOTPSetupState{Key: st.Key, Confirmed: true})
		},
		"the zero Claimed": func(q *storedb.Queries, _ app.Claimed) error {
			return w.flows.SaveClaimed(t.Context(), q, app.Claimed{}, totpSetup(t))
		},
		"no Queries": func(_ *storedb.Queries, c app.Claimed) error {
			return w.flows.SaveClaimed(t.Context(), nil, c, totpSetup(t))
		},
	} {
		err := w.s.InTx(t.Context(), func(q *storedb.Queries) error {
			c, ok, err := w.flows.Claim(t.Context(), q, tok, app.FlowTOTPSetup)
			if err != nil || !ok {
				return fmt.Errorf("claim: %t, %w", ok, err)
			}
			return save(q, c)
		})
		if err == nil || errors.Is(err, app.ErrFlowGone) {
			t.Errorf("SaveClaimed of %s: %v, want an error that is not ErrFlowGone", name, err)
		}
	}
	if f, _ := w.load(t, tok, app.FlowTOTPSetup); f.Spent || !sameState(f.State, confirmed) {
		t.Error("a SaveClaimed refused as a bug changed the flow")
	}
}
