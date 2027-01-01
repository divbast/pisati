// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// shareWorld is a post world with the share links' use cases, reading
// the world's clock.
type shareWorld struct {
	*postWorld
	shares *app.Shares
}

func newShareWorld(t *testing.T) *shareWorld {
	t.Helper()
	w := &shareWorld{postWorld: newPostWorld(t)}
	w.shares = w.newShares(t, w.now)
	return w
}

// newShares returns the world's share links' use cases, reading the time
// from clock.
func (w *shareWorld) newShares(t *testing.T, clock func() time.Time) *app.Shares {
	t.Helper()
	s, err := app.NewShares(app.SharesDeps{Store: w.s, Log: w.log, Clock: clock, Rand: rand.Reader})
	if err != nil {
		t.Fatalf("NewShares: %v", err)
	}
	return s
}

// share makes a share link of the post id for bw, failing the test on an
// error.
func (w *shareWorld) share(t *testing.T, bw blogWriter, id account.PublicID) app.IssuedShare {
	t.Helper()
	issued, err := w.shares.Make(t.Context(), w.sess(t, bw), id)
	if err != nil {
		t.Fatalf("Make: %v", err)
	}
	return issued
}

// works reports whether the link tok shows the post id, failing the test
// on any error but *app.NotFoundError.
func (w *shareWorld) works(t *testing.T, shares *app.Shares, tok auth.Token, id account.PublicID) bool {
	t.Helper()
	got, err := shares.View(t.Context(), tok)
	if isNotFound(err) {
		return false
	}
	if err != nil {
		t.Fatalf("View: %v", err)
	}
	if got.PublicID != id {
		t.Fatalf("View shows the post %s, want %s", got.PublicID, id)
	}
	return true
}

// logOf returns the security log of user, newest first.
func (w *shareWorld) logOf(t *testing.T, user auth.UserID) []app.Event {
	t.Helper()
	events, err := w.log.List(t.Context(), user)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	return events
}

// localIn returns at as a datetime-local field gives it, in the zone of
// the blog of bw.
func (w *shareWorld) localIn(t *testing.T, bw blogWriter, at time.Time) string {
	t.Helper()
	var zone string
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT time_zone FROM blogs WHERE public_id = ?`,
		bw.blog.PublicID.String()).Scan(&zone); err != nil {
		t.Fatal(err)
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		t.Fatal(err)
	}
	return at.In(loc).Format("2006-01-02T15:04")
}

// TestShareOnlyDrafts: a draft gets a link, which works for 7 days; a
// scheduled or published post is a *ConflictError wrapping post.ErrNotDraft,
// and gets none.
func TestShareOnlyDrafts(t *testing.T) {
	t.Parallel()
	w := newShareWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	draft := w.create(t, alice, titled("Draft", "draft"), app.HowSave)
	issued := w.share(t, alice, draft)
	if want := w.now().Add(post.ShareLifetime); !issued.Expires.Equal(want) {
		t.Errorf("the link expires at %v, want %v, 7 days on", issued.Expires, want)
	}
	if !w.works(t, w.shares, issued.Token, draft) {
		t.Error("the draft's link does not work")
	}
	status, err := w.shares.Status(t.Context(), w.sess(t, alice), draft)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if at, ok := status.Expires(); !ok || !at.Equal(issued.Expires) {
		t.Errorf("Status = %v, %v; want the link, until %v", at, ok, issued.Expires)
	}

	published := w.create(t, alice, titled("Out", "published"), app.HowPublish)
	ed := text("scheduled")
	ed.Date = formDate(w.localIn(t, alice, w.now().Add(48*time.Hour)))
	scheduled := w.create(t, alice, ed, app.HowPublish)
	if r := w.row(t, scheduled); r.state != "scheduled" {
		t.Fatalf("the post is %s, want scheduled", r.state)
	}
	for name, id := range map[string]account.PublicID{"published": published, "scheduled": scheduled} {
		_, err := w.shares.Make(t.Context(), w.sess(t, alice), id)
		if !isConflict(err) || !errors.Is(err, post.ErrNotDraft) {
			t.Errorf("Make of a %s post: %v, want *app.ConflictError wrapping post.ErrNotDraft", name, err)
		}
		status, err := w.shares.Status(t.Context(), w.sess(t, alice), id)
		if _, ok := status.Expires(); err != nil || ok {
			t.Errorf("Status of a %s post: %v, %v; want no link", name, ok, err)
		}
	}
	if n := w.count(t, `SELECT count(*) FROM share_links`); n != 1 {
		t.Errorf("%d share links, want the draft's alone", n)
	}
}

// TestNewShareReplacesOld: a post has one link; making another stops the
// old one working.
func TestNewShareReplacesOld(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newShareWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, text("draft"), app.HowSave)
	old := w.share(t, alice, id)
	w.clock.set(w.now().Add(time.Minute))
	renewed := w.share(t, alice, id)
	if w.works(t, w.shares, old.Token, id) {
		t.Error("the old link still works")
	}
	if !w.works(t, w.shares, renewed.Token, id) {
		t.Error("the new link does not work")
	}
	if !renewed.Expires.After(old.Expires) {
		t.Errorf("the new link expires at %v, want 7 days from its making, after %v", renewed.Expires, old.Expires)
	}
	if n := w.count(t, `SELECT count(*) FROM share_links WHERE post_id = ?`, w.row(t, id).id); n != 1 {
		t.Errorf("%d share links of the post, want 1", n)
	}
}

// TestShareEnds: a link stops working when it is withdrawn, the post is
// published or scheduled, or deleted, and while its writer's account is
// turned off; it works again if the account is turned on before it
// expires; and a move to another blog keeps it.
func TestShareEnds(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newShareWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	second := w.secondBlog(t, alice, "second", "UTC")
	bob := w.writer(t, "bob", account.RoleUser)
	ctx := t.Context()
	turn := func(t *testing.T, on bool) {
		t.Helper()
		var err error
		if on {
			err = w.accounts.Enable(ctx, app.ByOperator{}, bob.acct.Username)
		} else {
			err = w.accounts.Disable(ctx, app.ByOperator{}, bob.acct.Username)
		}
		if err != nil {
			t.Fatalf("turning bob's account on (%v): %v", on, err)
		}
	}
	for _, tc := range []struct {
		name  string
		by    blogWriter
		end   func(t *testing.T, id account.PublicID, tok auth.Token)
		works bool
	}{
		{name: "withdrawn", by: alice, end: func(t *testing.T, id account.PublicID, _ auth.Token) {
			if err := w.shares.Withdraw(t.Context(), w.sess(t, alice), id); err != nil {
				t.Fatalf("Withdraw: %v", err)
			}
		}},
		{name: "published", by: alice, end: func(t *testing.T, id account.PublicID, _ auth.Token) {
			w.saved(t, alice, id, 1, text("draft"), app.HowPublish)
		}},
		{name: "published, then a draft again", by: alice, end: func(t *testing.T, id account.PublicID, _ auth.Token) {
			w.saved(t, alice, id, 1, text("draft"), app.HowPublish)
			w.saved(t, alice, id, 2, text("draft"), app.HowUnpublish)
		}},
		{name: "scheduled", by: alice, end: func(t *testing.T, id account.PublicID, _ auth.Token) {
			ed := text("draft")
			ed.Date = formDate(w.localIn(t, alice, w.now().Add(24*time.Hour)))
			w.saved(t, alice, id, 1, ed, app.HowPublish)
		}},
		{name: "deleted", by: alice, end: func(t *testing.T, id account.PublicID, _ auth.Token) {
			if err := w.posts.Delete(t.Context(), w.sess(t, alice), id); err != nil {
				t.Fatalf("Delete: %v", err)
			}
		}},
		{name: "writer turned off", by: bob, end: func(t *testing.T, _ account.PublicID, _ auth.Token) {
			turn(t, false)
			t.Cleanup(func() { turn(t, true) })
		}},
		{
			name: "writer turned on again before it expires", by: bob, works: true,
			end: func(t *testing.T, id account.PublicID, tok auth.Token) {
				turn(t, false)
				if w.works(t, w.shares, tok, id) {
					t.Error("the link works while its writer is turned off")
				}
				turn(t, true)
			},
		},
		{
			name: "moved to another blog", by: alice, works: true,
			end: func(t *testing.T, id account.PublicID, _ auth.Token) {
				w.saved(t, alice, id, 1, e2(text("draft"), second.PublicID), app.HowSave)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A fresh session: bob's ends when he is turned off.
			tc.by.value = renewWith(t, w.sessions, tc.by.acct.ID, auth.MethodPasswordTOTP, firefoxOnMac).Value
			id := w.create(t, tc.by, text("draft"), app.HowSave)
			issued := w.share(t, tc.by, id)
			tc.end(t, id, issued.Token)
			if got := w.works(t, w.shares, issued.Token, id); got != tc.works {
				t.Errorf("the link works: %v, want %v", got, tc.works)
			}
		})
	}
	// Bob's account is on: the link works again only before it expires.
	t.Run("writer turned on again after it expired", func(t *testing.T) {
		bob.value = renewWith(t, w.sessions, bob.acct.ID, auth.MethodPasswordTOTP, firefoxOnMac).Value
		id := w.create(t, bob, text("draft"), app.HowSave)
		issued := w.share(t, bob, id)
		turn(t, false)
		w.clock.set(issued.Expires)
		turn(t, true)
		if w.works(t, w.shares, issued.Token, id) {
			t.Error("the link works after it expired")
		}
	})
}

// TestShareExpires: a link works until 7 days after its making, and not
// from then on, read on the bubble's clock.
func TestShareExpires(t *testing.T) {
	t.Parallel()
	w := newShareWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, text("draft"), app.HowSave)
	synctest.Test(t, func(t *testing.T) {
		shares := w.newShares(t, time.Now)
		issued, err := shares.Make(t.Context(), w.sess(t, alice), id)
		if err != nil {
			t.Fatalf("Make: %v", err)
		}
		time.Sleep(post.ShareLifetime - time.Millisecond)
		if !w.works(t, shares, issued.Token, id) {
			t.Error("the link stopped working before its 7 days")
		}
		if st, err := shares.Status(t.Context(), w.sess(t, alice), id); err != nil {
			t.Fatalf("Status: %v", err)
		} else if _, ok := st.Expires(); !ok {
			t.Error("Status shows no link a millisecond before it expires")
		}
		time.Sleep(time.Millisecond)
		if w.works(t, shares, issued.Token, id) {
			t.Error("the link works once its 7 days have passed")
		}
		if st, err := shares.Status(t.Context(), w.sess(t, alice), id); err != nil {
			t.Fatalf("Status: %v", err)
		} else if at, ok := st.Expires(); ok {
			t.Errorf("Status shows the link that expired, until %v", at)
		}
	})
}

// TestShareStoresOnlyTheDigest: the database holds a link's SHA-256, and
// never the token; and the IssuedShare formats without it.
func TestShareStoresOnlyTheDigest(t *testing.T) {
	t.Parallel()
	w := newShareWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, text("draft"), app.HowSave)
	issued := w.share(t, alice, id)
	raw := issued.Token.Reveal()
	if len(raw) != 43 {
		t.Fatalf("the token is %d characters, want 43, 256 bits of base64url", len(raw))
	}
	var stored []byte
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT token_hash FROM share_links WHERE post_id = ?`,
		w.row(t, id).id).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	digest := issued.Token.Digest()
	if !bytes.Equal(stored, digest[:]) {
		t.Errorf("the stored hash is %x, want the token's SHA-256", stored)
	}
	parsed, ok := auth.ParseToken(raw)
	if !ok {
		t.Fatal("the token does not parse back")
	}
	decoded := parsed.Digest()
	if sum := sha256.Sum256(decodedBytes(t, raw)); !bytes.Equal(sum[:], decoded[:]) {
		t.Error("the digest is not the SHA-256 of the token's bytes")
	}
	wantNowhere(t, filepath.Dir(w.s.Path()), "the share link", []byte(raw), decodedBytes(t, raw))
	for _, shown := range []string{fmt.Sprint(issued), fmt.Sprintf("%+v", issued), fmt.Sprintf("%#v", issued)} {
		if strings.Contains(shown, raw) {
			t.Errorf("the IssuedShare formats as %q, holding its token", shown)
		}
	}
	var zero auth.Token
	if _, err := w.shares.View(t.Context(), zero); !isNotFound(err) {
		t.Errorf("View of the zero Token: %v, want *app.NotFoundError", err)
	}
}

// decodedBytes returns the 32 bytes the token spelt as raw holds.
func decodedBytes(t *testing.T, raw string) []byte {
	t.Helper()
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || len(b) != 32 {
		t.Fatalf("the token does not decode to 32 bytes: %v", err)
	}
	return b
}

// TestShareEventsRecorded: making and withdrawing a link each add an
// event to the writer's security log, from the writer's browser, with no
// detail: no title of the post, which a deleted post must leave nowhere.
// A withdrawal with no link records nothing.
func TestShareEventsRecorded(t *testing.T) {
	t.Parallel()
	w := newShareWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	const title = "A title only the post holds"
	id := w.create(t, alice, titled(title, "draft"), app.HowSave)
	before := len(w.logOf(t, alice.acct.ID))
	w.share(t, alice, id)
	if err := w.shares.Withdraw(t.Context(), w.sess(t, alice), id); err != nil {
		t.Fatalf("Withdraw: %v", err)
	}
	if err := w.shares.Withdraw(t.Context(), w.sess(t, alice), id); err != nil {
		t.Fatalf("Withdraw with no link: %v", err)
	}
	events := w.logOf(t, alice.acct.ID)
	if len(events) != before+2 {
		t.Fatalf("%d events, want %d: one made, one withdrawn", len(events), before+2)
	}
	kinds := []app.EventKind{events[0].Kind, events[1].Kind}
	if !slices.Equal(kinds, []app.EventKind{app.EventShareWithdrawn, app.EventShareMade}) {
		t.Errorf("the newest events are %v, want share-withdrawn, share-made", kinds)
	}
	for _, e := range events[:2] {
		if e.Actor != app.ActorAccount || e.Agent != firefoxOnMac || e.Detail != (app.EventDetail{}) {
			t.Errorf("%s is %+v, want by the account, from its browser, with no detail", e.Kind, e)
		}
	}
	rows, err := w.s.DB().QueryContext(t.Context(), `SELECT kind, coalesce(detail, ''), coalesce(method, ''),
		coalesce(factor, '') FROM security_events WHERE user_id = ? AND kind LIKE 'share-%'`, alice.acct.ID)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for rows.Next() {
		var kind, detail, method, factor string
		if err := rows.Scan(&kind, &detail, &method, &factor); err != nil {
			t.Fatal(errors.Join(err, rows.Close()))
		}
		n++
		if detail != "" || method != "" || factor != "" {
			t.Errorf("the %s row holds %q, %q, %q; want nothing beside its kind", kind, detail, method, factor)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("%d share rows in the security log, want 2", n)
	}
	// No column of any of the account's events holds the title, in any
	// form SQLite can read it as text.
	if leaked := count(t, w.s, `SELECT count(*) FROM security_events WHERE user_id = ? AND
		instr(CAST(kind AS TEXT) || coalesce(CAST(detail AS TEXT), '') || coalesce(CAST(method AS TEXT), '') ||
		coalesce(CAST(factor AS TEXT), '') || coalesce(CAST(actor AS TEXT), '') ||
		coalesce(CAST(agent_browser AS TEXT), '') || coalesce(CAST(agent_system AS TEXT), ''), ?) > 0`,
		alice.acct.ID, title); leaked != 0 {
		t.Errorf("%d of the account's events hold the post's title", leaked)
	}
}

// TestShareForeignIsMissing: every Shares method that names a post finds
// it through its owner: another writer's post, and no post, are the same
// *NotFoundError, a published one too; and no session, or one that may only
// enrol, is refused before anything is read.
func TestShareForeignIsMissing(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newShareWorld(t)
	bob := w.writer(t, "bob", account.RoleUser)
	draft := w.create(t, bob, text("bob's draft"), app.HowSave)
	published := w.create(t, bob, text("bob's post"), app.HowPublish)
	w.share(t, bob, draft)
	alice := w.writer(t, "alice", account.RoleUser)
	ada := w.writer(t, "ada", account.RoleAdmin)
	calls := map[string]func(app.Session, account.PublicID) error{
		"Make":     func(s app.Session, id account.PublicID) error { return second(w.shares.Make(t.Context(), s, id)) },
		"Withdraw": func(s app.Session, id account.PublicID) error { return w.shares.Withdraw(t.Context(), s, id) },
		"Status":   func(s app.Session, id account.PublicID) error { return second(w.shares.Status(t.Context(), s, id)) },
	}
	_, enrolling := w.newcomer(t, "nell", account.StateActive)
	for name, call := range calls {
		var first string
		for _, target := range []account.PublicID{draft, published} {
			for _, other := range []blogWriter{alice, ada} {
				err := call(w.sess(t, other), target)
				if !isNotFound(err) {
					t.Errorf("%s of bob's by %s: %v, want *app.NotFoundError", name, other.acct.Username, err)
					continue
				}
				if first == "" {
					first = err.Error()
				} else if err.Error() != first {
					t.Errorf("%s: %q, want the same error as every other, %q", name, err, first)
				}
			}
		}
		if err := call(w.sess(t, bob), newPublicID(t)); !isNotFound(err) || err.Error() != first {
			t.Errorf("%s of an ID nothing has: %v, want the same *app.NotFoundError", name, err)
		}
		if err := call(app.Session{}, draft); !isUnauthenticated(err) {
			t.Errorf("%s with no session: %v, want *app.UnauthenticatedError", name, err)
		}
		if err := call(w.session(t, enrolling), draft); !isForbidden(err) {
			t.Errorf("%s by a session that may only enrol: %v, want *app.ForbiddenError", name, err)
		}
	}
	if n := w.count(t, `SELECT count(*) FROM share_links`); n != 1 {
		t.Errorf("%d share links, want bob's own alone", n)
	}
	if got := w.logOf(t, alice.acct.ID); slices.ContainsFunc(got, func(e app.Event) bool {
		return e.Kind == app.EventShareMade || e.Kind == app.EventShareWithdrawn
	}) {
		t.Error("alice's log records a share link")
	}
}

// TestShareSweep: the sweep deletes the links that have expired, at their
// expiry or after, 500 a transaction, the first to expire first, and
// keeps the rest.
func TestShareSweep(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newShareWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, text("draft"), app.HowSave)
	now := w.now()
	const old = 1203
	exec(t, w.s, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
		INSERT INTO posts (public_id, blog_id, kind, state, slug, lang, dir, created_at, updated_at)
		SELECT 'old-' || i, blog_id, 'post', 'draft', '', 'en', 'auto', 1, 1 FROM n, (SELECT blog_id FROM posts LIMIT 1)`,
		old+1)
	// Old i expires old - i milliseconds before now; old-<old+1> at now.
	exec(t, w.s, `INSERT INTO share_links (post_id, token_hash, created_at, expires_at)
		SELECT id, randomblob(32), 1, ?1 - (?2 - CAST(substr(public_id, 5) AS INTEGER)) FROM posts
		WHERE public_id LIKE 'old-%'`, ms(now), old+1)
	kept := w.share(t, alice, id)
	exec(t, w.s, `CREATE TRIGGER refuse_one BEFORE DELETE ON share_links
		WHEN old.post_id = (SELECT id FROM posts WHERE public_id = 'old-501')
		BEGIN SELECT RAISE(ABORT, 'refused'); END`)
	if got, err := w.shares.Sweep(t.Context()); err == nil || got != 500 {
		t.Errorf("Sweep = %d, %v; want 500 and the refusal: 500 a transaction, the first to expire first", got, err)
	}
	exec(t, w.s, `DROP TRIGGER refuse_one`)
	if got, err := w.shares.Sweep(t.Context()); err != nil || got != old+1-500 {
		t.Errorf("Sweep = %d, %v; want %d: the rest, and the one that expires now", got, err, old+1-500)
	}
	if n := w.count(t, `SELECT count(*) FROM share_links`); n != 1 {
		t.Errorf("%d share links left, want the live one", n)
	}
	if !w.works(t, w.shares, kept.Token, id) {
		t.Error("the sweep ended the live link")
	}
	var zero *app.Shares
	if _, err := zero.Sweep(t.Context()); err == nil {
		t.Error("the nil Shares swept")
	}
}

// TestNewSharesRefusesMissing: NewShares names each dependency it is not
// given.
func TestNewSharesRefusesMissing(t *testing.T) {
	t.Parallel()
	_, err := app.NewShares(app.SharesDeps{})
	if err == nil {
		t.Fatal("NewShares took no dependencies")
	}
	for _, want := range []string{"store", "Log", "clock", "random source"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("NewShares' error %q does not name the %s", err, want)
		}
	}
}
