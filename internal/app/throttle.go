// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/divbast/pisati/internal/config"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/crypto"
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

// NamesKept is how many names the throttle keeps a counter for by
// default: 1,048,576. A failure of a new name when it keeps as many drops
// the name whose last failure is the oldest, whether or not an account
// has either.
const NamesKept = 1 << 20

// throttleKeySize is how many random bytes the throttle's key holds.
const throttleKeySize = 32

// ThrottleOptions are how Throttle judges sign-ins. Name is the policy of
// each name's own counter, which judges a browser that has not signed in
// to the name's account before, whether or not an account has the name;
// Device is the policy of a browser's own counter at an account it has
// signed in to; Names is how many names the throttle keeps a counter for
// at most, 1 or more. NewThrottle refuses what throttle.New refuses.
type ThrottleOptions struct {
	Name, Device throttle.Policy
	Names        int
}

// DefaultThrottleOptions returns the options Pisati throttles sign-ins
// with: throttle.SubjectPolicy for names, 5 failures free, then 2 s
// doubling up to 5 minutes, forgotten 24 hours after the last;
// throttle.DevicePolicy for browsers, as that with 10 free; and NamesKept
// names.
func DefaultThrottleOptions() ThrottleOptions {
	return ThrottleOptions{Name: throttle.SubjectPolicy(), Device: throttle.DevicePolicy(), Names: NamesKept}
}

// Who is a sign-in attempt as the throttle judges it: the name it was
// typed with, lowered and trimmed of the space around it, whose counter
// judges it when the browser has no device cookie for the name's account,
// whether or not an account has the name; and that account, if any,
// whose browsers' device cookies judge the attempts that come from them.
// Make one with UnknownName or AccountName. The zero Who is the empty
// name, which no account has.
type Who struct {
	name  string
	user  auth.UserID
	known bool
}

// UnknownName returns the Who of a name that no account has, as a form
// sent it: its counter is that of the name lowered and trimmed, so that
// each spelling a sign-in reads as one name shares one counter.
func UnknownName(typed string) Who {
	return Who{name: strings.ToLower(strings.TrimSpace(typed))}
}

// AccountName returns the Who of a's username, whose counter is the one
// UnknownName gives the name typed for it, and of a, whose browsers'
// device cookies judge the attempts that come from them.
func AccountName(a account.Account) Who {
	return Who{name: a.Username.String(), user: a.ID, known: true}
}

// check returns an error unless w is an unknown name, or the name of an
// account of a user ID above 0.
func (w Who) check(method string) error {
	if w.known && (w.user <= 0 || w.name == "") {
		return fmt.Errorf("app.Throttle.%s was given the account %d, of no ID above 0 or no username, %s", method,
			w.user, bug)
	}
	return nil
}

// Throttle slows the guessing of passwords and codes at sign-in without
// ever locking anyone out, as OWASP describes: each attempt after a run
// of failures waits, the wait answered at once and never slept, and grows
// with each further failure, up to a cap. It is the throttle package's
// judgement, on Pisati's database.
//
// Every name typed at sign-in has a counter of its own, in one table,
// whether or not an account has the name: kept by the name's HMAC-SHA-256
// under a key of its own, sealed with the keyring, never by the name; at
// most ThrottleOptions.Names of them, the names whose last failure is the
// oldest dropped first; forgotten a day after their last failure. So a
// name with an account is kept, judged, timed and forgotten as one with
// none, across a restart and a flood of names alike. A success never
// resets a name's counter. It keeps no name in throttle.Table, whose
// counts a flood of names or a restart would take, which would tell the
// names it keeps from those the database does.
//
// A browser's device cookie, __Host-pisati-device, holds a token of its
// own for each account the browser has signed in to, at most
// DeviceTokensKept, and the database a row for each at its account, the
// token's SHA-256 alone. A browser with a row at an account is judged
// there by that row's counter, under ThrottleOptions.Device, so that a
// stranger guessing at the name never slows it, until the row's failures
// reach the policy's Distrust, after which the name's counter judges it.
// Every successful sign-in gives the browser a new token for that
// account, its row's failures none, and leaves the browser's tokens for
// other accounts as they were; so a copy of the cookie made before is
// trusted no longer at that account.
//
// Its methods are safe for concurrent use. The zero Throttle has no
// database: its methods return an error.
type Throttle struct {
	store  *store.Store
	keys   *crypto.Keyring
	judge  *throttle.Throttle
	clock  func() time.Time
	rnd    io.Reader
	cookie cookieSpec
	// memory is how long a name's counter remembers a failure, after
	// which SweepFailures deletes it; names is the most names it keeps.
	memory time.Duration
	names  int
	// key is the throttle's key, once read from the database: nil until
	// then.
	key atomic.Pointer[[throttleKeySize]byte]
}

// NewThrottle returns a Throttle kept in s, its key sealed with k, reading
// the time from clock and drawing its key and device cookies' tokens from
// rnd, which must be safe for concurrent use, as crypto/rand's Reader is.
// Its device cookie is named, and Secure or not, as every cookie of
// Pisati's is for base's scheme. It returns an error for a store Open did
// not return, a nil keyring, the zero base, a nil clock or rnd, or options
// it refuses.
func NewThrottle(s *store.Store, k *crypto.Keyring, base config.BaseURL, clock func() time.Time, rnd io.Reader,
	o ThrottleOptions,
) (*Throttle, error) {
	var errs []error
	if s.DB() == nil {
		errs = append(errs, errors.New("app.NewThrottle was given a store that store.Open did not return, "+bug))
	}
	if k == nil {
		errs = append(errs, errors.New("app.NewThrottle was given no keyring, "+bug))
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
	judge, err := throttle.New(throttle.Options{Subject: o.Name, Device: o.Device})
	if err != nil {
		errs = append(errs, fmt.Errorf("app.NewThrottle was given options it cannot use, %s: %w", bug, err))
	}
	if o.Names < 1 {
		errs = append(errs, fmt.Errorf("app.NewThrottle was given options whose Names is %d, but it must keep 1 name or "+
			"more, %s", o.Names, bug))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &Throttle{
		store: s, keys: k, judge: judge, clock: clock, rnd: rnd, cookie: newCookieSpec(base, deviceStem),
		memory: o.Name.Memory, names: o.Names,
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
// device cookie is device, the zero DeviceCookie for none, may be judged now,
// as Throttle describes; when it may not, retryAfter is how long is left
// of its wait. It reads the database, and never writes it: before the
// first failure, when there is no key yet, no name has a counter. A Who
// of no account is a bug, and an error.
func (t *Throttle) Check(ctx context.Context, w Who, device DeviceCookie) (retryAfter time.Duration, admitted bool, err error) {
	if err := t.Made(); err != nil {
		return 0, false, err
	}
	return t.check(ctx, t.store.Queries(), w, device)
}

// check is Check, through q, which may run in a caller's transaction.
func (t *Throttle) check(ctx context.Context, q *storedb.Queries, w Who, device DeviceCookie) (time.Duration, bool, error) {
	if err := w.check("Check"); err != nil {
		return 0, false, err
	}
	key, _, err := t.readKey(ctx, q)
	if err != nil {
		return 0, false, err
	}
	now := t.clock()
	return t.judge.Check(ctx, t.counters(q, key, w, device, now), now)
}

// Record records o, what a sign-in attempt for w from the browser whose
// device cookie is device came to, as throttle.Throttle.Record does: it
// judges the attempt again against its counter as it stands, and records
// o only when that counter still admits it, so that attempts sent
// together are judged no more often than one at a time would be. When it
// no longer does, the caller answers the attempt as held back, whatever
// it came to. It runs in a write transaction of its own, for a name an
// account has and one no account has alike, and makes the throttle's key
// there when there is none yet.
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

// record is Record, inside the write transaction q runs in, so that a
// caller records the outcome together with what goes with it, and judges
// it again in the same step.
func (t *Throttle) record(ctx context.Context, q *storedb.Queries, w Who, device DeviceCookie, o throttle.Outcome) (time.Duration,
	bool, error,
) {
	if err := w.check("Record"); err != nil {
		return 0, false, err
	}
	key, err := t.keyIn(ctx, q)
	if err != nil {
		return 0, false, err
	}
	now := t.clock()
	return t.judge.Record(ctx, t.counters(q, key, w, device, now), o, now)
}

// standing is how the counters of a sign-in attempt stand, as the
// operator's log tells of them: failures is how many failures the name's
// counter holds that still count, and deviceKnown whether the browser's
// device cookie has a live row at the name's account, which then judges
// the browser there, unless it is distrusted.
type standing struct {
	failures    int
	deviceKnown bool
}

// standing returns how the counters of an attempt for w, from the browser
// whose device cookie is device, stand now, as q reads them. It reads, and
// never writes, as Check does: a name with no row, as before the first
// failure, holds none. A Who of no account is a bug, and an error.
func (t *Throttle) standing(ctx context.Context, q *storedb.Queries, w Who, device DeviceCookie) (standing, error) {
	if err := w.check("standing"); err != nil {
		return standing{}, err
	}
	key, _, err := t.readKey(ctx, q)
	if err != nil {
		return standing{}, err
	}
	now := t.clock()
	c := t.counters(q, key, w, device, now)
	f, err := c.Subject(ctx)
	if err != nil {
		return standing{}, err
	}
	_, _, known, err := c.device(ctx)
	if err != nil {
		return standing{}, err
	}
	// As the name's policy counts them: none once its memory has passed
	// since the last.
	n := max(f.Count, 0)
	if max(now.Sub(f.Last), 0) >= t.memory {
		n = 0
	}
	return standing{failures: n, deviceKnown: known}, nil
}

// Succeed gives the browser whose device cookie is device, the zero
// DeviceCookie for none, which has signed in to the account user, a new
// token for that account, in a write transaction of its own, as succeed
// does, and returns the cookie that holds it. It consults no counter, so a
// sign-in the throttle never judged, as a passkey's, calls it alone.
func (t *Throttle) Succeed(ctx context.Context, user auth.UserID, device DeviceCookie) (http.Cookie, error) {
	if err := t.Made(); err != nil {
		return http.Cookie{}, err
	}
	var c http.Cookie
	err := t.store.InTx(ctx, func(q *storedb.Queries) error {
		var err error
		c, _, err = t.succeed(ctx, q, user, device)
		return err
	})
	if err != nil {
		return http.Cookie{}, err
	}
	return c, nil
}

// succeed gives the browser whose device cookie is device, which has
// signed in to the account user, a new token for that account, as OWASP's
// device-cookie protocol issues a new cookie after each successful sign-in,
// inside the transaction q runs in, so that a caller gives it together
// with the sign-in, and returns the cookie, for DeviceLifetime. It draws
// the new token; when one of device's tokens has a live row at user, it
// gives that row the new token, with no failures, renewed for
// DeviceLifetime, and else it makes a row for it. Every other account's
// token and row stay as they are, so a copy of the browser's cookie keeps
// nothing of user's, and user's sign-in takes nothing of another's. The
// cookie keeps the browser's other tokens that still have a live row, in
// their order, then the new one; past DeviceTokensKept it drops those
// given longest ago, and their rows. When the account then has rows of
// more than DevicesPerAccount browsers, it drops those whose last sign-in
// is the oldest, never this one. It reports whether the browser had a
// live row at user, as a browser that has signed in to it before has. A
// user that is not above 0, or names no account, is a bug, and an error;
// so is a random source that fails.
func (t *Throttle) succeed(ctx context.Context, q *storedb.Queries, user auth.UserID, device DeviceCookie) (http.Cookie,
	bool, error,
) {
	if user <= 0 {
		return http.Cookie{}, false, fmt.Errorf("app.Throttle.Succeed was given the account %d, but a user ID is above 0, %s",
			user, bug)
	}
	now := t.clock()
	fresh, err := drawToken(t.rnd, "a new device cookie's token")
	if err != nil {
		return http.Cookie{}, false, err
	}
	digest := fresh.Digest()
	expires := now.Add(DeviceLifetime).UnixMilli()
	rotated := false
	kept := make([]auth.Token, 0, len(device.tokens)+1)
	for _, old := range device.tokens {
		d := old.Digest()
		if !rotated {
			n, err := q.RotateDeviceCookie(ctx, storedb.RotateDeviceCookieParams{
				NewHash: digest[:], ExpiresAt: expires, OldHash: d[:], UserID: int64(user), Now: now.UnixMilli(),
			})
			if err != nil {
				return http.Cookie{}, false, fmt.Errorf("the browser's device token cannot be replaced in the database: %w", err)
			}
			if rotated = n > 0; rotated {
				continue
			}
		}
		live, err := q.DeviceTokenLive(ctx, storedb.DeviceTokenLiveParams{TokenHash: d[:], Now: now.UnixMilli()})
		if err != nil {
			return http.Cookie{}, false, fmt.Errorf("whether a device token still has a row cannot be read from the database: %w", err)
		}
		if live {
			kept = append(kept, old)
		}
	}
	if !rotated {
		if err := q.InsertDeviceCookie(ctx, storedb.InsertDeviceCookieParams{
			TokenHash: digest[:], UserID: int64(user), Now: now.UnixMilli(), ExpiresAt: expires,
		}); err != nil {
			return http.Cookie{}, false, fmt.Errorf("the browser's device cookie cannot be saved in the database: %w", err)
		}
	}
	kept = append(kept, fresh)
	for len(kept) > DeviceTokensKept {
		d := kept[0].Digest()
		if err := q.DeleteDeviceToken(ctx, d[:]); err != nil {
			return http.Cookie{}, false, fmt.Errorf("a device token the cookie no longer holds cannot be deleted from the database: %w",
				err)
		}
		kept = kept[1:]
	}
	if _, err := q.PruneUserDeviceCookies(ctx, storedb.PruneUserDeviceCookiesParams{
		UserID: int64(user), Renewed: digest[:], Now: now.UnixMilli(), AlsoKept: DevicesPerAccount - 1,
	}); err != nil {
		return http.Cookie{}, false, fmt.Errorf("the account's device cookies past the %d it may have cannot be deleted: %w",
			DevicesPerAccount, err)
	}
	return t.cookie.cookie(DeviceCookie{tokens: kept}.value(), deviceMaxAge), rotated, nil
}

// readKey returns the throttle's key as q sees it: the committed one,
// which committedKey reads and keeps; else, inside a transaction that has
// made one, that one, which is not kept, as the transaction may yet roll
// back; else the zero key, under which no name has a counter, and false.
func (t *Throttle) readKey(ctx context.Context, q *storedb.Queries) (*[throttleKeySize]byte, bool, error) {
	k, ok, err := t.committedKey(ctx)
	if err != nil || ok {
		return k, ok, err
	}
	return t.keyThrough(ctx, q)
}

// committedKey returns the throttle's key as the database has committed
// it, read through the store's own queries, which see no transaction's
// uncommitted rows, and keeps it, so that it is read once; or false when
// none is committed yet.
func (t *Throttle) committedKey(ctx context.Context) (*[throttleKeySize]byte, bool, error) {
	if k := t.key.Load(); k != nil {
		return k, true, nil
	}
	k, ok, err := t.keyThrough(ctx, t.store.Queries())
	if err != nil || !ok {
		return k, ok, err
	}
	t.key.Store(k)
	return k, true, nil
}

// keyThrough returns the throttle's key as q reads it, opened with the
// keyring, and keeps nothing: the zero key and false when there is none.
func (t *Throttle) keyThrough(ctx context.Context, q *storedb.Queries) (*[throttleKeySize]byte, bool, error) {
	sealed, err := q.ThrottleKey(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return &[throttleKeySize]byte{}, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("the sign-in throttle's key cannot be read from the database: %w", err)
	}
	raw, err := t.keys.Open(sealed, ThrottleKeyField().Assoc(1))
	if err != nil {
		return nil, false, fmt.Errorf("the sign-in throttle's key in the database cannot be opened, %s: %w", restoreAdvice,
			err)
	}
	if len(raw) != throttleKeySize {
		return nil, false, fmt.Errorf("the sign-in throttle's key in the database holds %d bytes, not %d, %s", len(raw),
			throttleKeySize, restoreAdvice)
	}
	return (*[throttleKeySize]byte)(raw), true, nil
}

// keyIn returns the throttle's key as q sees it, as readKey does, or makes
// one and keeps it there, sealed, when there is none yet, inside the write
// transaction q runs in. A key it makes is not kept in memory: until the
// transaction commits, only reads through it see the key, and the first
// read through the store's own queries after the commit, as the next
// Check or Record makes first, finds it and keeps it. A transaction that
// rolls back takes the key with it, and the next record makes another.
func (t *Throttle) keyIn(ctx context.Context, q *storedb.Queries) (*[throttleKeySize]byte, error) {
	k, ok, err := t.readKey(ctx, q)
	if err != nil || ok {
		return k, err
	}
	var b [throttleKeySize]byte
	if _, err := io.ReadFull(t.rnd, b[:]); err != nil {
		return nil, fmt.Errorf("the %d random bytes of the sign-in throttle's key cannot be read: %w", len(b), err)
	}
	if b == ([throttleKeySize]byte{}) {
		return nil, fmt.Errorf("every one of the %d random bytes read for the sign-in throttle's key is zero, which a "+
			"working random source does not give", len(b))
	}
	sealed, err := t.keys.Seal(b[:], ThrottleKeyField().Assoc(1))
	if err != nil {
		return nil, fmt.Errorf("the sign-in throttle's key cannot be sealed: %w", err)
	}
	if err := q.InsertThrottleKey(ctx, sealed); err != nil {
		return nil, fmt.Errorf("the sign-in throttle's key cannot be saved in the database: %w", err)
	}
	return &b, nil
}

// counters returns the counters that judge an attempt for w from the
// browser whose device cookie is device, at now, through q: w's name's,
// kept by its HMAC under key, and the browser's at w's account.
func (t *Throttle) counters(q *storedb.Queries, key *[throttleKeySize]byte, w Who, device DeviceCookie, now time.Time) nameCounters {
	mac := hmac.New(sha256.New, key[:])
	mac.Write([]byte(w.name))
	return nameCounters{q: q, name: mac.Sum(nil), user: w.user, devices: device.digests(), now: now, most: t.names}
}

// SweepFailures deletes the names' failed sign-ins whose last was longer
// ago than the name's policy remembers, and which so count for nothing,
// and returns how many names' it deleted, at most 500 in each write
// transaction. On an error it returns the error and how many it had
// deleted before it.
func (t *Throttle) SweepFailures(ctx context.Context) (int, error) {
	if err := t.Made(); err != nil {
		return 0, err
	}
	forgottenBy := t.clock().Add(-t.memory).UnixMilli()
	n, err := sweepInBatches(ctx, t.store, func(ctx context.Context, q *storedb.Queries, _ *opLog) (int64, error) {
		return q.SweepNameFailures(ctx, storedb.SweepNameFailuresParams{ForgottenBy: forgottenBy, Batch: rowBatch})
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
	n, err := sweepInBatches(ctx, t.store, func(ctx context.Context, q *storedb.Queries, _ *opLog) (int64, error) {
		return q.SweepDeviceCookies(ctx, storedb.SweepDeviceCookiesParams{Now: now, Batch: rowBatch})
	})
	if err != nil {
		return n, fmt.Errorf("the expired device cookies cannot be deleted from the database: %w", err)
	}
	return n, nil
}

// revokeDevices forgets every browser the account user signed in from,
// but the one whose device cookie is keep: the zero DeviceCookie keeps
// none. It deletes their rows through q, inside the caller's transaction,
// so that the browsers are forgotten together with the change that calls
// for it, as turning the account off or signing it out everywhere does.
// Each browser forgotten is judged by the name's own counter again.
func revokeDevices(ctx context.Context, q *storedb.Queries, user auth.UserID, keep DeviceCookie) error {
	var kept []byte
	for _, d := range keep.digests() {
		held, err := q.DeviceTokenAtAccount(ctx, storedb.DeviceTokenAtAccountParams{TokenHash: d[:], UserID: int64(user)})
		if err != nil {
			return fmt.Errorf("the browser's device token cannot be read from the database: %w", err)
		}
		if held {
			kept = d[:]
			break
		}
	}
	if _, err := q.DeleteUserDeviceCookies(ctx, storedb.DeleteUserDeviceCookiesParams{UserID: int64(user), Keep: kept}); err != nil {
		return fmt.Errorf("the account's device cookies cannot be deleted from the database: %w", err)
	}
	return nil
}

// nameCounters are the counters of an attempt for the name whose HMAC is
// name, at the account user, the zero UserID for a name no account has,
// from the browser whose device cookie's tokens have the SHA-256s devices,
// none for no cookie, at now, through q. A name keeps at most most
// counters. Their updates read and write in more than one statement, so
// they are one step only inside a write transaction, which q runs in when
// they are called.
type nameCounters struct {
	q       *storedb.Queries
	name    []byte
	user    auth.UserID
	devices []auth.Digest
	now     time.Time
	most    int
}

// Subject returns the name's failures.
func (c nameCounters) Subject(ctx context.Context) (throttle.Failures, error) {
	row, err := c.q.NameFailures(ctx, c.name)
	if errors.Is(err, sql.ErrNoRows) {
		return throttle.Failures{}, nil
	}
	if err != nil {
		return throttle.Failures{}, fmt.Errorf("the name's failed sign-ins cannot be read from the database: %w", err)
	}
	return throttle.Failures{Count: int(row.Failures), Last: time.UnixMilli(row.LastFailedAt).UTC()}, nil
}

// Device returns the browser's failures at the account, or false when
// the browser has no live row there, as when it has no device cookie. It
// reads the row of each of the cookie's tokens at the account in turn,
// until one has one; a name no account has is read for all the same, at
// no account, so that it costs what an account's name does.
func (c nameCounters) Device(ctx context.Context) (throttle.Failures, bool, error) {
	_, f, ok, err := c.device(ctx)
	return f, ok, err
}

// device returns which of the cookie's tokens has a live row at the
// account, and that row's failures, or false when none has.
func (c nameCounters) device(ctx context.Context) (auth.Digest, throttle.Failures, bool, error) {
	for _, d := range c.devices {
		row, err := c.q.DeviceFailures(ctx, storedb.DeviceFailuresParams{TokenHash: d[:], UserID: int64(c.user), Now: c.now.UnixMilli()})
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return auth.Digest{}, throttle.Failures{}, false,
				fmt.Errorf("the browser's failed sign-ins cannot be read from the database: %w", err)
		}
		f := throttle.Failures{Count: int(row.Failures)}
		if row.LastFailedAt.Valid {
			f.Last = time.UnixMilli(row.LastFailedAt.Int64).UTC()
		}
		return d, f, true, nil
	}
	return auth.Digest{}, throttle.Failures{}, false, nil
}

// UpdateSubject stores next's result as the name's failures: none deletes
// its row, and a result that changes nothing writes nothing. A name new
// to the table, when the table then holds more than most, drops the names
// whose last failure is the oldest, as many as are past most.
func (c nameCounters) UpdateSubject(ctx context.Context, next func(throttle.Failures) throttle.Failures) error {
	cur, err := c.Subject(ctx)
	if err != nil {
		return err
	}
	f := next(cur)
	switch {
	case f.Count == cur.Count && f.Last.Equal(cur.Last):
		return nil
	case f.Count <= 0:
		if err := c.q.DeleteNameFailures(ctx, c.name); err != nil {
			return fmt.Errorf("the name's failed sign-ins cannot be deleted from the database: %w", err)
		}
		return nil
	}
	if err := c.q.SetNameFailures(ctx, storedb.SetNameFailuresParams{
		NameHash: c.name, Failures: int64(f.Count), LastFailedAt: f.Last.UnixMilli(),
	}); err != nil {
		return fmt.Errorf("the name's failed sign-ins cannot be saved in the database: %w", err)
	}
	held, err := c.q.NamesCounted(ctx)
	if err != nil {
		return fmt.Errorf("how many names the throttle keeps cannot be read from the database: %w", err)
	}
	if past := held - int64(c.most); past > 0 {
		if _, err := c.q.DropOldestNames(ctx, storedb.DropOldestNamesParams{Kept: c.name, Drop: past}); err != nil {
			return fmt.Errorf("the names past the %d the throttle keeps cannot be deleted from the database: %w", c.most, err)
		}
	}
	return nil
}

// UpdateDevice stores next's result as the browser's failures at the
// account, or returns false when it has no live row there.
func (c nameCounters) UpdateDevice(ctx context.Context, next func(throttle.Failures) throttle.Failures) (bool, error) {
	d, cur, ok, err := c.device(ctx)
	if err != nil || !ok {
		return false, err
	}
	f := next(cur)
	if f.Count == cur.Count && f.Last.Equal(cur.Last) {
		return true, nil
	}
	last := sql.NullInt64{}
	if f.Count > 0 {
		last = sql.NullInt64{Int64: f.Last.UnixMilli(), Valid: true}
	}
	if _, err := c.q.SetDeviceFailures(ctx, storedb.SetDeviceFailuresParams{
		Failures: int64(max(f.Count, 0)), LastFailedAt: last, TokenHash: d[:], UserID: int64(c.user),
	}); err != nil {
		return false, fmt.Errorf("the browser's failed sign-ins cannot be saved in the database: %w", err)
	}
	return true, nil
}
