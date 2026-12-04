// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/access"
	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/core/blog"
	"github.com/divbast/pisati/internal/logtest"
	"github.com/divbast/pisati/internal/testtier"
	"github.com/divbast/pisati/internal/throttle"
)

// todaysHash is how a hash made with auth.DefaultParams, under the test
// pepper, begins.
const todaysHash = "$argon2id$v=19$m=65536,t=3,p=4,pepper=1$"

// upgradingUnlocks returns Unlocks on w's store that verify and hash with
// h, which is to hash as the real Hasher does, and log to logs: so every
// blog password w's blogs hashed cheaply is an outdated hash to them.
func upgradingUnlocks(t *testing.T, w *unlockWorld, h hasher, logs *logBuffer) *app.Unlocks {
	t.Helper()
	table, err := throttle.NewTable(app.UnlockTableSize)
	if err != nil {
		t.Fatalf("NewTable: %v", err)
	}
	u, err := app.NewUnlocks(app.UnlockDeps{
		Store: w.s, Hasher: h, Clock: w.now, Rand: w.rnd, Table: table, Policy: app.UnlockPolicy(),
		Logger: slog.New(slog.NewJSONHandler(logs, nil)),
	})
	if err != nil {
		t.Fatalf("NewUnlocks: %v", err)
	}
	return u
}

// blogHash returns the hash the blog id holds of its password.
func blogHash(t *testing.T, w *unlockWorld, id blog.ID) string {
	t.Helper()
	var h string
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT password_hash FROM blogs WHERE id = ?`, id).Scan(&h); err != nil {
		t.Fatal(err)
	}
	return h
}

// tryWith is u's Try of phrase for the blog name, by a stranger, which
// must unlock it.
func tryWith(t *testing.T, u *app.Unlocks, name, phrase string) *app.Unlocked {
	t.Helper()
	r, err := u.Try(t.Context(), access.Stranger{}, blogName(t, name), phrase)
	if err != nil {
		t.Fatalf("Try(%s): %v", name, err)
	}
	got, ok := r.(*app.Unlocked)
	if !ok {
		t.Fatalf("Try(%s) with its password = %#v, want *app.Unlocked", name, r)
	}
	return got
}

// wantTodaysHash fails the test unless the blog id holds a hash of phrase
// made with today's params, which h checks as a Match that needs nothing,
// and returns it.
func wantTodaysHash(t *testing.T, w *unlockWorld, h hasher, id blog.ID, phrase string) string {
	t.Helper()
	stored := blogHash(t, w, id)
	if !strings.HasPrefix(stored, todaysHash) {
		t.Fatalf("the blog's hash has the settings %s, want today's", strings.SplitAfterN(stored, "$", 5)[3])
	}
	back, err := auth.ParseHash(stored)
	if err != nil {
		t.Fatalf("ParseHash(the new hash): %v", err)
	}
	if v, err := h.Verify(t.Context(), password(t, phrase), back); err != nil || v != (auth.Match{}) {
		t.Errorf("the new hash checks the password as %#v, %v; want a Match that needs nothing", v, err)
	}
	return stored
}

// TestRightPasswordUpgradesAnOutdatedHash: a right password whose blog's
// hash was made with weaker params than today's stores a new hash of it,
// with today's, as it unlocks the blog. That is no change of password:
// the unlocks made before it still hold, and the blog's changed_at stays.
// The next right password hashes nothing.
func TestRightPasswordUpgradesAnOutdatedHash(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newUnlockWorld(t)
	notes := w.passwordBlog(t, "notes", notesPhrase)
	other := w.passwordBlog(t, "other", otherPhrase)
	before := w.unlock(t, "notes", notesPhrase)
	old, otherOld := blogHash(t, w, notes.blog.ID), blogHash(t, w, other.blog.ID)
	exec(t, w.s, `UPDATE blogs SET changed_at = 1`)
	w.clock.set(w.now().Add(time.Hour))

	h := &countingVerifier{inner: newHasher(t, testPepper(t))}
	u := upgradingUnlocks(t, w, h, &logBuffer{})
	after := tryWith(t, u, "notes", notesPhrase)
	upgraded := wantTodaysHash(t, w, h, notes.blog.ID, notesPhrase)
	if upgraded == old {
		t.Fatal("the outdated hash is still the blog's")
	}
	if n := h.hashes.Load(); n != 1 {
		t.Errorf("the try hashed %d times, want once", n)
	}
	for what, tok := range map[string]auth.Token{"the unlock before": before.Token, "the new unlock": after.Token} {
		if got := w.holds(t, notes.blog.ID, tok); got != access.Unlocked {
			t.Errorf("%s: Holds = %v, want Unlocked", what, got)
		}
	}
	if n := unlockRows(t, w, notes.blog.ID); n != 2 {
		t.Errorf("%d unlocks stored, want 2", n)
	}
	if at := count(t, w.s, `SELECT changed_at FROM blogs WHERE id = ?`, notes.blog.ID); at != 1 {
		t.Errorf("changed_at = %d, want it unmoved", at)
	}
	if got := blogHash(t, w, other.blog.ID); got != otherOld {
		t.Error("another blog's hash changed")
	}

	tryWith(t, u, "notes", notesPhrase)
	if got := blogHash(t, w, notes.blog.ID); got != upgraded {
		t.Error("the next right password hashed it again")
	}
	if n := h.hashes.Load(); n != 1 {
		t.Errorf("after the next try, %d hashes, want the one", n)
	}
}

// TestTryOverlappingAnUpgradeStillUnlocks: a right password checked
// against the outdated hash, while another try with it upgrades the hash,
// still unlocks the blog, as the password is the same; the upgrade that
// landed first stays, the later try's own new hash never replacing it,
// and both unlocks hold.
func TestTryOverlappingAnUpgradeStillUnlocks(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newUnlockWorld(t)
	notes := w.passwordBlog(t, "notes", notesPhrase)
	work := &workingVerifier{inner: newHasher(t, testPepper(t))}
	u := upgradingUnlocks(t, w, work, &logBuffer{})

	old := blogHash(t, w, notes.blog.ID)
	var first *app.Unlocked
	var landed string
	f := func(v auth.Verdict) {
		if m, ok := v.(auth.Match); !ok || !m.NeedsRehash {
			t.Errorf("the verdict was %#v, want a match that needs a rehash", v)
		}
		first = tryWith(t, u, "notes", notesPhrase)
		landed = blogHash(t, w, notes.blog.ID)
	}
	work.after.Store(&f)
	second := tryWith(t, u, "notes", notesPhrase)
	if first == nil {
		t.Fatal("the overlapping try never ran")
	}
	upgraded := wantTodaysHash(t, w, work, notes.blog.ID, notesPhrase)
	if landed == old {
		t.Fatal("the overlapping try did not upgrade the hash")
	}
	if upgraded != landed {
		t.Error("the try it overlapped replaced the overlapping try's new hash with its own")
	}
	for what, tok := range map[string]auth.Token{"the overlapping try": first.Token, "the try it overlapped": second.Token} {
		if got := w.holds(t, notes.blog.ID, tok); got != access.Unlocked {
			t.Errorf("%s: Holds = %v, want Unlocked", what, got)
		}
	}
	if n := unlockRows(t, w, notes.blog.ID); n != 2 {
		t.Errorf("%d unlocks stored, want 2", n)
	}
	tryWith(t, u, "notes", notesPhrase)
	if got := blogHash(t, w, notes.blog.ID); got != upgraded {
		t.Error("a later right password replaced the upgraded hash")
	}
}

// failingHash verifies with hasher, and fails every hash.
type failingHash struct{ hasher }

func (failingHash) Hash(context.Context, auth.Password) (auth.Hash, error) {
	return auth.Hash{}, errors.New("no hash today")
}

// TestUnlockStandsWhenTheUpgradeFails: a right password whose outdated
// hash cannot be hashed again still unlocks the blog, and leaves its hash
// as it was, for a later right password to upgrade; the operator's log
// holds one warning, naming the blog by its public ID and the error, and
// neither the password nor a hash.
func TestUnlockStandsWhenTheUpgradeFails(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newUnlockWorld(t)
	notes := w.passwordBlog(t, "notes", notesPhrase)
	old := blogHash(t, w, notes.blog.ID)
	logs := &logBuffer{}
	u := upgradingUnlocks(t, w, failingHash{newHasher(t, testPepper(t))}, logs)
	tok := tryWith(t, u, "notes", notesPhrase).Token
	if got := w.holds(t, notes.blog.ID, tok); got != access.Unlocked {
		t.Errorf("Holds = %v, want Unlocked", got)
	}
	if got := blogHash(t, w, notes.blog.ID); got != old {
		t.Error("the blog's hash changed though no new one was made")
	}

	text := logs.String()
	var records []map[string]any
	for line := range strings.Lines(text) {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("a log line that is not JSON: %q", line)
		}
		records = append(records, rec)
	}
	const said = "blog password not hashed again, so the blog keeps its older hash until a reader next unlocks it"
	if len(records) != 1 || records[0]["level"] != "WARN" || records[0]["msg"] != said ||
		records[0]["error"] != "no hash today" {
		t.Errorf("logged %v; want one warning, %q, with the error", records, said)
	}
	public := notes.blog.PublicID.String()
	if v, ok, err := logtest.NameIn(text, public); err != nil || !ok || v != public {
		t.Errorf("the warning names the blog as %q, %t, %v; want its public ID %s", v, ok, err, public)
	}
	for what, secret := range map[string]string{"the blog's phrase": notesPhrase, "its hash": old, "a hash": "$argon2id"} {
		if strings.Contains(text, secret) || logtest.NameInText(text, secret) {
			t.Errorf("the log holds %s", what)
		}
	}
}

// TestPasswordChangedAgainAfterAnUpgradeIsWrong: a right password checked
// against the outdated hash, which another try upgrades meanwhile, and
// which the writer then changes before the first try can store its
// unlock, answers *WrongPassword, records no failure, and stores no
// unlock: the password it was checked against is no longer the blog's.
func TestPasswordChangedAgainAfterAnUpgradeIsWrong(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newUnlockWorld(t)
	notes := w.passwordBlog(t, "notes", notesPhrase)
	work := &workingVerifier{inner: newHasher(t, testPepper(t))}
	u := upgradingUnlocks(t, w, work, &logBuffer{})

	// After the first check, another try upgrades the hash; after the
	// check against that new hash, the writer sets another password.
	change := func(auth.Verdict) { w.visibility(t, notes, "password", otherPhrase) }
	upgrade := func(auth.Verdict) {
		tryWith(t, u, "notes", notesPhrase)
		work.after.Store(&change)
	}
	work.after.Store(&upgrade)
	r, err := u.Try(t.Context(), access.Stranger{}, blogName(t, "notes"), notesPhrase)
	if err != nil || !isWrongPassword(r) {
		t.Fatalf("Try = %#v, %v; want *WrongPassword", r, err)
	}
	if work.after.Load() != nil {
		t.Fatal("the writer's change never ran")
	}
	if n := unlockRows(t, w, notes.blog.ID); n != 0 {
		t.Errorf("%d unlocks stored, want none", n)
	}
	// No failure was recorded: 20 wrong guesses are still free.
	for i := range 20 {
		if r, err := u.Try(t.Context(), access.Stranger{}, blogName(t, "notes"), "a wrong one, a wrong one"); err != nil ||
			!isWrongPassword(r) {
			t.Fatalf("guess %d after the change: Try = %#v, %v; want *WrongPassword", i+1, r, err)
		}
	}
	tryWith(t, u, "notes", otherPhrase)
}
