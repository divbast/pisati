// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/pisati-platform/pisati/internal/core/apitoken"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/indieauth"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// ClientRef identifies the app as it was approved. Its zero value is a personal token.
type ClientRef struct {
	ClientID string `json:"client_id"`
	Name     string `json:"name"`
}

// Redeemed holds the token shown once and the identity it represents.
type Redeemed struct {
	Secret    apitoken.Secret
	Scopes    apitoken.Scopes
	ExpiresIn time.Duration
	Me        string
	Profile   *BlogProfile
}

// BlogProfile is the public title and address requested with profile.
type BlogProfile struct{ Name, URL string }

// ErrBadCode covers every refused exchange without disclosing the reason.
var ErrBadCode = errors.New("the code is not valid")

type exchangeKind uint8

const (
	tokenExchange exchangeKind = iota + 1
	signInExchange
)

// Redeem spends a scoped code and makes its token in the same transaction.
func (a *Apps) Redeem(ctx context.Context, r indieauth.CodeRequest) (Redeemed, error) {
	return a.exchange(ctx, r, tokenExchange)
}

// RedeemProfile spends a sign-in code and returns a profile only if requested.
func (a *Apps) RedeemProfile(ctx context.Context, r indieauth.CodeRequest) (string, *BlogProfile, error) {
	got, err := a.exchange(ctx, r, signInExchange)
	return got.Me, got.Profile, err
}

func (a *Apps) exchange(ctx context.Context, r indieauth.CodeRequest, kind exchangeKind) (Redeemed, error) {
	if err := a.Made(); err != nil {
		return Redeemed{}, err
	}
	var result Redeemed
	err := inTx(ctx, a.store, func(q *storedb.Queries, ops *opLog) error {
		set, err := siteSettingsIn(ctx, q)
		if err != nil {
			return err
		}
		if set.Apps != site.On {
			return &NotFoundError{}
		}
		code, ok := auth.ParseToken(r.Code)
		if !ok {
			return nil
		}
		now := a.clock()
		digest := code.Digest()
		row, err := q.SpendAppCode(ctx, storedb.SpendAppCodeParams{Now: now.UnixMilli(), Digest: digest[:]})
		log := a.log.in(q, ops)
		if errors.Is(err, sql.ErrNoRows) {
			return reusedCode(ctx, log, digest, now)
		}
		if err != nil {
			return fmt.Errorf("spend an app code: %w", err)
		}
		if row.ClientID != r.ClientID || row.RedirectUri != r.RedirectURI ||
			!indieauth.VerifyS256(row.Challenge, r.Verifier) || row.Life.Valid != (kind == tokenExchange) {
			return nil
		}
		result, err = a.grantIn(ctx, log, row, set, now)
		return err
	})
	if err != nil {
		return Redeemed{}, err
	}
	// A refusal must commit the spend or the revocation on reuse. Every
	// successful grant has a public identity, even a sign-in without profile.
	if result.Me == "" {
		return Redeemed{}, fmt.Errorf("%w: %w", &InvalidError{Reason: Malformed}, ErrBadCode)
	}
	return result, nil
}

func (a *Apps) grantIn(ctx context.Context, log *logTx, row storedb.AppCode, set site.Settings, now time.Time) (Redeemed, error) {
	user := auth.UserID(row.UserID)
	blogs, err := ownedIdentities(ctx, log.q, user, set)
	if _, ok := errors.AsType[*ForbiddenError](err); ok {
		return Redeemed{}, nil
	}
	if _, ok := errors.AsType[*ConsentPageError](err); ok {
		return Redeemed{}, nil
	}
	if err != nil {
		return Redeemed{}, err
	}
	var result Redeemed
	for _, b := range blogs {
		if b.id == row.BlogID {
			result.Me = a.Me(b.view.Name)
			if row.Profile == 1 {
				result.Profile = &BlogProfile{Name: b.view.Title, URL: result.Me}
			}
			break
		}
	}
	if result.Me == "" || !row.Life.Valid {
		return result, nil
	}
	limit, err := appLimit(ctx, log.q, user, now)
	if err != nil || limit {
		return Redeemed{}, err
	}
	f, err := approvedForm(row)
	if err != nil {
		return Redeemed{}, err
	}
	made, id, err := a.tokens.makeIn(ctx, log, tokenGrant{
		user: user, form: f, blogs: []int64{row.BlogID},
		app: ClientRef{ClientID: row.ClientID, Name: row.ClientName},
	}, now)
	if err != nil {
		return Redeemed{}, err
	}
	if err := log.q.SetAppCodeToken(ctx, storedb.SetAppCodeTokenParams{
		TokenID: sql.NullInt64{Int64: id, Valid: true}, ID: row.ID,
	}); err != nil {
		return Redeemed{}, fmt.Errorf("associate a token with its code: %w", err)
	}
	result.Secret, result.Scopes, result.ExpiresIn = made.Secret, f.scopes, made.Ends.Sub(now)
	return result, nil
}

func approvedForm(row storedb.AppCode) (tokenForm, error) {
	id, err := indieauth.ParseClientID(row.ClientID)
	if err != nil {
		return tokenForm{}, errors.New("invalid stored app address")
	}
	name, err := appTokenName(row.ClientName, id.Host())
	if err != nil {
		return tokenForm{}, err
	}
	life, ok := apitoken.ParseLife(row.Life.String)
	if !ok {
		return tokenForm{}, errors.New("invalid stored token life")
	}
	scopes, err := scopesOf(storedb.TokensOfUserRow{
		MayRead: row.MayRead, MayCreate: row.MayCreate, MayUpdate: row.MayUpdate,
		MayDelete: row.MayDelete, MayDraft: row.MayDraft,
	})
	return tokenForm{name: name, life: life, scopes: scopes}, err
}

func reusedCode(ctx context.Context, log *logTx, digest auth.Digest, now time.Time) error {
	row, err := log.q.AppCodeByDigest(ctx, digest[:])
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read a spent app code: %w", err)
	}
	if !row.UsedAt.Valid || !row.TokenID.Valid {
		return nil
	}
	label, err := log.q.RevokeCodeToken(ctx, storedb.RevokeCodeTokenParams{Now: now.UnixMilli(), ID: row.TokenID.Int64, UserID: row.UserID})
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("end the token of a reused code: %w", err)
	}
	name, err := apitoken.NewName(label)
	if err != nil {
		return err
	}
	return log.record(ctx, auth.UserID(row.UserID), Event{Kind: EventTokenCodeReused, Actor: ActorAccount, Detail: DetailToken(name)})
}

const codeRetention = 24 * time.Hour

// Sweep removes codes older than a day, including spent codes kept to detect reuse.
func (a *Apps) Sweep(ctx context.Context) (int, error) {
	if err := a.Made(); err != nil {
		return 0, err
	}
	var n int64
	err := a.store.InTx(ctx, func(q *storedb.Queries) error {
		var err error
		n, err = q.SweepAppCodes(ctx, a.clock().Add(-codeRetention).UnixMilli())
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("delete old app codes: %w", err)
	}
	return int(n), nil
}
