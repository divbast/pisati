// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"io"

	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/crypto"
	"github.com/divbast/pisati/internal/store"
	"github.com/divbast/pisati/internal/store/storedb"
)

// bug ends the message of what only a mistake in Pisati's code does.
const bug = "which is a bug in Pisati"

// hashSlots is how many argon2id calls run at once: one. Each takes
// 64 MiB and four threads for tens of milliseconds, so a burst of
// sign-ins run all at once could exhaust the server's memory; one at a
// time, a burst waits instead.
const hashSlots = 1

// pepperVersion is the version of the one pepper Pisati keeps, which each
// hash made under it names: its row's id in password_pepper.
const pepperVersion auth.PepperVersion = 1

// pepperSize is how many random bytes the pepper holds.
const pepperSize = 32

// LoadPepper returns the pepper every password hash in the database s
// holds is made under, opened with k; or, when s has none yet, makes one
// of 32 bytes from rnd, keeps it in s sealed with k for PepperField, and
// returns it. It reads, and makes, in one write transaction, so that two
// that run at once on a new database find one pepper. The pepper is kept
// nowhere else, so a copy of the database without its main key, as
// pisati backup makes, holds hashes that no one can check a guess
// against, as OWASP's Password Storage Cheat Sheet describes a pepper.
// rnd must be safe for concurrent use, as crypto/rand's Reader is. It
// returns an error for a store Open did not return, a nil k or rnd, a
// source that fails, and a stored pepper that does not open, or is not
// one.
func LoadPepper(ctx context.Context, s *store.Store, k *crypto.Keyring, rnd io.Reader) (auth.Pepper, error) {
	var errs []error
	if s.DB() == nil {
		errs = append(errs, errors.New("app.LoadPepper was given a store that store.Open did not return, "+bug))
	}
	if k == nil {
		errs = append(errs, errors.New("app.LoadPepper was given no keyring, "+bug))
	}
	if rnd == nil {
		errs = append(errs, errors.New("app.LoadPepper was given no random source, "+bug))
	}
	if err := errors.Join(errs...); err != nil {
		return auth.Pepper{}, err
	}
	var pepper auth.Pepper
	err := s.InTx(ctx, func(q *storedb.Queries) error {
		var err error
		pepper, err = pepperIn(ctx, q, k, rnd)
		return err
	})
	if err != nil {
		return auth.Pepper{}, err
	}
	return pepper, nil
}

// pepperIn is LoadPepper's work, inside the write transaction q runs in.
func pepperIn(ctx context.Context, q *storedb.Queries, k *crypto.Keyring, rnd io.Reader) (auth.Pepper, error) {
	sealed, err := q.PasswordPepper(ctx)
	switch {
	case err == nil:
		raw, err := k.Open(sealed, PepperField().Assoc(int64(pepperVersion)))
		if err != nil {
			return auth.Pepper{}, fmt.Errorf("the pepper the password hashes are made under cannot be opened, %s: %w",
				restoreAdvice, err)
		}
		defer clear(raw)
		pepper, err := auth.ParsePepper(pepperVersion, raw)
		if err != nil {
			return auth.Pepper{}, fmt.Errorf("the pepper the password hashes are made under, opened, is not one, %s: %w",
				restoreAdvice, err)
		}
		return pepper, nil
	case !errors.Is(err, sql.ErrNoRows):
		return auth.Pepper{}, fmt.Errorf("the pepper the password hashes are made under cannot be read from the "+
			"database: %w", err)
	}
	var b [pepperSize]byte
	if _, err := io.ReadFull(rnd, b[:]); err != nil {
		return auth.Pepper{}, fmt.Errorf("the %d random bytes of the pepper the password hashes are made under cannot "+
			"be read: %w", len(b), err)
	}
	pepper, err := auth.NewPepper(pepperVersion, b)
	clear(b[:])
	if err != nil {
		return auth.Pepper{}, fmt.Errorf("the pepper the password hashes are made under cannot be made: %w", err)
	}
	raw := pepper.Raw()
	defer clear(raw)
	sealed, err = k.Seal(raw, PepperField().Assoc(int64(pepperVersion)))
	if err != nil {
		return auth.Pepper{}, fmt.Errorf("the pepper the password hashes are made under cannot be sealed: %w", err)
	}
	if err := q.InsertPasswordPepper(ctx, sealed); err != nil {
		return auth.Pepper{}, fmt.Errorf("the pepper the password hashes are made under cannot be saved in the "+
			"database: %w", err)
	}
	return pepper, nil
}

// Hasher hashes passwords, and verifies them against their hashes, with
// argon2id at auth.DefaultParams, under the site's pepper, one call at a
// time. A call waits for its turn until its context ends. Its methods are
// safe for concurrent use. The zero Hasher has no slot to take: its
// methods return an error.
type Hasher struct {
	slots  chan struct{}
	rnd    io.Reader
	pepper auth.Pepper
	// decoy is a real hash of a password no one knows, under the pepper,
	// which a sign-in for a user that does not exist is verified against:
	// see Verify.
	decoy auth.Hash
}

// NewHasher returns a Hasher hashing under pepper, the site's, which
// LoadPepper gives, and drawing its salts from rnd, which must be safe
// for concurrent use, as crypto/rand's Reader is. It makes the decoy
// Verify uses at once, a hash under pepper of a password drawn from rnd
// and then dropped, so it takes as long as one hash, and 64 MiB while it
// does. It returns an error for the zero Pepper, a nil rnd, when rnd
// fails, or when ctx has ended.
func NewHasher(ctx context.Context, pepper auth.Pepper, rnd io.Reader) (*Hasher, error) {
	if pepper.Version() == 0 {
		return nil, errors.New("app.NewHasher was given no pepper (the zero Pepper), " + bug)
	}
	if rnd == nil {
		return nil, errors.New("app.NewHasher was given no random source, " + bug)
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("making the password hasher was stopped before it began: %w", err)
	}
	var secret [32]byte
	if _, err := io.ReadFull(rnd, secret[:]); err != nil {
		return nil, fmt.Errorf("the %d random bytes of the password hasher's decoy cannot be read: %w", len(secret), err)
	}
	p, err := auth.ParsePassword(base64.RawURLEncoding.EncodeToString(secret[:]))
	if err != nil {
		return nil, fmt.Errorf("the password hasher's decoy password cannot be made, %s: %w", bug, err)
	}
	decoy, err := hashWith(rnd, pepper, p)
	if err != nil {
		return nil, fmt.Errorf("the password hasher's decoy cannot be made: %w", err)
	}
	return &Hasher{slots: make(chan struct{}, hashSlots), rnd: rnd, pepper: pepper, decoy: decoy}, nil
}

// Hash returns p's hash under the pepper, made with auth.DefaultParams
// and a salt of 16 bytes from the random source, drawn once it has its
// turn. It returns auth.ErrPasswordTooShort for the zero Password, and
// its context's error when that ends first. Store the hash as its PHC
// form, which alone holds its salt and key: every other form of it is
// redacted.
func (h *Hasher) Hash(ctx context.Context, p auth.Password) (auth.Hash, error) {
	if err := h.acquire(ctx); err != nil {
		return auth.Hash{}, err
	}
	defer h.release()
	return hashWith(h.rnd, h.pepper, p)
}

// Verify returns auth.Verify's verdict on p and stored, under the pepper,
// once it has its turn, or its context's error when that ends first.
//
// It takes the zero Hash to stand for a user that does not exist: it then
// verifies p against the decoy NewHasher made, a real hash with
// auth.DefaultParams under the same pepper, and returns auth.Mismatch. So
// a sign-in for a user that does not exist takes as long as one for a
// user that does, and passing the zero Hash for a user not found is all a
// caller needs to do for that.
func (h *Hasher) Verify(ctx context.Context, p auth.Password, stored auth.Hash) (auth.Verdict, error) {
	if err := h.acquire(ctx); err != nil {
		return nil, err
	}
	defer h.release()
	// String is empty for the zero Hash alone, and shows no secret.
	if stored.String() == "" {
		// Only the time the decoy's verification takes is wanted.
		auth.Verify(p, h.pepper, h.decoy)
		return auth.Mismatch{}, nil
	}
	return auth.Verify(p, h.pepper, stored), nil
}

// hashWith returns p's hash under pepper, with auth.DefaultParams and a
// salt drawn from rnd.
func hashWith(rnd io.Reader, pepper auth.Pepper, p auth.Password) (auth.Hash, error) {
	var salt auth.Salt
	if _, err := io.ReadFull(rnd, salt[:]); err != nil {
		return auth.Hash{}, fmt.Errorf("the %d random bytes of a password's salt cannot be read: %w", len(salt), err)
	}
	hash, err := auth.HashPassword(p, pepper, salt, auth.DefaultParams())
	if err != nil {
		return auth.Hash{}, fmt.Errorf("the password cannot be hashed: %w", err)
	}
	return hash, nil
}

// acquire waits for a slot, until ctx ends. It returns an error for a
// Hasher NewHasher did not make, and ctx's when it has ended.
func (h *Hasher) acquire(ctx context.Context) error {
	if h == nil || h.slots == nil {
		return errors.New("app.Hasher was used without app.NewHasher, " + bug)
	}
	// A context that has already ended never takes a free slot, which
	// select would pick at random.
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("the wait to hash a password was cut short: %w", err)
	}
	select {
	case h.slots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("the wait to hash a password was cut short: %w", ctx.Err())
	}
}

// release gives back the slot acquire took.
func (h *Hasher) release() {
	<-h.slots
}
