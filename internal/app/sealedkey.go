// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"

	"github.com/divbast/pisati/internal/crypto"
	"github.com/divbast/pisati/internal/store/storedb"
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
