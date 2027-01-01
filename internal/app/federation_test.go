// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"database/sql"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/federation"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// fedWorld is a site's federation on a store of its own, served from base.
type fedWorld struct {
	s        *store.Store
	keys     *crypto.Keyring
	f        *app.Federation
	settings *app.Settings
	logs     *logBuffer
}

// newFedWorld returns the federation of a site served from base.
func newFedWorld(t *testing.T, base string) *fedWorld {
	t.Helper()
	return newFedWorldWith(t, base, nil)
}

// newFedWorldWith is newFedWorld with newKey making the actors' private
// keys, when it is not nil.
func newFedWorldWith(t *testing.T, base string, newKey func() (*rsa.PrivateKey, error)) *fedWorld {
	t.Helper()
	s, _ := newStore(t)
	keys, _ := newKeyring(t, s)
	w := &fedWorld{s: s, keys: keys, logs: &logBuffer{}}
	log := slog.New(slog.NewJSONHandler(w.logs, nil))
	clock := func() time.Time { return time.UnixMilli(1_800_000_000_000) }
	var err error
	w.f, err = app.NewFederation(app.FederationDeps{
		Store: s, Keyring: keys, Clock: clock, Rand: rand.Reader, Log: log, Base: baseURL(t, base), Mode: site.ModeMulti,
		NewKey: newKey,
	})
	if err != nil {
		t.Fatalf("NewFederation: %v", err)
	}
	if w.settings, err = app.NewSettings(s, clock, log, site.ModeMulti, baseURL(t, base)); err != nil {
		t.Fatalf("NewSettings: %v", err)
	}
	return w
}

// turnOn turns federation on, failing the test on an error.
func (w *fedWorld) turnOn(t *testing.T) {
	t.Helper()
	if _, err := w.f.Change(t.Context(), func(s *federation.Settings) error {
		s.Federation = site.On
		return nil
	}); err != nil {
		t.Fatalf("turn federation on: %v", err)
	}
}

// domain parses d, failing the test on an error.
func domain(t testing.TB, d string) federation.Domain {
	t.Helper()
	got, err := federation.ParseDomain(d)
	if err != nil {
		t.Fatalf("ParseDomain(%q): %v", d, err)
	}
	return got
}

// publicBlog stores an active account with a public blog named name.
func publicBlog(t *testing.T, s *store.Store, name string) writer {
	t.Helper()
	w := addWriter(t, s, name, account.RoleUser, 0)
	exec(t, s, `UPDATE blogs SET visibility = 'public' WHERE id = ?`, w.blog)
	return w
}

// remoteActor stores an account of the server host, and returns its ID.
func remoteActor(t *testing.T, s *store.Store, host, name string) int64 {
	t.Helper()
	key, ok := federation.HostKey(host)
	if !ok {
		t.Fatalf("HostKey(%q) is none", host)
	}
	iri := "https://" + host + "/users/" + name
	var id int64
	if err := s.DB().QueryRowContext(t.Context(), `INSERT INTO remote_actors (iri, host, host_key, handle, inbox, key_id,
		public_key, fetched_at, used_at) VALUES (?, ?, ?, ?, ?, ?, 'key', 1, 1) RETURNING id`, iri, host, key,
		"@"+name+"@"+host, iri+"/inbox", iri+"#main-key").Scan(&id); err != nil {
		t.Fatalf("store the account %s: %v", name, err)
	}
	return id
}

// follow stores a follow of the blog by the remote account.
func follow(t *testing.T, s *store.Store, blogID, actor int64) {
	t.Helper()
	exec(t, s, `INSERT INTO followers (public_id, blog_id, actor_id, follow_iri, created_at) VALUES (?, ?, ?, ?, 1)`,
		newPublicID(t).String(), blogID, actor, fmt.Sprintf("https://remote.example/follow/%d", actor))
}

// react stores a like and a boost of the post by the remote account.
func react(t *testing.T, s *store.Store, post, actor int64) {
	t.Helper()
	for _, kind := range []string{"like", "boost"} {
		exec(t, s, `INSERT INTO reactions (post_id, number, kind, actor_id, activity_iri, created_at) VALUES (?, 1, ?, ?, ?, 1)`,
			post, kind, actor, fmt.Sprintf("https://remote.example/%s/%d", kind, actor))
	}
}

// countOf returns the number a query that counts reads.
func countOf(t *testing.T, s *store.Store, query string, args ...any) int {
	t.Helper()
	var n int
	if err := s.DB().QueryRowContext(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

// TestTurningOnNeedsHTTPS: federation turns on at a site served over
// https from a name, and is refused, staying off, at one served from
// http, from an IP address or from a port, each refusal naming its rule.
func TestTurningOnNeedsHTTPS(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		base string
		want error
	}{
		{localBase, federation.ErrNeedsHTTPS},
		{"https://127.0.0.1", federation.ErrNeedsName},
		{"https://blog.example:8443", federation.ErrNeedsNoPort},
		{httpsBase, nil},
	} {
		t.Run(c.base, func(t *testing.T) {
			t.Parallel()
			w := newFedWorld(t, c.base)
			_, err := w.f.Change(t.Context(), func(s *federation.Settings) error {
				s.Federation = site.On
				return nil
			})
			got, gerr := w.f.Settings(t.Context())
			if gerr != nil {
				t.Fatal(gerr)
			}
			if c.want == nil {
				if err != nil || got.Federation != site.On {
					t.Fatalf("Change on at %s = %v, settings %+v; want on", c.base, err, got)
				}
				return
			}
			if !errors.Is(err, c.want) || got.Federation != site.Off {
				t.Fatalf("Change on at %s = %v, settings %+v; want %v and off", c.base, err, got, c.want)
			}
		})
	}
}

// TestChangeSavesAndKeepsTheOthers: Change saves what change leaves, the
// mode and the usage count with the switch, an error change returns
// changes nothing, and turning off, or changing the others, asks nothing
// of the site's address.
func TestChangeSavesAndKeepsTheOthers(t *testing.T) {
	t.Parallel()
	w := newFedWorld(t, httpsBase)
	ctx := t.Context()
	got, err := w.f.Settings(ctx)
	if err != nil || got != federation.DefaultSettings() {
		t.Fatalf("Settings on a new site = %+v, %v; want the defaults", got, err)
	}
	saved, err := w.f.Change(ctx, func(s *federation.Settings) error {
		s.Federation, s.Mode, s.Usage = site.On, federation.ModeAllowList, site.On
		return nil
	})
	want := federation.Settings{Federation: site.On, Mode: federation.ModeAllowList, Usage: site.On}
	if err != nil || saved != want {
		t.Fatalf("Change = %+v, %v; want %+v", saved, err, want)
	}
	boom := errors.New("boom")
	if _, err := w.f.Change(ctx, func(s *federation.Settings) error {
		s.Federation = site.Off
		return boom
	}); !errors.Is(err, boom) {
		t.Fatalf("Change = %v, want the error change returned", err)
	}
	if got, err := w.f.Settings(ctx); err != nil || got != want {
		t.Errorf("a refused Change left %+v, %v; want %+v", got, err, want)
	}
	if _, err := w.f.Change(ctx, func(s *federation.Settings) error {
		s.Federation = site.Switch(9)
		return nil
	}); err == nil {
		t.Errorf("Change to a switch that is none of its values did not fail")
	}
}

// TestMembersOnlyAndFederationExclude: with federation on, members-only
// reading cannot be turned on, and with members-only on, federation
// cannot be turned on, each refusal changing nothing.
func TestMembersOnlyAndFederationExclude(t *testing.T) {
	t.Parallel()
	t.Run("federation first", func(t *testing.T) {
		t.Parallel()
		w := newFedWorld(t, httpsBase)
		w.turnOn(t)
		_, err := w.settings.ChangeSite(t.Context(), site.ModeMulti, func(s *site.Settings) error {
			s.MembersOnly = site.On
			return nil
		})
		if !errors.Is(err, site.ErrMembersOnlyFederates) {
			t.Fatalf("members-only on while federation is on = %v, want ErrMembersOnlyFederates", err)
		}
		if got := siteNow(t.Context(), t, &signupWorld{settings: w.settings}); got.MembersOnly != site.Off {
			t.Errorf("the refused change left members-only %v", got.MembersOnly)
		}
	})
	t.Run("members-only first", func(t *testing.T) {
		t.Parallel()
		w := newFedWorld(t, httpsBase)
		setSwitches(t, &signupWorld{settings: w.settings}, site.ModeMulti, site.Off, site.Off, site.On)
		_, err := w.f.Change(t.Context(), func(s *federation.Settings) error {
			s.Federation = site.On
			return nil
		})
		if !errors.Is(err, federation.ErrMembersOnly) {
			t.Fatalf("federation on while members-only is on = %v, want ErrMembersOnly", err)
		}
		if got, err := w.f.Settings(t.Context()); err != nil || got.Federation != site.Off {
			t.Errorf("the refused change left federation %v, %v", got.Federation, err)
		}
	})
	t.Run("members-only off again with federation on", func(t *testing.T) {
		t.Parallel()
		w := newFedWorld(t, httpsBase)
		w.turnOn(t)
		if _, err := w.settings.ChangeSite(t.Context(), site.ModeMulti, func(s *site.Settings) error {
			s.Reader = site.On
			return nil
		}); err != nil {
			t.Fatalf("another site setting with federation on: %v", err)
		}
	})
}

// TestBlockRemovesFollowersAndReactions: blocking a domain lists it, and
// removes the follows, likes and boosts of its accounts, in every blog,
// leaving those of other servers.
func TestBlockRemovesFollowersAndReactions(t *testing.T) {
	t.Parallel()
	w := newFedWorld(t, httpsBase)
	ctx := t.Context()
	alice, bob := publicBlog(t, w.s, "alice"), publicBlog(t, w.s, "bob")
	post := addPost(t, w.s, alice)
	untouched := addPost(t, w.s, bob)
	bad1, bad2 := remoteActor(t, w.s, "bad.example", "one"), remoteActor(t, w.s, "bad.example", "two")
	good := remoteActor(t, w.s, "good.example", "one")
	for _, a := range []int64{bad1, bad2, good} {
		follow(t, w.s, alice.blog, a)
		react(t, w.s, post, a)
	}
	follow(t, w.s, bob.blog, bad1)
	react(t, w.s, untouched, good)
	exec(t, w.s, `UPDATE posts SET counts_changed_at = 5`)

	removed, err := w.f.Block(ctx, app.ByOperator{}, domain(t, "bad.example"))
	if err != nil || removed != 3 {
		t.Fatalf("Block = %d, %v; want 3 followers removed", removed, err)
	}
	if n := countOf(t, w.s, `SELECT count(*) FROM followers`); n != 1 {
		t.Errorf("%d follows left, want the one of good.example", n)
	}
	if n := countOf(t, w.s, `SELECT count(*) FROM reactions WHERE actor_id = ?`, good); n != 4 {
		t.Errorf("%d of good.example's reactions left, want 4", n)
	}
	if n := countOf(t, w.s, `SELECT count(*) FROM reactions`); n != 4 {
		t.Errorf("%d reactions left, want only good.example's 4", n)
	}
	// The post whose reactions went records that its counts changed, so its
	// page's Last-Modified moves; the other post's stays.
	for id, want := range map[int64]int64{post: 1_800_000_000_000, untouched: 5} {
		if got := countOf(t, w.s, `SELECT counts_changed_at FROM posts WHERE id = ?`, id); int64(got) != want {
			t.Errorf("post %d's counts changed at %d, want %d", id, got, want)
		}
	}
	lists, err := w.f.Lists(ctx)
	if err != nil || lists.Admit("bad.example", federation.ModeOpen) != federation.Blocked ||
		lists.Admit("good.example", federation.ModeOpen) != federation.Admitted {
		t.Errorf("Lists after Block = %+v, %v; want bad.example blocked and good.example admitted", lists, err)
	}
	// Blocking again lists nothing twice, and finds nothing more to remove.
	if removed, err := w.f.Block(ctx, app.ByOperator{}, domain(t, "bad.example")); err != nil || removed != 0 {
		t.Errorf("Block again = %d, %v; want 0", removed, err)
	}
	if n := countOf(t, w.s, `SELECT count(*) FROM federation_domains WHERE list = 'block'`); n != 1 {
		t.Errorf("%d domains blocked, want 1", n)
	}
}

// TestBlockRemovesInBatches: a block removes the follows of more accounts
// than one statement takes, all in the one call.
func TestBlockRemovesInBatches(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newFedWorld(t, httpsBase)
	alice := publicBlog(t, w.s, "alice")
	exec(t, w.s, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 1200)
		INSERT INTO remote_actors (iri, host, host_key, handle, inbox, key_id, public_key, fetched_at, used_at)
		SELECT 'https://bulk.example/u/' || i, 'bulk.example', 'example.bulk.', '@u@bulk.example', 'https://bulk.example/i',
			'https://bulk.example/u/' || i || '#k', 'key', 1, 1 FROM n`)
	exec(t, w.s, `INSERT INTO followers (public_id, blog_id, actor_id, follow_iri, created_at)
		SELECT 'f' || id, ?, id, 'https://remote.example/f/' || id, 1 FROM remote_actors`, alice.blog)
	removed, err := w.f.Block(t.Context(), app.ByOperator{}, domain(t, "bulk.example"))
	if err != nil || removed != 1200 {
		t.Fatalf("Block = %d, %v; want 1200", removed, err)
	}
}

// TestBlockCoversSubdomains: blocking b.example removes the followers of
// a.b.example, and of b.example itself, and none of ab.example's.
func TestBlockCoversSubdomains(t *testing.T) {
	t.Parallel()
	w := newFedWorld(t, httpsBase)
	alice := publicBlog(t, w.s, "alice")
	hosts := map[string]int64{}
	for _, h := range []string{"b.example", "a.b.example", "ab.example", "example", "b.example.org"} {
		hosts[h] = remoteActor(t, w.s, h, "u")
		follow(t, w.s, alice.blog, hosts[h])
	}
	removed, err := w.f.Block(t.Context(), app.ByOperator{}, domain(t, "b.example"))
	if err != nil || removed != 2 {
		t.Fatalf("Block = %d, %v; want 2", removed, err)
	}
	for h, id := range hosts {
		left := countOf(t, w.s, `SELECT count(*) FROM followers WHERE actor_id = ?`, id)
		covered := h == "b.example" || h == "a.b.example"
		if covered && left != 0 || !covered && left != 1 {
			t.Errorf("the followers of %s left: %d, want covered=%t to be removed", h, left, covered)
		}
	}
}

// TestListsAreCapped: the two lists hold federation.MaxListed domains
// together; a new domain is refused beyond it, on either list, and one
// that is listed already is not.
func TestListsAreCapped(t *testing.T) {
	t.Parallel()
	w := newFedWorld(t, httpsBase)
	ctx := t.Context()
	exec(t, w.s, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
		INSERT INTO federation_domains (domain, list, added_at)
		SELECT 'd' || i || '.example', CASE WHEN i % 2 = 0 THEN 'block' ELSE 'allow' END, 1 FROM n`, federation.MaxListed)
	if _, err := w.f.Block(ctx, app.ByOperator{}, domain(t, "new.example")); !errors.Is(err, app.ErrListFull) {
		t.Errorf("Block on full lists = %v, want ErrListFull", err)
	}
	if _, err := w.f.Allow(ctx, app.ByOperator{}, domain(t, "new.example")); !errors.Is(err, app.ErrListFull) {
		t.Errorf("Allow on full lists = %v, want ErrListFull", err)
	}
	if n := countOf(t, w.s, `SELECT count(*) FROM federation_domains WHERE domain = 'new.example'`); n != 0 {
		t.Errorf("a refused domain was listed %d times", n)
	}
	if changed, err := w.f.Allow(ctx, app.ByOperator{}, domain(t, "d1.example")); err != nil || changed {
		t.Errorf("Allow of a listed domain = %v, %v; want no change", changed, err)
	}
	if _, err := w.f.Block(ctx, app.ByOperator{}, domain(t, "d1.example")); !errors.Is(err, app.ErrListFull) {
		t.Errorf("Block of a domain that is only allowed, on full lists = %v, want ErrListFull", err)
	}
	blocked, allowed, err := w.f.Listed(ctx)
	if err != nil || len(blocked)+len(allowed) != federation.MaxListed {
		t.Fatalf("Listed = %d + %d domains, %v; want %d together", len(blocked), len(allowed), err, federation.MaxListed)
	}
	if changed, err := w.f.Unblock(ctx, app.ByOperator{}, domain(t, "d2.example")); err != nil || !changed {
		t.Fatalf("Unblock = %v, %v", changed, err)
	}
	if changed, err := w.f.Allow(ctx, app.ByOperator{}, domain(t, "new.example")); err != nil || !changed {
		t.Errorf("Allow once there is room = %v, %v; want it listed", changed, err)
	}
}

// TestListsChange: each of the four reports whether it changed anything,
// and Lists admits as the allow-list mode says.
func TestListsChange(t *testing.T) {
	t.Parallel()
	w := newFedWorld(t, httpsBase)
	ctx := t.Context()
	d := domain(t, "friend.example")
	for step, c := range []struct {
		name string
		do   func() (bool, error)
		want bool
	}{
		{"Allow", func() (bool, error) { return w.f.Allow(ctx, app.ByOperator{}, d) }, true},
		{"Allow again", func() (bool, error) { return w.f.Allow(ctx, app.ByOperator{}, d) }, false},
		{"Unblock when not blocked", func() (bool, error) { return w.f.Unblock(ctx, app.ByOperator{}, d) }, false},
		{"Disallow", func() (bool, error) { return w.f.Disallow(ctx, app.ByOperator{}, d) }, true},
		{"Disallow again", func() (bool, error) { return w.f.Disallow(ctx, app.ByOperator{}, d) }, false},
	} {
		if got, err := c.do(); err != nil || got != c.want {
			t.Errorf("step %d, %s = %v, %v; want %v", step, c.name, got, err, c.want)
		}
	}
	if _, err := w.f.Allow(ctx, app.ByOperator{}, d); err != nil {
		t.Fatal(err)
	}
	lists, err := w.f.Lists(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := lists.Admit("friend.example", federation.ModeAllowList); got != federation.Admitted {
		t.Errorf("an allowed server in allow-list mode: %v", got)
	}
	if got := lists.Admit("other.example", federation.ModeAllowList); got != federation.NotListed {
		t.Errorf("an unlisted server in allow-list mode: %v", got)
	}
	if _, err := w.f.Block(ctx, app.ByOperator{}, d); err != nil {
		t.Fatal(err)
	}
	if lists, err = w.f.Lists(ctx); err != nil || lists.Admit("friend.example", federation.ModeAllowList) != federation.Blocked {
		t.Errorf("a server on both lists is not blocked: %v", err)
	}
	if changed, err := w.f.Unblock(ctx, app.ByOperator{}, d); err != nil || !changed {
		t.Errorf("Unblock = %v, %v; want it unblocked", changed, err)
	}
}

// TestFederatingFollowsTheRule: a blog federates while federation is on,
// it is public, its writer's account is active, and it is not suspended:
// a hidden blog federates.
func TestFederatingFollowsTheRule(t *testing.T) {
	t.Parallel()
	w := newFedWorld(t, httpsBase)
	ctx := t.Context()
	alice := publicBlog(t, w.s, "alice")
	quiet := addWriter(t, w.s, "quiet", account.RoleUser, 0)
	check := func(b int64, want bool, when string) {
		t.Helper()
		if got, err := w.f.Federating(ctx, blog.ID(b)); err != nil || got != want {
			t.Errorf("Federating %s = %v, %v; want %v", when, got, err, want)
		}
	}
	check(alice.blog, false, "with federation off")
	w.turnOn(t)
	check(alice.blog, true, "a public blog, federation on")
	check(quiet.blog, false, "an unlisted blog")
	check(alice.blog+1000, false, "a blog that does not exist")
	exec(t, w.s, `UPDATE blogs SET standing = 'hidden' WHERE id = ?`, alice.blog)
	check(alice.blog, true, "a hidden blog")
	exec(t, w.s, `UPDATE blogs SET standing = 'suspended' WHERE id = ?`, alice.blog)
	check(alice.blog, false, "a suspended blog")
	exec(t, w.s, `UPDATE blogs SET standing = 'normal' WHERE id = ?`, alice.blog)
	exec(t, w.s, `UPDATE users SET state = 'disabled' WHERE id = ?`, alice.user)
	check(alice.blog, false, "a blog of a disabled account")
}

// TestStatus: the status counts the blogs on the fediverse, the followers
// and the servers they are on, the domains on each list, and the failing
// servers, whose number is the true one when more are named than it
// lists; the blogs are none while federation is off.
func TestStatus(t *testing.T) {
	t.Parallel()
	w := newFedWorld(t, httpsBase)
	ctx := t.Context()
	alice := publicBlog(t, w.s, "alice")
	addWriter(t, w.s, "quiet", account.RoleUser, 0)
	a1, a2 := remoteActor(t, w.s, "a.example", "u"), remoteActor(t, w.s, "a.example", "v")
	b := remoteActor(t, w.s, "b.example", "u")
	for _, id := range []int64{a1, a2, b} {
		follow(t, w.s, alice.blog, id)
	}
	exec(t, w.s, `INSERT INTO remote_hosts (host, failing_since, failing_days, last_failed_day) VALUES
		('slow.example', 2000, 1, 0), ('old.example', 1000, 1, 0), ('fine.example', NULL, NULL, NULL)`)
	exec(t, w.s, `INSERT INTO federation_domains (domain, list, added_at) VALUES ('x.example', 'block', 1),
		('y.example', 'block', 1), ('z.example', 'allow', 1)`)
	off, err := w.f.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if off.Settings.Federation != site.Off || off.Blogs != 0 {
		t.Errorf("Status with federation off = %+v, want no blogs on the fediverse", off)
	}
	w.turnOn(t)
	got, err := w.f.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.Settings.Federation != site.On || got.Blogs != 1 || got.Followers != 3 || got.FollowerServers != 2 ||
		got.Blocked != 2 || got.Allowed != 1 || got.FailingTotal != 2 {
		t.Errorf("Status = %+v, want on, 1 blog, 3 followers on 2 servers, 2 blocked, 1 allowed, 2 failing", got)
	}
	exec(t, w.s, `UPDATE blogs SET standing = 'suspended' WHERE id = ?`, alice.blog)
	if suspended, err := w.f.Status(ctx); err != nil || suspended.Blogs != 0 {
		t.Errorf("Status with the one public blog suspended = %d blogs, %v; want none", suspended.Blogs, err)
	}
	if len(got.Failing) != 2 || got.Failing[0].Host != "old.example" || got.Failing[1].Host != "slow.example" ||
		!got.Failing[0].Since.Equal(time.UnixMilli(1000)) {
		t.Errorf("Failing = %+v, want old.example then slow.example", got.Failing)
	}
	exec(t, w.s, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 300)
		INSERT INTO remote_hosts (host, failing_since, failing_days, last_failed_day) SELECT 'h' || i || '.example', 5000 + i, 1, 0 FROM n`)
	many, err := w.f.Status(ctx)
	if err != nil || many.FailingTotal != 302 || len(many.Failing) != app.StatusHosts {
		t.Errorf("Status with 302 failing = %d failing, %d named, %v; want 302 and %d named", many.FailingTotal,
			len(many.Failing), err, app.StatusHosts)
	}
}

// actorRows returns how many rows local_actors holds for the actor public.
func actorRows(t *testing.T, s *store.Store, public string) int {
	t.Helper()
	return countOf(t, s, `SELECT count(*) FROM local_actors WHERE public_id = ?`, public)
}

// TestKeyIsMadeOnceUnderRace: two requests at once for the key of a blog
// that has none, with no row and with a row that holds no key, make one
// row and one key, and both get it.
func TestKeyIsMadeOnceUnderRace(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		row  bool
	}{{"no row", false}, {"a row with no key", true}} {
		t.Run(c.name, func(t *testing.T) {
			w := newFedWorld(t, httpsBase)
			alice := publicBlog(t, w.s, "alice")
			var actor int64
			if c.row {
				exec(t, w.s, `INSERT INTO local_actors (public_id, blog_id, made_at) VALUES (?, ?, 1)`,
					alice.blogPublic.String(), alice.blog)
				actor = countOfID(t, w.s, alice.blogPublic.String())
			}
			synctest.Test(t, func(t *testing.T) {
				var wg sync.WaitGroup
				got := make([]app.ActorKey, 2)
				errs := make([]error, 2)
				for i := range got {
					wg.Go(func() {
						if c.row && i == 1 {
							got[i], errs[i] = w.f.ActorKey(t.Context(), actor)
							return
						}
						got[i], errs[i] = w.f.BlogKey(t.Context(), blog.ID(alice.blog))
					})
				}
				wg.Wait()
				for i, err := range errs {
					if err != nil {
						t.Fatalf("request %d: %v", i, err)
					}
				}
				if got[0].PEM == "" || got[0].PEM != got[1].PEM || got[0].ID != got[1].ID || got[0].KeyID != got[1].KeyID {
					t.Errorf("the two requests got different keys: %q and %q", got[0].PEM, got[1].PEM)
				}
			})
			if n := actorRows(t, w.s, alice.blogPublic.String()); n != 1 {
				t.Errorf("%d actor rows, want 1", n)
			}
			wantLogged(t, w.logs, "a fediverse key was made", "INFO", 1, "")
		})
	}
}

// countOfID returns the row ID of the actor public.
func countOfID(t *testing.T, s *store.Store, public string) int64 {
	t.Helper()
	var id int64
	if err := s.DB().QueryRowContext(t.Context(), `SELECT id FROM local_actors WHERE public_id = ?`, public).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// TestKeyIsSealed: the column never holds the key's bytes, in either
// encoding; it opens only at its own row; and the key it opens to is the
// one that signs and the one the public PEM names.
func TestKeyIsSealed(t *testing.T) {
	t.Parallel()
	w := newFedWorld(t, httpsBase)
	ctx := t.Context()
	alice, bob := publicBlog(t, w.s, "alice"), publicBlog(t, w.s, "bob")
	key, err := w.f.BlogKey(ctx, blog.ID(alice.blog))
	if err != nil {
		t.Fatal(err)
	}
	other, err := w.f.BlogKey(ctx, blog.ID(bob.blog))
	if err != nil {
		t.Fatal(err)
	}
	var sealed []byte
	var stored string
	if err := w.s.DB().QueryRowContext(ctx, `SELECT private_key, public_key FROM local_actors WHERE id = ?`, key.ID).
		Scan(&sealed, &stored); err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key.Signer.Private)
	if err != nil {
		t.Fatal(err)
	}
	pkcs1 := x509.MarshalPKCS1PrivateKey(key.Signer.Private)
	for what, plain := range map[string][]byte{"PKCS #8": der, "PKCS #1": pkcs1, "the exponent": key.Signer.Private.D.Bytes()} {
		if bytes.Contains(sealed, plain[:min(len(plain), 64)]) {
			t.Errorf("the private_key column holds the key's bytes, as %s", what)
		}
	}
	if bytes.Contains(sealed, []byte("PRIVATE KEY")) {
		t.Errorf("the private_key column holds a PEM")
	}
	opened, err := w.keys.Open(sealed, app.FederationKeyField().Assoc(key.ID))
	if err != nil || !bytes.Equal(opened, der) {
		t.Errorf("the column does not open at its own row to the key: %v", err)
	}
	if _, err := w.keys.Open(sealed, app.FederationKeyField().Assoc(other.ID)); err == nil {
		t.Errorf("the column opened at another actor's row")
	}
	if key.PEM != stored {
		t.Errorf("the key's PEM is not the stored public key")
	}
	block, _ := pem.Decode([]byte(key.PEM))
	if block == nil || block.Type != "PUBLIC KEY" {
		t.Fatalf("the public key is not a PUBLIC KEY block: %q", key.PEM)
	}
	pub, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil || !key.Signer.Private.PublicKey.Equal(pub) {
		t.Errorf("the public PEM is not the signer's public half: %v", err)
	}
	if key.Signer.Private.N.BitLen() != 3072 {
		t.Errorf("the key has %d bits, want 3072", key.Signer.Private.N.BitLen())
	}
	if want := httpsBase + "/users/" + alice.blogPublic.String() + "#main-key"; key.KeyID != want || key.Signer.ID != want {
		t.Errorf("key ID = %q, signer ID = %q; want %q", key.KeyID, key.Signer.ID, want)
	}
	// A second read opens the same key, with no new one made.
	again, err := w.f.BlogKey(ctx, blog.ID(alice.blog))
	if err != nil || again.PEM != key.PEM || !again.Signer.Private.Equal(key.Signer.Private) {
		t.Errorf("the second read of the key = %v; want the same key", err)
	}
	// The log tells of each key made, and holds none.
	log := w.logs.String()
	wantLogged(t, w.logs, "a fediverse key was made", "INFO", 2, "")
	if strings.Contains(log, "PUBLIC KEY") || strings.Contains(log, "PRIVATE KEY") || strings.Contains(log, "alice") {
		t.Errorf("the log holds a key or a name:\n%s", log)
	}
	if !strings.Contains(log, alice.blogPublic.String()) {
		t.Errorf("the log does not name the blog by its public ID:\n%s", log)
	}
}

// TestSiteKey: the site's own actor has a key, at its own address, made
// once, and rotated like a blog's.
func TestSiteKey(t *testing.T) {
	t.Parallel()
	w := newFedWorld(t, httpsBase)
	ctx := t.Context()
	key, err := w.f.SiteKey(ctx)
	if err != nil || key.KeyID != httpsBase+"/actor#main-key" {
		t.Fatalf("SiteKey = %q, %v; want the site actor's key", key.KeyID, err)
	}
	if again, err := w.f.SiteKey(ctx); err != nil || again.PEM != key.PEM {
		t.Errorf("SiteKey again = %v, %v; want the same key", again.PEM == key.PEM, err)
	}
	if err := w.f.RotateSiteKey(ctx); err != nil {
		t.Fatal(err)
	}
	if rotated, err := w.f.SiteKey(ctx); err != nil || rotated.PEM == key.PEM || rotated.KeyID != key.KeyID {
		t.Errorf("SiteKey after RotateSiteKey = %v; want a new key at the same address", err)
	}
	wantLogged(t, w.logs, "a fediverse key was made", "INFO", 2, "")
}

// TestRotateKeyChangesTheKey: a rotation gives the blog a new key at the
// same address, notes when, and is refused for a blog that is not on the
// fediverse and for one that does not exist; a blog that had no key gets
// its first.
func TestRotateKeyChangesTheKey(t *testing.T) {
	t.Parallel()
	w := newFedWorld(t, httpsBase)
	ctx := t.Context()
	w.turnOn(t)
	alice, quiet := publicBlog(t, w.s, "alice"), addWriter(t, w.s, "quiet", account.RoleUser, 0)
	old, err := w.f.BlogKey(ctx, blog.ID(alice.blog))
	if err != nil {
		t.Fatal(err)
	}
	if err := w.f.RotateKey(ctx, &queuedJobs{}, blog.ID(alice.blog)); err != nil {
		t.Fatal(err)
	}
	now, err := w.f.BlogKey(ctx, blog.ID(alice.blog))
	if err != nil {
		t.Fatal(err)
	}
	if now.PEM == old.PEM || now.Signer.Private.Equal(old.Signer.Private) || now.ID != old.ID || now.KeyID != old.KeyID {
		t.Errorf("after RotateKey: a new key at the same row and address is wanted")
	}
	if byRow, err := w.f.ActorKey(ctx, old.ID); err != nil || byRow.PEM != now.PEM {
		t.Errorf("ActorKey by row after RotateKey = %v; want the new key", err)
	}
	var rotated sql.NullInt64
	if err := w.s.DB().QueryRowContext(ctx, `SELECT rotated_at FROM local_actors WHERE id = ?`, old.ID).Scan(&rotated); err != nil ||
		!rotated.Valid {
		t.Errorf("rotated_at after RotateKey = %v, %v; want a time", rotated, err)
	}
	for name, id := range map[string]int64{"an unlisted blog": quiet.blog, "no blog": alice.blog + 1000} {
		if err := w.f.RotateKey(ctx, &queuedJobs{}, blog.ID(id)); !errors.Is(err, app.ErrNotOnFediverse) {
			t.Errorf("RotateKey for %s = %v, want ErrNotOnFediverse", name, err)
		}
	}
	if n := actorRows(t, w.s, quiet.blogPublic.String()); n != 0 {
		t.Errorf("a refused rotation made %d actor rows", n)
	}
	bob := publicBlog(t, w.s, "bob")
	if err := w.f.RotateKey(ctx, &queuedJobs{}, blog.ID(bob.blog)); err != nil {
		t.Fatalf("RotateKey of a blog with no key: %v", err)
	}
	if k, err := w.f.BlogKey(ctx, blog.ID(bob.blog)); err != nil || k.PEM == "" {
		t.Errorf("the first key of a blog rotated before it had one = %v", err)
	}
}

// TestActorKeyOfADepartedActor: a departed actor still signs while it
// holds its key, as a row with no blog, and has none to give once the key
// is erased; an unknown row has none either.
func TestActorKeyOfADepartedActor(t *testing.T) {
	t.Parallel()
	w := newFedWorld(t, httpsBase)
	ctx := t.Context()
	alice := publicBlog(t, w.s, "alice")
	key, err := w.f.BlogKey(ctx, blog.ID(alice.blog))
	if err != nil {
		t.Fatal(err)
	}
	exec(t, w.s, `UPDATE local_actors SET departed_at = 5, blog_id = NULL WHERE id = ?`, key.ID)
	if got, err := w.f.ActorKey(ctx, key.ID); err != nil || got.PEM != key.PEM {
		t.Errorf("ActorKey of a departed actor with its key = %v; want the key", err)
	}
	exec(t, w.s, `UPDATE local_actors SET public_key = NULL, private_key = NULL WHERE id = ?`, key.ID)
	if _, err := w.f.ActorKey(ctx, key.ID); !errors.Is(err, app.ErrActorGone) {
		t.Errorf("ActorKey of a departed actor with no key = %v, want ErrActorGone", err)
	}
	if _, err := w.f.ActorKey(ctx, 99999); !errors.Is(err, app.ErrActorGone) {
		t.Errorf("ActorKey of no actor = %v, want ErrActorGone", err)
	}
	if n := countOf(t, w.s, `SELECT count(*) FROM local_actors WHERE id = 99999`); n != 0 {
		t.Errorf("ActorKey of no actor made a row")
	}
}

// TestKeysNeedAnAddress: at a site that is not at an https name, whose
// actors have no addresses, no key is made.
func TestKeysNeedAnAddress(t *testing.T) {
	t.Parallel()
	w := newFedWorld(t, localBase)
	alice := publicBlog(t, w.s, "alice")
	if _, err := w.f.BlogKey(t.Context(), blog.ID(alice.blog)); !errors.Is(err, federation.ErrOrigin) {
		t.Errorf("BlogKey at an http site = %v, want ErrOrigin", err)
	}
	if n := actorRows(t, w.s, alice.blogPublic.String()); n != 0 {
		t.Errorf("a refused key made %d actor rows", n)
	}
}

// TestNewFederationNeedsEverything: each missing dependency is named.
func TestNewFederationNeedsEverything(t *testing.T) {
	t.Parallel()
	_, err := app.NewFederation(app.FederationDeps{})
	if err == nil {
		t.Fatal("NewFederation with nothing succeeded")
	}
	for _, want := range []string{"store", "keyring", "clock", "random source", "logger", "base URL"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error does not name the %s: %v", want, err)
		}
	}
	var zero *app.Federation
	if _, err := zero.Settings(t.Context()); err == nil {
		t.Errorf("a nil Federation read the settings")
	}
}

// freshKeys returns n RSA keys, made once, for a test that has Federation
// make its actors' keys from them, one after another, so that each key is
// a different one.
func freshKeys(t *testing.T, n int) func() (*rsa.PrivateKey, error) {
	t.Helper()
	keys := make([]*rsa.PrivateKey, n)
	for i := range keys {
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatal(err)
		}
		keys[i] = k
	}
	var mu sync.Mutex
	return func() (*rsa.PrivateKey, error) {
		mu.Lock()
		defer mu.Unlock()
		if len(keys) == 0 {
			return nil, errors.New("no more test keys")
		}
		k := keys[0]
		keys = keys[1:]
		return k, nil
	}
}

// TestKeyIsNotMadeInsideAWriteTransaction: while a key is being made, by
// first use or by rotation, another write to the database goes through at
// once, so no write transaction is held open for the making. The test's
// key maker is asked for the key and, in its place, writes through the
// store with a short deadline: it fails when the write lock is held.
func TestKeyIsNotMadeInsideAWriteTransaction(t *testing.T) {
	t.Parallel()
	var w *fedWorld
	var mu sync.Mutex
	var blocked []error
	keys := freshKeys(t, 4)
	newKey := func() (*rsa.PrivateKey, error) {
		ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
		defer cancel()
		err := w.s.InTx(ctx, func(q *storedb.Queries) error {
			_, err := q.SetFederatedMode(ctx, "multi")
			return err
		})
		mu.Lock()
		blocked = append(blocked, err)
		mu.Unlock()
		return keys()
	}
	w = newFedWorldWith(t, httpsBase, newKey)
	w.turnOn(t)
	ctx := t.Context()
	alice := publicBlog(t, w.s, "alice")
	if _, err := w.f.BlogKey(ctx, blog.ID(alice.blog)); err != nil {
		t.Fatalf("BlogKey: %v", err)
	}
	if err := w.f.RotateKey(ctx, &queuedJobs{}, blog.ID(alice.blog)); err != nil {
		t.Fatalf("RotateKey: %v", err)
	}
	if err := w.f.RotateSiteKey(ctx); err != nil {
		t.Fatalf("RotateSiteKey: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(blocked) != 3 {
		t.Fatalf("the key maker was asked %d times, want 3", len(blocked))
	}
	for i, err := range blocked {
		if err != nil {
			t.Errorf("key %d: a write made while the key was made failed: %v", i+1, err)
		}
	}
}

// TestPublicKeyNeverOpensThePrivateKey: the public half of a key is read,
// and made when it is not there yet, without opening the sealed private
// key: with the column overwritten by bytes that open to nothing, the
// public reads still answer, and a read for signing does not.
func TestPublicKeyNeverOpensThePrivateKey(t *testing.T) {
	t.Parallel()
	w := newFedWorldWith(t, httpsBase, freshKeys(t, 3))
	ctx := t.Context()
	alice, bob := publicBlog(t, w.s, "alice"), publicBlog(t, w.s, "bob")
	first, err := w.f.BlogPublicKey(ctx, blog.ID(alice.blog))
	if err != nil || first.PEM == "" || first.ID == 0 ||
		first.KeyID != httpsBase+"/users/"+alice.blogPublic.String()+"#main-key" {
		t.Fatalf("BlogPublicKey = %+v, %v; want a key at the blog's address", first, err)
	}
	site, err := w.f.SitePublicKey(ctx)
	if err != nil || site.KeyID != httpsBase+"/actor#main-key" || site.PEM == "" {
		t.Fatalf("SitePublicKey = %+v, %v", site, err)
	}
	signing, err := w.f.BlogKey(ctx, blog.ID(bob.blog))
	if err != nil {
		t.Fatal(err)
	}
	exec(t, w.s, `UPDATE local_actors SET private_key = x'00ff00ff'`)
	if got, err := w.f.BlogPublicKey(ctx, blog.ID(alice.blog)); err != nil || got != first {
		t.Errorf("BlogPublicKey with an unopenable private key = %+v, %v; want %+v", got, err, first)
	}
	if got, err := w.f.SitePublicKey(ctx); err != nil || got != site {
		t.Errorf("SitePublicKey with an unopenable private key = %+v, %v; want %+v", got, err, site)
	}
	if got, err := w.f.PublicKey(ctx, signing.ID); err != nil || got.PEM != signing.PEM || got.KeyID != signing.KeyID {
		t.Errorf("PublicKey by row = %+v, %v; want the key's public half", got, err)
	}
	if _, err := w.f.ActorKey(ctx, signing.ID); err == nil {
		t.Errorf("ActorKey opened a private key that cannot be opened")
	}
}
