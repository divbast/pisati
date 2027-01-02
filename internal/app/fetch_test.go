// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pisati-platform/pisati/internal/activitypub"
	"github.com/pisati-platform/pisati/internal/activitypub/httpsig"
	"github.com/pisati-platform/pisati/internal/activitypub/webfinger"
	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/federation"
	"github.com/pisati-platform/pisati/internal/fedtest"
	"github.com/pisati-platform/pisati/internal/outbound"
)

// netLog records the names a fetcher's clients looked up and the addresses
// they connected to.
type netLog struct {
	mu        sync.Mutex
	lookups   []string
	connected []netip.AddrPort
}

func (n *netLog) seen() ([]string, []netip.AddrPort) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.lookups), slices.Clone(n.connected)
}

// fetching is a site's federation, turned on unless off is set, with a
// Fetcher that reaches a fake fediverse.
type fetching struct {
	w       *fedWorld
	fed     *fedtest.Fediverse
	fetcher *app.Fetcher
	net     *netLog
}

// fetchSetup is how newFetching builds its world: extra names the
// fetcher's clients resolve, beyond the fediverse's, and whether
// federation stays off.
type fetchSetup struct {
	names map[string]netip.Addr
	off   bool
}

// newFedWorldForFetch returns a federation for the site
// https://pisati.example whose site key is made from a 2,048-bit key made
// at once. Call it outside a synctest bubble: it opens the store.
func newFedWorldForFetch(t *testing.T) *fedWorld {
	t.Helper()
	return newFedWorldWith(t, "https://pisati.example", freshKeys(t, 1))
}

// newFetching returns a fetcher on w reaching a fediverse of hosts. It
// may run inside a synctest bubble.
func newFetching(t *testing.T, w *fedWorld, setup fetchSetup, hosts ...string) *fetching {
	t.Helper()
	if !setup.off {
		w.turnOn(t)
	}
	fx := &fetching{w: w, fed: fedKeys.New(t, hosts...), net: &netLog{}}
	client := func(o outbound.Options) *outbound.Client {
		o = fx.fed.Options(o)
		lookup, connect := o.Lookup, o.Connect
		o.Lookup = func(ctx context.Context, host string) ([]netip.Addr, error) {
			fx.net.mu.Lock()
			fx.net.lookups = append(fx.net.lookups, host)
			fx.net.mu.Unlock()
			if a, ok := setup.names[host]; ok {
				return []netip.Addr{a}, nil
			}
			return lookup(ctx, host)
		}
		o.Connect = func(ctx context.Context, network string, to netip.AddrPort) (net.Conn, error) {
			fx.net.mu.Lock()
			fx.net.connected = append(fx.net.connected, to)
			fx.net.mu.Unlock()
			return connect(ctx, network, to)
		}
		c, err := outbound.New(o)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(c.CloseIdleConnections)
		return c
	}
	var err error
	fx.fetcher, err = app.NewFetcher(app.FetcherDeps{
		Docs: client(app.DocumentOptions()), WebFinger: client(app.WebFingerOptions()),
		Store: w.s, Federation: w.f, Clock: time.Now,
	})
	if err != nil {
		t.Fatalf("NewFetcher: %v", err)
	}
	return fx
}

// knowSiteKey tells the fediverse the site's key, so that its signed GETs
// verify, and returns the key's ID.
func (fx *fetching) knowSiteKey(t *testing.T) string {
	t.Helper()
	k, err := fx.w.f.SitePublicKey(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	pub, err := activitypub.PublicKey{PEM: k.PEM}.RSA(2048, 4096)
	if err != nil {
		t.Fatal(err)
	}
	fx.fed.Know(k.KeyID, pub)
	return k.KeyID
}

// remoteRows returns how many remote accounts the store holds.
func (fx *fetching) remoteRows(t *testing.T) int {
	t.Helper()
	return countOf(t, fx.w.s, `SELECT count(*) FROM remote_actors`)
}

// iriOf parses s, failing the test if it is not an IRI.
func iriOf(t testing.TB, s string) activitypub.IRI {
	t.Helper()
	i, err := activitypub.ParseIRI(s)
	if err != nil {
		t.Fatalf("ParseIRI(%q): %v", s, err)
	}
	return i
}

// handleOf parses s, failing the test if it is not a handle.
func handleOf(t testing.TB, s string) webfinger.Handle {
	t.Helper()
	h, err := webfinger.ParseHandle(s)
	if err != nil {
		t.Fatalf("ParseHandle(%q): %v", s, err)
	}
	return h
}

// wantErr fails the test unless err wraps kind, and unless its text names
// no account, as wantNoSenderText says.
func wantErr(t *testing.T, what string, err, kind error) {
	t.Helper()
	if !errors.Is(err, kind) {
		t.Errorf("%s: %v, want an error wrapping %v", what, err, kind)
		return
	}
	wantNoSenderText(t, what, err)
}

// wantNoSenderText fails the test if err's text holds an address, an
// account's name or a key.
func wantNoSenderText(t *testing.T, what string, err error) {
	t.Helper()
	for _, s := range []string{"/users/", "alice", "@", "BEGIN"} {
		if strings.Contains(err.Error(), s) {
			t.Errorf("%s: the error %q holds %q", what, err, s)
		}
	}
}

// gets returns the GETs among rs.
func gets(rs []fedtest.Request) []fedtest.Request {
	return slices.DeleteFunc(rs, func(r fedtest.Request) bool { return r.Method != http.MethodGet })
}

func TestFetchSignsWithTheSiteKey(t *testing.T) {
	t.Parallel()

	fx := newFetching(t, newFedWorldForFetch(t), fetchSetup{}, "social.example")
	alice := fx.fed.Account("social.example", "alice")
	keyID := fx.knowSiteKey(t)

	got, err := fx.fetcher.Actor(t.Context(), iriOf(t, alice.ID()))
	if err != nil {
		t.Fatalf("Actor: %v", err)
	}
	if got.ID == 0 || got.IRI.String() != alice.ID() || got.Host != "social.example" || got.Handle != "alice@social.example" ||
		got.Inbox.String() != alice.Inbox() || got.SharedInbox.String() != alice.SharedInbox() {
		t.Errorf("Actor = %+v, want alice as her actor says", got)
	}
	rs := alice.Requests()
	if len(rs) != 1 || rs[0].Method != http.MethodGet || rs[0].Scheme != httpsig.Cavage || rs[0].KeyID != keyID || !rs[0].Verified {
		t.Errorf("alice received %+v, want one draft-cavage GET signed by %s that verifies", rs, keyID)
	}
}

func TestFetchRefusesWhatTheGuardRefuses(t *testing.T) {
	t.Parallel()

	for _, addr := range []string{"https://127.0.0.1/inbox", "https://[::1]/inbox", "https://10.0.0.1/inbox", "https://private.example/inbox"} {
		for _, how := range []string{"inbox", "redirect"} {
			t.Run(how+" "+addr, func(t *testing.T) {
				t.Parallel()

				fx := newFetching(t, newFedWorldForFetch(t), fetchSetup{
					names: map[string]netip.Addr{"private.example": netip.MustParseAddr("192.168.1.1")},
				}, "social.example")
				alice := fx.fed.Account("social.example", "alice")
				if how == "inbox" {
					alice.InboxAt(addr)
				} else {
					alice.RedirectTo(addr)
				}
				_, err := fx.fetcher.Actor(t.Context(), iriOf(t, alice.ID()))
				wantErr(t, "Actor", err, app.ErrRemoteInvalid)
				_, _, err = fx.fetcher.Key(t.Context(), alice.KeyID(), app.KeyHeld)
				wantErr(t, "Key", err, app.ErrRemoteInvalid)
				if n := fx.remoteRows(t); n != 0 {
					t.Errorf("%d accounts stored, want none", n)
				}
				_, connected := fx.net.seen()
				for _, to := range connected {
					if !netip.MustParsePrefix("11.42.0.0/24").Contains(to.Addr()) {
						t.Errorf("connected to %v, outside the fediverse", to)
					}
				}
			})
		}
	}
}

func TestFetchRefusesForeignID(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		set  func(a, bob *fedtest.Account)
		// keyOnly is a case whose actor is sound and whose key is not.
		keyOnly bool
	}{
		{"an id that is not the address", func(a, _ *fedtest.Account) { a.WrongID() }, false},
		{"a GoToSocial key whose actor's id is not its address", func(a, _ *fedtest.Account) { a.GoToSocialKey(); a.WrongID() }, false},
		{"a GoToSocial stub naming an actor on another server", func(a, bob *fedtest.Account) {
			a.GoToSocialKey()
			a.StubNames(bob.ID())
		}, true},
		{"a GoToSocial stub naming an actor that is not there", func(a, _ *fedtest.Account) {
			a.GoToSocialKey()
			a.StubNames(a.ID() + "_gone")
		}, true},
		{"a redirect to another server", func(a, bob *fedtest.Account) { a.RedirectTo(bob.ID()) }, false},
		{"a GoToSocial stub redirected to another server", func(a, bob *fedtest.Account) { a.GoToSocialKey(); a.RedirectTo(bob.KeyID()) }, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			fx := newFetching(t, newFedWorldForFetch(t), fetchSetup{}, "social.example", "other.example")
			alice := fx.fed.Account("social.example", "alice")
			bob := fx.fed.Account("other.example", "bob")
			c.set(alice, bob)
			_, _, err := fx.fetcher.Key(t.Context(), alice.KeyID(), app.KeyHeld)
			wantErr(t, "Key", err, app.ErrRemoteInvalid)
			if n := fx.remoteRows(t); n != 0 {
				t.Errorf("%d accounts stored, want none", n)
			}
			// A stub that names another server's actor sends Pisati nowhere.
			if rs := bob.Requests(); c.keyOnly && len(rs) != 0 {
				t.Errorf("bob received %+v, want nothing", rs)
			}
			if !c.keyOnly {
				_, err = fx.fetcher.Actor(t.Context(), iriOf(t, alice.ID()))
				wantErr(t, "Actor", err, app.ErrRemoteInvalid)
				if n := fx.remoteRows(t); n != 0 {
					t.Errorf("%d accounts stored, want none", n)
				}
			}
		})
	}
}

func TestKeyMustBeOwnedBothWays(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		set  func(a *fedtest.Account)
		ok   bool
		gets int
	}{
		{"a key at its actor's fragment", func(*fedtest.Account) {}, true, 1},
		{"a GoToSocial key stub, its actor listing it", func(a *fedtest.Account) { a.GoToSocialKey() }, true, 2},
		{"an actor that lists another key", func(a *fedtest.Account) { a.NoKeyBackLink() }, false, 1},
		{"a GoToSocial stub whose actor lists another key", func(a *fedtest.Account) { a.GoToSocialKey(); a.NoKeyBackLink() }, false, 2},
		{"an actor that lists a key on another server", func(a *fedtest.Account) { a.KeyElsewhere() }, false, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			fx := newFetching(t, newFedWorldForFetch(t), fetchSetup{}, "social.example")
			alice := fx.fed.Account("social.example", "alice")
			c.set(alice)
			fx.knowSiteKey(t)
			got, key, err := fx.fetcher.Key(t.Context(), alice.KeyID(), app.KeyHeld)
			rs := gets(alice.Requests())
			if len(rs) != c.gets {
				t.Errorf("alice received %d GETs, want %d: %+v", len(rs), c.gets, rs)
			}
			for _, r := range rs {
				if !r.Verified {
					t.Errorf("the GET of %s was not signed with the site's key: %+v", r.URL, r)
				}
			}
			if !c.ok {
				wantErr(t, "Key", err, app.ErrRemoteInvalid)
				if n := fx.remoteRows(t); n != 0 {
					t.Errorf("%d accounts stored, want none", n)
				}
				return
			}
			if err != nil {
				t.Fatalf("Key: %v", err)
			}
			if got.IRI.String() != alice.ID() || key == nil || !key.Equal(alice.PublicKey()) {
				t.Errorf("Key = %+v, %v, want alice's actor and key", got, key)
			}
			var keyID, iri string
			if err := fx.w.s.DB().QueryRowContext(t.Context(), `SELECT key_id, iri FROM remote_actors`).Scan(&keyID, &iri); err != nil {
				t.Fatal(err)
			}
			if keyID != alice.KeyID() || iri != alice.ID() {
				t.Errorf("stored the key %q of %q, want %q of %q", keyID, iri, alice.KeyID(), alice.ID())
			}
		})
	}
}

func TestActorWithAKeyOnAnotherServerIsNotStored(t *testing.T) {
	t.Parallel()

	fx := newFetching(t, newFedWorldForFetch(t), fetchSetup{}, "social.example")
	alice := fx.fed.Account("social.example", "alice")
	alice.KeyElsewhere()
	_, err := fx.fetcher.Actor(t.Context(), iriOf(t, alice.ID()))
	wantErr(t, "Actor", err, app.ErrRemoteInvalid)
	if n := fx.remoteRows(t); n != 0 {
		t.Errorf("%d accounts stored, want none", n)
	}
}

func TestKeyIDHeldByAnotherAccountIsRefused(t *testing.T) {
	t.Parallel()

	fx := newFetching(t, newFedWorldForFetch(t), fetchSetup{}, "social.example")
	alice := fx.fed.Account("social.example", "alice")
	key, _ := federation.HostKey("social.example")
	exec(t, fx.w.s, `INSERT INTO remote_actors (iri, host, host_key, handle, inbox, key_id, public_key, fetched_at, used_at)
		VALUES ('https://social.example/users/mallory', 'social.example', ?, 'mallory@social.example',
		'https://social.example/users/mallory/inbox', ?, 'key', 1, 1)`, key, alice.KeyID())
	_, err := fx.fetcher.Actor(t.Context(), iriOf(t, alice.ID()))
	wantErr(t, "Actor", err, app.ErrRemoteInvalid)
	if n := fx.remoteRows(t); n != 1 {
		t.Errorf("%d accounts stored, want mallory's alone", n)
	}
}

func TestKeyCacheLifetime(t *testing.T) {
	t.Parallel()

	w := newFedWorldForFetch(t)
	synctest.Test(t, func(t *testing.T) {
		fx := newFetching(t, w, fetchSetup{}, "social.example")
		alice := fx.fed.Account("social.example", "alice")
		key := func(use app.KeyFetch) {
			t.Helper()
			got, k, err := fx.fetcher.Key(t.Context(), alice.KeyID(), use)
			if err != nil || got.IRI.String() != alice.ID() || !k.Equal(alice.PublicKey()) {
				t.Fatalf("Key: %+v, %v, %v, want alice's", got, k, err)
			}
		}
		wantGets := func(when string, n int) {
			t.Helper()
			if got := len(gets(alice.Requests())); got != n {
				t.Errorf("%s: %d GETs, want %d", when, got, n)
			}
		}
		key(app.KeyHeld)
		wantGets("first", 1)
		time.Sleep(23 * time.Hour)
		key(app.KeyHeld)
		if _, err := fx.fetcher.Actor(t.Context(), iriOf(t, alice.ID())); err != nil {
			t.Fatal(err)
		}
		wantGets("within 24 hours", 1)
		time.Sleep(time.Hour)
		key(app.KeyHeld)
		wantGets("after 24 hours", 2)
		key(app.KeyAgain)
		wantGets("again", 3)
		exec(t, fx.w.s, `UPDATE remote_actors SET refetch = 1`)
		key(app.KeyHeld)
		wantGets("marked to fetch again", 4)
		key(app.KeyHeld)
		wantGets("after the fetch that cleared the mark", 4)
	})
}

func TestGoneIs410(t *testing.T) {
	t.Parallel()

	fx := newFetching(t, newFedWorldForFetch(t), fetchSetup{}, "social.example")
	alice := fx.fed.Account("social.example", "alice")
	alice.KeyGone()
	_, _, err := fx.fetcher.Key(t.Context(), alice.KeyID(), app.KeyHeld)
	wantErr(t, "Key", err, app.ErrRemoteGone)
	_, err = fx.fetcher.Actor(t.Context(), iriOf(t, alice.ID()))
	wantErr(t, "Actor", err, app.ErrRemoteGone)

	gts := fx.fed.Account("social.example", "gts")
	gts.GoToSocialKey()
	gts.KeyGone()
	_, _, err = fx.fetcher.Key(t.Context(), gts.KeyID(), app.KeyHeld)
	wantErr(t, "a GoToSocial key", err, app.ErrRemoteGone)
}

func TestFetchErrorKinds(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		status int
		want   error
	}{
		{http.StatusInternalServerError, app.ErrRemoteUnavailable},
		{http.StatusServiceUnavailable, app.ErrRemoteUnavailable},
		{http.StatusTooManyRequests, app.ErrRemoteUnavailable},
		{http.StatusNotFound, app.ErrRemoteInvalid},
		{http.StatusUnauthorized, app.ErrRemoteInvalid},
		{http.StatusNoContent, app.ErrRemoteInvalid},
	} {
		t.Run(http.StatusText(c.status), func(t *testing.T) {
			t.Parallel()

			fx := newFetching(t, newFedWorldForFetch(t), fetchSetup{}, "social.example")
			alice := fx.fed.Account("social.example", "alice")
			alice.DocumentStatus(c.status)
			_, err := fx.fetcher.Actor(t.Context(), iriOf(t, alice.ID()))
			wantErr(t, "Actor", err, c.want)
		})
	}

	t.Run("a server that does not answer in time", func(t *testing.T) {
		t.Parallel()

		w := newFedWorldForFetch(t)
		synctest.Test(t, func(t *testing.T) {
			fx := newFetching(t, w, fetchSetup{}, "social.example")
			alice := fx.fed.Account("social.example", "alice")
			alice.Slow(11 * time.Second)
			_, err := fx.fetcher.Actor(t.Context(), iriOf(t, alice.ID()))
			wantErr(t, "Actor", err, app.ErrRemoteUnavailable)
		})
	})

	t.Run("a host outside the fediverse", func(t *testing.T) {
		t.Parallel()

		fx := newFetching(t, newFedWorldForFetch(t), fetchSetup{}, "social.example")
		_, err := fx.fetcher.Actor(t.Context(), iriOf(t, "https://missing.example/users/alice"))
		wantErr(t, "Actor", err, app.ErrRemoteUnavailable)
	})
}

func TestFetchRefusesAnotherMediaType(t *testing.T) {
	t.Parallel()

	fx := newFetching(t, newFedWorldForFetch(t), fetchSetup{}, "social.example")
	alice := fx.fed.Account("social.example", "alice")
	alice.ServeAs("application/json")
	_, err := fx.fetcher.Actor(t.Context(), iriOf(t, alice.ID()))
	wantErr(t, "Actor", err, app.ErrRemoteInvalid)
	if n := fx.remoteRows(t); n != 0 {
		t.Errorf("%d accounts stored, want none", n)
	}
}

// TestFetchesAreBounded: 17 fetches asked for at once are all made, and
// never more than 16 of them at once. The server counts the most it held,
// so the test never depends on the moment it looks.
func TestFetchesAreBounded(t *testing.T) {
	t.Parallel()

	w := newFedWorldForFetch(t)
	synctest.Test(t, func(t *testing.T) {
		fx := newFetching(t, w, fetchSetup{}, "social.example")
		// The site's key is made before the fetches, so that none waits on
		// the others to make it.
		fx.knowSiteKey(t)
		// One slow account, fetched 17 times at once: none finds it held,
		// as no fetch ends before the others begin.
		alice := fx.fed.Account("social.example", "alice")
		alice.Slow(5 * time.Second)
		var wg sync.WaitGroup
		errs := make([]error, 17)
		for i := range errs {
			wg.Go(func() {
				_, errs[i] = fx.fetcher.Actor(t.Context(), iriOf(t, alice.ID()))
			})
		}
		wg.Wait()
		if err := errors.Join(errs...); err != nil {
			t.Errorf("Actor: %v", err)
		}
		if n := fx.fed.MostAtOnce(); n != 16 {
			t.Errorf("%d fetches ran at once, want 16", n)
		}
		if n := len(fx.fed.Requests()); n != 17 {
			t.Errorf("%d fetches in all, want 17", n)
		}
	})
}

func TestResolveFindsTheActor(t *testing.T) {
	t.Parallel()

	fx := newFetching(t, newFedWorldForFetch(t), fetchSetup{}, "social.example")
	alice := fx.fed.Account("social.example", "alice")

	jrd, err := fx.fetcher.Lookup(t.Context(), handleOf(t, alice.Handle()))
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if self, ok := jrd.Self(); !ok || self != alice.ID() {
		t.Errorf("Lookup's self link is %q (%v), want %q", self, ok, alice.ID())
	}

	got, err := fx.fetcher.Resolve(t.Context(), handleOf(t, alice.Handle()), nil)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if got.IRI.String() != alice.ID() || got.Handle != "alice@social.example" || got.Host != "social.example" {
		t.Errorf("Resolve = %+v, want alice", got)
	}
	var host, hostKey, handle string
	if err := fx.w.s.DB().QueryRowContext(t.Context(), `SELECT host, host_key, handle FROM remote_actors WHERE id = ?`, got.ID).
		Scan(&host, &hostKey, &handle); err != nil {
		t.Fatal(err)
	}
	if want, _ := federation.HostKey("social.example"); host != "social.example" || hostKey != want || handle != "alice@social.example" {
		t.Errorf("stored %q, %q, %q, want social.example, %q and alice@social.example", host, hostKey, handle, want)
	}
	webfingers := 0
	for _, r := range fx.fed.Requests() {
		if strings.Contains(r.URL, "/.well-known/webfinger") {
			webfingers++
		}
	}
	if webfingers != 2 {
		t.Errorf("%d WebFinger requests, want 2", webfingers)
	}
}

func TestResolveRefusesABadSelfLink(t *testing.T) {
	t.Parallel()

	fx := newFetching(t, newFedWorldForFetch(t), fetchSetup{}, "social.example")
	_, err := fx.fetcher.Resolve(t.Context(), handleOf(t, "nobody@social.example"), nil)
	wantErr(t, "Resolve of no account", err, app.ErrRemoteInvalid)
	// Each a form of the account's own actor's address that is not an
	// accepted IRI, so that a lenient reading would find the account.
	for i, bad := range []func(id string) string{
		func(id string) string { return strings.Replace(id, "https:", "http:", 1) },
		func(id string) string { return strings.Replace(id, "social.example", "social.example:8443", 1) },
		func(id string) string { return strings.Replace(id, "https://", "https://someone@", 1) },
		func(string) string { return "javascript:alert(1)" },
	} {
		alice := fx.fed.Account("social.example", "alice"+strconv.Itoa(i))
		self := bad(alice.ID())
		alice.SelfLink(self)
		_, err := fx.fetcher.Resolve(t.Context(), handleOf(t, alice.Handle()), nil)
		wantErr(t, "Resolve with the self link "+self, err, app.ErrRemoteInvalid)
		if rs := alice.Requests(); len(rs) != 0 {
			t.Errorf("self link %s: alice received %+v, want nothing", self, rs)
		}
	}
	if n := fx.remoteRows(t); n != 0 {
		t.Errorf("%d accounts stored, want none", n)
	}
}

func TestLookupUsesTheWebFingerLimits(t *testing.T) {
	t.Parallel()

	w := newFedWorldForFetch(t)
	synctest.Test(t, func(t *testing.T) {
		fx := newFetching(t, w, fetchSetup{}, "social.example")
		alice := fx.fed.Account("social.example", "alice")
		// Longer than a lookup may take, shorter than a document's fetch.
		alice.Slow(6 * time.Second)
		_, err := fx.fetcher.Lookup(t.Context(), handleOf(t, alice.Handle()))
		wantErr(t, "Lookup", err, app.ErrRemoteUnavailable)
		if _, err := fx.fetcher.Actor(t.Context(), iriOf(t, alice.ID())); err != nil {
			t.Errorf("Actor: %v, want the slow actor fetched", err)
		}
	})
}

func TestNothingIsFetchedWhileFederationIsOff(t *testing.T) {
	t.Parallel()

	fx := newFetching(t, newFedWorldForFetch(t), fetchSetup{off: true}, "social.example")
	alice := fx.fed.Account("social.example", "alice")
	_, err := fx.fetcher.Actor(t.Context(), iriOf(t, alice.ID()))
	wantErr(t, "Actor", err, app.ErrFederationOff)
	_, _, err = fx.fetcher.Key(t.Context(), alice.KeyID(), app.KeyAgain)
	wantErr(t, "Key", err, app.ErrFederationOff)
	_, err = fx.fetcher.Resolve(t.Context(), handleOf(t, alice.Handle()), nil)
	wantErr(t, "Resolve", err, app.ErrFederationOff)
	_, err = fx.fetcher.Lookup(t.Context(), handleOf(t, alice.Handle()))
	wantErr(t, "Lookup", err, app.ErrFederationOff)
	if rs := fx.fed.Requests(); len(rs) != 0 {
		t.Errorf("the fediverse received %+v, want nothing", rs)
	}
	if lookups, connected := fx.net.seen(); len(lookups) != 0 || len(connected) != 0 {
		t.Errorf("looked up %q and connected to %v, want nothing", lookups, connected)
	}
}

func TestFetchRefusesServersTheListsRefuse(t *testing.T) {
	t.Parallel()

	fx := newFetching(t, newFedWorldForFetch(t), fetchSetup{}, "social.example", "other.example")
	alice := fx.fed.Account("social.example", "alice")
	bob := fx.fed.Account("other.example", "bob")
	if _, err := fx.w.f.Block(t.Context(), app.ByOperator{}, domain(t, "social.example")); err != nil {
		t.Fatal(err)
	}
	_, err := fx.fetcher.Actor(t.Context(), iriOf(t, alice.ID()))
	wantErr(t, "Actor of a blocked server", err, app.ErrRemoteInvalid)
	_, _, err = fx.fetcher.Key(t.Context(), alice.KeyID(), app.KeyHeld)
	wantErr(t, "Key of a blocked server", err, app.ErrRemoteInvalid)
	_, err = fx.fetcher.Lookup(t.Context(), handleOf(t, alice.Handle()))
	wantErr(t, "Lookup on a blocked server", err, app.ErrRemoteInvalid)

	if _, err := fx.w.f.Change(t.Context(), func(s *federation.Settings) error {
		s.Mode = federation.ModeAllowList
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	_, err = fx.fetcher.Actor(t.Context(), iriOf(t, bob.ID()))
	wantErr(t, "Actor of a server not on the allow list", err, app.ErrRemoteInvalid)
	if rs := fx.fed.Requests(); len(rs) != 0 {
		t.Errorf("the fediverse received %+v, want nothing", rs)
	}
}

// TestActorDoesNotProveAKeyAtAnotherAddress: an actor that lists a key
// whose address is not its own, with a fragment, is stored, but its key
// is not usable until Key has proved it at the key's own address; and the
// key ID it lists is not taken from the account that does own it.
func TestActorDoesNotProveAKeyAtAnotherAddress(t *testing.T) {
	t.Parallel()

	fx := newFetching(t, newFedWorldForFetch(t), fetchSetup{}, "social.example")
	gts := fx.fed.Account("social.example", "gts")
	gts.GoToSocialKey()
	mallory := fx.fed.Account("social.example", "mallory")
	mallory.ListsKey(gts.KeyID())

	if _, err := fx.fetcher.Actor(t.Context(), iriOf(t, gts.ID())); err != nil {
		t.Fatalf("Actor of gts: %v", err)
	}
	if _, err := fx.fetcher.Actor(t.Context(), iriOf(t, mallory.ID())); err != nil {
		t.Fatalf("Actor of mallory: %v", err)
	}
	var held int
	if err := fx.w.s.DB().QueryRowContext(t.Context(), `SELECT count(*) FROM remote_actors WHERE key_id = ?`, gts.KeyID()).Scan(&held); err != nil {
		t.Fatal(err)
	}
	if held != 0 {
		t.Errorf("%d accounts hold gts's key ID before it was proved, want none", held)
	}

	keyAt := func() int {
		n := 0
		for _, r := range gts.Requests() {
			if r.URL == gts.KeyID() {
				n++
			}
		}
		return n
	}
	before := keyAt()
	owner, key, err := fx.fetcher.Key(t.Context(), gts.KeyID(), app.KeyHeld)
	if err != nil {
		t.Fatalf("Key: %v, want gts's key", err)
	}
	if owner.IRI.String() != gts.ID() || !key.Equal(gts.PublicKey()) {
		t.Errorf("Key returned %s's key, want gts's", owner.IRI)
	}
	if keyAt() != before+1 {
		t.Errorf("the key's own address was fetched %d times, want once: a held key that was never proved is proved first", keyAt()-before)
	}

	// A key at a fragment of the actor's address is proved by the actor
	// itself, and used as held.
	alice := fx.fed.Account("social.example", "alice")
	if _, err := fx.fetcher.Actor(t.Context(), iriOf(t, alice.ID())); err != nil {
		t.Fatalf("Actor of alice: %v", err)
	}
	n := len(alice.Requests())
	if owner, key, err := fx.fetcher.Key(t.Context(), alice.KeyID(), app.KeyHeld); err != nil || owner.IRI.String() != alice.ID() || !key.Equal(alice.PublicKey()) {
		t.Errorf("Key of alice: %v, want alice's key", err)
	}
	if got := len(alice.Requests()) - n; got != 0 {
		t.Errorf("alice received %d more requests, want none: the key Actor stored is held", got)
	}
}

// TestFetcherRefusesAClientThatDoesNotDecideRedirects: a documents client
// made without the Fetcher's redirect decision is a bug, and a fetch it
// redirected fails, as no redirect may go undecided.
func TestFetcherRefusesAClientThatDoesNotDecideRedirects(t *testing.T) {
	t.Parallel()

	w := newFedWorldForFetch(t)
	w.turnOn(t)
	fed := fedKeys.New(t, "social.example")
	o := fed.Options(app.DocumentOptions())
	o.Redirect = nil
	docs, err := outbound.New(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(docs.CloseIdleConnections)
	wf, err := outbound.New(fed.Options(app.WebFingerOptions()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(wf.CloseIdleConnections)
	f, err := app.NewFetcher(app.FetcherDeps{Docs: docs, WebFinger: wf, Store: w.s, Federation: w.f, Clock: time.Now})
	if err != nil {
		t.Fatal(err)
	}
	moved := fed.Account("social.example", "moved")
	old := fed.Account("social.example", "old")
	old.RedirectTo(moved.ID())
	if _, err := f.Actor(t.Context(), iriOf(t, old.ID())); err == nil || errors.Is(err, app.ErrRemoteInvalid) || errors.Is(err, app.ErrRemoteUnavailable) {
		t.Errorf("Actor: %v, want an error that is no fault of the other server", err)
	}
	var n int
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT count(*) FROM remote_actors`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d accounts stored (%v), want none", n, err)
	}
}

// requestsTo returns the requests the fediverse received for host.
func (fx *fetching) requestsTo(host string) []fedtest.Request {
	var out []fedtest.Request
	for _, r := range fx.fed.Requests() {
		if strings.HasPrefix(r.URL, "https://"+host+"/") {
			out = append(out, r)
		}
	}
	return out
}

// TestRedirectsAreDecidedBeforeTheyAreSent: a redirect a fetch does not
// allow is refused before anything is sent to its target. A document's
// redirect must stay on the first address's origin; a WebFinger lookup's
// may change server, to an https one the lists admit, and is never
// signed. A document's redirect on its origin is signed again, for its
// new address, so that a server that requires signed fetches answers it.
func TestRedirectsAreDecidedBeforeTheyAreSent(t *testing.T) {
	t.Parallel()

	fx := newFetching(t, newFedWorldForFetch(t), fetchSetup{}, "social.example", "other.example", "blocked.example")
	keyID := fx.knowSiteKey(t)
	if _, err := fx.w.f.Block(t.Context(), app.ByOperator{}, domain(t, "blocked.example")); err != nil {
		t.Fatal(err)
	}
	// Few accounts, as each makes a key: a redirects as each case sets,
	// and both it and the account it moved to require signed fetches.
	bob := fx.fed.Account("other.example", "bob")
	moved := fx.fed.Account("social.example", "moved")
	moved.AuthorizedFetch()
	a := fx.fed.Account("social.example", "old")
	a.AuthorizedFetch()
	const carol = "https://blocked.example/users/carol"
	carolQuery := handleOf(t, "carol@blocked.example").QueryURL()

	t.Run("a document redirected to another server", func(t *testing.T) {
		a.RedirectTo(bob.ID())
		_, err := fx.fetcher.Actor(t.Context(), iriOf(t, a.ID()))
		wantErr(t, "Actor", err, app.ErrRemoteInvalid)
		if rs := fx.requestsTo("other.example"); len(rs) != 0 {
			t.Errorf("other.example received %+v, want nothing", rs)
		}
	})
	t.Run("a document redirected to a blocked server", func(t *testing.T) {
		a.RedirectTo(carol)
		_, err := fx.fetcher.Actor(t.Context(), iriOf(t, a.ID()))
		wantErr(t, "Actor", err, app.ErrRemoteInvalid)
		if rs := fx.requestsTo("blocked.example"); len(rs) != 0 {
			t.Errorf("blocked.example received %+v, want nothing", rs)
		}
	})
	t.Run("a document redirected on its server is signed for its new address", func(t *testing.T) {
		a.RedirectTo(moved.ID())
		got, err := fx.fetcher.Actor(t.Context(), iriOf(t, a.ID()))
		if err != nil {
			t.Fatalf("Actor: %v, want the account it was redirected to", err)
		}
		if got.IRI.String() != moved.ID() {
			t.Errorf("Actor returned %s, want %s", got.IRI, moved.ID())
		}
		rs := moved.Requests()
		if len(rs) != 1 || !rs[0].Verified || rs[0].KeyID != keyID || rs[0].URL != moved.ID() {
			t.Errorf("the new address received %+v, want one GET whose signature verifies for it", rs)
		}
	})
	t.Run("a lookup redirected to a blocked server", func(t *testing.T) {
		a.WebFingerRedirectTo(carolQuery)
		_, err := fx.fetcher.Lookup(t.Context(), handleOf(t, a.Handle()))
		wantErr(t, "Lookup", err, app.ErrRemoteInvalid)
		if rs := fx.requestsTo("blocked.example"); len(rs) != 0 {
			t.Errorf("blocked.example received %+v, want nothing", rs)
		}
	})
	t.Run("a lookup redirected to an http address", func(t *testing.T) {
		a.WebFingerRedirectTo(strings.Replace(handleOf(t, bob.Handle()).QueryURL(), "https:", "http:", 1))
		_, err := fx.fetcher.Lookup(t.Context(), handleOf(t, a.Handle()))
		wantErr(t, "Lookup", err, app.ErrRemoteInvalid)
		if _, connected := fx.net.seen(); slices.ContainsFunc(connected, func(to netip.AddrPort) bool { return to.Port() == 80 }) {
			t.Errorf("connected to %v, want no connection to port 80", connected)
		}
		if rs := fx.requestsTo("other.example"); len(rs) != 0 {
			t.Errorf("other.example received %+v, want nothing", rs)
		}
	})
	t.Run("a lookup redirected to another server it may ask", func(t *testing.T) {
		a.WebFingerRedirectTo(handleOf(t, bob.Handle()).QueryURL())
		jrd, err := fx.fetcher.Lookup(t.Context(), handleOf(t, a.Handle()))
		if err != nil {
			t.Fatalf("Lookup: %v, want bob's descriptor", err)
		}
		if jrd.Subject != "acct:"+bob.Handle() {
			t.Errorf("Lookup ended at %q, want bob's", jrd.Subject)
		}
		for _, r := range fx.fed.Requests() {
			if strings.Contains(r.URL, "/.well-known/webfinger") && r.KeyID != "" {
				t.Errorf("the lookup %s carried a signature, want none", r.URL)
			}
		}
	})
}

func TestFetchRefusesAnIPv6LiteralHost(t *testing.T) {
	t.Parallel()

	fx := newFetching(t, newFedWorldForFetch(t), fetchSetup{}, "social.example")
	_, err := fx.fetcher.Actor(t.Context(), iriOf(t, "https://[2606:4700::1111]/users/a"))
	wantErr(t, "Actor", err, app.ErrRemoteInvalid)
	_, _, err = fx.fetcher.Key(t.Context(), "https://[2606:4700::1111]/users/a#main-key", app.KeyHeld)
	wantErr(t, "Key", err, app.ErrRemoteInvalid)
	if lookups, connected := fx.net.seen(); len(lookups) != 0 || len(connected) != 0 {
		t.Errorf("looked up %q and connected to %v, want nothing", lookups, connected)
	}
}

func TestKeyRefusesAKeyIDThatIsNoIRI(t *testing.T) {
	t.Parallel()

	fx := newFetching(t, newFedWorldForFetch(t), fetchSetup{}, "social.example")
	for _, id := range []string{"", "http://social.example/users/alice#main-key", "acct:alice@social.example"} {
		_, _, err := fx.fetcher.Key(t.Context(), id, app.KeyHeld)
		wantErr(t, "Key "+id, err, app.ErrRemoteInvalid)
	}
}

func TestNewFetcherNeedsItsDependencies(t *testing.T) {
	t.Parallel()

	_, err := app.NewFetcher(app.FetcherDeps{})
	if err == nil {
		t.Fatal("NewFetcher with nothing succeeded")
	}
	for _, want := range []string{"documents", "WebFinger", "store", "federation", "clock"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error does not name the %s: %v", want, err)
		}
	}
	var zero *app.Fetcher
	if _, err := zero.Actor(t.Context(), iriOf(t, "https://social.example/users/alice")); err == nil {
		t.Errorf("a nil Fetcher fetched")
	}
}

// TestFetchKeepsAMalformedHostOutOfItsErrors: a server named by text that
// is not a host name, which url.Parse reads, is refused on each path that
// can meet one, before anything is looked up, and its name, the sender's
// text, is in no error.
func TestFetchKeepsAMalformedHostOutOfItsErrors(t *testing.T) {
	t.Parallel()

	planted := "https://" + plantedHost + "/users/alice"
	cases := []struct {
		name  string
		fetch func(t *testing.T, fx *fetching, alice *fedtest.Account) error
	}{
		{"Actor", func(t *testing.T, fx *fetching, _ *fedtest.Account) error {
			_, err := fx.fetcher.Actor(t.Context(), iriOf(t, planted))
			return err
		}},
		{"Key", func(t *testing.T, fx *fetching, _ *fedtest.Account) error {
			_, _, err := fx.fetcher.Key(t.Context(), planted+"#main-key", app.KeyHeld)
			return err
		}},
		{"Resolve, a self link", func(t *testing.T, fx *fetching, alice *fedtest.Account) error {
			alice.SelfLink(planted)
			_, err := fx.fetcher.Resolve(t.Context(), handleOf(t, alice.Handle()), nil)
			return err
		}},
		{"Lookup, a redirect", func(t *testing.T, fx *fetching, alice *fedtest.Account) error {
			alice.WebFingerRedirectTo("https://" + plantedHost + "/.well-known/webfinger?resource=acct:alice@social.example")
			_, err := fx.fetcher.Lookup(t.Context(), handleOf(t, alice.Handle()))
			return err
		}},
		{"Resolve, a redirect", func(t *testing.T, fx *fetching, alice *fedtest.Account) error {
			alice.WebFingerRedirectTo("https://" + plantedHost + "/.well-known/webfinger?resource=acct:alice@social.example")
			_, err := fx.fetcher.Resolve(t.Context(), handleOf(t, alice.Handle()), nil)
			return err
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			fx := newFetching(t, newFedWorldForFetch(t), fetchSetup{}, "social.example")
			alice := fx.fed.Account("social.example", "alice")
			err := c.fetch(t, fx, alice)
			if !errors.Is(err, app.ErrRemoteInvalid) {
				t.Fatalf("%s: %v, want an error wrapping %v", c.name, err, app.ErrRemoteInvalid)
			}
			for _, s := range []string{"planted", "<b>", "!$&"} {
				if strings.Contains(err.Error(), s) {
					t.Errorf("%s: the error %q holds the sender's text %q", c.name, err, s)
				}
			}
			lookups, _ := fx.net.seen()
			for _, l := range lookups {
				if l != "social.example" {
					t.Errorf("%s: looked up %q, want only social.example", c.name, l)
				}
			}
		})
	}
}
