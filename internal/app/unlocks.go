// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"time"

	"github.com/pisati-platform/pisati/internal/core/access"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
	"github.com/pisati-platform/pisati/internal/throttle"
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

// UnlockDeps is what NewUnlocks builds Unlocks from, each required: the
// store the unlocks are kept in; the hasher that verifies a blog's
// password, and hashes it again when its hash is outdated; the clock;
// the random source tokens are drawn from, safe for concurrent use, as
// crypto/rand's Reader is; the table that keeps each blog's failed
// guesses, in memory, so that a restart forgets them; the policy it
// judges them by, UnlockPolicy's in Pisati; and Logger, the operator's
// log, which takes a new hash that could not be made.
type UnlockDeps struct {
	Store  *store.Store
	Hasher passwordHasher
	Clock  func() time.Time
	Rand   io.Reader
	Table  *throttle.Table
	Policy throttle.Policy
	Logger *slog.Logger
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
//     unlock of the blog, and deleting the blog deletes them;
//   - the right password, when its hash was made with other params than
//     today's, is hashed again with today's, as OWASP's Password Storage
//     cheat sheet says. That is no new password: it ends no unlock.
//
// Its methods are safe for concurrent use. The zero Unlocks has no
// database: its methods return an error.
type Unlocks struct {
	store  *store.Store
	hasher passwordHasher
	clock  func() time.Time
	rnd    io.Reader
	table  *throttle.Table
	judge  *throttle.Throttle
	logger *slog.Logger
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
	if d.Logger == nil {
		missing("logger")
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
		logger: d.Logger,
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
// it: its ID, its public ID and the hash of its password.
type lockedBlog struct {
	id     blog.ID
	public account.PublicID
	hash   auth.Hash
}

// Try tries typed as the password of the blog named b, for who, in this
// order:
//  1. on a members-only site a Stranger gets ErrSignInNeeded, before the
//     blog is read, whatever b is;
//  2. a blog that is missing, not a password blog, or whose writer's
//     account is off is *NotFoundError, after the same verification as a
//     wrong password;
//  3. while the blog's failed guesses wait, it is *UnlockWait, and typed
//     is not checked;
//  4. a password that is not the blog's, or that auth.ParsePassword
//     refuses, verified against a decoy then, records a failure and is
//     *WrongPassword;
//  5. the right one stores a new unlock, and is *Unlocked. When its hash
//     was made with other params than today's, a new hash of it, made
//     before the unlock's write transaction, replaces the old one in that
//     transaction; a new hash that cannot be made is left for a later
//     right password to make.
//
// A password or visibility that changed while typed was checked answers
// as the blog now is: typed is still the password when the hash the blog
// now holds checks it, as after another try's new hash of it. Try's
// errors hold neither typed nor a token. It logs one thing alone: a new
// hash it could not make, as a warning naming the blog's public ID and
// the error, never typed nor a hash.
func (u *Unlocks) Try(ctx context.Context, who access.Asker, b blog.Name, typed string) (UnlockResult, error) {
	if err := u.Made(); err != nil {
		return nil, err
	}
	if who == nil {
		return nil, errors.New("app.Unlocks.Try was given no asker, " + bug)
	}
	q := u.store.Queries()
	if err := unlockSiteReadable(ctx, q, who); err != nil {
		return nil, err
	}
	row, err := q.UnlockBlogNamed(ctx, b.String())
	found, locked, err := lockedBlogOf(row, err)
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
		return nil, u.unlockNotFound(ctx, p)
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
	right, err := matched(verdict)
	if err != nil {
		return nil, err
	}
	if !right {
		return u.unlockWrongPassword(ctx, guesses)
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
	return u.keep(ctx, locked, p, u.unlockRehash(ctx, locked, p, verdict))
}

// unlockSiteReadable returns Try's answer to who on the site's settings,
// which q reads: ErrSignInNeeded for a Stranger on a members-only site,
// and nil for an asker who may read the site.
func unlockSiteReadable(ctx context.Context, q *storedb.Queries, who access.Asker) error {
	set, err := siteSettingsIn(ctx, q)
	if err != nil {
		return err
	}
	switch access.ReadSite(set, who).(type) {
	case access.SignIn:
		return ErrSignInNeeded
	case access.Allowed:
	case access.Missing, access.Password:
		return errors.New("access.ReadSite answered neither SignIn nor Allowed, " + bug)
	}
	return nil
}

// unlockNotFound verifies p against the decoy, so that a blog not found
// takes as long as a wrong password, and returns *NotFoundError, or the
// hasher's error.
func (u *Unlocks) unlockNotFound(ctx context.Context, p auth.Password) error {
	if _, err := u.hasher.Verify(ctx, p, auth.Hash{}); err != nil {
		return err
	}
	return &NotFoundError{}
}

// unlockWrongPassword records a wrong password in guesses, the blog's
// failed guesses, and returns *WrongPassword, or *UnlockWait when the
// failures now hold the blog back.
func (u *Unlocks) unlockWrongPassword(ctx context.Context, guesses throttle.TableCounters) (UnlockResult, error) {
	wait, admitted, err := u.judge.Record(ctx, guesses, throttle.Failed, u.clock())
	if err != nil {
		return nil, err
	}
	if !admitted {
		return &UnlockWait{RetryAfter: wait}, nil
	}
	return &WrongPassword{}, nil
}

// unlockRehash returns a new hash of p, the right password of locked,
// when verdict asks for one, and the zero Hash when it does not or the
// hash cannot be made. A new hash is a gain, never a condition of the
// unlock: one that cannot be made, as when the random source fails, is
// logged as a warning, and leaves the old hash for a later right
// password to replace.
func (u *Unlocks) unlockRehash(ctx context.Context, locked lockedBlog, p auth.Password, verdict auth.Verdict) auth.Hash {
	if verdict != (auth.Match{NeedsRehash: true}) {
		return auth.Hash{}
	}
	upgraded, err := u.hasher.Hash(ctx, p)
	if err != nil {
		u.logger.WarnContext(ctx, "blog password not hashed again, so the blog keeps its older hash until a "+
			"reader next unlocks it", "blog", locked.public.String(), "error", err)
		return auth.Hash{}
	}
	return upgraded
}

// matched reports whether verdict, the hasher's, is a match, and returns
// an error for a verdict that is neither a match nor a mismatch.
func matched(verdict auth.Verdict) (bool, error) {
	switch verdict.(type) {
	case auth.Match:
		return true, nil
	case auth.Mismatch:
		return false, nil
	default:
		return false, fmt.Errorf("the hasher gave the verdict %T, which is neither a match nor a mismatch, %s", verdict, bug)
	}
}

// guessKey is the guess table's key of the blog id: its ID, which a blog
// keeps for good and a new blog never takes.
func guessKey(id blog.ID) string {
	return "blog " + strconv.FormatInt(int64(id), 10)
}

// lockedBlogOf reads the row a query of a blog returned, with err, its
// error: true and the blog for a password blog of an active writer that
// reaches others; false for no row, any other blog, a suspended blog, or
// a writer whose account is off; and an error for any other query error,
// or a row Pisati never writes.
func lockedBlogOf(row storedb.UnlockBlogNamedRow, err error) (bool, lockedBlog, error) {
	if errors.Is(err, sql.ErrNoRows) {
		return false, lockedBlog{}, nil
	}
	if err != nil {
		return false, lockedBlog{}, fmt.Errorf("a blog cannot be read from the database: %w", err)
	}
	v, ok := blog.ParseVisibility(row.Visibility)
	if !ok {
		return false, lockedBlog{}, errors.New("a blog in the database has a visibility that is none of the choices")
	}
	standing, ok := blog.ParseStanding(row.Standing)
	if !ok {
		return false, lockedBlog{}, errors.New("a blog in the database has a standing that is none of them")
	}
	state, err := account.ParseState(row.WriterState)
	if err != nil {
		return false, lockedBlog{}, fmt.Errorf("a blog's writer in the database: %w", err)
	}
	if !v.NeedsPassword() || !standing.Reaches() || state != account.StateActive {
		return false, lockedBlog{}, nil
	}
	if !row.PasswordHash.Valid {
		return false, lockedBlog{}, errors.New("a password blog in the database has no password")
	}
	h, err := auth.ParseHash(row.PasswordHash.String)
	if err != nil {
		return false, lockedBlog{}, fmt.Errorf("a password blog's password hash in the database: %w", err)
	}
	public, ok := account.ParsePublicID(row.PublicID)
	if !ok {
		return false, lockedBlog{}, errors.New("a password blog in the database has a public ID that is not one")
	}
	return true, lockedBlog{id: blog.ID(row.ID), public: public, hash: h}, nil
}

// keep stores a new unlock of b, whose password p was just checked
// against b's hash, and returns it, with upgraded, a new hash of p, in
// place of b's hash unless it is the zero Hash. It does so in a write
// transaction that reads the blog again, so that a visibility changed
// since the check answers as the blog now is, and no unlock outlives the
// change that ends it. When the blog holds another hash by then, p is
// checked against that one, outside any transaction: the same password,
// hashed again by another try, is stored as its unlock in a second
// transaction, which keeps the other try's hash; another password is
// *WrongPassword, as is one changed again before that transaction.
func (u *Unlocks) keep(ctx context.Context, b lockedBlog, p auth.Password, upgraded auth.Hash) (UnlockResult, error) {
	tok, err := u.newToken()
	if err != nil {
		return nil, err
	}
	res, now, err := u.keepIfHeld(ctx, b, upgraded, tok)
	if err != nil || res != nil {
		return res, err
	}
	verdict, err := u.hasher.Verify(ctx, p, now.hash)
	if err != nil {
		return nil, err
	}
	right, err := matched(verdict)
	if err != nil {
		return nil, err
	}
	if !right {
		return &WrongPassword{}, nil
	}
	if res, _, err = u.keepIfHeld(ctx, now, auth.Hash{}, tok); err != nil || res != nil {
		return res, err
	}
	return &WrongPassword{}, nil
}

// newToken draws a new unlock's token from the random source.
func (u *Unlocks) newToken() (auth.Token, error) {
	var drawn [32]byte
	if _, err := io.ReadFull(u.rnd, drawn[:]); err != nil {
		return auth.Token{}, fmt.Errorf("the %d random bytes of an unlock's token cannot be read: %w", len(drawn), err)
	}
	tok, err := auth.NewToken(drawn)
	if err != nil {
		return auth.Token{}, fmt.Errorf("an unlock's token cannot be made from the random source: %w", err)
	}
	return tok, nil
}

// keepIfHeld stores tok as a new unlock of b, and upgraded, unless it is
// the zero Hash, as b's hash, in one write transaction, while the blog
// still holds b's hash, and returns the unlock. A blog that is no longer
// a password blog of an active writer is *NotFoundError. A blog that holds
// another hash stores nothing, and returns no result, and the blog as it
// is now.
func (u *Unlocks) keepIfHeld(ctx context.Context, b lockedBlog, upgraded auth.Hash, tok auth.Token,
) (UnlockResult, lockedBlog, error) {
	var res UnlockResult
	var now lockedBlog
	err := inTx(ctx, u.store, func(q *storedb.Queries, _ *opLog) error {
		row, err := q.UnlockBlogByID(ctx, int64(b.id))
		found, current, err := lockedBlogOf(storedb.UnlockBlogNamedRow(row), err)
		switch {
		case err != nil:
			return err
		case !found:
			return &NotFoundError{}
		case current.hash.PHC() != b.hash.PHC():
			now = current
			return nil
		}
		if made := upgraded.PHC(); made != "" {
			if _, err := q.UpgradeBlogPasswordHash(ctx, storedb.UpgradeBlogPasswordHashParams{
				Upgraded: sql.NullString{String: made, Valid: true}, ID: int64(b.id),
				Checked: sql.NullString{String: b.hash.PHC(), Valid: true},
			}); err != nil {
				return fmt.Errorf("the blog's password, hashed again, cannot be saved in the database: %w", err)
			}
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
		return nil, lockedBlog{}, err
	}
	return res, now, nil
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
