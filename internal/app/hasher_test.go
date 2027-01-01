// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// password returns s as a Password, failing the test if it is not one.
func password(t *testing.T, s string) auth.Password {
	t.Helper()
	p, err := auth.ParsePassword(s)
	if err != nil {
		t.Fatalf("ParsePassword: %v", err)
	}
	return p
}

// testPepper returns the pepper the tests hash passwords under, unless
// they load a database's own.
func testPepper(t testing.TB) auth.Pepper {
	t.Helper()
	p, err := auth.NewPepper(1, [32]byte([]byte("the app tests' pepper, 32 bytes!")))
	if err != nil {
		t.Fatalf("NewPepper: %v", err)
	}
	return p
}

// loadPepper returns the pepper of s, opened with k, as serve loads it.
func loadPepper(t testing.TB, s *store.Store, k *crypto.Keyring) auth.Pepper {
	t.Helper()
	p, err := app.LoadPepper(t.Context(), s, k, rand.Reader)
	if err != nil {
		t.Fatalf("LoadPepper: %v", err)
	}
	return p
}

// newHasher returns a Hasher under pepper, drawing salts from crypto/rand.
func newHasher(t testing.TB, pepper auth.Pepper) *app.Hasher {
	t.Helper()
	h, err := app.NewHasher(t.Context(), pepper, rand.Reader)
	if err != nil {
		t.Fatalf("NewHasher: %v", err)
	}
	return h
}

// gatedRand is a random source that, once shut, holds each Read until
// the test lets it through, and counts how many Reads it holds at once.
// A Hasher reads each salt while it holds its one slot, so the count is
// how many hashes run at once.
type gatedRand struct {
	shut    atomic.Bool
	release chan struct{}
	inside  atomic.Int32
	most    atomic.Int32
}

func newGatedRand() *gatedRand {
	return &gatedRand{release: make(chan struct{})}
}

func (g *gatedRand) Read(p []byte) (int, error) {
	if g.shut.Load() {
		n := g.inside.Add(1)
		for {
			most := g.most.Load()
			if n <= most || g.most.CompareAndSwap(most, n) {
				break
			}
		}
		<-g.release
		g.inside.Add(-1)
	}
	for i := range p {
		p[i] = byte(i + 1)
	}
	return len(p), nil
}

// laterFailingRand is crypto/rand until failing is set, and then fails.
type laterFailingRand struct {
	failing atomic.Bool
}

func (r *laterFailingRand) Read(p []byte) (int, error) {
	if r.failing.Load() {
		return 0, errors.New("no randomness to be had")
	}
	return rand.Read(p)
}

func TestHasherBoundsConcurrency(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		rnd := newGatedRand()
		h, err := app.NewHasher(ctx, testPepper(t), rnd)
		if err != nil {
			t.Fatalf("NewHasher: %v", err)
		}
		p := password(t, "correct horse battery staple")
		stored, err := h.Hash(ctx, p)
		if err != nil {
			t.Fatalf("Hash: %v", err)
		}
		rnd.shut.Store(true)

		// The first hash takes the slot, and holds it while it waits on
		// its salt.
		const hashes = 4
		var hashing sync.WaitGroup
		hash := func() {
			hashing.Go(func() {
				if _, err := h.Hash(ctx, p); err != nil {
					t.Errorf("Hash: %v", err)
				}
			})
		}
		hash()
		synctest.Wait()

		// Everything after it waits: the other hashes, a verification,
		// and two calls whose context ends while they wait, which return
		// its error without hashing.
		for range hashes - 1 {
			hash()
		}
		verified := make(chan auth.Verdict, 1)
		go func() {
			v, err := h.Verify(ctx, p, stored)
			if err != nil {
				t.Errorf("Verify: %v", err)
			}
			verified <- v
		}()
		waiting, stopWaiting := context.WithCancel(ctx)
		gaveUp := make(chan error, 2)
		go func() {
			_, err := h.Hash(waiting, p)
			gaveUp <- err
		}()
		go func() {
			_, err := h.Verify(waiting, p, stored)
			gaveUp <- err
		}()
		synctest.Wait()
		select {
		case v := <-verified:
			t.Errorf("Verify returned %#v while a hash held the slot", v)
		default:
		}
		stopWaiting()
		for range 2 {
			if err := <-gaveUp; !errors.Is(err, context.Canceled) {
				t.Errorf("a wait whose context ended returned %v, want context.Canceled", err)
			}
		}

		for i := range hashes {
			synctest.Wait()
			if n := rnd.inside.Load(); n != 1 {
				t.Errorf("round %d: %d hashes at once, want 1", i, n)
			}
			rnd.release <- struct{}{}
		}
		hashing.Wait()
		if v := <-verified; v != (auth.Match{}) {
			t.Errorf("Verify = %#v, want a Match", v)
		}
		if most := rnd.most.Load(); most != 1 {
			t.Errorf("at most %d hashes ran at once, want 1", most)
		}

		// A context that has already ended never waits.
		ended, end := context.WithCancel(ctx)
		end()
		if _, err := h.Hash(ended, p); !errors.Is(err, context.Canceled) {
			t.Errorf("Hash with an ended context: %v, want context.Canceled", err)
		}
		if _, err := h.Verify(ended, p, stored); !errors.Is(err, context.Canceled) {
			t.Errorf("Verify with an ended context: %v, want context.Canceled", err)
		}
	})
}

func TestHasherVerify(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	ctx := t.Context()
	h := newHasher(t, testPepper(t))
	p := password(t, "correct horse battery staple")
	stored, err := h.Hash(ctx, p)
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}
	if !strings.HasPrefix(stored.String(), "$argon2id$v=19$m=65536,t=3,p=4,pepper=1$") {
		t.Errorf("Hash made %s, want DefaultParams, under the pepper's version", stored)
	}
	again, err := h.Hash(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if again.PHC() == stored.PHC() {
		t.Error("two hashes of one password are the same: the salt is not new each time")
	}

	for _, tc := range []struct {
		name   string
		p      auth.Password
		stored auth.Hash
		want   auth.Verdict
	}{
		{name: "the password", p: p, stored: stored, want: auth.Match{}},
		{name: "another password", p: password(t, "correct horse battery stapler"), stored: stored, want: auth.Mismatch{}},
		// The zero Hash stands for a user that does not exist, and never
		// matches.
		{name: "no user", p: p, stored: auth.Hash{}, want: auth.Mismatch{}},
		{name: "the zero Password", p: auth.Password{}, stored: stored, want: auth.Mismatch{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v, err := h.Verify(ctx, tc.p, tc.stored)
			if err != nil {
				t.Fatalf("Verify: %v", err)
			}
			if v != tc.want {
				t.Errorf("Verify = %#v, want %#v", v, tc.want)
			}
		})
	}

	if _, err := h.Hash(ctx, auth.Password{}); !errors.Is(err, auth.ErrPasswordTooShort) {
		t.Errorf("Hash(zero Password): %v, want ErrPasswordTooShort", err)
	}
}

// TestVerifyTakesAsLongWithoutUser checks a sign-in for a user that does
// not exist, verified against the zero Hash, costs an argon2id call as one
// for a user that does: its decoy is a hash under the pepper, as every
// hash is, with DefaultParams, and skipping it, or checking it without
// the pepper, which Verify refuses at once, takes microseconds rather than
// tens of milliseconds, far outside the margin of four allowed for noise.
// Each side is timed at its quickest of three.
func TestVerifyTakesAsLongWithoutUser(t *testing.T) {
	testtier.Slow(t)
	ctx := t.Context()
	h := newHasher(t, testPepper(t))
	p := password(t, "correct horse battery staple")
	stored, err := h.Hash(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	quickest := func(against auth.Hash) time.Duration {
		best := time.Duration(math.MaxInt64)
		for range 3 {
			start := time.Now()
			if _, err := h.Verify(ctx, p, against); err != nil {
				t.Fatal(err)
			}
			best = min(best, time.Since(start))
		}
		return best
	}
	known, absent := quickest(stored), quickest(auth.Hash{})
	if absent < known/4 {
		t.Errorf("Verify took %s for no user and %s for a real hash: the time shows whether the user exists", absent, known)
	}
}

func TestNewHasherRefuses(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	pepper := testPepper(t)
	for _, tc := range []struct {
		name   string
		ended  bool
		pepper auth.Pepper
		rnd    io.Reader
	}{
		{name: "nil random source", pepper: pepper},
		{name: "failing random source", pepper: pepper, rnd: failingRand{}},
		{name: "short random source", pepper: pepper, rnd: &shortRand{n: 40}},
		{name: "ended context", ended: true, pepper: pepper, rnd: rand.Reader},
		{name: "the zero Pepper", rnd: rand.Reader},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.ended {
				cancel()
			}
			h, err := app.NewHasher(ctx, tc.pepper, tc.rnd)
			if err == nil || h != nil {
				t.Errorf("NewHasher = %v, %v; want nil and an error", h, err)
			}
		})
	}

	t.Run("a random source that fails later", func(t *testing.T) {
		rnd := &laterFailingRand{}
		h, err := app.NewHasher(t.Context(), pepper, rnd)
		if err != nil {
			t.Fatalf("NewHasher: %v", err)
		}
		rnd.failing.Store(true)
		if got, err := h.Hash(t.Context(), password(t, "correct horse battery staple")); err == nil {
			t.Errorf("Hash with no salt to draw = %s, nil; want an error", got)
		}
	})

	t.Run("the zero Hasher", func(t *testing.T) {
		p := password(t, "correct horse battery staple")
		for name, h := range map[string]*app.Hasher{"zero": {}, "nil": nil} {
			if _, err := h.Hash(t.Context(), p); err == nil {
				t.Errorf("Hash on the %s Hasher: no error", name)
			}
			if _, err := h.Verify(t.Context(), p, auth.Hash{}); err == nil {
				t.Errorf("Verify on the %s Hasher: no error", name)
			}
		}
	})
}

// TestHashRoundTripsThroughDatabase stores a hash as its PHC form, the
// one form that keeps its salt and key, and reads it back.
func TestHashRoundTripsThroughDatabase(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	ctx := t.Context()
	s, _ := newStore(t)
	h := newHasher(t, testPepper(t))
	p := password(t, "correct horse battery staple")
	hash, err := h.Hash(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().ExecContext(ctx, `CREATE TABLE test_hashes (phc TEXT NOT NULL) STRICT`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().ExecContext(ctx, `INSERT INTO test_hashes (phc) VALUES (?)`, hash.PHC()); err != nil {
		t.Fatalf("store the PHC form: %v", err)
	}
	// The Hash itself is no value the driver takes, so it cannot be
	// written in its redacted form by mistake.
	if _, err := s.DB().ExecContext(ctx, `INSERT INTO test_hashes (phc) VALUES (?)`, hash); err == nil {
		t.Error("the driver stored a Hash given as it is")
	}

	var stored string
	if err := s.DB().QueryRowContext(ctx, `SELECT phc FROM test_hashes`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != hash.PHC() || strings.Contains(stored, "redacted") {
		t.Errorf("stored %q, want the PHC form", stored)
	}
	back, err := auth.ParseHash(stored)
	if err != nil {
		t.Fatalf("ParseHash(stored): %v", err)
	}
	if back.PHC() != hash.PHC() {
		t.Error("the hash read back has another PHC form")
	}
	if v, err := h.Verify(ctx, p, back); err != nil || v != (auth.Match{}) {
		t.Errorf("Verify(read back) = %#v, %v; want a Match", v, err)
	}
}

// sealedPepper returns the pepper, sealed, as its row holds it.
func sealedPepper(t *testing.T, s *store.Store) []byte {
	t.Helper()
	var b []byte
	if err := s.DB().QueryRowContext(t.Context(), `SELECT sealed FROM password_pepper WHERE id = 1`).Scan(&b); err != nil {
		t.Fatal(err)
	}
	return b
}

// TestLoadPepper: the pepper is made at the first load, once, in one
// write transaction, so that loads at once on a new database all find the
// one pepper; it is kept sealed for its row, never in the clear, and
// opens to the same pepper ever after; and a hash made under it checks
// under that database's pepper alone.
func TestLoadPepper(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	ctx := t.Context()
	s, dir := newStore(t)
	k, _ := newKeyring(t, s)
	peppers := make([]auth.Pepper, 8)
	var loading sync.WaitGroup
	for i := range peppers {
		loading.Go(func() {
			p, err := app.LoadPepper(ctx, s, k, rand.Reader)
			if err != nil {
				t.Errorf("LoadPepper %d: %v", i, err)
			}
			peppers[i] = p
		})
	}
	loading.Wait()
	if n := count(t, s, `SELECT count(*) FROM password_pepper`); n != 1 {
		t.Fatalf("%d peppers after 8 loads at once, want 1", n)
	}
	raw := peppers[0].Raw()
	if len(raw) != 32 {
		t.Fatalf("the pepper is %d bytes, want 32", len(raw))
	}
	for i, p := range peppers {
		if p.Version() != 1 || !bytes.Equal(p.Raw(), raw) {
			t.Errorf("load %d found version %d and another pepper; want version 1 and the one pepper", i, p.Version())
		}
	}
	if again := loadPepper(t, s, k); !bytes.Equal(again.Raw(), raw) {
		t.Error("a later load found another pepper")
	}
	wantNowhere(t, dir, "the pepper", raw)

	sealed := sealedPepper(t, s)
	if opened, err := k.Open(sealed, app.PepperField().Assoc(1)); err != nil || !bytes.Equal(opened, raw) {
		t.Errorf("the sealed pepper opens for its row to another pepper (%v)", err)
	}
	if _, err := k.Open(sealed, app.ThrottleKeyField().Assoc(1)); err == nil {
		t.Error("the sealed pepper opens as the throttle's key: it is not bound to its row")
	}

	p := password(t, "correct horse battery staple")
	stored, err := newHasher(t, peppers[3]).Hash(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := newHasher(t, loadPepper(t, s, k)).Verify(ctx, p, stored); err != nil || v != (auth.Match{}) {
		t.Errorf("Verify under the database's pepper, loaded again = %#v, %v; want a Match", v, err)
	}
	elsewhere, _ := newStore(t)
	otherKeys, _ := newKeyring(t, elsewhere)
	if v, err := newHasher(t, loadPepper(t, elsewhere, otherKeys)).Verify(ctx, p, stored); err != nil ||
		v != (auth.Mismatch{}) {
		t.Errorf("Verify under another database's pepper = %#v, %v; want Mismatch", v, err)
	}
}

// TestPepperMade: a database holds no pepper until the first load makes
// it, and asking makes none.
func TestPepperMade(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	k, _ := newKeyring(t, s)
	for range 2 {
		if made, err := app.PepperMade(t.Context(), s); err != nil || made {
			t.Fatalf("PepperMade before the first load = %v, %v; want false", made, err)
		}
	}
	if n := count(t, s, `SELECT count(*) FROM password_pepper`); n != 0 {
		t.Fatalf("%d peppers after asking, want none", n)
	}
	loadPepper(t, s, k)
	if made, err := app.PepperMade(t.Context(), s); err != nil || !made {
		t.Errorf("PepperMade after the first load = %v, %v; want true", made, err)
	}
	if _, err := app.PepperMade(t.Context(), &store.Store{}); err == nil {
		t.Error("PepperMade of a store Open did not return gave no error")
	}
}

// TestPepperSealedAgainOnRotation: a rotation of the data keys seals the
// pepper again with the new one, under which it opens to the same pepper,
// so that a hash made before still checks.
func TestPepperSealedAgainOnRotation(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	ctx := t.Context()
	s, _ := newStore(t)
	k, _ := newKeyring(t, s)
	pepper := loadPepper(t, s, k)
	p := password(t, "correct horse battery staple")
	stored, err := newHasher(t, pepper).Hash(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	before := sealedPepper(t, s)
	rotate(t, s, k)
	after := sealedPepper(t, s)
	if keyIDOf(t, after) == keyIDOf(t, before) {
		t.Errorf("after a rotation, the pepper is sealed with the same data key, %s", keyIDOf(t, after))
	}
	again := loadPepper(t, s, k)
	if !bytes.Equal(again.Raw(), pepper.Raw()) {
		t.Fatal("after the rotation, the pepper opens to another")
	}
	if v, err := newHasher(t, again).Verify(ctx, p, stored); err != nil || v != (auth.Match{}) {
		t.Errorf("Verify of a hash made before the rotation = %#v, %v; want a Match", v, err)
	}
}

// fixedRand gives the byte b, again and again.
type fixedRand byte

func (r fixedRand) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = byte(r)
	}
	return len(p), nil
}

func TestLoadPepperRefuses(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	k, _ := newKeyring(t, s)
	for _, tc := range []struct {
		name string
		s    *store.Store
		k    *crypto.Keyring
		rnd  io.Reader
	}{
		{name: "a store Open did not return", s: &store.Store{}, k: k, rnd: rand.Reader},
		{name: "no keyring", s: s, rnd: rand.Reader},
		{name: "no random source", s: s, k: k},
		{name: "a failing random source", s: s, k: k, rnd: failingRand{}},
		{name: "a random source of zeros", s: s, k: k, rnd: fixedRand(0)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if p, err := app.LoadPepper(t.Context(), tc.s, tc.k, tc.rnd); err == nil || p.Version() != 0 {
				t.Errorf("LoadPepper = version %d, %v; want the zero Pepper and an error", p.Version(), err)
			}
			if n := count(t, s, `SELECT count(*) FROM password_pepper`); n != 0 {
				t.Errorf("%d peppers kept, want none", n)
			}
		})
	}

	for _, tc := range []struct {
		name string
		row  func() []byte
	}{
		{"a sealed value that does not open", func() []byte { return []byte("not sealed at all") }},
		{"a sealed value of 31 bytes", func() []byte {
			b, err := k.Seal(make([]byte, 31), app.PepperField().Assoc(1))
			if err != nil {
				t.Fatal(err)
			}
			return b
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exec(t, s, `DELETE FROM password_pepper`)
			exec(t, s, `INSERT INTO password_pepper (id, sealed) VALUES (1, ?)`, tc.row())
			if p, err := app.LoadPepper(t.Context(), s, k, rand.Reader); err == nil || p.Version() != 0 {
				t.Errorf("LoadPepper = version %d, %v; want the zero Pepper and an error", p.Version(), err)
			}
		})
	}
}
