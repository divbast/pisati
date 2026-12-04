// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/divbast/pisati/internal/core/access"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/core/blog"
	"github.com/divbast/pisati/internal/store"
	"github.com/divbast/pisati/internal/store/storedb"
	"github.com/divbast/pisati/internal/throttle"
)

// UnlockLifetime is how long an unlock of a password blog lasts: 30 days
// from the right password, after which the reader types it again.
const UnlockLifetime = 30 * 24 * time.Hour

// UnlockTableSize is how many blogs the guess table keeps failures for:
// 4,096, the blog whose last failure is the oldest dropped first.
const UnlockTableSize = 4096

// UnlockPolicy returns how a password blog's guesses are slowed: 20
// failures free, then a wait of a second that doubles with each further
// failure up to a minute, forgotten an hour after the last failure. The
// wait never passes a minute, so no one is locked out of a blog for good.
func UnlockPolicy() throttle.Policy {
	return throttle.Policy{Free: 20, First: time.Second, Cap: time.Minute, Memory: time.Hour}
}

// ErrSignInNeeded is a request a visitor with no session makes on a
// members-only site: they sign in first, whatever they asked for, so the
// answer says nothing about what exists.
var ErrSignInNeeded = errors.New("the site is for its members only, and the visitor has not signed in")

// standInText is verified, against the decoy alone, in place of a
// typed password that auth.ParsePassword refuses: it is no secret, as it
// is never checked against a blog's hash.
const standInText = "a stand-in for a password that cannot be one"

// passwordVerifier verifies a password against its hash, as Hasher does:
// the zero Hash against a decoy, in the same time.
type passwordVerifier interface {
	Verify(ctx context.Context, p auth.Password, h auth.Hash) (auth.Verdict, error)
}

// UnlockDeps is what NewUnlocks builds Unlocks from, each required: the
// store the unlocks are kept in; the hasher that verifies a blog's
// password; the clock; the random source tokens are drawn from, safe for
// concurrent use, as crypto/rand's Reader is; the table that keeps each
// blog's failed guesses, in memory, so that a restart forgets them; and
// the policy it judges them by, UnlockPolicy's in Pisati.
type UnlockDeps struct {
	Store  *store.Store
	Hasher passwordVerifier
	Clock  func() time.Time
	Rand   io.Reader
	Table  *throttle.Table
	Policy throttle.Policy
}

// Unlocks lets a reader into a password blog with its password, for one
// browser, as OWASP's Authentication and Session Management cheat sheets
// describe a password and a session:
//   - the right password gives a token of 256 random bits, which the
//     browser keeps; the database keeps only its SHA-256, with its expiry,
//     UnlockLifetime on;
//   - a wrong password, whatever was wrong with it, is one answer, after
//     the same work, as is a blog that is missing, not a password blog,
//     or whose writer is off, but for the answer itself;
//   - each blog's failed guesses are slowed, never stopped for good, by
//     the policy, in a table in memory; a right password clears none, and
//     only time forgets them. Readers who unlocked the blog are not slowed;
//   - a new password, and each change of the blog's visibility, ends every
//     unlock of the blog, and deleting the blog deletes them.
//
// Its methods are safe for concurrent use. The zero Unlocks has no
// database: its methods return an error.
type Unlocks struct {
	store  *store.Store
	hasher passwordVerifier
	clock  func() time.Time
	rnd    io.Reader
	table  *throttle.Table
	judge  *throttle.Throttle
	// standIn is the password verified, against the decoy, in place of
	// one auth.ParsePassword refuses.
	standIn auth.Password
}

// NewUnlocks returns the Unlocks d describes, or an error for a store
// that store.Open did not return, a missing dependency, or a policy
// throttle.New refuses.
func NewUnlocks(d UnlockDeps) (*Unlocks, error) {
	var errs []error
	if d.Store.DB() == nil {
		errs = append(errs, errors.New("app.NewUnlocks was given a store that store.Open did not return, "+bug))
	}
	missing := func(what string) {
		errs = append(errs, fmt.Errorf("app.NewUnlocks was given no %s, %s", what, bug))
	}
	if d.Hasher == nil {
		missing("hasher")
	}
	if d.Clock == nil {
		missing("clock")
	}
	if d.Rand == nil {
		missing("random source")
	}
	if d.Table == nil {
		missing("guess table")
	}
	// The table keeps no devices, so the device policy never judges; it
	// is the same policy, which throttle.New takes.
	judge, err := throttle.New(throttle.Options{Subject: d.Policy, Device: d.Policy})
	if err != nil {
		errs = append(errs, fmt.Errorf("app.NewUnlocks was given a policy it cannot use, %s: %w", bug, err))
	}
	standIn, err := auth.ParsePassword(standInText)
	if err != nil {
		errs = append(errs, fmt.Errorf("the stand-in for a password that cannot be one is refused, %s: %w", bug, err))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &Unlocks{
		store: d.Store, hasher: d.Hasher, clock: d.Clock, rnd: d.Rand, table: d.Table, judge: judge, standIn: standIn,
	}, nil
}

// Made returns nil for Unlocks that NewUnlocks made, and an error for any
// other, the zero Unlocks and a nil one among them.
func (u *Unlocks) Made() error {
	if u == nil || u.store == nil {
		return errors.New("app.Unlocks was used without app.NewUnlocks, " + bug)
	}
	return nil
}

// UnlockResult is what a try of a blog's password comes to, when it
// comes to no error: one of the variants below, each a pointer type.
//
//sumtype:decl
type UnlockResult interface {
	unlockResult()
}

// Unlocked is the right password: Token is what the browser keeps, until
// Expires, and shows to read the blog.
type Unlocked struct {
	Token   auth.Token
	Expires time.Time
}

// WrongPassword is a password that is not the blog's, whatever was wrong
// with it: one answer for every reason.
type WrongPassword struct{}

// UnlockWait is a try the blog's failed guesses hold back: no password
// is checked until RetryAfter has passed.
type UnlockWait struct {
	RetryAfter time.Duration
}

func (*Unlocked) unlockResult()      {}
func (*WrongPassword) unlockResult() {}
func (*UnlockWait) unlockResult()    {}

// lockedBlog is a password blog of an active writer, as an unlock needs
// it: its ID and the hash of its password.
type lockedBlog struct {
	id   blog.ID
	hash auth.Hash
}

// Try tries typed as the password of the blog named b, for who, in this
// order:
//  1. on a members-only site a Stranger gets ErrSignInNeeded, before the
//     blog is read, whatever b is;
//  2. a blog that is missing, not a password blog, or whose writer's
//     account is off is *NotFound, after the same verification as a
//     wrong password;
//  3. while the blog's failed guesses wait, it is *UnlockWait, and typed
//     is not checked;
//  4. a password that is not the blog's, or that auth.ParsePassword
//     refuses, verified against a decoy then, records a failure and is
//     *WrongPassword;
//  5. the right one stores a new unlock, and is *Unlocked.
//
// A password or visibility that changed while typed was checked answers
// as the blog now is. Try never logs, and its errors hold neither typed
// nor a token.
func (u *Unlocks) Try(ctx context.Context, who access.Asker, b blog.Name, typed string) (UnlockResult, error) {
	if err := u.Made(); err != nil {
		return nil, err
	}
	if who == nil {
		return nil, errors.New("app.Unlocks.Try was given no asker, " + bug)
	}
	q := u.store.Queries()
	set, err := siteSettingsIn(ctx, q)
	if err != nil {
		return nil, err
	}
	switch access.ReadSite(set, who).(type) {
	case access.SignIn:
		return nil, ErrSignInNeeded
	case access.Allowed:
	case access.Missing, access.Password:
		return nil, errors.New("access.ReadSite answered neither SignIn nor Allowed, " + bug)
	}
	row, err := q.UnlockBlogNamed(ctx, b.String())
	found, locked, err := lockedBlogOf(row.ID, row.Visibility, row.PasswordHash, row.WriterState, err)
	if err != nil {
		return nil, err
	}
	// A password ParsePassword refuses is verified as the stand-in, against
	// the decoy, and so is any password of a blog not found: each takes as
	// long as a wrong password, and can match nothing. The zero Password
	// would not do: auth.Verify refuses it at once, with no hashing.
	p, refused := auth.ParsePassword(typed)
	if refused != nil {
		p = u.standIn
	}
	if !found {
		if _, err := u.hasher.Verify(ctx, p, auth.Hash{}); err != nil {
			return nil, err
		}
		return nil, &NotFound{}
	}
	guesses := u.table.Counters(guessKey(locked.id))
	wait, admitted, err := u.judge.Check(ctx, guesses, u.clock())
	if err != nil {
		return nil, err
	}
	if !admitted {
		return &UnlockWait{RetryAfter: wait}, nil
	}
	against := locked.hash
	if refused != nil {
		against = auth.Hash{}
	}
	verdict, err := u.hasher.Verify(ctx, p, against)
	if err != nil {
		return nil, err
	}
	switch verdict.(type) {
	case auth.Match:
	case auth.Mismatch:
		wait, admitted, err = u.judge.Record(ctx, guesses, throttle.Failed, u.clock())
		if err != nil {
			return nil, err
		}
		if !admitted {
			return &UnlockWait{RetryAfter: wait}, nil
		}
		return &WrongPassword{}, nil
	default:
		return nil, fmt.Errorf("the hasher gave the verdict %T, which is neither a match nor a mismatch, %s", verdict, bug)
	}
	// Tries sent together are judged as one at a time would be: a right
	// password the failures before it now hold back waits as they do.
	wait, admitted, err = u.judge.Record(ctx, guesses, throttle.Succeeded, u.clock())
	if err != nil {
		return nil, err
	}
	if !admitted {
		return &UnlockWait{RetryAfter: wait}, nil
	}
	return u.keep(ctx, locked)
}

// guessKey is the guess table's key of the blog id: its ID, which a blog
// keeps for good and a new blog never takes.
func guessKey(id blog.ID) string {
	return "blog " + strconv.FormatInt(int64(id), 10)
}

// lockedBlogOf reads the row a query of a blog returned, with err, its
// error: true and the blog for a password blog of an active writer;
// false for no row, any other blog, or a writer whose account is off;
// and an error for any other query error, or a row Pisati never writes.
func lockedBlogOf(id int64, visibility string, hash sql.NullString, writer string, err error) (bool, lockedBlog, error) {
	if errors.Is(err, sql.ErrNoRows) {
		return false, lockedBlog{}, nil
	}
	if err != nil {
		return false, lockedBlog{}, fmt.Errorf("a blog cannot be read from the database: %w", err)
	}
	v, ok := blog.ParseVisibility(visibility)
	if !ok {
		return false, lockedBlog{}, errors.New("a blog in the database has a visibility that is none of the choices")
	}
	state, err := account.ParseState(writer)
	if err != nil {
		return false, lockedBlog{}, fmt.Errorf("a blog's writer in the database: %w", err)
	}
	if !v.NeedsPassword() || state != account.StateActive {
		return false, lockedBlog{}, nil
	}
	if !hash.Valid {
		return false, lockedBlog{}, errors.New("a password blog in the database has no password")
	}
	h, err := auth.ParseHash(hash.String)
	if err != nil {
		return false, lockedBlog{}, fmt.Errorf("a password blog's password hash in the database: %w", err)
	}
	return true, lockedBlog{id: blog.ID(id), hash: h}, nil
}

// keep stores a new unlock of b, whose password was just checked, and
// returns it: in one write transaction that reads the blog again, so that
// a password or visibility changed since the check answers as the blog
// now is, and no unlock outlives the change that ends it.
func (u *Unlocks) keep(ctx context.Context, b lockedBlog) (UnlockResult, error) {
	var drawn [32]byte
	if _, err := io.ReadFull(u.rnd, drawn[:]); err != nil {
		return nil, fmt.Errorf("the %d random bytes of an unlock's token cannot be read: %w", len(drawn), err)
	}
	tok, err := auth.NewToken(drawn)
	if err != nil {
		return nil, fmt.Errorf("an unlock's token cannot be made from the random source: %w", err)
	}
	var res UnlockResult
	err = inTx(ctx, u.store, func(q *storedb.Queries, _ *opLog) error {
		row, err := q.UnlockBlogByID(ctx, int64(b.id))
		found, current, err := lockedBlogOf(row.ID, row.Visibility, row.PasswordHash, row.WriterState, err)
		switch {
		case err != nil:
			return err
		case !found:
			return &NotFound{}
		case current.hash.PHC() != b.hash.PHC():
			res = &WrongPassword{}
			return nil
		}
		made := time.UnixMilli(u.clock().UnixMilli()).UTC()
		expires := made.Add(UnlockLifetime)
		digest := tok.Digest()
		if err := q.InsertBlogUnlock(ctx, storedb.InsertBlogUnlockParams{
			TokenHash: digest[:], BlogID: int64(b.id), CreatedAt: made.UnixMilli(), ExpiresAt: expires.UnixMilli(),
		}); err != nil {
			return fmt.Errorf("an unlock cannot be stored in the database: %w", err)
		}
		res = &Unlocked{Token: tok, Expires: expires}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// Holds reports, through q, which may run in the caller's transaction,
// whether t unlocks the blog id now: Unlocked when its SHA-256 is that of
// an unlock of that blog that has not expired, and Locked otherwise. The
// zero Token is Locked, with no query.
func (u *Unlocks) Holds(ctx context.Context, q *storedb.Queries, id blog.ID, t auth.Token) (access.Lock, error) {
	if err := u.Made(); err != nil {
		return access.Locked, err
	}
	digest := t.Digest()
	if digest == (auth.Digest{}) {
		return access.Locked, nil
	}
	if q == nil {
		return access.Locked, errors.New("app.Unlocks.Holds was given no queries, " + bug)
	}
	live, err := q.BlogUnlockLive(ctx, storedb.BlogUnlockLiveParams{
		TokenHash: digest[:], BlogID: int64(id), Now: u.clock().UnixMilli(),
	})
	if err != nil {
		return access.Locked, fmt.Errorf("an unlock cannot be read from the database: %w", err)
	}
	if live == 0 {
		return access.Locked, nil
	}
	return access.Unlocked, nil
}

// endUnlocks deletes every unlock of the blog id, through q, in the
// caller's transaction: the one that changes its password or visibility.
func endUnlocks(ctx context.Context, q *storedb.Queries, id int64) error {
	if _, err := q.EndBlogUnlocks(ctx, id); err != nil {
		return fmt.Errorf("the blog's unlocks cannot be deleted from the database: %w", err)
	}
	return nil
}

// Sweep deletes the unlocks that have expired, and returns how many it
// deleted, at most 500 in each write transaction, those that expired
// first first. On an error it returns the error and how many it had
// deleted before it.
func (u *Unlocks) Sweep(ctx context.Context) (int, error) {
	if err := u.Made(); err != nil {
		return 0, err
	}
	now := u.clock().UnixMilli()
	n, err := sweepInBatches(ctx, u.store, func(ctx context.Context, q *storedb.Queries, _ *opLog) (int64, error) {
		return q.SweepBlogUnlocks(ctx, storedb.SweepBlogUnlocksParams{Now: now, Batch: rowBatch})
	})
	if err != nil {
		return n, fmt.Errorf("the expired unlocks cannot be deleted from the database: %w", err)
	}
	return n, nil
}
