// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/config"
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
}

// stateOf returns a state of kind k. The flowKinds whose states later tasks
// add take a second step's state, which Start refuses for them.
func stateOf(t testing.TB, k app.FlowKind) app.FlowState {
	t.Helper()
	if k == app.FlowTOTPSetup {
		return confirmedSetup(t)
	}
	return &app.SecondStepState{First: app.FirstPassword}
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
// confirmed, and a set of recovery codes.
func confirmedSetup(t testing.TB) *app.TOTPSetupState {
	t.Helper()
	st := totpSetup(t)
	st.Confirmed = true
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
	c, err := w.flows.Start(t.Context(), prev, k, app.ForUser(1), st)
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

// claim claims t's flow in a transaction of its own, as a submit does
// before it checks a code, failing the test on an error.
func (w *flowWorld) claim(t *testing.T, tok auth.Token) bool {
	t.Helper()
	var won bool
	if err := w.s.InTx(t.Context(), func(q *storedb.Queries) error {
		var err error
		won, err = w.flows.Claim(t.Context(), q, tok)
		return err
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
	for _, k := range flowKinds {
		if got := k.kind.String(); got != k.spelt {
			t.Errorf("%d.String() = %q, want %q", k.kind, got, k.spelt)
		}
		if got := k.kind.Lifetime(); got != k.lifetime {
			t.Errorf("%s.Lifetime() = %v, want %v", k.kind, got, k.lifetime)
		}
	}
	for _, none := range []app.FlowKind{0, app.FlowProvider + 1} {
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
	for _, tc := range []struct {
		base, name string
		secure     bool
	}{
		{httpsBase, "__Host-pisati-flow", true},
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
				if kind.kind == app.FlowPasskey || kind.kind == app.FlowProvider {
					continue
				}
				c, err := flows.Start(t.Context(), auth.Token{}, kind.kind, app.ForUser(1), stateOf(t, kind.kind))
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
	for _, other := range []app.FlowKind{app.FlowTOTPSetup, app.FlowPasskey, app.FlowProvider} {
		if _, ok := w.load(t, tok, other); ok {
			t.Errorf("the second step's token loads a flow of %s", other)
		}
	}
	for _, other := range []app.FlowKind{0, app.FlowProvider + 1} {
		if _, ok, err := w.flows.Load(t.Context(), tok, other); ok || err == nil {
			t.Errorf("Load of the kind %d = %t, %v; want none and an error", other, ok, err)
		}
	}
}

func TestFlowExpires(t *testing.T) {
	for _, kind := range flowKinds {
		if kind.kind == app.FlowPasskey || kind.kind == app.FlowProvider {
			continue
		}
		t.Run(kind.spelt, func(t *testing.T) {
			inBubble(t, func(t *testing.T, s *store.Store) {
				k, _ := newKeyring(t, s)
				addUsers(t, s, 1)
				flows := newFlows(t, s, k, time.Now, httpsBase)
				c, err := flows.Start(t.Context(), auth.Token{}, kind.kind, app.ForUser(1), stateOf(t, kind.kind))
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
					won, err = flows.Claim(t.Context(), q, tok)
					return err
				}); err != nil || won {
					t.Errorf("Claim of an expired flow = %t, %v; want false", won, err)
				}
				if err := s.InTx(t.Context(), func(q *storedb.Queries) error {
					return flows.Spend(t.Context(), q, tok)
				}); !errors.Is(err, app.ErrFlowGone) {
					t.Errorf("Spend of an expired flow: %v, want ErrFlowGone", err)
				}
			})
		})
	}
}

func TestFlowSealed(t *testing.T) {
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
	_, want, err := app.EncodeFlowState(st)
	if err != nil {
		t.Fatal(err)
	}
	if string(plain) != string(want) {
		t.Error("the payload opens to something other than the state's encoding")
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

	confirmed := &app.TOTPSetupState{Key: st.Key, Codes: confirmedSetup(t).Codes, Confirmed: true}
	if err := w.flows.Save(t.Context(), tok, confirmed); err != nil {
		t.Fatalf("Save: %v", err)
	}
	f, ok = w.load(t, tok, app.FlowTOTPSetup)
	if !ok {
		t.Fatal("no flow after Save")
	}
	got, isSetup = f.State.(*app.TOTPSetupState)
	if !isSetup || string(got.Key.Raw()) != string(st.Key.Raw()) || !got.Confirmed {
		t.Fatalf("the state saved is %+v, want the key, confirmed", f.State)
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

func TestFlowSave(t *testing.T) {
	w := newFlowWorld(t)
	_, tok := w.start(t, auth.Token{}, app.FlowTOTPSetup, totpSetup(t))
	if err := w.flows.Save(t.Context(), tok, &app.SecondStepState{First: app.FirstPassword}); !errors.Is(err, app.ErrFlowGone) {
		t.Errorf("Save of another kind's state: %v, want ErrFlowGone", err)
	}
	if err := w.flows.Save(t.Context(), randomToken(t), totpSetup(t)); !errors.Is(err, app.ErrFlowGone) {
		t.Errorf("Save under another token: %v, want ErrFlowGone", err)
	}
	for name, st := range map[string]app.FlowState{
		"no state":                         nil,
		"a nil state":                      (*app.TOTPSetupState)(nil),
		"the zero key":                     &app.TOTPSetupState{},
		"codes before it is confirmed":     &app.TOTPSetupState{Key: totpSetup(t).Key, Codes: confirmedSetup(t).Codes},
		"a set of fewer codes":             &app.TOTPSetupState{Key: totpSetup(t).Key, Codes: confirmedSetup(t).Codes[:3], Confirmed: true},
		"a zero code":                      &app.TOTPSetupState{Key: totpSetup(t).Key, Codes: make([]auth.RecoveryCode, auth.RecoveryCodesPerSet), Confirmed: true},
		"a second step of no factor":       &app.SecondStepState{},
		"a second step of no known factor": &app.SecondStepState{First: 3},
	} {
		if err := w.flows.Save(t.Context(), tok, st); err == nil || errors.Is(err, app.ErrFlowGone) {
			t.Errorf("Save of %s: %v, want an error that is not ErrFlowGone", name, err)
		}
	}
	if !w.claim(t, tok) {
		t.Fatal("the claim was lost")
	}
	if err := w.flows.Save(t.Context(), tok, totpSetup(t)); !errors.Is(err, app.ErrFlowGone) {
		t.Errorf("Save of a spent flow: %v, want ErrFlowGone", err)
	}
}

func TestFlowAttempts(t *testing.T) {
	w := newFlowWorld(t)
	_, tok := w.start(t, auth.Token{}, app.FlowSecondStep, &app.SecondStepState{First: app.FirstPassword})
	const limit = 5
	if _, err := w.flows.Fail(t.Context(), tok, limit); err == nil || errors.Is(err, app.ErrFlowGone) {
		t.Errorf("Fail of a flow no submit claimed: %v, want an error that is not ErrFlowGone", err)
	}
	if f, _ := w.load(t, tok, app.FlowSecondStep); f.Attempts != 0 || f.Spent {
		t.Fatalf("a refused Fail changed the flow: %d attempts, spent %t", f.Attempts, f.Spent)
	}
	for n := 1; n <= limit; n++ {
		if !w.claim(t, tok) {
			t.Fatalf("attempt %d: the claim was lost", n)
		}
		if f, _ := w.load(t, tok, app.FlowSecondStep); !f.Spent {
			t.Errorf("attempt %d: the claimed flow loads as not spent", n)
		}
		left, err := w.flows.Fail(t.Context(), tok, limit)
		if err != nil {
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
	if w.claim(t, tok) {
		t.Error("a flow at its limit was claimed again")
	}
	if _, err := w.flows.Fail(t.Context(), randomToken(t), limit); !errors.Is(err, app.ErrFlowGone) {
		t.Errorf("Fail of no flow: %v, want ErrFlowGone", err)
	}
	_, other := w.start(t, auth.Token{}, app.FlowSecondStep, &app.SecondStepState{First: app.FirstPassword})
	w.claim(t, other)
	for _, bad := range []int{0, -1} {
		if _, err := w.flows.Fail(t.Context(), other, bad); err == nil {
			t.Errorf("Fail with the limit %d: no error", bad)
		}
	}
	if left, err := w.flows.Fail(t.Context(), other, 1); err != nil || left != 0 {
		t.Errorf("Fail with the limit 1 = %d, %v; want 0 left", left, err)
	}
	if f, _ := w.load(t, other, app.FlowSecondStep); !f.Spent {
		t.Error("the flow past a limit of 1 is not spent")
	}
}

// TestFlowClaimOnce: of submits that claim one flow at once, one wins, and
// only its failure is counted; every other sees the flow spent.
func TestFlowClaimOnce(t *testing.T) {
	w := newFlowWorld(t)
	_, tok := w.start(t, auth.Token{}, app.FlowSecondStep, &app.SecondStepState{First: app.FirstPassword})
	const submits = 8
	start := make(chan struct{})
	won := make(chan bool, submits)
	// Every submit loads the flow, unspent, before any claims it.
	var wg, loaded sync.WaitGroup
	loaded.Add(submits)
	for range submits {
		wg.Go(func() {
			if f, ok, err := w.flows.Load(t.Context(), tok, app.FlowSecondStep); err != nil || !ok || f.Spent {
				t.Errorf("Load before the claims = %+v, %t, %v; want the flow, not spent", f, ok, err)
			}
			loaded.Done()
			<-start
			var claimed bool
			if err := w.s.InTx(t.Context(), func(q *storedb.Queries) error {
				var err error
				claimed, err = w.flows.Claim(t.Context(), q, tok)
				return err
			}); err != nil {
				t.Errorf("Claim: %v", err)
			}
			won <- claimed
		})
	}
	loaded.Wait()
	close(start)
	wg.Wait()
	close(won)
	winners := 0
	for claimed := range won {
		if claimed {
			winners++
		}
	}
	if winners != 1 {
		t.Fatalf("%d of %d claims at once won, want exactly 1", winners, submits)
	}
	if f, _ := w.load(t, tok, app.FlowSecondStep); !f.Spent || f.Attempts != 0 {
		t.Errorf("after the claims: spent %t, %d attempts; want spent, and no failure counted", f.Spent, f.Attempts)
	}
	if _, err := w.flows.Fail(t.Context(), tok, 5); err != nil {
		t.Fatalf("the winner's Fail: %v", err)
	}
	if f, _ := w.load(t, tok, app.FlowSecondStep); f.Spent || f.Attempts != 1 {
		t.Errorf("after the winner's failure: spent %t, %d attempts; want 1 attempt, and the flow free again",
			f.Spent, f.Attempts)
	}
}

func TestFlowSpentKept(t *testing.T) {
	inBubble(t, func(t *testing.T, s *store.Store) {
		k, _ := newKeyring(t, s)
		addUsers(t, s, 1)
		flows := newFlows(t, s, k, time.Now, httpsBase)
		c, err := flows.Start(t.Context(), auth.Token{}, app.FlowSecondStep, app.ForUser(1),
			&app.SecondStepState{First: app.FirstProvider})
		if err != nil {
			t.Fatal(err)
		}
		tok := token(t, c.Value)
		time.Sleep(time.Minute)
		if err := s.InTx(t.Context(), func(q *storedb.Queries) error { return flows.Spend(t.Context(), q, tok) }); err != nil {
			t.Fatalf("Spend: %v", err)
		}
		// Spent twice, as a claim then the success it was for: still spent.
		if err := s.InTx(t.Context(), func(q *storedb.Queries) error { return flows.Spend(t.Context(), q, tok) }); err != nil {
			t.Fatalf("Spend again: %v", err)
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
	w := newFlowWorld(t)
	c, err := w.flows.Start(t.Context(), auth.Token{}, app.FlowSecondStep, app.ForUser(2),
		&app.SecondStepState{First: app.FirstPassword})
	if err != nil {
		t.Fatal(err)
	}
	f, _ := w.load(t, token(t, c.Value), app.FlowSecondStep)
	if user, ok := f.User(); !ok || user != 2 {
		t.Errorf("User() = %d, %t; want 2, true", user, ok)
	}
	c, err = w.flows.Start(t.Context(), auth.Token{}, app.FlowSecondStep, app.ForNoUser(),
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
	w := newFlowWorld(t)
	second := &app.SecondStepState{First: app.FirstPassword}
	for name, call := range map[string]func() (http.Cookie, error){
		"the zero FlowFor": func() (http.Cookie, error) {
			return w.flows.Start(t.Context(), auth.Token{}, app.FlowSecondStep, app.FlowFor{}, second)
		},
		"the user 0": func() (http.Cookie, error) {
			return w.flows.Start(t.Context(), auth.Token{}, app.FlowSecondStep, app.ForUser(0), second)
		},
		"a user that does not exist": func() (http.Cookie, error) {
			return w.flows.Start(t.Context(), auth.Token{}, app.FlowSecondStep, app.ForUser(99), second)
		},
		"no state": func() (http.Cookie, error) {
			return w.flows.Start(t.Context(), auth.Token{}, app.FlowSecondStep, app.ForUser(1), nil)
		},
		"a state of another kind": func() (http.Cookie, error) {
			return w.flows.Start(t.Context(), auth.Token{}, app.FlowTOTPSetup, app.ForUser(1), second)
		},
		"the zero kind": func() (http.Cookie, error) {
			return w.flows.Start(t.Context(), auth.Token{}, 0, app.ForUser(1), second)
		},
		"a kind whose state this version does not hold": func() (http.Cookie, error) {
			return w.flows.Start(t.Context(), auth.Token{}, app.FlowPasskey, app.ForNoUser(), second)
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
		broken, err := app.NewFlows(w.s, w.k, baseURL(t, httpsBase), w.clock.now, rnd)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := broken.Start(t.Context(), auth.Token{}, app.FlowSecondStep, app.ForUser(1), second); err == nil {
			t.Errorf("Start with a random source that %s: no error", name)
		}
	}
}

func TestFlowLoadRefusesDamage(t *testing.T) {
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

func TestFlowSweep(t *testing.T) {
	w := newFlowWorld(t)
	// 501 that expire at once, past one batch of 500, and one that lives.
	exec(t, w.s, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 501)
		INSERT INTO flows (id_hash, kind, user_id, payload, created_at, expires_at)
		SELECT randomblob(32), 'second-step', 1, x'00', ?, ? FROM n`, ms(at), ms(at.Add(time.Minute)))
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
	s, _ := newStore(t)
	k, _ := newKeyring(t, s)
	base := baseURL(t, httpsBase)
	for name, build := range map[string]func() (*app.Flows, error){
		"no store":      func() (*app.Flows, error) { return app.NewFlows(new(store.Store), k, base, time.Now, rand.Reader) },
		"no keyring":    func() (*app.Flows, error) { return app.NewFlows(s, nil, base, time.Now, rand.Reader) },
		"no base URL":   func() (*app.Flows, error) { return app.NewFlows(s, k, config.BaseURL{}, time.Now, rand.Reader) },
		"no clock":      func() (*app.Flows, error) { return app.NewFlows(s, k, base, nil, rand.Reader) },
		"no randomness": func() (*app.Flows, error) { return app.NewFlows(s, k, base, time.Now, nil) },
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
		if _, err := f.Start(t.Context(), tok, app.FlowSecondStep, app.ForNoUser(), &app.SecondStepState{First: 1}); err == nil {
			t.Errorf("Start of %s: no error", name)
		}
		if _, _, err := f.Load(t.Context(), tok, app.FlowSecondStep); err == nil {
			t.Errorf("Load of %s: no error", name)
		}
		if err := f.Save(t.Context(), tok, &app.SecondStepState{First: 1}); err == nil {
			t.Errorf("Save of %s: no error", name)
		}
		if _, err := f.Fail(t.Context(), tok, 5); err == nil {
			t.Errorf("Fail of %s: no error", name)
		}
		if _, err := f.Sweep(t.Context()); err == nil {
			t.Errorf("Sweep of %s: no error", name)
		}
		if err := s.InTx(t.Context(), func(q *storedb.Queries) error {
			_, err := f.Claim(t.Context(), q, tok)
			return err
		}); err == nil {
			t.Errorf("Claim of %s: no error", name)
		}
		if err := s.InTx(t.Context(), func(q *storedb.Queries) error { return f.Spend(t.Context(), q, tok) }); err == nil {
			t.Errorf("Spend of %s: no error", name)
		}
	}
	if err := newFlows(t, s, k, time.Now, httpsBase).Made(); err != nil {
		t.Errorf("Made of Flows NewFlows made: %v", err)
	}
}

// sameState reports whether a and b hold the same state, secrets
// compared by what their readers give.
func sameState(a, b app.FlowState) bool {
	switch x := a.(type) {
	case *app.SecondStepState:
		y, ok := b.(*app.SecondStepState)
		return ok && x.First == y.First
	case *app.TOTPSetupState:
		y, ok := b.(*app.TOTPSetupState)
		if !ok || string(x.Key.Raw()) != string(y.Key.Raw()) || x.Confirmed != y.Confirmed || len(x.Codes) != len(y.Codes) {
			return false
		}
		for i := range x.Codes {
			if x.Codes[i].Reveal() != y.Codes[i].Reveal() {
				return false
			}
		}
		return true
	default:
		return false
	}
}

// FuzzFlowState: a payload's state decodes to a state that encodes and
// decodes back to itself, or not at all, whatever the bytes; and every
// variant comes back whole from its encoding.
func FuzzFlowState(f *testing.F) {
	// The seeds' keys and codes are counted bytes, and their payloads are
	// encoded as the test runs, so that no key is spelt in the source.
	keyBytes := make([]byte, 20)
	codeBytes := make([]byte, 15*auth.RecoveryCodesPerSet)
	for i := range codeBytes {
		codeBytes[i] = byte(i + 1)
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
	_, unconfirmed, err := app.EncodeFlowState(&app.TOTPSetupState{Key: seedKey})
	if err != nil {
		f.Fatal(err)
	}
	f.Add(uint8(1), []byte(`{"first":"password"}`), uint8(1), keyBytes, []byte{}, false)
	f.Add(uint8(2), unconfirmed, uint8(2), keyBytes, codeBytes, true)
	// A confirmed set-up of one code, which its rules refuse.
	oneCode := strings.Replace(string(unconfirmed), `"codes":[]`, `"codes":["`+seedCode.Reveal()+`"]`, 1)
	oneCode = strings.Replace(oneCode, `"confirmed":false`, `"confirmed":true`, 1)
	f.Add(uint8(2), []byte(oneCode), uint8(1), keyBytes, codeBytes[:15], true)
	f.Add(uint8(2), []byte(`{"key":"","codes":null,"confirmed":true}`), uint8(0), []byte{}, []byte{1}, true)
	f.Add(uint8(1), []byte(`{"first":"password"} {}`), uint8(9), []byte{}, []byte{}, false)
	f.Add(uint8(3), []byte(`null`), uint8(2), []byte{}, []byte{}, false)
	f.Fuzz(func(t *testing.T, kind uint8, payload []byte, first uint8, key, codes []byte, confirmed bool) {
		k := app.FlowKind(kind % 6)
		if st, err := app.DecodeFlowState(k, payload); err == nil {
			gotKind, again, err := app.EncodeFlowState(st)
			if err != nil || gotKind != k {
				t.Fatalf("a decoded state does not encode as its kind: %v, %v", gotKind, err)
			}
			back, err := app.DecodeFlowState(k, again)
			if err != nil || !sameState(st, back) {
				t.Fatalf("a decoded state does not come back from its encoding: %v", err)
			}
		}

		// Every variant, built from the input, round trips.
		var states []app.FlowState
		states = append(states, &app.SecondStepState{First: app.FirstFactor(first % 4)})
		setup := &app.TOTPSetupState{Confirmed: confirmed}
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
		states = append(states, setup)
		for _, st := range states {
			gotKind, b, err := app.EncodeFlowState(st)
			if err != nil {
				continue
			}
			back, err := app.DecodeFlowState(gotKind, b)
			if err != nil || !sameState(st, back) {
				t.Fatalf("a state of %s does not come back from its encoding: %v", gotKind, err)
			}
		}
	})
}
