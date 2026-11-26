// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"

	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/store/storedb"
)

// CheckPassword is checkPassword, for the tests.
func (c *Credentials) CheckPassword(raw string, u account.Username) (auth.Password, error) {
	return c.checkPassword(raw, u)
}

// SetPasswordHash runs setPassword in a transaction of its own, as a use
// case runs it in its own, with the hash made before it.
func (c *Credentials) SetPasswordHash(ctx context.Context, user auth.UserID, h auth.Hash) error {
	return c.store.InTx(ctx, func(q *storedb.Queries) error { return c.setPassword(ctx, q, user, h) })
}

// ActivateTOTP runs activateTOTP in a transaction of its own.
func (c *Credentials) ActivateTOTP(ctx context.Context, user auth.UserID, k auth.TOTPKey, used auth.Step) error {
	return c.store.InTx(ctx, func(q *storedb.Queries) error { return c.activateTOTP(ctx, q, user, k, used) })
}

// ReplaceRecoveryCodes runs replaceRecoveryCodes in a transaction of its
// own.
func (c *Credentials) ReplaceRecoveryCodes(ctx context.Context, user auth.UserID, set []auth.RecoveryCode) error {
	return c.store.InTx(ctx, func(q *storedb.Queries) error { return c.replaceRecoveryCodes(ctx, q, user, set) })
}

// EncodeFlow is encodeFlow, for the tests: a flow of kind k for who, whose
// token's SHA-256 is digest, holding st, as its payload holds it before
// it is sealed.
func EncodeFlow(k FlowKind, who FlowFor, digest auth.Digest, st FlowState) ([]byte, error) {
	return encodeFlow(sealedFlow{kind: k, who: who, digest: digest, state: st})
}

// DecodeFlow is decodeFlow, for the tests.
func DecodeFlow(b []byte) (FlowKind, FlowFor, auth.Digest, FlowState, error) {
	sf, err := decodeFlow(b)
	return sf.kind, sf.who, sf.digest, sf.state, err
}

// Record records events in the security log of user in one transaction,
// as a use case that records them together does: every event through the
// one log the transaction has.
func (l *SecurityLog) Record(ctx context.Context, user auth.UserID, events ...Event) error {
	return l.store.InTx(ctx, func(q *storedb.Queries) error {
		tx := l.in(q)
		for _, e := range events {
			if err := tx.record(ctx, user, e); err != nil {
				return err
			}
		}
		return nil
	})
}

// RecordIn records events in the security logs of several accounts, in
// the transaction q runs in, every event through the one log that
// transaction has.
func (l *SecurityLog) RecordIn(ctx context.Context, q *storedb.Queries, events map[auth.UserID][]Event) error {
	tx := l.in(q)
	for user, es := range events {
		for _, e := range es {
			if err := tx.record(ctx, user, e); err != nil {
				return err
			}
		}
	}
	return nil
}

// CreateThen makes an account as Create does, but inside a transaction
// that then runs in after it, as a use case that makes an account
// together with another row does: when then fails, no account is made.
func (a *Accounts) CreateThen(ctx context.Context, by Actor, n NewAccount, then func(*storedb.Queries) error) (account.Account, error) {
	var made account.Account
	err := a.store.InTx(ctx, func(q *storedb.Queries) error {
		var err error
		if made, err = a.create(ctx, a.log.in(q), by, n); err != nil {
			return err
		}
		return then(q)
	})
	return made, err
}
