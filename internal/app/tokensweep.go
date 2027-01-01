// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"fmt"

	"github.com/pisati-platform/pisati/internal/core/apitoken"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/store/storedb"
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

// endTokens invalidates pending app codes and ends every live token of
// the account in the recovery transaction. It records tokens-ended only
// when at least one token was live.
func endTokens(ctx context.Context, log *logTx, user auth.UserID, by Actor, agent auth.Agent) error {
	now := log.log.clock()
	n, err := log.q.EndTokensOfUser(ctx, storedb.EndTokensOfUserParams{
		Now: now.UnixMilli(), Why: apitoken.EndedReset.String(), UserID: int64(user),
	})
	if err != nil {
		return fmt.Errorf("an account's tokens cannot be ended in the database: %w", err)
	}
	// Even a writer with no tokens may have approved an outstanding grant.
	if err := log.q.InvalidateAppCodesOfUser(ctx, storedb.InvalidateAppCodesOfUserParams{
		Now: now.UnixMilli(), UserID: int64(user),
	}); err != nil {
		return fmt.Errorf("an account's app codes cannot be invalidated in the database: %w", err)
	}
	if n == 0 {
		return nil
	}
	return log.record(ctx, user, Event{At: now, Kind: EventTokensEnded, Actor: by, Agent: agent})
}
