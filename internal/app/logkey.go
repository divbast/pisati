// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"fmt"
	"io"

	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// logKeyRow is the row of security_log_key that holds the key, which
// LogKeyField's seal names.
const logKeyRow = 1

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
	return loadSealedKey(ctx, "app.LoadLogKey", s, k, rnd, logKey(), logKeyOf)
}

// logKey is the key the security log is chained under, as the database
// keeps it sealed.
func logKey() sealedKey {
	return sealedKey{
		what: "the key the security log is chained under", field: LogKeyField(), row: logKeyRow,
		read: (*storedb.Queries).SecurityLogKey, insert: (*storedb.Queries).InsertSecurityLogKey,
	}
}

// logKeyOf returns the security log's key of the bytes b the database
// keeps.
func logKeyOf(b *[sealedKeySize]byte) (auth.LogKey, error) {
	key, err := auth.NewLogKey(*b)
	if err != nil {
		return auth.LogKey{}, fmt.Errorf("the key the security log is chained under is not a valid key, %s: %w",
			restoreAdvice, err)
	}
	return key, nil
}
