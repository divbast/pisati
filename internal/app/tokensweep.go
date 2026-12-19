// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"fmt"

	"github.com/divbast/pisati/internal/core/apitoken"
	"github.com/divbast/pisati/internal/core/auth"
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

// endTokens ends every live token of the account user, as a recovery or a
// reset of it does, in the transaction log runs in, at the log's now, and
// records tokens-ended in its security log, by by, from agent's browser,
// when it ended at least one.
func endTokens(ctx context.Context, log *logTx, user auth.UserID, by Actor, agent auth.Agent) error {
	now := log.log.clock()
	n, err := log.q.EndTokensOfUser(ctx, storedb.EndTokensOfUserParams{
		Now: now.UnixMilli(), Why: apitoken.EndedReset.String(), UserID: int64(user),
	})
	if err != nil {
		return fmt.Errorf("an account's tokens cannot be ended in the database: %w", err)
	}
	if n == 0 {
		return nil
	}
	return log.record(ctx, user, Event{At: now, Kind: EventTokensEnded, Actor: by, Agent: agent})
}
