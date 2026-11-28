// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"

	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/crypto"
	"github.com/divbast/pisati/internal/store"
	"github.com/divbast/pisati/internal/store/storedb"
)

// logKeyRow is the row of security_log_key that holds the key, which
// LogKeyField's seal names.
const logKeyRow = 1

// logKeySize is how many random bytes the key holds.
const logKeySize = 32

// LoadLogKey returns the key every account's security log is chained
// under, kept in the database s, opened with k; or, when s has none yet,
// makes one of 32 bytes from rnd, keeps it in s sealed with k for
// LogKeyField, and returns it. It reads, and makes, in one write
// transaction, so that two that run at once on a new database find one
// key. The key is kept nowhere else, and apart from the pepper, so whoever
// changes a copy of the database without its main key cannot sign a
// change to the log, as OWASP's Logging Cheat Sheet asks. rnd must be
// safe for concurrent use, as crypto/rand's Reader is. It returns an error
// for a store Open did not return, a nil k or rnd, a source that fails,
// and a stored key that does not open, or is not one.
func LoadLogKey(ctx context.Context, s *store.Store, k *crypto.Keyring, rnd io.Reader) (auth.LogKey, error) {
	var errs []error
	if s.DB() == nil {
		errs = append(errs, errors.New("app.LoadLogKey was given a store that store.Open did not return, "+bug))
	}
	if k == nil {
		errs = append(errs, errors.New("app.LoadLogKey was given no keyring, "+bug))
	}
	if rnd == nil {
		errs = append(errs, errors.New("app.LoadLogKey was given no random source, "+bug))
	}
	if err := errors.Join(errs...); err != nil {
		return auth.LogKey{}, err
	}
	var key auth.LogKey
	err := s.InTx(ctx, func(q *storedb.Queries) error {
		var err error
		key, err = logKeyIn(ctx, q, k, rnd)
		return err
	})
	if err != nil {
		return auth.LogKey{}, err
	}
	return key, nil
}

// logKeyIn is LoadLogKey's work, inside the write transaction q runs in.
func logKeyIn(ctx context.Context, q *storedb.Queries, k *crypto.Keyring, rnd io.Reader) (auth.LogKey, error) {
	sealed, err := q.SecurityLogKey(ctx)
	switch {
	case err == nil:
		raw, err := k.Open(sealed, LogKeyField().Assoc(logKeyRow))
		if err != nil {
			return auth.LogKey{}, fmt.Errorf("the key the security log is chained under cannot be opened, %s: %w",
				restoreAdvice, err)
		}
		defer clear(raw)
		key, err := auth.ParseLogKey(raw)
		if err != nil {
			return auth.LogKey{}, fmt.Errorf("the key the security log is chained under was opened, but it is not a "+
				"valid key, %s: %w", restoreAdvice, err)
		}
		return key, nil
	case !errors.Is(err, sql.ErrNoRows):
		return auth.LogKey{}, fmt.Errorf("the key the security log is chained under cannot be read from the database: %w",
			err)
	}
	var b [logKeySize]byte
	if _, err := io.ReadFull(rnd, b[:]); err != nil {
		return auth.LogKey{}, fmt.Errorf("the %d random bytes of the key the security log is chained under cannot be "+
			"read: %w", len(b), err)
	}
	key, err := auth.NewLogKey(b)
	clear(b[:])
	if err != nil {
		return auth.LogKey{}, fmt.Errorf("the key the security log is chained under cannot be made: %w", err)
	}
	raw := key.Raw()
	defer clear(raw)
	sealed, err = k.Seal(raw, LogKeyField().Assoc(logKeyRow))
	if err != nil {
		return auth.LogKey{}, fmt.Errorf("the key the security log is chained under cannot be sealed: %w", err)
	}
	if err := q.InsertSecurityLogKey(ctx, sealed); err != nil {
		return auth.LogKey{}, fmt.Errorf("the key the security log is chained under cannot be saved in the database: %w",
			err)
	}
	return key, nil
}
