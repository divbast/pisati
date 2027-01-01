// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/apitoken"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/indieauth"
	"github.com/pisati-platform/pisati/internal/passkeytest"
	"github.com/pisati-platform/pisati/internal/store/storedb"
	"github.com/pisati-platform/pisati/internal/throttle"
)

// GivePasskey makes a passkey for the account user with a, and stores it
// as AddFinish stores one, named name, but in a transaction of its own,
// with no ceremony's flow, and nothing else changed or recorded, as an
// account that holds a passkey already is set up for a test. It returns
// the passkey's public ID.
func (p *Passkeys) GivePasskey(ctx context.Context, user auth.UserID, a *passkeytest.Authenticator, name string) (account.PublicID,
	error,
) {
	var id account.PublicID
	err := p.store.InTx(ctx, func(q *storedb.Queries) error {
		acct, ok, err := accountIn(ctx, q, p.ways, user)
		if err != nil || !ok {
			return fmt.Errorf("no account %d: %w", user, err)
		}
		u, _, err := p.userOf(ctx, q, acct)
		if err != nil {
			return err
		}
		creation, data, err := p.wa.BeginRegistration(u,
			webauthn.WithCredentialParameters(webauthn.CredentialParametersRecommendedL3()))
		if err != nil {
			return err
		}
		opts, err := json.Marshal(creation.Response)
		if err != nil {
			return err
		}
		resp, err := a.Create(opts, passkeytest.Answer{})
		if err != nil {
			return err
		}
		parsed, err := protocol.ParseCredentialCreationResponseBytes(resp)
		if err != nil {
			return err
		}
		cred, err := p.wa.CreateCredential(u, *data, parsed)
		if err != nil {
			return err
		}
		n, err := account.ParsePasskeyName(name)
		if err != nil {
			return err
		}
		var b [16]byte
		if _, err := io.ReadFull(p.rnd, b[:]); err != nil {
			return err
		}
		if id, err = account.NewPublicID(b); err != nil {
			return err
		}
		raw, err := json.Marshal(cred)
		if err != nil {
			return err
		}
		return q.InsertPasskey(ctx, storedb.InsertPasskeyParams{
			PublicID: id.String(), UserID: int64(user), CredentialID: cred.ID, Credential: raw, Name: n.String(),
			CreatedAt: p.clock().UnixMilli(),
		})
	})
	return id, err
}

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
func (c *Credentials) ActivateTOTP(ctx context.Context, user auth.UserID, k auth.TOTPKey, used auth.Step, d auth.Drift) error {
	return c.store.InTx(ctx, func(q *storedb.Queries) error { return c.activateTOTP(ctx, q, user, k, used, d) })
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
		tx := l.in(q, &opLog{})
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
	tx := l.in(q, &opLog{})
	for user, es := range events {
		for _, e := range es {
			if err := tx.record(ctx, user, e); err != nil {
				return err
			}
		}
	}
	return nil
}

// PageBetween is Page, calling between once it has read the invites that
// have not ended, before it reads those that have.
func (i *Invites) PageBetween(ctx context.Context, s Session, between func()) ([]Invite, error) {
	return i.page(ctx, s, between)
}

// CreateThen makes an account as Create does, but inside a transaction
// that then runs in after it, as a use case that makes an account
// together with another row does: when then fails, no account is made.
func (a *Accounts) CreateThen(ctx context.Context, by Actor, n NewAccount, then func(*storedb.Queries) error) (account.Account, error) {
	var made account.Account
	err := a.store.InTx(ctx, func(q *storedb.Queries) error {
		var err error
		if made, err = a.create(ctx, a.log.in(q, &opLog{}), by, n); err != nil {
			return err
		}
		return then(q)
	})
	return made, err
}

// NameHash returns the HMAC that name's counter is kept by, under the
// throttle's key as the database holds it, or false when it holds none
// yet.
func (t *Throttle) NameHash(ctx context.Context, name string) ([]byte, bool, error) {
	key, ok, err := t.readKey(ctx, t.store.Queries())
	if err != nil || !ok {
		return nil, ok, err
	}
	return t.counters(nil, key, UnknownName(name), DeviceCookie{}, time.Time{}).name, true, nil
}

// Key returns the throttle's key, opened, as the database holds it, or
// false when it holds none yet.
func (t *Throttle) Key(ctx context.Context) ([]byte, bool, error) {
	key, ok, err := t.readKey(ctx, t.store.Queries())
	if err != nil || !ok {
		return nil, ok, err
	}
	return key[:], true, nil
}

// NameFailures returns the failures name's counter holds.
func (t *Throttle) NameFailures(ctx context.Context, name string) (throttle.Failures, error) {
	key, _, err := t.readKey(ctx, t.store.Queries())
	if err != nil {
		return throttle.Failures{}, err
	}
	return t.counters(t.store.Queries(), key, UnknownName(name), DeviceCookie{}, time.Time{}).Subject(ctx)
}

// SetNameFailures stores f as name's counter, making the throttle's key
// when there is none yet, in a transaction of its own, as a stranger's
// failures before a test leave it.
func (t *Throttle) SetNameFailures(ctx context.Context, name string, f throttle.Failures) error {
	return t.store.InTx(ctx, func(q *storedb.Queries) error {
		key, err := t.keyIn(ctx, q)
		if err != nil {
			return err
		}
		return t.counters(q, key, UnknownName(name), DeviceCookie{}, time.Time{}).UpdateSubject(ctx,
			func(throttle.Failures) throttle.Failures { return f })
	})
}

// errRolledBack ends RecordRolledBack's transaction.
var errRolledBack = errors.New("rolled back by the test")

// RecordRolledBack records a failure of name in a transaction that then
// rolls back, as one does that fails after the record.
func (t *Throttle) RecordRolledBack(ctx context.Context, name string) error {
	err := t.store.InTx(ctx, func(q *storedb.Queries) error {
		if _, _, err := t.record(ctx, q, UnknownName(name), DeviceCookie{}, throttle.Failed); err != nil {
			return err
		}
		return errRolledBack
	})
	if errors.Is(err, errRolledBack) {
		return nil
	}
	return err
}

// Digests returns the SHA-256 of each of d's tokens, in d's order.
func (d DeviceCookie) Digests() []auth.Digest {
	return d.digests()
}

// Value returns d as its cookie holds it.
func (d DeviceCookie) Value() string {
	return d.value()
}

// RecordTwiceRolledBack records a failure of each of names, in one
// transaction that then rolls back, as one does that reads the key it made
// and fails after.
func (t *Throttle) RecordTwiceRolledBack(ctx context.Context, names ...string) error {
	err := t.store.InTx(ctx, func(q *storedb.Queries) error {
		for _, name := range names {
			if _, _, err := t.record(ctx, q, UnknownName(name), DeviceCookie{}, throttle.Failed); err != nil {
				return err
			}
		}
		return errRolledBack
	})
	if errors.Is(err, errRolledBack) {
		return nil
	}
	return err
}

// RevokeDevices runs revokeDevices in a transaction of its own.
func (t *Throttle) RevokeDevices(ctx context.Context, user auth.UserID, keep DeviceCookie) error {
	return t.store.InTx(ctx, func(q *storedb.Queries) error { return revokeDevices(ctx, q, user, keep) })
}

// Record records o, what a sign-in attempt for w from the browser whose
// device cookie is device came to, as throttle.Throttle.Record does: it
// judges the attempt again against its counter as it stands, and records
// o only when that counter still admits it, so that attempts sent
// together are judged no more often than one at a time would be. When it
// no longer does, the caller answers the attempt as held back, whatever
// it came to. It runs in a write transaction of its own, for a name an
// account has and one no account has alike, and makes the throttle's key
// there when there is none yet. It is for the tests: the sign-in records
// inside its own transactions.
func (t *Throttle) Record(ctx context.Context, w Who, device DeviceCookie, o throttle.Outcome) (retryAfter time.Duration,
	admitted bool, err error,
) {
	if err := t.Made(); err != nil {
		return 0, false, err
	}
	err = t.store.InTx(ctx, func(q *storedb.Queries) error {
		var err error
		retryAfter, admitted, err = t.record(ctx, q, w, device, o)
		return err
	})
	if err != nil {
		return 0, false, err
	}
	return retryAfter, admitted, nil
}

// WithInvite returns n made with the invite whose row is row, as only an
// invite's use makes one: for the tests of an invite's account.
func WithInvite(n NewAccount, row int64) NewAccount {
	n.invite = inviteRow(row)
	return n
}

// StartUncheckedLink begins a link for r's session as Start does, but
// with no current credential, and its flow not marked as begun after one,
// as no Start begins a link: for the tests of the callback's refusal.
func (o *OIDC) StartUncheckedLink(ctx context.Context, r ProviderRequest) (Result, error) {
	user, _ := r.Session.User()
	return o.authorize(ctx, r, ForUser(user), nil)
}

// OffersFor is offers, for the tests, of a session a sign-in began, while
// password sign-in is on.
func OffersFor(scope account.Scope, a account.Account) ([]EnrolChoice, error) {
	return offers(scope, a, startSignIn, SignInWays{Passwords: config.PasswordSignInOn})
}

// SessionStart is how a session began, for the tests: by a sign-in, or
// from a one-time link.
type SessionStart = sessionStart

// The ways a session begins, for the tests.
const (
	StartSignIn = startSignIn
	StartLink   = startLink
)

// OffersOf returns what View offers a session of scope, of the account a,
// begun as how says, while the site lets an account sign in as ways says:
// the offers a session in that state is shown, before a site with no
// passkeys drops its passkey.
func OffersOf(scope account.Scope, a account.Account, how SessionStart, ways SignInWays) ([]EnrolChoice,
	error,
) {
	return offers(scope, a, how, ways)
}

// All returns every event in the security log of user within
// SecurityLogRetention, oldest first, for the tests: as the export reads
// them, through allIn, in a read transaction of its own, writing the
// operator's record of a chain that does not hold, as the export does.
func (l *SecurityLog) All(ctx context.Context, user auth.UserID) ([]Event, error) {
	if err := l.Made(); err != nil {
		return nil, err
	}
	var events []Event
	var found chainFound
	err := l.store.InReadTx(ctx, func(q *storedb.Queries) error {
		var err error
		events, found, err = l.allIn(ctx, q, user)
		return err
	})
	if err != nil {
		return nil, err
	}
	l.report(ctx, found)
	return events, nil
}

// DropHost runs the sweep's removal step for host alone, as SweepDeadHosts
// runs it for each server it found dead: a test calls it with a selection
// that a delivery has made stale since.
func (f *Federation) DropHost(ctx context.Context, host string) (int, error) {
	return f.dropHost(ctx, host)
}

// NewTokenCaller returns the TokenCaller of the token whose row ID is id,
// public ID publicID and name name, of the account acct, with the grant g,
// as the call's authentication would make it.
func NewTokenCaller(acct account.Account, g apitoken.Grant, id int64, publicID account.PublicID,
	name apitoken.Name,
) TokenCaller {
	return newTokenCaller(acct, g, id, publicID, name)
}

// AppTokenName is appTokenName, for the tests.
var AppTokenName = appTokenName

// AppLookup exposes the lookup used by the consent flow for tests.
func AppLookup(d appTransport, log *slog.Logger) func(context.Context, indieauth.ClientID) ClientDetails {
	return newAppClients(d, time.Now, log, "1.0").details
}
