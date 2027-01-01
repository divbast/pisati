// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"fmt"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/store/storedb"
	"github.com/pisati-platform/pisati/internal/throttle"
)

// FactorAsk is what a change that asks for the account's second factor
// alone asks for, as an address change does, beside a recent sign-in:
// never the password. The zero FactorAsk is none.
type FactorAsk uint8

// What such a change asks for.
const (
	// FactorCode is a code of the account's authenticator app, or one of
	// its recovery codes, typed: for an account with an app.
	FactorCode FactorAsk = iota + 1
	// FactorPasskey is one of the account's passkeys: for an account with
	// passkeys and no app.
	FactorPasskey
	// FactorProvider is nothing more: for an account that signs in
	// through its OIDC provider alone, whose recent step-up there stands
	// for its second factor.
	FactorProvider
)

// FactorAskOf returns what a change that asks for a's second factor asks
// for: a code, for an account with an authenticator app; else a passkey,
// for one with a passkey; else nothing more than the recent sign-in, for
// an account that signs in through its provider alone.
func FactorAskOf(a account.Account) FactorAsk {
	switch {
	case a.Methods.TOTP:
		return FactorCode
	case a.Methods.Passkeys > 0:
		return FactorPasskey
	}
	return FactorProvider
}

// checkSecondFactor checks current, the second factor a form gave for
// acct, before the change it guards, as FactorAskOf says acct asks for
// it, and returns its proof, which holdCurrent ends inside the change's
// transaction. It never asks for the password, and never hashes one:
//   - for FactorCode, current is what was typed, a *TypedCurrent: a code
//     of the app, or one of the recovery codes, judged here by SignIn's
//     throttle at the account's name (AccountName), as a sign-in's code
//     is; a code the throttle holds back is a *RateLimitedError. Anything else
//     typed is answered and counted as a wrong code. The change's
//     transaction checks it, and takes it when it is right: a recovery
//     code so spent records no event of its own, as the change's own
//     event stands for it;
//   - for FactorPasskey, current is the assertion of one of acct's
//     passkeys, a *PasskeyCurrent, from the step-up ceremony its flow
//     names, as Passkeys checks the current credential of a change;
//   - for FactorProvider, current is not looked at: the session's recent
//     step-up stands for the factor.
//
// A credential of the other kind is *ForbiddenError.
func checkSecondFactor(ctx context.Context, signIn *SignIn, passkeys *Passkeys, acct account.Account, current Current,
	device DeviceCookie,
) (proof, error) {
	switch ask := FactorAskOf(acct); ask {
	case FactorCode:
		typed, ok := current.(*TypedCurrent)
		if !ok || typed == nil {
			return nil, &ForbiddenError{}
		}
		return signIn.factorCode(ctx, acct, typed.Value, device)
	case FactorPasskey:
		c, ok := current.(*PasskeyCurrent)
		if !ok || c == nil {
			return nil, &ForbiddenError{}
		}
		return passkeys.passkeyProofOf(c)
	case FactorProvider:
		return &stepUpProof{}, nil
	default:
		return nil, fmt.Errorf("app.FactorAskOf gave %d, which app does not know, %s", ask, bug)
	}
}

// factorCode judges typed, a code given as acct's second factor alone, by
// the throttle, from the browser whose device cookie is device, and
// returns it as a proof, read as a code of the app when auth.ParseCode
// takes it, else as a recovery code when auth.ParseRecoveryCode takes it,
// else as a code of no form, which matches nothing. A code the throttle
// holds back is a *RateLimitedError, logged as held back.
func (s *SignIn) factorCode(ctx context.Context, acct account.Account, typed string, device DeviceCookie) (proof,
	error,
) {
	if err := s.Made(); err != nil {
		return nil, err
	}
	at := &attempt{step: stepCurrentCode, account: acct.PublicID, known: true}
	who := AccountName(acct)
	wait, admitted, err := s.throttle.Check(ctx, who, device)
	if err != nil {
		return nil, err
	}
	if !admitted {
		if err := s.note(ctx, s.store.Queries(), at, who, device); err != nil {
			return nil, err
		}
		s.tell(ctx, at, &Throttled{RetryAfter: wait})
		return nil, &RateLimitedError{RetryAfter: wait}
	}
	if c, err := auth.ParseCode(typed); err == nil {
		return &factorCodeProof{code: &TOTPCode{Code: c}}, nil
	}
	if c, err := auth.ParseRecoveryCode(typed); err == nil {
		return &factorCodeProof{code: &RecoveryCode{Code: c}}, nil
	}
	return &factorCodeProof{code: &TOTPCode{}}, nil
}

// holdFactorCode ends factorCode's check of code inside the transaction q
// runs in, with acct as that transaction reads it, as holdCurrent does a
// code of the app: the throttle judges it again, then it is checked
// against the account's app, or spent as one of its recovery codes, and
// its outcome recorded. A wrong one is a failure, whose refusal ops holds
// for the operator's log, and false; a code the throttle no longer admits
// is a *RateLimitedError.
func (s *SignIn) holdFactorCode(ctx context.Context, q *storedb.Queries, ops *opLog, acct account.Account, code SecondCode,
	device DeviceCookie,
) (bool, error) {
	at := &attempt{step: stepCurrentCode, account: acct.PublicID, known: true}
	who := AccountName(acct)
	wait, admitted, err := s.throttle.check(ctx, q, who, device)
	if err != nil {
		return false, err
	}
	if !admitted {
		return false, &RateLimitedError{RetryAfter: wait}
	}
	var right bool
	switch c := code.(type) {
	case *TOTPCode:
		right, err = s.creds.CheckTOTP(ctx, q, acct.ID, c.Code)
	case *RecoveryCode:
		right, err = s.creds.UseRecoveryCode(ctx, q, acct.ID, c.Code)
	default:
		return false, fmt.Errorf("a second factor's code of the type %T is none that app.SignIn knows, %s", code, bug)
	}
	if err != nil {
		return false, err
	}
	o := throttle.Passed
	if !right {
		o = throttle.Failed
	}
	wait, admitted, err = s.record(ctx, q, at, who, device, o)
	switch {
	case err != nil:
		return false, err
	case !admitted:
		return false, &RateLimitedError{RetryAfter: wait}
	case !right:
		ops.add(func(ctx context.Context) { s.refusedLog(ctx, at, acct.PublicID.String()) })
	}
	return right, nil
}
