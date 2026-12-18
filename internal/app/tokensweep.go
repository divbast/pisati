// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"fmt"

	"github.com/divbast/pisati/internal/core/apitoken"
	"github.com/divbast/pisati/internal/store/storedb"
)

// Sweep deletes every token that ended, or whose end came,
// apitoken.KeptAfterEnd ago or longer, and returns how many it deleted.
// Until then an ended token stays, so that a late use of it is told
// apart from a token the site never made, and logged. On an error it
// returns the error and none deleted.
func (t *Tokens) Sweep(ctx context.Context) (int, error) {
	if err := t.Made(); err != nil {
		return 0, err
	}
	cutoff := t.clock().Add(-apitoken.KeptAfterEnd).UnixMilli()
	var n int64
	err := t.store.InTx(ctx, func(q *storedb.Queries) error {
		var err error
		n, err = q.SweepTokens(ctx, cutoff)
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("the tokens ended long ago cannot be deleted from the database: %w", err)
	}
	return int(n), nil
}
