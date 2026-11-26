// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/divbast/pisati/internal/config"
	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/store"
	"github.com/divbast/pisati/internal/store/storedb"
	"github.com/divbast/pisati/internal/throttle"
)

// DeviceLifetime is how long a device cookie lives: 365 days after the
// browser's last sign-in with it, as each sign-in renews it.
const DeviceLifetime = 365 * 24 * time.Hour

// deviceMaxAge is the device cookie's Max-Age, in seconds: its whole
// lifetime, which each sign-in renews.
const deviceMaxAge = int(DeviceLifetime / time.Second)

// DevicesPerAccount is how many browsers an account keeps a device
// cookie's row for: 50, as many as it may have sessions. A sign-in from
// one more drops the row of the browser whose last sign-in is the oldest.
const DevicesPerAccount = 50

// ThrottleOptions are how Throttle judges sign-ins. Account is the policy
// of an account's own counter, which judges a browser that has not signed
// in to the account before, and of each unknown name's; Device is the
// policy of a browser's own counter at an account it has signed in to;
// UnknownNames is how many names that no account has the throttle keeps a
// counter for, in memory. NewThrottle refuses what throttle.New or
// throttle.NewTable refuses.
type ThrottleOptions struct {
	Account, Device throttle.Policy
	UnknownNames    int
}

// DefaultThrottleOptions returns the options Pisati throttles sign-ins
// with: throttle.SubjectPolicy for accounts and unknown names, 5 failures
// free, then 2 s doubling up to 5 minutes, forgotten 24 hours after the
// last; throttle.DevicePolicy for browsers, as that with 10 free; and
// 65,536 unknown names.
func DefaultThrottleOptions() ThrottleOptions {
	return ThrottleOptions{
		Account: throttle.SubjectPolicy(), Device: throttle.DevicePolicy(), UnknownNames: throttle.DefaultTableSize,
	}
}

// Who is the counter that judges a sign-in attempt when the browser has
// no device cookie for it: a known account's, which the database keeps,
// or an unknown name's, which the throttle keeps in memory, so that a
// name no account has waits as an account does. Make one with
// KnownAccount or UnknownName. The zero Who is the unknown name "", the
// empty name, which no account has.
type Who struct {
	known bool
	user  auth.UserID
	name  string
}

// KnownAccount returns the Who of the account id.
func KnownAccount(id auth.UserID) Who {
	return Who{known: true, user: id}
}

// UnknownName returns the Who of name, a name that no account has, as a
// form sent it: its counter is that of name lowered and trimmed of the
// space around it, so that each spelling a sign-in reads as one name
// shares one counter. The name serves as its counter's key alone.
func UnknownName(name string) Who {
	return Who{name: strings.ToLower(strings.TrimSpace(name))}
}

// check returns an error unless w is an unknown name, or the account of a
// user ID above 0.
func (w Who) check(method string) error {
	if w.known && w.user <= 0 {
		return fmt.Errorf("app.Throttle.%s was given the account %d, but a user ID is above 0, %s", method, w.user, bug)
	}
	return nil
}

// Throttle slows the guessing of passwords and codes at sign-in without
// ever locking anyone out, as OWASP describes: each attempt after a run
// of failures waits, the wait answered at once and never slept, and grows
// with each further failure, up to a cap. It is the throttle package's
// judgement, on Pisati's storage.
//
// A browser that has signed in to an account before holds a device
// cookie, __Host-pisati-device, and the database a row for it at that
// account, its token's SHA-256 alone: such a browser is judged by its own
// counter at the account, under ThrottleOptions.Device, so that a stranger
// guessing at the account never slows it. Any other attempt at an account
// is judged by the account's own counter. A name that no account has is
// judged by a counter of its own, in memory, under the same policy, so
// that the waits show nothing of which names have accounts. A success
// resets only the counter that judged it, and sets or renews the
// browser's device cookie.
//
// Its methods are safe for concurrent use. The zero Throttle has no
// database: its methods return an error.
type Throttle struct {
	store  *store.Store
	judge  *throttle.Throttle
	names  *throttle.Table
	clock  func() time.Time
	rnd    io.Reader
	cookie cookieSpec
	// memory is how long the account's counter remembers a failure, after
	// which SweepFailures deletes it.
	memory time.Duration
}

// NewThrottle returns a Throttle kept in s, reading the time from clock
// and drawing device cookies' tokens from rnd, which must be safe for
// concurrent use, as crypto/rand's Reader is. Its device cookie is named,
// and Secure or not, as every cookie of Pisati's is for base's scheme. It
// returns an error for a store Open did not return, the zero base, a nil
// clock or rnd, or options it refuses.
func NewThrottle(s *store.Store, base config.BaseURL, clock func() time.Time, rnd io.Reader, o ThrottleOptions) (*Throttle, error) {
	var errs []error
	if s.DB() == nil {
		errs = append(errs, errors.New("app.NewThrottle was given a store that store.Open did not return, "+bug))
	}
	if base == (config.BaseURL{}) {
		errs = append(errs, errors.New("app.NewThrottle was given no base URL (the zero BaseURL), "+bug))
	}
	if clock == nil {
		errs = append(errs, errors.New("app.NewThrottle was given no clock, "+bug))
	}
	if rnd == nil {
		errs = append(errs, errors.New("app.NewThrottle was given no random source, "+bug))
	}
	judge, err := throttle.New(throttle.Options{Subject: o.Account, Device: o.Device})
	if err != nil {
		errs = append(errs, fmt.Errorf("app.NewThrottle was given options it cannot use, %s: %w", bug, err))
	}
	names, err := throttle.NewTable(o.UnknownNames)
	if err != nil {
		errs = append(errs, fmt.Errorf("app.NewThrottle was given options it cannot use, %s: %w", bug, err))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &Throttle{
		store: s, judge: judge, names: names, clock: clock, rnd: rnd, cookie: newCookieSpec(base, deviceStem),
		memory: o.Account.Memory,
	}, nil
}

// Made returns nil for a Throttle that NewThrottle made, and an error for
// any other, the zero Throttle and a nil one among them, whose methods can
// do nothing: as a caller wiring it up checks.
func (t *Throttle) Made() error {
	if t == nil || t.store == nil {
		return errors.New("app.Throttle was used without app.NewThrottle, " + bug)
	}
	return nil
}

// CookieName returns the name of the device cookie: __Host-pisati-device
// over https, and pisati-device over plain http on localhost. It is "" for
// the zero Throttle.
func (t *Throttle) CookieName() string {
	if t == nil {
		return ""
	}
	return t.cookie.name
}

// Check reports whether a sign-in attempt for w, from the browser whose
// device cookie holds device, the zero Token for none, may be judged now,
// as Throttle describes; when it may not, retryAfter is how long is left
// of its wait. It reads the database, and never writes it. A Who of no
// account is a bug, and an error.
func (t *Throttle) Check(ctx context.Context, w Who, device auth.Token) (retryAfter time.Duration, admitted bool, err error) {
	if err := t.Made(); err != nil {
		return 0, false, err
	}
	return t.check(ctx, t.store.Queries(), w, device)
}

// check is Check, through q, which may run in a caller's transaction.
func (t *Throttle) check(ctx context.Context, q *storedb.Queries, w Who, device auth.Token) (time.Duration, bool, error) {
	if err := w.check("Check"); err != nil {
		return 0, false, err
	}
	now := t.clock()
	if !w.known {
		return t.judge.Check(ctx, t.names.Counters(w.name), now)
	}
	return t.judge.Check(ctx, t.atAccount(q, w.user, device, now), now)
}

// Fail counts a failed sign-in attempt for w, from the browser whose
// device cookie holds device, the zero Token for none, on the counter
// that judges it, as Check chooses it: an account's in a write
// transaction of its own, and an unknown name's in memory.
func (t *Throttle) Fail(ctx context.Context, w Who, device auth.Token) error {
	if err := t.Made(); err != nil {
		return err
	}
	if !w.known {
		return t.fail(ctx, t.store.Queries(), w, device)
	}
	return t.store.InTx(ctx, func(q *storedb.Queries) error {
		return t.fail(ctx, q, w, device)
	})
}

// fail is Fail, through q, inside a write transaction that q runs in, so
// that a caller counts the failure together with what goes with it.
func (t *Throttle) fail(ctx context.Context, q *storedb.Queries, w Who, device auth.Token) error {
	if err := w.check("Fail"); err != nil {
		return err
	}
	now := t.clock()
	if !w.known {
		return t.judge.Fail(ctx, t.names.Counters(w.name), now)
	}
	return t.judge.Fail(ctx, t.atAccount(q, w.user, device, now), now)
}

// Succeed records that the account user signed in from the browser whose
// device cookie holds device, the zero Token for none, in a write
// transaction of its own, as succeed does, and returns the device cookie
// to set. It consults no counter: every sign-in that succeeds sets or
// renews the cookie, whatever way it signed in.
func (t *Throttle) Succeed(ctx context.Context, user auth.UserID, device auth.Token) (http.Cookie, error) {
	if err := t.Made(); err != nil {
		return http.Cookie{}, err
	}
	var c http.Cookie
	err := t.store.InTx(ctx, func(q *storedb.Queries) error {
		var err error
		c, err = t.succeed(ctx, q, user, device)
		return err
	})
	if err != nil {
		return http.Cookie{}, err
	}
	return c, nil
}

// succeed records a sign-in of the account user from the browser whose
// device cookie holds device, inside the transaction q runs in, so that a
// caller records it together with the sign-in. It resets the counter that
// judged the sign-in, and that one alone: the browser's own, when it has
// a live row at the account, else the account's. It keeps the browser's
// row at the account, a new one or the one it had renewed, for
// DeviceLifetime from now, under the browser's token, or a new token when
// device is the zero Token; and drops the account's rows past the
// DevicesPerAccount whose last sign-in is the newest, never this one. It
// returns the cookie that holds the token, for DeviceLifetime. A user that
// is not above 0, or names no account, is a bug, and an error; so is a
// random source that fails.
func (t *Throttle) succeed(ctx context.Context, q *storedb.Queries, user auth.UserID, device auth.Token) (http.Cookie, error) {
	if err := KnownAccount(user).check("Succeed"); err != nil {
		return http.Cookie{}, err
	}
	now := t.clock()
	if err := t.judge.Succeed(ctx, t.atAccount(q, user, device, now)); err != nil {
		return http.Cookie{}, err
	}
	tok := device
	if !tokenGiven(tok) {
		var err error
		if tok, err = drawToken(t.rnd, "a new device cookie's token"); err != nil {
			return http.Cookie{}, err
		}
	}
	digest := tok.Digest()
	if err := q.KeepDeviceCookie(ctx, storedb.KeepDeviceCookieParams{
		TokenHash: digest[:], UserID: int64(user), Now: now.UnixMilli(), ExpiresAt: now.Add(DeviceLifetime).UnixMilli(),
	}); err != nil {
		return http.Cookie{}, fmt.Errorf("the browser's device cookie cannot be saved in the database: %w", err)
	}
	if _, err := q.PruneUserDeviceCookies(ctx, storedb.PruneUserDeviceCookiesParams{
		UserID: int64(user), Renewed: digest[:], Now: now.UnixMilli(), AlsoKept: DevicesPerAccount - 1,
	}); err != nil {
		return http.Cookie{}, fmt.Errorf("the account's device cookies past the %d it may have cannot be deleted: %w",
			DevicesPerAccount, err)
	}
	return t.cookie.cookie(tok.Reveal(), deviceMaxAge), nil
}

// tokenGiven reports whether t is a token, and not the zero Token.
func tokenGiven(t auth.Token) bool {
	return t.Digest() != (auth.Digest{})
}

// atAccount returns the counters that judge an attempt at the account
// user from the browser whose device cookie holds device, at now, through
// q: the account's, and the browser's at the account. An unknown name's
// are the names table's instead.
func (*Throttle) atAccount(q *storedb.Queries, user auth.UserID, device auth.Token, now time.Time) accountCounters {
	return accountCounters{q: q, user: user, device: device.Digest(), now: now}
}

// SweepFailures deletes the accounts' failed sign-ins whose last was
// longer ago than the account's policy remembers, and which so count for
// nothing, and returns how many accounts' it deleted, at most 500 in each
// write transaction. On an error it returns the error and how many it
// had deleted before it.
func (t *Throttle) SweepFailures(ctx context.Context) (int, error) {
	if err := t.Made(); err != nil {
		return 0, err
	}
	forgottenBy := t.clock().Add(-t.memory).UnixMilli()
	n, err := sweepInBatches(ctx, t.store, func(ctx context.Context, q *storedb.Queries) (int64, error) {
		return q.SweepAccountFailures(ctx, storedb.SweepAccountFailuresParams{ForgottenBy: forgottenBy, Batch: rowBatch})
	})
	if err != nil {
		return n, fmt.Errorf("the forgotten sign-in failures cannot be deleted from the database: %w", err)
	}
	return n, nil
}

// SweepDevices deletes the device cookies' rows past their lifetime, and
// returns how many it deleted, at most 500 in each write transaction. On
// an error it returns the error and how many it had deleted before it.
func (t *Throttle) SweepDevices(ctx context.Context) (int, error) {
	if err := t.Made(); err != nil {
		return 0, err
	}
	now := t.clock().UnixMilli()
	n, err := sweepInBatches(ctx, t.store, func(ctx context.Context, q *storedb.Queries) (int64, error) {
		return q.SweepDeviceCookies(ctx, storedb.SweepDeviceCookiesParams{Now: now, Batch: rowBatch})
	})
	if err != nil {
		return n, fmt.Errorf("the expired device cookies cannot be deleted from the database: %w", err)
	}
	return n, nil
}

// revokeDevices forgets every browser the account user signed in from,
// but the one whose device cookie holds keep: the zero Token keeps none.
// It deletes their rows through q, inside the caller's transaction, so
// that the browsers are forgotten together with the change that calls
// for it, as turning the account off or signing it out everywhere does.
// Each browser forgotten is judged by the account's own counter again.
func revokeDevices(ctx context.Context, q *storedb.Queries, user auth.UserID, keep auth.Token) error {
	var kept []byte
	if tokenGiven(keep) {
		d := keep.Digest()
		kept = d[:]
	}
	if _, err := q.DeleteUserDeviceCookies(ctx, storedb.DeleteUserDeviceCookiesParams{UserID: int64(user), Keep: kept}); err != nil {
		return fmt.Errorf("the account's device cookies cannot be deleted from the database: %w", err)
	}
	return nil
}

// accountCounters are the counters of an attempt at the account user from
// the browser whose device cookie's token has the SHA-256 device, the
// zero Digest for none, at now, through q. Their updates read and write
// in two statements, so they are one step only inside a write
// transaction, which q runs in when they are called.
type accountCounters struct {
	q      *storedb.Queries
	user   auth.UserID
	device auth.Digest
	now    time.Time
}

// Subject returns the account's failures.
func (c accountCounters) Subject(ctx context.Context) (throttle.Failures, error) {
	row, err := c.q.AccountFailures(ctx, int64(c.user))
	if errors.Is(err, sql.ErrNoRows) {
		return throttle.Failures{}, nil
	}
	if err != nil {
		return throttle.Failures{}, fmt.Errorf("the account's failed sign-ins cannot be read from the database: %w", err)
	}
	return throttle.Failures{Count: int(row.Failures), Last: time.UnixMilli(row.LastFailedAt).UTC()}, nil
}

// Device returns the browser's failures at the account, or false when
// the browser has no live row there, as when it has no device cookie.
func (c accountCounters) Device(ctx context.Context) (throttle.Failures, bool, error) {
	if c.device == (auth.Digest{}) {
		return throttle.Failures{}, false, nil
	}
	row, err := c.q.DeviceFailures(ctx, storedb.DeviceFailuresParams{
		TokenHash: c.device[:], UserID: int64(c.user), Now: c.now.UnixMilli(),
	})
	if errors.Is(err, sql.ErrNoRows) {
		return throttle.Failures{}, false, nil
	}
	if err != nil {
		return throttle.Failures{}, false, fmt.Errorf("the browser's failed sign-ins cannot be read from the database: %w", err)
	}
	f := throttle.Failures{Count: int(row.Failures)}
	if row.LastFailedAt.Valid {
		f.Last = time.UnixMilli(row.LastFailedAt.Int64).UTC()
	}
	return f, true, nil
}

// UpdateSubject stores next's result as the account's failures: none
// deletes its row.
func (c accountCounters) UpdateSubject(ctx context.Context, next func(throttle.Failures) throttle.Failures) error {
	cur, err := c.Subject(ctx)
	if err != nil {
		return err
	}
	f := next(cur)
	if f.Count <= 0 {
		err = c.q.DeleteAccountFailures(ctx, int64(c.user))
	} else {
		err = c.q.SetAccountFailures(ctx, storedb.SetAccountFailuresParams{
			UserID: int64(c.user), Failures: int64(f.Count), LastFailedAt: f.Last.UnixMilli(),
		})
	}
	if err != nil {
		return fmt.Errorf("the account's failed sign-ins cannot be saved in the database: %w", err)
	}
	return nil
}

// UpdateDevice stores next's result as the browser's failures at the
// account, or returns false when it has no live row there.
func (c accountCounters) UpdateDevice(ctx context.Context, next func(throttle.Failures) throttle.Failures) (bool, error) {
	cur, ok, err := c.Device(ctx)
	if err != nil || !ok {
		return false, err
	}
	f := next(cur)
	last := sql.NullInt64{}
	if f.Count > 0 {
		last = sql.NullInt64{Int64: f.Last.UnixMilli(), Valid: true}
	}
	if _, err := c.q.SetDeviceFailures(ctx, storedb.SetDeviceFailuresParams{
		Failures: int64(max(f.Count, 0)), LastFailedAt: last, TokenHash: c.device[:], UserID: int64(c.user),
	}); err != nil {
		return false, fmt.Errorf("the browser's failed sign-ins cannot be saved in the database: %w", err)
	}
	return true, nil
}
