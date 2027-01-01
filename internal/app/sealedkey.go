// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"

	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// sealedKeySize is how many bytes each key the database keeps sealed
// holds: the pepper, the security log's key and the throttle's key.
const sealedKeySize = 32

// sealedKey is a key of sealedKeySize random bytes that the database
// keeps in a row of its own, sealed with the keyring: what the errors call
// it; the field it is sealed for, and the row it is sealed to; and the
// queries that read and insert its row.
type sealedKey struct {
	what   string
	field  crypto.Field
	row    int64
	read   func(*storedb.Queries, context.Context) ([]byte, error)
	insert func(*storedb.Queries, context.Context, []byte) error
}

// openIn returns the key k names, as q reads it, opened with keys, and
// true; or false when the database holds none yet. A key that does not
// open, or opens to anything but sealedKeySize bytes, is an error saying
// to restore the database with its main key.
func (k sealedKey) openIn(ctx context.Context, q *storedb.Queries, keys *crypto.Keyring) ([sealedKeySize]byte, bool,
	error,
) {
	sealed, err := k.read(q, ctx)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return [sealedKeySize]byte{}, false, nil
	case err != nil:
		return [sealedKeySize]byte{}, false, fmt.Errorf("%s cannot be read from the database: %w", k.what, err)
	}
	raw, err := keys.Open(sealed, k.field.Assoc(k.row))
	if err != nil {
		return [sealedKeySize]byte{}, false, fmt.Errorf("%s cannot be opened, %s: %w", k.what, restoreAdvice, err)
	}
	defer clear(raw)
	if len(raw) != sealedKeySize {
		return [sealedKeySize]byte{}, false, fmt.Errorf("%s in the database holds %d bytes, not %d, %s", k.what, len(raw),
			sealedKeySize, restoreAdvice)
	}
	return [sealedKeySize]byte(raw), true, nil
}

// loadIn returns the key k names, as openIn does, or, when the database
// holds none yet, makes one of sealedKeySize bytes from rnd and keeps it
// there, sealed with keys, inside the write transaction q runs in: so
// that two that run at once on a new database find one key. A source that
// fails, or gives bytes that are every one zero, is an error.
func (k sealedKey) loadIn(ctx context.Context, q *storedb.Queries, keys *crypto.Keyring, rnd io.Reader) (
	[sealedKeySize]byte, error,
) {
	b, ok, err := k.openIn(ctx, q, keys)
	if err != nil || ok {
		return b, err
	}
	if _, err := io.ReadFull(rnd, b[:]); err != nil {
		return [sealedKeySize]byte{}, fmt.Errorf("the %d random bytes of %s cannot be read: %w", len(b), k.what, err)
	}
	if b == ([sealedKeySize]byte{}) {
		return [sealedKeySize]byte{}, fmt.Errorf("every one of the %d random bytes read for %s is zero, which a "+
			"working random source does not give", len(b), k.what)
	}
	sealed, err := keys.Seal(b[:], k.field.Assoc(k.row))
	if err != nil {
		clear(b[:])
		return [sealedKeySize]byte{}, fmt.Errorf("%s cannot be sealed: %w", k.what, err)
	}
	if err := k.insert(q, ctx, sealed); err != nil {
		clear(b[:])
		return [sealedKeySize]byte{}, fmt.Errorf("%s cannot be saved in the database: %w", k.what, err)
	}
	return b, nil
}

// loadSealedKey is the work LoadPepper, LoadLogKey and LoadMailKeys share,
// caller naming which: it refuses a store Open did not return and a nil
// keys or rnd, each as a bug; then, in one write transaction of s, loads
// key as loadIn does, and returns what of makes of its bytes, which it
// clears after. of reads the bytes through a pointer, so the only copy
// of them is the one it hands on.
func loadSealedKey[T any](ctx context.Context, caller string, s *store.Store, keys *crypto.Keyring, rnd io.Reader,
	key sealedKey, of func(*[sealedKeySize]byte) (T, error),
) (T, error) {
	var zero T
	var errs []error
	if s.DB() == nil {
		errs = append(errs, errors.New(caller+" was given a store that store.Open did not return, "+bug))
	}
	if keys == nil {
		errs = append(errs, errors.New(caller+" was given no keyring, "+bug))
	}
	if rnd == nil {
		errs = append(errs, errors.New(caller+" was given no random source, "+bug))
	}
	if err := errors.Join(errs...); err != nil {
		return zero, err
	}
	var v T
	err := s.InTx(ctx, func(q *storedb.Queries) error {
		b, err := key.loadIn(ctx, q, keys, rnd)
		defer clear(b[:])
		if err != nil {
			return err
		}
		v, err = of(&b)
		return err
	})
	if err != nil {
		return zero, err
	}
	return v, nil
}
