// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/access"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/logtest"
	"github.com/pisati-platform/pisati/internal/throttle"
)

// The passwords the unlock tests set for a password blog, and type.
const (
	notesPhrase = "a garden of forking paths"
	otherPhrase = "the library of babel is endless"
)

// seqRand is the unlock tests' random source: each read fills its buffer
// with the next of a run of byte values, 1, 2, 3 and on, so that each
// token it gives is known and differs from the one before.
type seqRand struct {
	mu   sync.Mutex
	next byte
}

func (r *seqRand) Read(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.next++
	for i := range p {
		p[i] = r.next
	}
	return len(p), nil
}

// workingVerifier verifies with inner, and counts the verifications
// given the zero Password, which auth.Verify answers at once, with no
// hashing: each is a try whose time would show what was wrong with it.
type workingVerifier struct {
	inner hasher
	idle  atomic.Int64
	// after, when set, is taken and run once, after the next verification
	// is done, with its verdict.
	after atomic.Pointer[func(auth.Verdict)]
}

func (v *workingVerifier) Verify(ctx context.Context, p auth.Password, h auth.Hash) (auth.Verdict, error) {
	// CheckPassword refuses as too short the zero Password alone: every
	// other holds 15 characters or more.
	if errors.Is(auth.CheckPassword(p), auth.ErrPasswordTooShort) {
		v.idle.Add(1)
	}
	verdict, err := v.inner.Verify(ctx, p, h)
	if f := v.after.Swap(nil); f != nil && err == nil {
		(*f)(verdict)
	}
	return verdict, err
}

func (v *workingVerifier) Hash(ctx context.Context, p auth.Password) (auth.Hash, error) {
	return v.inner.Hash(ctx, p)
}

// unlockWorld is a blog world with the unlocks of its password blogs,
// whose tokens come from rnd and whose guesses table counts; work is the
// verifier they verify with.
type unlockWorld struct {
	*blogWorld
	unlocks *app.Unlocks
	rnd     *seqRand
	table   *throttle.Table
	work    *workingVerifier
}

func newUnlockWorld(t *testing.T) *unlockWorld {
	t.Helper()
	w := &unlockWorld{blogWorld: newBlogWorld(t), rnd: &seqRand{}}
	w.work = &workingVerifier{inner: w.verifier}
	var err error
	if w.table, err = throttle.NewTable(app.UnlockTableSize); err != nil {
		t.Fatalf("NewTable: %v", err)
	}
	if w.unlocks, err = app.NewUnlocks(app.UnlockDeps{
		Store: w.s, Hasher: w.work, Clock: w.now, Rand: w.rnd, Table: w.table, Policy: app.UnlockPolicy(), Logger: slog.New(slog.DiscardHandler),
	}); err != nil {
		t.Fatalf("NewUnlocks: %v", err)
	}
	return w
}

// passwordBlog makes the account name with its first blog, a password
// blog whose readers type phrase.
func (w *unlockWorld) passwordBlog(t *testing.T, name, phrase string) blogWriter {
	t.Helper()
	bw := w.writer(t, name, account.RoleUser)
	w.visibility(t, bw, "password", phrase)
	return bw
}

// visibility saves bw's blog's settings with visibility v and phrase
// typed as its password, "" for none.
func (w *unlockWorld) visibility(t *testing.T, bw blogWriter, v, phrase string) {
	t.Helper()
	f := validForm()
	f.Visibility, f.Password = v, phrase
	if err := w.blogs.SaveSettings(t.Context(), w.sess(t, bw), bw.blog.PublicID, f); err != nil {
		t.Fatalf("SaveSettings(%s, %q): %v", v, phrase, err)
	}
}

// try is Try by who for the blog name with typed, failing the test on an
// error.
func (w *unlockWorld) try(t *testing.T, who access.Asker, name, typed string) app.UnlockResult {
	t.Helper()
	r, err := w.unlocks.Try(t.Context(), who, blogName(t, name), typed)
	if err != nil {
		t.Fatalf("Try(%s): %v", name, err)
	}
	return r
}

// unlock is a right password's Try for name, which must unlock it.
func (w *unlockWorld) unlock(t *testing.T, name, phrase string) *app.Unlocked {
	t.Helper()
	u, ok := w.try(t, access.Stranger{}, name, phrase).(*app.Unlocked)
	if !ok {
		t.Fatalf("Try(%s) with its password did not unlock it", name)
	}
	return u
}

// holds is Holds for the blog id and tok, failing the test on an error.
func (w *unlockWorld) holds(t *testing.T, id blog.ID, tok auth.Token) access.Lock {
	t.Helper()
	l, err := w.unlocks.Holds(t.Context(), w.s.Queries(), id, tok)
	if err != nil {
		t.Fatalf("Holds: %v", err)
	}
	return l
}

// unlockRows returns how many unlocks the blog id has stored.
func unlockRows(t *testing.T, w *unlockWorld, id blog.ID) int {
	t.Helper()
	var n int
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT count(*) FROM blog_unlocks WHERE blog_id = ?`, id).
		Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func blogName(t *testing.T, s string) blog.Name {
	t.Helper()
	n, err := blog.ParseName(s)
	if err != nil {
		t.Fatalf("ParseName(%q): %v", s, err)
	}
	return n
}

// TestUnlockWithTheRightPassword: the right password unlocks the blog
// with a token of the random source's 32 bytes, which expires 30 days
// on; the database holds its SHA-256 and expiry, never the token, and
// Holds finds it.
func TestUnlockWithTheRightPassword(t *testing.T) {
	t.Parallel()
	w := newUnlockWorld(t)
	notes := w.passwordBlog(t, "notes", notesPhrase)
	w.rnd.next = 6
	u := w.unlock(t, "notes", notesPhrase)

	var drawn [32]byte
	for i := range drawn {
		drawn[i] = 7
	}
	if got, want := u.Token.Reveal(), base64.RawURLEncoding.EncodeToString(drawn[:]); got != want {
		t.Errorf("the token is %q, want the random source's bytes, %q", got, want)
	}
	if app.UnlockLifetime != 30*24*time.Hour {
		t.Errorf("UnlockLifetime = %v, want 30 days", app.UnlockLifetime)
	}
	if want := w.now().Add(30 * 24 * time.Hour); !u.Expires.Equal(want) || u.Expires.Location() != time.UTC {
		t.Errorf("Expires = %v, want %v in UTC", u.Expires, want)
	}
	var hash []byte
	var blogID, created, expires int64
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT token_hash, blog_id, created_at, expires_at FROM blog_unlocks`).
		Scan(&hash, &blogID, &created, &expires); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(drawn[:])
	if string(hash) != string(sum[:]) || blog.ID(blogID) != notes.blog.ID || created != w.now().UnixMilli() ||
		expires != u.Expires.UnixMilli() {
		t.Errorf("the row is %x, blog %d, %d to %d; want the token's SHA-256 %x, blog %d, now to its expiry", hash, blogID,
			created, expires, sum, notes.blog.ID)
	}
	if got := w.holds(t, notes.blog.ID, u.Token); got != access.Unlocked {
		t.Errorf("Holds = %v, want Unlocked", got)
	}
	if got := w.holds(t, notes.blog.ID, auth.Token{}); got != access.Locked {
		t.Errorf("Holds of no token = %v, want Locked", got)
	}
	if n := unlockRows(t, w, notes.blog.ID); n != 1 {
		t.Errorf("%d unlocks stored, want 1", n)
	}
}

// TestUnlockWithoutRandomnessFails: a random source that fails is an
// error, and stores no unlock.
func TestUnlockWithoutRandomnessFails(t *testing.T) {
	t.Parallel()
	w := newUnlockWorld(t)
	notes := w.passwordBlog(t, "notes", notesPhrase)
	u, err := app.NewUnlocks(app.UnlockDeps{
		Store: w.s, Hasher: w.verifier, Clock: w.now, Rand: failingRand{}, Table: w.table, Policy: app.UnlockPolicy(), Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	if r, err := u.Try(t.Context(), access.Stranger{}, blogName(t, "notes"), notesPhrase); err == nil {
		t.Errorf("Try with no randomness = %T, want an error", r)
	}
	if n := unlockRows(t, w, notes.blog.ID); n != 0 {
		t.Errorf("%d unlocks stored, want none", n)
	}
}

// TestWrongPasswordHasOneAnswer: a wrong password, an empty one, a short
// one, one of 2,000 bytes and another blog's are each *WrongPassword,
// after one verification each that hashes, and unlock nothing.
func TestWrongPasswordHasOneAnswer(t *testing.T) {
	t.Parallel()
	w := newUnlockWorld(t)
	notes := w.passwordBlog(t, "notes", notesPhrase)
	w.passwordBlog(t, "other", otherPhrase)
	for name, typed := range map[string]string{
		"wrong": "not the password at all, no", "empty": "", "2,000 bytes": strings.Repeat("a", 2000),
		"another blog's": otherPhrase, "short": "short",
	} {
		before := w.verifier.calls.Load()
		r := w.try(t, access.Stranger{}, "notes", typed)
		if wp, ok := r.(*app.WrongPassword); !ok || *wp != (app.WrongPassword{}) {
			t.Errorf("%s: Try = %#v, want *WrongPassword", name, r)
		}
		if n := w.verifier.calls.Load() - before; n != 1 {
			t.Errorf("%s: %d verifications, want 1", name, n)
		}
	}
	if n := w.work.idle.Load(); n != 0 {
		t.Errorf("%d verifications of the zero Password, which hash nothing; want none", n)
	}
	if n := unlockRows(t, w, notes.blog.ID); n != 0 {
		t.Errorf("%d unlocks stored, want none", n)
	}
}

// TestMissingBlogAnswersAsNotFound: a blog that does not exist, a public
// one, a private one, a password blog whose writer is off and one an
// admin suspended are each *NotFoundError, whatever is typed, after one
// verification each that hashes, as a wrong password's.
func TestMissingBlogAnswersAsNotFound(t *testing.T) {
	t.Parallel()
	w := newUnlockWorld(t)
	w.writer(t, "open", account.RoleUser)
	closed := w.writer(t, "closed", account.RoleUser)
	w.visibility(t, closed, "private", "")
	w.passwordBlog(t, "gone", notesPhrase)
	if err := w.accounts.Disable(t.Context(), app.ByOperator{}, username(t, "gone")); err != nil {
		t.Fatal(err)
	}
	w.passwordBlog(t, "held", notesPhrase)
	exec(t, w.s, `UPDATE blogs SET standing = 'suspended' WHERE name = 'held'`)
	for _, name := range []string{"nothing-here", "open", "closed", "gone", "held"} {
		for _, typed := range []string{notesPhrase, "", strings.Repeat("a", 2000)} {
			before := w.verifier.calls.Load()
			r, err := w.unlocks.Try(t.Context(), access.Stranger{}, blogName(t, name), typed)
			if _, ok := errors.AsType[*app.NotFoundError](err); !ok || r != nil {
				t.Errorf("%s: Try = %v, %v; want *NotFoundError", name, r, err)
			}
			if n := w.verifier.calls.Load() - before; n != 1 {
				t.Errorf("%s: %d verifications, want 1, as a wrong password has", name, n)
			}
		}
	}
	if n := w.work.idle.Load(); n != 0 {
		t.Errorf("%d verifications of the zero Password, which hash nothing; want none", n)
	}
}

// TestUnlockOnAMembersOnlySiteAsksToSignIn: on a members-only site a
// Stranger is sent to sign in before the blog is read, for a password
// blog, a missing one and a public one alike, and records no failure;
// a Member is answered as on any other site.
func TestUnlockOnAMembersOnlySiteAsksToSignIn(t *testing.T) {
	t.Parallel()
	w := newUnlockWorld(t)
	notes := w.passwordBlog(t, "notes", notesPhrase)
	w.writer(t, "open", account.RoleUser)
	if _, err := w.settings.ChangeSite(t.Context(), site.ModeMulti, func(s *site.Settings) error {
		s.MembersOnly = site.On
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"notes", "nothing-here", "open"} {
		for _, typed := range []string{notesPhrase, "a wrong one, a wrong one"} {
			for range 30 {
				before := w.verifier.calls.Load()
				r, err := w.unlocks.Try(t.Context(), access.Stranger{}, blogName(t, name), typed)
				if !errors.Is(err, app.ErrSignInNeeded) || r != nil {
					t.Fatalf("%s: Try by a stranger = %v, %v; want ErrSignInNeeded", name, r, err)
				}
				if n := w.verifier.calls.Load() - before; n != 0 {
					t.Fatalf("%s: %d verifications, want none", name, n)
				}
			}
		}
	}
	if n := unlockRows(t, w, notes.blog.ID); n != 0 {
		t.Errorf("%d unlocks stored, want none", n)
	}
	member := access.Member{User: notes.acct.ID}
	if r := w.try(t, member, "notes", "a wrong one, a wrong one"); !isWrongPassword(r) {
		t.Errorf("Try by a member, wrong = %#v, want *WrongPassword", r)
	}
	if _, ok := w.try(t, member, "notes", notesPhrase).(*app.Unlocked); !ok {
		t.Error("Try by a member with the password did not unlock the blog")
	}
	if _, err := w.unlocks.Try(t.Context(), member, blogName(t, "open"), notesPhrase); !isNotFound(err) {
		t.Errorf("Try by a member of a public blog = %v, want *NotFoundError", err)
	}
}

func isWrongPassword(r app.UnlockResult) bool {
	_, ok := r.(*app.WrongPassword)
	return ok
}

// waitOf returns r's wait, or false when r is no *UnlockWait.
func waitOf(r app.UnlockResult) (time.Duration, bool) {
	wait, ok := r.(*app.UnlockWait)
	if !ok {
		return 0, false
	}
	return wait.RetryAfter, true
}

// TestUnlockPolicy: the blog's guesses are judged by 20 failures free,
// then a wait of a second doubling to a minute, forgotten an hour after
// the last failure, in a table of 4,096 blogs.
func TestUnlockPolicy(t *testing.T) {
	t.Parallel()
	if got, want := app.UnlockPolicy(), (throttle.Policy{
		Free: 20, First: time.Second, Cap: time.Minute, Memory: time.Hour,
	}); got != want {
		t.Errorf("UnlockPolicy() = %+v, want %+v", got, want)
	}
	if app.UnlockTableSize != 4096 {
		t.Errorf("UnlockTableSize = %d, want 4,096", app.UnlockTableSize)
	}
}

// TestGuessesSlowDownAndNeverLockForGood: 20 wrong guesses are free and
// the 21st is judged; then each guess waits 1, 2, 4 … s, never more than
// 60; a right password during a wait is refused and admitted after it;
// an hour after the last failure the blog is free again.
func TestGuessesSlowDownAndNeverLockForGood(t *testing.T) {
	t.Parallel()
	w := newUnlockWorld(t)
	w.passwordBlog(t, "notes", notesPhrase)
	const wrong = "a wrong one, a wrong one"
	for i := range 21 {
		if r := w.try(t, access.Stranger{}, "notes", wrong); !isWrongPassword(r) {
			t.Fatalf("guess %d: Try = %#v, want *WrongPassword", i+1, r)
		}
	}
	for _, want := range []time.Duration{
		time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 32 * time.Second,
		time.Minute, time.Minute, time.Minute,
	} {
		before := w.verifier.calls.Load()
		got, ok := waitOf(w.try(t, access.Stranger{}, "notes", wrong))
		if !ok || got != want {
			t.Fatalf("Try during the wait = %v, %t; want a wait of %v", got, ok, want)
		}
		if n := w.verifier.calls.Load() - before; n != 0 {
			t.Errorf("a refused guess verified %d times, want none", n)
		}
		w.clock.set(w.now().Add(want - time.Millisecond))
		if got, ok := waitOf(w.try(t, access.Stranger{}, "notes", notesPhrase)); !ok || got != time.Millisecond {
			t.Fatalf("the right password a millisecond before the wait ends = %v, %t; want refused", got, ok)
		}
		w.clock.set(w.now().Add(time.Millisecond))
		if r := w.try(t, access.Stranger{}, "notes", wrong); !isWrongPassword(r) {
			t.Fatalf("a guess once the wait of %v is over = %#v, want *WrongPassword", want, r)
		}
	}
	w.clock.set(w.now().Add(time.Minute))
	if _, ok := w.try(t, access.Stranger{}, "notes", notesPhrase).(*app.Unlocked); !ok {
		t.Error("the right password once the wait is over did not unlock the blog")
	}
	// Only time forgets the failures: the right password cleared none.
	if r := w.try(t, access.Stranger{}, "notes", wrong); !isWrongPassword(r) {
		t.Fatalf("Try = %#v, want *WrongPassword", r)
	}
	if _, ok := waitOf(w.try(t, access.Stranger{}, "notes", wrong)); !ok {
		t.Error("the right password reset the blog's failures")
	}
	w.clock.set(w.now().Add(time.Hour))
	for i := range 21 {
		if r := w.try(t, access.Stranger{}, "notes", wrong); !isWrongPassword(r) {
			t.Fatalf("an hour on, guess %d: Try = %#v, want *WrongPassword", i+1, r)
		}
	}
}

// afterCheck makes w's verifier run f once, after its next verification.
func (w *unlockWorld) afterCheck(f func(auth.Verdict)) {
	w.work.after.Store(&f)
}

// TestChangeDuringTheCheckUnlocksNothing: a right password whose blog
// changes while it is checked stores no unlock: a new password answers
// *WrongPassword; a change to unlisted, and the blog deleted, *NotFoundError.
func TestChangeDuringTheCheckUnlocksNothing(t *testing.T) {
	t.Parallel()
	w := newUnlockWorld(t)
	notes := w.passwordBlog(t, "notes", notesPhrase)
	w.perAccount(t, "2")
	second, err := w.blogs.Make(t.Context(), w.sess(t, notes), "second")
	if err != nil {
		t.Fatal(err)
	}
	f := withPhrase(validForm(), notesPhrase)
	f.Visibility = "password"
	if err := w.blogs.SaveSettings(t.Context(), w.sess(t, notes), second.PublicID, f); err != nil {
		t.Fatal(err)
	}
	matched := func(change func()) func(auth.Verdict) {
		return func(v auth.Verdict) {
			if _, ok := v.(auth.Match); !ok {
				t.Errorf("the verdict was %T, want a match", v)
			}
			change()
		}
	}

	w.afterCheck(matched(func() { w.visibility(t, notes, "password", otherPhrase) }))
	if r := w.try(t, access.Stranger{}, "notes", notesPhrase); !isWrongPassword(r) {
		t.Errorf("a password changed during the check: Try = %#v, want *WrongPassword", r)
	}
	w.afterCheck(matched(func() { w.visibility(t, notes, "unlisted", "") }))
	if _, err := w.unlocks.Try(t.Context(), access.Stranger{}, blogName(t, "notes"), otherPhrase); !isNotFound(err) {
		t.Errorf("a change to unlisted during the check: Try = %v, want *NotFoundError", err)
	}
	if n := unlockRows(t, w, notes.blog.ID); n != 0 {
		t.Errorf("%d unlocks stored, want none", n)
	}
	w.afterCheck(matched(func() {
		if err := w.blogs.Delete(t.Context(), w.sess(t, notes), second.PublicID, "second"); err != nil {
			t.Error(err)
		}
	}))
	if _, err := w.unlocks.Try(t.Context(), access.Stranger{}, blogName(t, "second"), notesPhrase); !isNotFound(err) {
		t.Errorf("the blog deleted during the check: Try = %v, want *NotFoundError", err)
	}
	var all int
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT count(*) FROM blog_unlocks`).Scan(&all); err != nil || all != 0 {
		t.Errorf("%d unlocks stored (%v), want none", all, err)
	}
}

// TestGuessesSentTogetherAreJudgedOneAtATime: a try admitted before
// failures that land while it is checked waits as they do, whether its
// password was wrong or right; the right one stores no unlock.
func TestGuessesSentTogetherAreJudgedOneAtATime(t *testing.T) {
	t.Parallel()
	w := newUnlockWorld(t)
	notes := w.passwordBlog(t, "notes", notesPhrase)
	const wrong = "a wrong one, a wrong one"
	// 21 wrong guesses, sent while another is checked: the next is judged
	// after a wait of a second.
	others := func(auth.Verdict) {
		for range 21 {
			w.try(t, access.Stranger{}, "notes", wrong)
		}
	}
	w.afterCheck(others)
	if got, ok := waitOf(w.try(t, access.Stranger{}, "notes", wrong)); !ok || got != time.Second {
		t.Errorf("a wrong password checked while 21 others failed: Try = %v, %t; want a wait of 1s", got, ok)
	}
	w.clock.set(w.now().Add(time.Hour))
	w.afterCheck(others)
	if got, ok := waitOf(w.try(t, access.Stranger{}, "notes", notesPhrase)); !ok || got != time.Second {
		t.Errorf("the right password checked while 21 others failed: Try = %v, %t; want a wait of 1s", got, ok)
	}
	if n := unlockRows(t, w, notes.blog.ID); n != 0 {
		t.Errorf("%d unlocks stored, want none", n)
	}
}

// TestUnlockedReadersAreNotSlowed: a reader who unlocked the blog still
// holds it while its guesses wait.
func TestUnlockedReadersAreNotSlowed(t *testing.T) {
	t.Parallel()
	w := newUnlockWorld(t)
	notes := w.passwordBlog(t, "notes", notesPhrase)
	u := w.unlock(t, "notes", notesPhrase)
	for range 22 {
		w.try(t, access.Stranger{}, "notes", "a wrong one, a wrong one")
	}
	if _, ok := waitOf(w.try(t, access.Stranger{}, "notes", notesPhrase)); !ok {
		t.Fatal("the guesses do not wait")
	}
	if got := w.holds(t, notes.blog.ID, u.Token); got != access.Unlocked {
		t.Errorf("Holds while guesses wait = %v, want Unlocked", got)
	}
}

// TestPasswordChangeEndsEveryUnlock: a new password ends every unlock
// of the blog, and so does each change of visibility, away from password
// and back; a save that changes neither keeps them, and another blog's
// stay.
func TestPasswordChangeEndsEveryUnlock(t *testing.T) {
	t.Parallel()
	w := newUnlockWorld(t)
	notes := w.passwordBlog(t, "notes", notesPhrase)
	other := w.passwordBlog(t, "other", otherPhrase)
	kept := w.unlock(t, "other", otherPhrase)

	first, second := w.unlock(t, "notes", notesPhrase), w.unlock(t, "notes", notesPhrase)
	w.visibility(t, notes, "password", "")
	if w.holds(t, notes.blog.ID, first.Token) != access.Unlocked || w.holds(t, notes.blog.ID, second.Token) != access.Unlocked {
		t.Error("a save that changed neither password nor visibility ended the unlocks")
	}
	w.visibility(t, notes, "password", otherPhrase)
	if w.holds(t, notes.blog.ID, first.Token) != access.Locked || w.holds(t, notes.blog.ID, second.Token) != access.Locked {
		t.Error("a new password left an unlock")
	}
	if n := unlockRows(t, w, notes.blog.ID); n != 0 {
		t.Errorf("after a new password, %d unlocks stored, want none", n)
	}

	third := w.unlock(t, "notes", otherPhrase)
	w.visibility(t, notes, "unlisted", "")
	if w.holds(t, notes.blog.ID, third.Token) != access.Locked || unlockRows(t, w, notes.blog.ID) != 0 {
		t.Error("a change of visibility away from password left an unlock")
	}
	// An unlock left while the blog is unlisted, as no Try makes one: the
	// change back ends it too.
	if _, err := w.s.DB().ExecContext(t.Context(), `INSERT INTO blog_unlocks (token_hash, blog_id, created_at, expires_at)
		VALUES (zeroblob(32), ?, 1, ?)`, notes.blog.ID, w.now().Add(time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	w.visibility(t, notes, "public", "")
	if n := unlockRows(t, w, notes.blog.ID); n != 0 {
		t.Errorf("after a change from unlisted to public, %d unlocks stored, want none", n)
	}
	if _, err := w.s.DB().ExecContext(t.Context(), `INSERT INTO blog_unlocks (token_hash, blog_id, created_at, expires_at)
		VALUES (zeroblob(32), ?, 1, ?)`, notes.blog.ID, w.now().Add(time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	w.visibility(t, notes, "password", notesPhrase)
	if n := unlockRows(t, w, notes.blog.ID); n != 0 {
		t.Errorf("after a change back to password, %d unlocks stored, want none", n)
	}
	if got := w.holds(t, other.blog.ID, kept.Token); got != access.Unlocked {
		t.Errorf("another blog's unlock = %v, want Unlocked", got)
	}
}

// TestAnotherBlogsTokenUnlocksNothing: a token of one blog is Locked at
// another.
func TestAnotherBlogsTokenUnlocksNothing(t *testing.T) {
	t.Parallel()
	w := newUnlockWorld(t)
	notes := w.passwordBlog(t, "notes", notesPhrase)
	other := w.passwordBlog(t, "other", notesPhrase)
	u := w.unlock(t, "notes", notesPhrase)
	if got := w.holds(t, other.blog.ID, u.Token); got != access.Locked {
		t.Errorf("Holds at another blog = %v, want Locked", got)
	}
	if got := w.holds(t, notes.blog.ID, u.Token); got != access.Unlocked {
		t.Errorf("Holds at its own blog = %v, want Unlocked", got)
	}
}

// TestExpiredUnlockIsLocked: an unlock holds until a millisecond before
// its expiry, and from its expiry on is Locked.
func TestExpiredUnlockIsLocked(t *testing.T) {
	t.Parallel()
	w := newUnlockWorld(t)
	notes := w.passwordBlog(t, "notes", notesPhrase)
	u := w.unlock(t, "notes", notesPhrase)
	w.clock.set(u.Expires.Add(-time.Millisecond))
	if got := w.holds(t, notes.blog.ID, u.Token); got != access.Unlocked {
		t.Errorf("Holds just before the expiry = %v, want Unlocked", got)
	}
	w.clock.set(u.Expires)
	if got := w.holds(t, notes.blog.ID, u.Token); got != access.Locked {
		t.Errorf("Holds at the expiry = %v, want Locked", got)
	}
}

// TestSweepRemovesExpired: Sweep deletes every expired unlock, more than
// one transaction's 500, and keeps the live ones.
func TestSweepRemovesExpired(t *testing.T) {
	t.Parallel()
	w := newUnlockWorld(t)
	notes := w.passwordBlog(t, "notes", notesPhrase)
	live := w.unlock(t, "notes", notesPhrase)
	if _, err := w.s.DB().ExecContext(t.Context(), `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 501)
		INSERT INTO blog_unlocks (token_hash, blog_id, created_at, expires_at)
		SELECT unhex(printf('%064x', i)), ?, 1, ? FROM n`, notes.blog.ID, w.now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	n, err := w.unlocks.Sweep(t.Context())
	if err != nil || n != 501 {
		t.Errorf("Sweep = %d, %v; want 501", n, err)
	}
	if got := unlockRows(t, w, notes.blog.ID); got != 1 {
		t.Errorf("%d unlocks left, want the live one", got)
	}
	if got := w.holds(t, notes.blog.ID, live.Token); got != access.Unlocked {
		t.Errorf("the live unlock = %v, want Unlocked", got)
	}
	if n, err := w.unlocks.Sweep(t.Context()); n != 0 || err != nil {
		t.Errorf("a second Sweep = %d, %v; want 0", n, err)
	}
}

// TestBlogDeleteRemovesItsUnlocks: deleting a blog deletes its unlocks,
// and leaves another blog's.
func TestBlogDeleteRemovesItsUnlocks(t *testing.T) {
	t.Parallel()
	w := newUnlockWorld(t)
	notes := w.passwordBlog(t, "notes", notesPhrase)
	w.perAccount(t, "2")
	second, err := w.blogs.Make(t.Context(), w.sess(t, notes), "second")
	if err != nil {
		t.Fatal(err)
	}
	f := withPhrase(validForm(), otherPhrase)
	f.Visibility = "password"
	if err := w.blogs.SaveSettings(t.Context(), w.sess(t, notes), second.PublicID, f); err != nil {
		t.Fatal(err)
	}
	w.unlock(t, "second", otherPhrase)
	kept := w.unlock(t, "notes", notesPhrase)
	if err := w.blogs.Delete(t.Context(), w.sess(t, notes), second.PublicID, "second"); err != nil {
		t.Fatal(err)
	}
	if n := unlockRows(t, w, second.ID); n != 0 {
		t.Errorf("%d unlocks of the deleted blog stored, want none", n)
	}
	if n := unlockRows(t, w, notes.blog.ID); n != 1 || w.holds(t, notes.blog.ID, kept.Token) != access.Unlocked {
		t.Errorf("the other blog has %d unlocks, want its one, still held", n)
	}
}

// TestNoTokenOrPasswordInLogs: neither a token nor a password reaches a
// log, from the results and errors Try, Holds and Sweep give, as a
// caller logs them, nor from the sweeps' own records.
func TestNoTokenOrPasswordInLogs(t *testing.T) {
	t.Parallel()
	w := newUnlockWorld(t)
	notes := w.passwordBlog(t, "notes", notesPhrase)
	logs := &logBuffer{}
	log := slog.New(slog.NewJSONHandler(logs, nil))
	u := w.unlock(t, "notes", notesPhrase)
	log.Info("unlocked", "result", u, "token", u.Token)
	for _, typed := range []string{notesPhrase, "a wrong one, a wrong one"} {
		r, err := w.unlocks.Try(t.Context(), access.Stranger{}, blogName(t, "notes"), typed)
		log.Info("tried", "result", r, "error", err)
		ended, cancel := context.WithCancel(t.Context())
		cancel()
		r, err = w.unlocks.Try(ended, access.Stranger{}, blogName(t, "notes"), typed)
		log.Info("tried", "result", r, "error", err)
	}
	failing, err := app.NewUnlocks(app.UnlockDeps{
		Store: w.s, Hasher: w.verifier, Clock: w.now, Rand: failingRand{}, Table: w.table, Policy: app.UnlockPolicy(), Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	r, err := failing.Try(t.Context(), access.Stranger{}, blogName(t, "notes"), notesPhrase)
	log.Info("tried", "result", r, "error", err)
	l, err := w.unlocks.Holds(t.Context(), w.s.Queries(), notes.blog.ID, u.Token)
	log.Info("holds", "lock", l, "error", err)

	// A store whose unlocks table is gone: every read and write of an
	// unlock fails.
	broken, _ := newStore(t)
	if _, err := broken.DB().ExecContext(t.Context(), `DROP TABLE blog_unlocks`); err != nil {
		t.Fatal(err)
	}
	gone, err := app.NewUnlocks(app.UnlockDeps{
		Store: broken, Hasher: w.verifier, Clock: w.now, Rand: w.rnd, Table: w.table, Policy: app.UnlockPolicy(), Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	l, err = gone.Holds(t.Context(), broken.Queries(), notes.blog.ID, u.Token)
	log.Info("holds", "lock", l, "error", err)
	if err := app.SweepNow(t.Context(), log, app.Sweep{What: "expired unlocks", Run: gone.Sweep}); err != nil {
		t.Fatal(err)
	}

	text := logs.String()
	if !strings.Contains(text, "sweep did not finish") {
		t.Fatalf("the broken sweep logged nothing:\n%s", text)
	}
	for what, secret := range map[string]string{
		"the token": u.Token.Reveal(), "the blog's phrase": notesPhrase,
	} {
		if strings.Contains(text, secret) || logtest.NameInText(text, secret) {
			t.Errorf("the log holds %s:\n%s", what, text)
		}
	}
}
