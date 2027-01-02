// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// start is when every test that sets the clock starts.
var start = time.Date(2026, 11, 26, 14, 5, 0, 0, time.UTC)

// world is the account use cases a test drives, on one store, with a
// clock the test sets.
type world struct {
	store    *store.Store
	clock    *fakeClock
	sessions *app.Sessions
	// keys seals what the store holds sealed.
	keys *crypto.Keyring
	log  *app.SecurityLog
	// logKey is the key log is chained under, and logs what it logs.
	logKey   auth.LogKey
	logs     *logBuffer
	accounts *app.Accounts
	// accountLogs holds what accounts logs, at info level and above.
	accountLogs *logBuffer
}

// newWorld returns the use cases on a new store, their clock at start,
// queueing jobs nowhere.
func newWorld(t *testing.T) *world {
	t.Helper()
	return newWorldWith(t, func(*store.Store) app.Jobs { return &queuedJobs{} })
}

// newWorldWith returns newWorld's use cases, their accounts queueing jobs
// with what jobsOn returns for their store.
func newWorldWith(t *testing.T, jobsOn func(*store.Store) app.Jobs) *world {
	t.Helper()
	s, _ := newStore(t)
	clock := newFakeClock(start)
	sessions := newSessions(t, s, clock.now, httpsBase)
	key := newLogKey(t)
	log, logs := newSecurityLog(t, s, key, clock.now)
	accountLogs := &logBuffer{}
	keys, _ := newKeyring(t, s)
	accounts, err := app.NewAccounts(app.AccountsDeps{
		Store: s, Sessions: sessions, Log: log, Clock: clock.now, Rand: rand.Reader,
		Logger: slog.New(slog.NewJSONHandler(accountLogs, nil)), Provider: testProvider(t), Ways: testWays(t),
		Jobs: jobsOn(s), Core: newCore(t), Keyring: keys,
	})
	if err != nil {
		t.Fatalf("NewAccounts: %v", err)
	}
	return &world{
		store: s, clock: clock, sessions: sessions, log: log, logKey: key, logs: logs, accounts: accounts,
		accountLogs: accountLogs, keys: keys,
	}
}

// testIssuer is the issuer of the provider the accounts' site offers,
// called Example ID, as the security log's is.
const testIssuer = "https://id.example"

// testProvider returns the provider the accounts' site offers.
func testProvider(t testing.TB) config.OIDC {
	t.Helper()
	issuer, err := config.ParseOptionalIssuer(testIssuer)
	if err != nil {
		t.Fatal(err)
	}
	return config.OIDC{Issuer: issuer, Name: "Example ID"}
}

// username returns s as a Username, failing the test if it is none.
func username(t *testing.T, s string) account.Username {
	t.Helper()
	u, err := account.ParseUsername(s)
	if err != nil {
		t.Fatalf("ParseUsername(%q): %v", s, err)
	}
	return u
}

// actorOf is who makes an account of origin o: the operator for the CLI,
// and the visitor otherwise.
func actorOf(o app.Origin) app.Actor {
	if o == app.OriginCLI {
		return app.ActorOperatorCLI
	}
	return app.ActorAccount
}

// create makes the active account name with role r, as origin o makes
// one, failing the test on an error.
func (w *world) create(t *testing.T, name string, r account.Role, o app.Origin) account.Account {
	t.Helper()
	return w.createIn(t, name, r, account.StateActive, o)
}

// createIn makes the account name with role r in state st, as origin o
// makes one, failing the test on an error.
func (w *world) createIn(t *testing.T, name string, r account.Role, st account.State, o app.Origin) account.Account {
	t.Helper()
	a, err := w.accounts.Create(t.Context(), actorOf(o), app.NewAccount{Username: username(t, name), Role: r, State: st, Origin: o})
	if err != nil {
		t.Fatalf("Create(%s): %v", name, err)
	}
	return a
}

// get returns the account id, failing the test when there is none.
func (w *world) get(t *testing.T, id auth.UserID) account.Account {
	t.Helper()
	a, ok, err := w.accounts.Get(t.Context(), id)
	if err != nil || !ok {
		t.Fatalf("Get(%d) = %v, %v; want the account", id, ok, err)
	}
	return a
}

// events returns the security log of id, newest first.
func (w *world) events(t *testing.T, id auth.UserID) []app.Event {
	t.Helper()
	events, err := w.log.List(t.Context(), id)
	if err != nil {
		t.Fatalf("List(%d): %v", id, err)
	}
	return events
}

// kinds returns the kinds of events, in their order.
func kinds(events []app.Event) []app.EventKind {
	out := make([]app.EventKind, 0, len(events))
	for _, e := range events {
		out = append(out, e.Kind)
	}
	return out
}

// wantKinds fails the test unless the security log of id holds exactly
// want, newest first.
func (w *world) wantKinds(t *testing.T, id auth.UserID, want ...app.EventKind) []app.Event {
	t.Helper()
	events := w.events(t, id)
	if got := kinds(events); !slices.Equal(got, want) {
		t.Errorf("the security log of %d = %v, want %v", id, got, want)
	}
	return events
}

// list returns every account, as List gives them.
func (w *world) list(t *testing.T) ([]account.Account, error) {
	t.Helper()
	var all []account.Account
	err := w.accounts.List(t.Context(), func(a account.Account) error {
		all = append(all, a)
		return nil
	})
	return all, err
}

// isNotFound reports whether err is an *app.NotFoundError.
func isNotFound(err error) bool {
	_, ok := errors.AsType[*app.NotFoundError](err)
	return ok
}

// count returns the one integer query returns from s.
func count(t *testing.T, s *store.Store, query string, args ...any) int {
	t.Helper()
	var n int
	if err := s.DB().QueryRowContext(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

// enrol marks the account id as having set up how it signs in.
func (w *world) enrol(t *testing.T, id auth.UserID) {
	t.Helper()
	exec(t, w.store, `UPDATE users SET enrolled_at = ? WHERE id = ?`, ms(w.clock.now()), id)
}

// wantInvalid fails the test unless err is an *app.InvalidError of field and
// reason.
func wantInvalid(t *testing.T, err error, field app.Field, reason app.Reason) {
	t.Helper()
	inv, ok := errors.AsType[*app.InvalidError](err)
	if !ok || inv.Field != field || inv.Reason != reason {
		t.Errorf("error %v, want *app.InvalidError{%s, %v}", err, field, reason)
	}
}

func TestCreateAccount(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	a, err := w.accounts.Create(ctx, app.ActorOperatorCLI, app.NewAccount{
		Username: username(t, "Alice"), Role: account.RoleAdmin, State: account.StateActive, Origin: app.OriginCLI,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if a.ID <= 0 || a.Username.String() != "alice" || a.Role != account.RoleAdmin || a.State != account.StateActive ||
		a.Methods != (account.Methods{}) || !a.Created.Equal(start) {
		t.Errorf("Create = %+v, want alice, an admin, active, with no method, made at %v", a, start)
	}
	if got := a.PublicID.String(); len(got) != 26 {
		t.Errorf("public ID %q, want 26 characters", got)
	}
	createAccountCheckRow(t, w, a)
	for name, find := range map[string]func() (account.Account, bool, error){
		"Get":  func() (account.Account, bool, error) { return w.accounts.Get(ctx, a.ID) },
		"Find": func() (account.Account, bool, error) { return w.accounts.Find(ctx, username(t, "alice")) },
	} {
		if got, ok, err := find(); err != nil || !ok || got != a {
			t.Errorf("%s = %+v, %v, %v; want %+v", name, got, ok, err, a)
		}
	}
	events := w.wantKinds(t, a.ID, app.EventAccountCreated)
	if e := events[0]; e.Actor != app.ActorOperatorCLI || !e.At.Equal(start) || e.Agent != (auth.Agent{}) {
		t.Errorf("the event is %+v, want by the operator with the CLI, at %v", e, start)
	}

	// A visitor's account is made by its own account.
	w.clock.set(start.Add(time.Minute))
	b := w.createIn(t, "bob", account.RoleUser, account.StatePending, app.OriginSignup)
	if b.PublicID == a.PublicID || b.ID == a.ID || b.State != account.StatePending {
		t.Errorf("a second account %+v shares the first's IDs, or lost its state", b)
	}
	if e := w.wantKinds(t, b.ID, app.EventAccountCreated)[0]; e.Actor != app.ActorAccount {
		t.Errorf("the visitor's account was made by %v, want account", e.Actor)
	}
	if n := count(t, w.store, `SELECT count(DISTINCT webauthn_handle) FROM users`); n != 2 {
		t.Errorf("%d WebAuthn handles for 2 accounts, want each its own", n)
	}
	if got, err := w.list(t); err != nil || len(got) != 2 || got[0] != a || got[1] != b {
		t.Errorf("List = %+v, %v; want alice then bob", got, err)
	}

	t.Run("not found", func(t *testing.T) { createAccountNotFound(t, w) })

	t.Run("refused as a bug", func(t *testing.T) { createAccountRefusedAsBug(t, w) })

	t.Run("a random source that fails", func(t *testing.T) { createAccountFailingRand(t, w) })
}

// createAccountCheckRow checks the users row of a, the account
// TestCreateAccount made: alice, its public ID, made from the CLI, not
// enrolled, with 32 random bytes as its WebAuthn handle.
func createAccountCheckRow(t *testing.T, w *world, a account.Account) {
	t.Helper()
	ctx := t.Context()
	var name, publicID, origin string
	var handle []byte
	var enrolled *int64
	if err := w.store.DB().QueryRowContext(ctx, `SELECT username, public_id, origin, webauthn_handle, enrolled_at FROM users WHERE id = ?`,
		a.ID).Scan(&name, &publicID, &origin, &handle, &enrolled); err != nil {
		t.Fatal(err)
	}
	if name != "alice" || publicID != a.PublicID.String() || origin != "cli" || enrolled != nil {
		t.Errorf("the row holds %s, %s, %s, enrolled %v; want alice, its public ID, cli, not enrolled", name, publicID, origin, enrolled)
	}
	if len(handle) != 32 || slices.Equal(handle, make([]byte, 32)) {
		t.Errorf("the WebAuthn handle is %d bytes, want 32 random bytes", len(handle))
	}
}

// createAccountNotFound checks that Find and Get of no account give
// false and no error.
func createAccountNotFound(t *testing.T, w *world) {
	t.Helper()
	if _, ok, err := w.accounts.Find(t.Context(), username(t, "nobody-here")); ok || err != nil {
		t.Errorf("Find of no account = %v, %v; want false, nil", ok, err)
	}
	if _, ok, err := w.accounts.Get(t.Context(), 999); ok || err != nil {
		t.Errorf("Get of no account = %v, %v; want false, nil", ok, err)
	}
	if _, ok, err := w.accounts.Find(t.Context(), account.Username{}); ok || err != nil {
		t.Errorf("Find of the zero Username = %v, %v; want false, nil", ok, err)
	}
}

// createAccountRefusedAsBug checks that Create refuses a NewAccount with
// a field missing, or made by an actor its origin does not have, with an
// error that is no app.Error, and makes no account.
func createAccountRefusedAsBug(t *testing.T, w *world) {
	t.Helper()
	for name, n := range map[string]struct {
		by app.Actor
		a  app.NewAccount
	}{
		"no username":          {app.ActorOperatorCLI, app.NewAccount{Role: account.RoleUser, State: account.StateActive, Origin: app.OriginCLI}},
		"no role":              {app.ActorOperatorCLI, app.NewAccount{Username: username(t, "c1"), State: account.StateActive, Origin: app.OriginCLI}},
		"no state":             {app.ActorOperatorCLI, app.NewAccount{Username: username(t, "c2"), Role: account.RoleUser, Origin: app.OriginCLI}},
		"no origin":            {app.ActorOperatorCLI, app.NewAccount{Username: username(t, "c3"), Role: account.RoleUser, State: account.StateActive}},
		"the CLI as a visitor": {app.ActorAccount, app.NewAccount{Username: username(t, "c4"), Role: account.RoleUser, State: account.StateActive, Origin: app.OriginCLI}},
		"a sign-up by the CLI": {app.ActorOperatorCLI, app.NewAccount{Username: username(t, "c5"), Role: account.RoleUser, State: account.StateActive, Origin: app.OriginSignup}},
	} {
		_, err := w.accounts.Create(t.Context(), n.by, n.a)
		if _, isApp := errors.AsType[app.Error](err); err == nil || isApp {
			t.Errorf("%s: Create = %v, want an error that is no app.Error", name, err)
		}
	}
	if n := count(t, w.store, `SELECT count(*) FROM users`); n != 2 {
		t.Errorf("%d accounts after the refusals, want 2", n)
	}
}

// createAccountFailingRand checks that Create makes no account from a
// random source that fails, runs dry or gives zeros.
func createAccountFailingRand(t *testing.T, w *world) {
	t.Helper()
	for name, rnd := range map[string]io.Reader{
		"fails":    failingRand{},
		"runs dry": &shortRand{n: 16},
		"zeros":    zeroRand{},
		// The public ID's 16 bytes, then zeros for the handle.
		"zeros for the handle": io.MultiReader(&shortRand{n: 16}, zeroRand{}),
	} {
		accounts, err := app.NewAccounts(app.AccountsDeps{
			Store: w.store, Sessions: w.sessions, Log: w.log, Clock: w.clock.now, Rand: rnd,
			Logger: slog.New(slog.DiscardHandler), Core: newCore(t), Keyring: w.keys,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := accounts.Create(t.Context(), app.ActorOperatorCLI, app.NewAccount{
			Username: username(t, "dora"), Role: account.RoleUser, State: account.StateActive, Origin: app.OriginCLI,
		}); err == nil {
			t.Errorf("%s: Create succeeded", name)
		}
	}
	if n := count(t, w.store, `SELECT count(*) FROM users WHERE username = 'dora'`); n != 0 {
		t.Error("an account was made from a random source that failed")
	}
}

// zeroRand is a random source that gives only zeros.
type zeroRand struct{}

func (zeroRand) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func TestCreateRefusesTakenAndTombstoned(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	w.create(t, "bob", account.RoleUser, app.OriginCLI)
	exec(t, w.store, `INSERT INTO username_tombstones (username) VALUES ('carol')`)
	for _, name := range []string{"Bob", "bob", "carol", "CAROL"} {
		_, err := w.accounts.Create(ctx, app.ActorOperatorCLI, app.NewAccount{
			Username: username(t, name), Role: account.RoleUser, State: account.StateActive, Origin: app.OriginCLI,
		})
		wantInvalid(t, err, app.FieldUsername, app.Taken)
	}
	if n := count(t, w.store, `SELECT count(*) FROM users`); n != 1 {
		t.Errorf("%d accounts, want bob alone", n)
	}
	if n := count(t, w.store, `SELECT count(*) FROM security_events`); n != 1 {
		t.Errorf("%d events, want bob's account-created alone", n)
	}
}

func TestCreateSecondOwnerRefused(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	w.create(t, "olga", account.RoleOwner, app.OriginCLI)
	_, err := w.accounts.Create(ctx, app.ActorOperatorCLI, app.NewAccount{
		Username: username(t, "pat"), Role: account.RoleOwner, State: account.StateActive, Origin: app.OriginCLI,
	})
	if _, ok := errors.AsType[*app.ConflictError](err); !ok {
		t.Errorf("a second owner: %v, want *app.ConflictError", err)
	}
	if _, ok, err := w.accounts.Find(ctx, username(t, "pat")); ok || err != nil {
		t.Errorf("the refused owner was made (%v, %v)", ok, err)
	}
	if a := w.create(t, "pat", account.RoleAdmin, app.OriginCLI); a.Role != account.RoleAdmin {
		t.Errorf("pat as an admin: %v", a.Role)
	}
}

func TestCreateInsideTransaction(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	n := app.NewAccount{Username: username(t, "quinn"), Role: account.RoleUser, State: account.StateActive, Origin: app.OriginSignup}
	refused := errors.New("the row beside the account is refused")
	if _, err := w.accounts.CreateThen(ctx, app.ActorAccount, n, func(*storedb.Queries) error { return refused }); !errors.Is(err, refused) {
		t.Fatalf("CreateThen = %v, want the refusal", err)
	}
	if got := count(t, w.store, `SELECT count(*) FROM users`) + count(t, w.store, `SELECT count(*) FROM security_events`); got != 0 {
		t.Errorf("%d rows left by a transaction that failed, want none", got)
	}
	a, err := w.accounts.CreateThen(ctx, app.ActorAccount, n, func(q *storedb.Queries) error {
		// The account is there for the rest of the transaction.
		if _, err := q.AccountByUsername(ctx, storedb.AccountByUsernameParams{Username: "quinn"}); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatalf("CreateThen: %v", err)
	}
	w.wantKinds(t, a.ID, app.EventAccountCreated)
}

func TestSetRole(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	dana := w.create(t, "dana", account.RoleUser, app.OriginCLI)
	w.clock.set(start.Add(time.Hour))
	if err := w.accounts.SetRole(ctx, app.ByOperator{}, dana.Username, account.RoleAdmin); err != nil {
		t.Fatalf("SetRole: %v", err)
	}
	if got := w.get(t, dana.ID).Role; got != account.RoleAdmin {
		t.Errorf("role %v, want admin", got)
	}
	events := w.wantKinds(t, dana.ID, app.EventRoleChanged, app.EventAccountCreated)
	if r, ok := events[0].Detail.Role(); !ok || r != account.RoleAdmin || events[0].Detail.String() != "admin" ||
		events[0].Actor != app.ActorOperatorCLI || !events[0].At.Equal(start.Add(time.Hour)) {
		t.Errorf("the event is %+v, want role-changed to admin, by the operator, an hour in", events[0])
	}

	// The role it has already changes nothing, and records nothing.
	if err := w.accounts.SetRole(ctx, app.ByOperator{}, dana.Username, account.RoleAdmin); err != nil {
		t.Errorf("SetRole to the same role: %v", err)
	}
	w.wantKinds(t, dana.ID, app.EventRoleChanged, app.EventAccountCreated)

	// Ownership moves only by a transfer, to it or from it.
	olga := w.create(t, "olga", account.RoleOwner, app.OriginCLI)
	for name, c := range map[string]struct {
		who account.Username
		to  account.Role
	}{
		"to owner":   {dana.Username, account.RoleOwner},
		"from owner": {olga.Username, account.RoleAdmin},
	} {
		err := w.accounts.SetRole(ctx, app.ByOperator{}, c.who, c.to)
		wantInvalid(t, err, app.FieldRole, app.NotAllowed)
		if !errors.Is(err, account.ErrOwnerByTransfer) {
			t.Errorf("%s: %v, want ErrOwnerByTransfer", name, err)
		}
	}
	if w.get(t, dana.ID).Role != account.RoleAdmin || w.get(t, olga.ID).Role != account.RoleOwner {
		t.Error("a refused role change changed a role")
	}
	w.wantKinds(t, olga.ID, app.EventAccountCreated)

	if err := w.accounts.SetRole(ctx, app.ByOperator{}, username(t, "nobody-here"), account.RoleAdmin); err == nil {
		t.Error("SetRole of no account succeeded")
	} else if _, ok := errors.AsType[*app.NotFoundError](err); !ok {
		t.Errorf("SetRole of no account: %v, want *app.NotFoundError", err)
	}
	if err := w.accounts.SetRole(ctx, app.ByOperator{}, dana.Username, 0); err == nil {
		t.Error("SetRole to the zero Role succeeded")
	}
}

// insertDevice stores a device cookie of user, with the hash hash.
func insertDevice(t *testing.T, s *store.Store, user auth.UserID, hash string) {
	t.Helper()
	exec(t, s, `INSERT INTO device_cookies (token_hash, user_id, created_at, expires_at) VALUES (?, ?, 1, 2)`, []byte(hash), user)
}

func TestDisableEnable(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	erin := w.create(t, "erin", account.RoleUser, app.OriginCLI)
	frank := w.create(t, "frank", account.RoleUser, app.OriginCLI)
	erinSessions := []string{renew(t, w.sessions, erin.ID).Value, renew(t, w.sessions, erin.ID).Value}
	frankSession := renew(t, w.sessions, frank.ID).Value
	insertDevice(t, w.store, erin.ID, "erin-phone")
	insertDevice(t, w.store, erin.ID, "erin-laptop")
	insertDevice(t, w.store, frank.ID, "frank-phone")
	memberOf(t, w.store, frank.ID, erin.ID)
	memberOf(t, w.store, erin.ID, frank.ID)

	if err := w.accounts.Disable(ctx, app.ByOperator{}, erin.Username); err != nil {
		t.Fatalf("Disable: %v", err)
	}
	if got := w.get(t, erin.ID).State; got != account.StateDisabled {
		t.Errorf("state %v, want disabled", got)
	}
	for _, v := range erinSessions {
		wantNoSession(t, w.sessions, v, "after Disable")
	}
	wantUser(t, w.sessions, frankSession, frank.ID, "another account's session, after Disable")
	if n := count(t, w.store, `SELECT count(*) FROM device_cookies WHERE user_id = ?`, erin.ID); n != 0 {
		t.Errorf("%d device cookies of the disabled account, want 0", n)
	}
	if n := count(t, w.store, `SELECT count(*) FROM device_cookies WHERE user_id = ?`, frank.ID); n != 1 {
		t.Errorf("%d device cookies of another account, want 1", n)
	}
	if n := memberSubscriptions(t, w.store, erin.ID); n != 0 {
		t.Errorf("%d subscriptions of the disabled account, want none", n)
	}
	if n := memberSubscriptions(t, w.store, frank.ID); n != 1 {
		t.Errorf("%d subscriptions of another account, want 1", n)
	}
	if e := w.wantKinds(t, erin.ID, app.EventDisabled, app.EventAccountCreated)[0]; e.Actor != app.ActorOperatorCLI {
		t.Errorf("disabled by %v, want the operator", e.Actor)
	}

	// Again, nothing changes, and nothing is recorded.
	if err := w.accounts.Disable(ctx, app.ByOperator{}, erin.Username); err != nil {
		t.Errorf("Disable again: %v", err)
	}
	w.wantKinds(t, erin.ID, app.EventDisabled, app.EventAccountCreated)

	if err := w.accounts.Enable(ctx, app.ByOperator{}, erin.Username); err != nil {
		t.Fatalf("Enable: %v", err)
	}
	if got := w.get(t, erin.ID).State; got != account.StateActive {
		t.Errorf("state %v, want active", got)
	}
	w.wantKinds(t, erin.ID, app.EventEnabled, app.EventDisabled, app.EventAccountCreated)
	if err := w.accounts.Enable(ctx, app.ByOperator{}, erin.Username); err != nil {
		t.Errorf("Enable of an active account: %v", err)
	}
	w.wantKinds(t, erin.ID, app.EventEnabled, app.EventDisabled, app.EventAccountCreated)

	t.Run("refused", func(t *testing.T) {
		olga := w.create(t, "olga", account.RoleOwner, app.OriginCLI)
		err := w.accounts.Disable(t.Context(), app.ByOperator{}, olga.Username)
		if _, ok := errors.AsType[*app.ConflictError](err); !ok || !errors.Is(err, app.ErrOwnerDisabled) {
			t.Errorf("Disable of the owner: %v, want *app.ConflictError and ErrOwnerDisabled", err)
		}
		gail := w.createIn(t, "gail", account.RoleUser, account.StatePending, app.OriginSignup)
		err = w.accounts.Enable(t.Context(), app.ByOperator{}, gail.Username)
		if _, ok := errors.AsType[*app.ConflictError](err); !ok || !errors.Is(err, app.ErrAwaitingApproval) {
			t.Errorf("Enable of a pending account: %v, want *app.ConflictError and ErrAwaitingApproval", err)
		}
		if w.get(t, olga.ID).State != account.StateActive || w.get(t, gail.ID).State != account.StatePending {
			t.Error("a refused change changed a state")
		}
		w.wantKinds(t, olga.ID, app.EventAccountCreated)
		w.wantKinds(t, gail.ID, app.EventAccountCreated)
		for name, f := range map[string]func() error{
			"Disable": func() error { return w.accounts.Disable(t.Context(), app.ByOperator{}, username(t, "nobody-here")) },
			"Enable":  func() error { return w.accounts.Enable(t.Context(), app.ByOperator{}, username(t, "nobody-here")) },
		} {
			if _, ok := errors.AsType[*app.NotFoundError](f()); !ok {
				t.Errorf("%s of no account: want *app.NotFoundError", name)
			}
		}
	})
}

func TestDisableRefusesPending(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	hank := w.createIn(t, "hank", account.RoleUser, account.StatePending, app.OriginSignup)
	session := renew(t, w.sessions, hank.ID).Value
	err := w.accounts.Disable(t.Context(), app.ByOperator{}, hank.Username)
	if _, ok := errors.AsType[*app.ConflictError](err); !ok || !errors.Is(err, app.ErrAwaitingApproval) {
		t.Errorf("Disable of a pending account: %v, want *app.ConflictError and ErrAwaitingApproval", err)
	}
	if got := w.get(t, hank.ID).State; got != account.StatePending {
		t.Errorf("state %v, want pending: an application is approved or declined, not turned off", got)
	}
	wantUser(t, w.sessions, session, hank.ID, "after the refused Disable")
	w.wantKinds(t, hank.ID, app.EventAccountCreated)
	// So no pending account becomes active by being turned off and on.
	if err := w.accounts.Enable(t.Context(), app.ByOperator{}, hank.Username); !errors.Is(err, app.ErrAwaitingApproval) {
		t.Errorf("Enable of the pending account: %v, want ErrAwaitingApproval", err)
	}
	if got := w.get(t, hank.ID).State; got != account.StatePending {
		t.Errorf("state %v, want pending", got)
	}
}

func TestTransferOwner(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	olga := w.create(t, "olga", account.RoleOwner, app.OriginCLI)
	pat := w.create(t, "pat", account.RoleAdmin, app.OriginCLI)
	w.enrol(t, pat.ID)
	before, owned, err := w.accounts.TransferOwner(ctx, app.ByOperator{}, pat.Username)
	if err != nil {
		t.Fatalf("TransferOwner: %v", err)
	}
	if !owned || before != olga.Username {
		t.Errorf("TransferOwner = %s, %v; want olga, who owned the site before", before, owned)
	}
	if w.get(t, olga.ID).Role != account.RoleAdmin || w.get(t, pat.ID).Role != account.RoleOwner {
		t.Error("olga is not an admin, or pat not the owner")
	}
	if e := w.wantKinds(t, olga.ID, app.EventGaveOwnership, app.EventAccountCreated)[0]; e.Actor != app.ActorOperatorCLI {
		t.Errorf("gave-ownership by %v, want the operator", e.Actor)
	}
	if e := w.wantKinds(t, pat.ID, app.EventBecameOwner, app.EventAccountCreated)[0]; e.Actor != app.ActorOperatorCLI {
		t.Errorf("became-owner by %v, want the operator", e.Actor)
	}

	// To the owner itself: nothing changes, and nothing is recorded.
	if before, owned, err := w.accounts.TransferOwner(ctx, app.ByOperator{}, pat.Username); err != nil || !owned ||
		before != pat.Username {
		t.Errorf("TransferOwner to the owner = %s, %v, %v; want pat itself", before, owned, err)
	}
	w.wantKinds(t, pat.ID, app.EventBecameOwner, app.EventAccountCreated)

	t.Run("an account that is not active is refused", func(t *testing.T) {
		quinn := w.createIn(t, "quinn", account.RoleUser, account.StatePending, app.OriginSignup)
		rita := w.create(t, "rita", account.RoleUser, app.OriginCLI)
		if err := w.accounts.Disable(t.Context(), app.ByOperator{}, rita.Username); err != nil {
			t.Fatal(err)
		}
		w.enrol(t, quinn.ID)
		w.enrol(t, rita.ID)
		for _, who := range []account.Account{quinn, rita} {
			_, _, err := w.accounts.TransferOwner(t.Context(), app.ByOperator{}, who.Username)
			if _, ok := errors.AsType[*app.ConflictError](err); !ok || !errors.Is(err, account.ErrNotActive) {
				t.Errorf("TransferOwner to %s: %v, want *app.ConflictError and ErrNotActive", who.Username, err)
			}
		}
		if w.get(t, pat.ID).Role != account.RoleOwner || w.get(t, quinn.ID).Role != account.RoleUser {
			t.Error("a refused transfer moved ownership")
		}
		if _, _, err := w.accounts.TransferOwner(t.Context(), app.ByOperator{}, username(t, "nobody-here")); !isNotFound(err) {
			t.Error("TransferOwner to no account: want *app.NotFoundError")
		}
	})

	t.Run("an account not set up is refused", func(t *testing.T) {
		una := w.create(t, "una", account.RoleAdmin, app.OriginSignup)
		_, _, err := w.accounts.TransferOwner(t.Context(), app.ByOperator{}, una.Username)
		if _, ok := errors.AsType[*app.ConflictError](err); !ok || !errors.Is(err, app.ErrNotEnrolled) {
			t.Errorf("TransferOwner to an account not set up: %v, want *app.ConflictError and ErrNotEnrolled", err)
		}
		if w.get(t, pat.ID).Role != account.RoleOwner || w.get(t, una.ID).Role != account.RoleAdmin {
			t.Error("a refused transfer moved ownership")
		}
		w.wantKinds(t, pat.ID, app.EventBecameOwner, app.EventAccountCreated)
	})

	t.Run("in one transaction", func(t *testing.T) {
		sam := w.create(t, "sam", account.RoleAdmin, app.OriginCLI)
		w.enrol(t, sam.ID)
		exec(t, w.store, `CREATE TRIGGER refuse_sam BEFORE UPDATE OF role ON users WHEN new.username = 'sam'
			BEGIN SELECT RAISE(ABORT, 'refused'); END`)
		if _, _, err := w.accounts.TransferOwner(t.Context(), app.ByOperator{}, sam.Username); err == nil {
			t.Fatal("TransferOwner succeeded past the refusal")
		}
		if w.get(t, pat.ID).Role != account.RoleOwner {
			t.Error("the owner was demoted by a transfer that failed")
		}
		w.wantKinds(t, pat.ID, app.EventBecameOwner, app.EventAccountCreated)
	})

	t.Run("with no owner", func(t *testing.T) {
		v := newWorld(t)
		tess := v.create(t, "tess", account.RoleAdmin, app.OriginCLI)
		v.enrol(t, tess.ID)
		if before, owned, err := v.accounts.TransferOwner(t.Context(), app.ByOperator{}, tess.Username); err != nil || owned {
			t.Fatalf("TransferOwner with no owner = %s, %v, %v; want no owner before, and no error", before, owned, err)
		}
		if v.get(t, tess.ID).Role != account.RoleOwner {
			t.Error("tess is not the owner")
		}
		v.wantKinds(t, tess.ID, app.EventBecameOwner, app.EventAccountCreated)
	})
}

func TestSweepUnenrolled(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	exec(t, w.store, `INSERT INTO invites (id, public_id, token_hash, made_by, max_uses, uses, expires_at, created_at)
		VALUES (100, 'invite', x'01', 'operator', 2, 1, ?, 1)`, ms(start.Add(time.Hour)))

	signup := w.createIn(t, "sally", account.RoleUser, account.StatePending, app.OriginSignup)
	withPassword := w.create(t, "with-password", account.RoleUser, app.OriginSignup)
	exec(t, w.store, `UPDATE users SET password_hash = 'stored' WHERE id = ?`, withPassword.ID)
	setup := w.create(t, "setup-owner", account.RoleOwner, app.OriginSetup)
	invited, err := w.accounts.Create(t.Context(), app.ActorAccount, app.WithInvite(app.NewAccount{
		Username: username(t, "invited"), Role: account.RoleUser, State: account.StateActive, Origin: app.OriginInvite,
	}, 100))
	if err != nil {
		t.Fatalf("Create(invited): %v", err)
	}
	provider := w.create(t, "provider", account.RoleUser, app.OriginProvider)
	cli := w.create(t, "cli", account.RoleUser, app.OriginCLI)
	enrolled := w.create(t, "enrolled", account.RoleUser, app.OriginSignup)
	w.enrol(t, enrolled.ID)
	session := renew(t, w.sessions, signup.ID).Value
	w.clock.set(start.Add(10 * time.Minute))
	young := w.create(t, "young", account.RoleUser, app.OriginSignup)

	w.clock.set(start.Add(30*time.Minute - time.Millisecond))
	if n, err := w.accounts.SweepUnenrolled(ctx); err != nil || n != 0 {
		t.Errorf("a millisecond before 30 min: SweepUnenrolled = %d, %v; want 0", n, err)
	}
	w.clock.set(start.Add(30 * time.Minute))
	if n, err := w.accounts.SweepUnenrolled(ctx); err != nil || n != 5 {
		t.Errorf("at 30 min: SweepUnenrolled = %d, %v; want 5", n, err)
	}
	for _, gone := range []account.Account{signup, withPassword, setup, invited, provider} {
		if _, ok, err := w.accounts.Get(ctx, gone.ID); ok || err != nil {
			t.Errorf("%s is still there (%v)", gone.Username, err)
		}
	}
	for _, kept := range []account.Account{cli, enrolled, young} {
		w.get(t, kept.ID)
	}
	if n := count(t, w.store, `SELECT count(*) FROM username_tombstones`); n != 0 {
		t.Errorf("%d tombstones, want none: an account never set up was never public", n)
	}
	if n := count(t, w.store, `SELECT uses FROM invites WHERE id = 100`); n != 0 {
		t.Errorf("the invite counts %d uses, want its use given back", n)
	}
	if n := count(t, w.store, `SELECT count(*) FROM security_events WHERE user_id = ?`, signup.ID); n != 0 {
		t.Errorf("%d events of a swept account, want none", n)
	}
	wantNoSession(t, w.sessions, session, "after the sweep")
	if n := count(t, w.store, `SELECT count(*) FROM sessions WHERE user_id = ?`, signup.ID); n != 0 {
		t.Errorf("%d sessions of the swept account are left, want them gone with it", n)
	}
	if _, ok, err := w.accounts.Find(ctx, signup.Username); ok || err != nil {
		t.Error("the swept account's name is still taken")
	}
	w.create(t, "sally", account.RoleUser, app.OriginSignup)

	w.clock.set(start.Add(40 * time.Minute))
	if n, err := w.accounts.SweepUnenrolled(ctx); err != nil || n != 1 {
		t.Errorf("at 40 min: SweepUnenrolled = %d, %v; want 1, the young account", n, err)
	}
}

func TestSweepUnenrolledKeepsOwners(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	// An owner that the setup page did not make, never set up: the sweep
	// keeps it, as a site without its owner cannot be set up again.
	vic := w.create(t, "vic", account.RoleUser, app.OriginSignup)
	exec(t, w.store, `UPDATE users SET role = 'owner' WHERE id = ?`, vic.ID)
	w.clock.set(start.Add(time.Hour))
	if n, err := w.accounts.SweepUnenrolled(t.Context()); err != nil || n != 0 {
		t.Errorf("SweepUnenrolled = %d, %v; want 0, the owner kept", n, err)
	}
	if w.get(t, vic.ID).Role != account.RoleOwner {
		t.Error("the owner is gone")
	}
}

// TestSweepUnenrolledCommitsEachBatch has the database refuse to delete
// the 501st account to be swept: the first 500 were deleted and committed
// in a transaction of their own.
func TestSweepUnenrolledCommitsEachBatch(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	const many, refused = 1203, 500
	if err := w.store.InTx(ctx, func(q *storedb.Queries) error {
		for i := range many {
			handle := make([]byte, 32)
			if _, err := rand.Read(handle); err != nil {
				return err
			}
			var b [16]byte
			b[0], b[1], b[2] = 1, byte(i>>8), byte(i)
			public, err := account.NewPublicID(b)
			if err != nil {
				return err
			}
			if _, err := q.InsertUser(ctx, storedb.InsertUserParams{
				PublicID: public.String(), Username: fmt.Sprintf("u%04d", i),
				Role: "user", State: "active", Origin: "signup", WebauthnHandle: handle,
				CreatedAt: ms(start) + int64(i),
			}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// A trigger takes no parameters, so the time is written into it.
	exec(t, w.store, fmt.Sprintf(`CREATE TRIGGER refuse_one BEFORE DELETE ON users WHEN old.created_at = %d
		BEGIN SELECT RAISE(ABORT, 'refused'); END`, ms(start)+refused))
	w.clock.set(start.Add(time.Hour))
	n, err := w.accounts.SweepUnenrolled(ctx)
	if err == nil || n != refused {
		t.Errorf("SweepUnenrolled = %d, %v; want %d and the refusal", n, err, refused)
	}
	if left := count(t, w.store, `SELECT count(*) FROM users`); left != many-refused {
		t.Errorf("%d accounts left, want %d: the batches before the refusal stay committed", left, many-refused)
	}
	exec(t, w.store, `DROP TRIGGER refuse_one`)
	if n, err := w.accounts.SweepUnenrolled(ctx); err != nil || n != many-refused {
		t.Errorf("the second sweep = %d, %v; want %d", n, err, many-refused)
	}
}

func TestListInBatches(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	const many = 1203
	if err := w.store.InTx(ctx, func(q *storedb.Queries) error {
		for i := range many {
			var b [16]byte
			if _, err := rand.Read(b[:]); err != nil {
				return err
			}
			id, err := account.NewPublicID(b)
			if err != nil {
				return err
			}
			if _, err := q.InsertUser(ctx, storedb.InsertUserParams{
				PublicID: id.String(), Username: fmt.Sprintf("u%04d", many-1-i), Role: "user", State: "active",
				Origin: "cli", WebauthnHandle: b[:], CreatedAt: ms(start),
			}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	all, err := w.list(t)
	if err != nil || len(all) != many {
		t.Fatalf("List gave %d accounts, %v; want %d", len(all), err, many)
	}
	for i, a := range all {
		if want := fmt.Sprintf("u%04d", i); a.Username.String() != want {
			t.Fatalf("account %d is %s, want %s: each once, in the order of their usernames", i, a.Username, want)
		}
	}
	stop := errors.New("enough")
	seen := 0
	err = w.accounts.List(ctx, func(account.Account) error {
		seen++
		if seen == 3 {
			return stop
		}
		return nil
	})
	if !errors.Is(err, stop) || seen != 3 {
		t.Errorf("List = %v after %d accounts; want the callback's error, after the 3rd", err, seen)
	}
}

func TestNewAccountsRefusesMissingDeps(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	full := app.AccountsDeps{
		Store: w.store, Sessions: w.sessions, Log: w.log, Clock: w.clock.now, Rand: rand.Reader,
		Logger: slog.New(slog.DiscardHandler), Core: newCore(t), Keyring: w.keys,
	}
	if _, err := app.NewAccounts(full); err != nil {
		t.Fatalf("NewAccounts with every dependency: %v", err)
	}
	for name, change := range map[string]func(*app.AccountsDeps){
		"store":    func(d *app.AccountsDeps) { d.Store = nil },
		"sessions": func(d *app.AccountsDeps) { d.Sessions = nil },
		"log":      func(d *app.AccountsDeps) { d.Log = nil },
		"clock":    func(d *app.AccountsDeps) { d.Clock = nil },
		"rand":     func(d *app.AccountsDeps) { d.Rand = nil },
		"logger":   func(d *app.AccountsDeps) { d.Logger = nil },
		"core":     func(d *app.AccountsDeps) { d.Core = nil },
		"keyring":  func(d *app.AccountsDeps) { d.Keyring = nil },
		"provider's name": func(d *app.AccountsDeps) {
			d.Provider = testProvider(t)
			d.Provider.Name = ""
		},
		// The ways name a provider the site does not offer.
		"provider in its ways": func(d *app.AccountsDeps) { d.Ways = testWays(t) },
		"ways' provider":       func(d *app.AccountsDeps) { d.Provider = testProvider(t) },
		"mode":                 func(d *app.AccountsDeps) { d.Mode = site.Mode(9) },
	} {
		d := full
		change(&d)
		if _, err := app.NewAccounts(d); err == nil {
			t.Errorf("NewAccounts without its %s returned no error", name)
		}
	}
	var zero *app.Accounts
	if err := zero.List(t.Context(), func(account.Account) error { return nil }); err == nil {
		t.Error("the nil Accounts listed accounts")
	}
}

// devices returns how many device cookies of user are stored.
func devices(t *testing.T, s *store.Store, user auth.UserID) int {
	t.Helper()
	return count(t, s, `SELECT count(*) FROM device_cookies WHERE user_id = ?`, user)
}

func TestSignOutUser(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	uma := w.create(t, "uma", account.RoleUser, app.OriginCLI)
	vic := w.create(t, "vic", account.RoleUser, app.OriginCLI)
	umas := []string{renew(t, w.sessions, uma.ID).Value, renew(t, w.sessions, uma.ID).Value}
	vics := renew(t, w.sessions, vic.ID).Value
	insertDevice(t, w.store, uma.ID, "uma-phone")
	insertDevice(t, w.store, uma.ID, "uma-laptop")
	insertDevice(t, w.store, vic.ID, "vic-phone")

	n, err := w.accounts.SignOutUser(ctx, app.ByOperator{}, uma.Username)
	if err != nil || n != 2 {
		t.Fatalf("SignOutUser = %d, %v; want 2 sessions ended", n, err)
	}
	for _, v := range umas {
		wantNoSession(t, w.sessions, v, "after SignOutUser")
	}
	if d := devices(t, w.store, uma.ID); d != 0 {
		t.Errorf("%d device cookies of the account signed out, want 0", d)
	}
	wantUser(t, w.sessions, vics, vic.ID, "another account's session")
	if d := devices(t, w.store, vic.ID); d != 1 {
		t.Errorf("%d device cookies of another account, want 1", d)
	}
	e := w.wantKinds(t, uma.ID, app.EventSignedOutEverywhere, app.EventAccountCreated)[0]
	if e.Actor != app.ActorOperatorCLI || e.Agent != (auth.Agent{}) || !e.At.Equal(start) {
		t.Errorf("the event %+v, want the operator's, with no browser, at %s", e, start)
	}
	w.wantKinds(t, vic.ID, app.EventAccountCreated)
	if got := w.notices(t, uma.ID); len(got) != 0 {
		t.Errorf("notices %v, want none: signing out changes no sign-in method", got)
	}

	// An account with no session is signed out all the same, and the log
	// says so: the operator asked.
	n, err = w.accounts.SignOutUser(ctx, app.ByOperator{}, uma.Username)
	if err != nil || n != 0 {
		t.Errorf("SignOutUser again = %d, %v; want 0", n, err)
	}
	w.wantKinds(t, uma.ID, app.EventSignedOutEverywhere, app.EventSignedOutEverywhere, app.EventAccountCreated)

	if _, err := w.accounts.SignOutUser(ctx, app.ByOperator{}, username(t, "nobody-here")); !isNotFound(err) {
		t.Errorf("SignOutUser of no account: %v, want *app.NotFoundError", err)
	}
	if _, err := w.accounts.SignOutUser(ctx, nil, vic.Username); err == nil {
		t.Error("SignOutUser by no actor: no error")
	}
	wantUser(t, w.sessions, vics, vic.ID, "after the refusals")
	w.wantKinds(t, vic.ID, app.EventAccountCreated)
}

func TestSignOutEveryone(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	uma := w.create(t, "uma", account.RoleUser, app.OriginCLI)
	vic := w.create(t, "vic", account.RoleAdmin, app.OriginCLI)
	pam := w.createIn(t, "pam", account.RoleUser, account.StatePending, app.OriginSignup)
	var all []string
	for _, a := range []account.Account{uma, uma, vic, pam} {
		all = append(all, renew(t, w.sessions, a.ID).Value)
	}
	insertDevice(t, w.store, uma.ID, "uma-phone")
	insertDevice(t, w.store, vic.ID, "vic-phone")

	n, err := w.accounts.SignOutEveryone(ctx, app.ActorOperatorCLI)
	if err != nil || n != 4 {
		t.Fatalf("SignOutEveryone = %d, %v; want 4 sessions ended", n, err)
	}
	for _, v := range all {
		wantNoSession(t, w.sessions, v, "after SignOutEveryone")
	}
	if d := count(t, w.store, `SELECT count(*) FROM device_cookies`); d != 0 {
		t.Errorf("%d device cookies, want 0", d)
	}
	for _, a := range []account.Account{uma, vic, pam} {
		e := w.wantKinds(t, a.ID, app.EventSignedOutEverywhere, app.EventAccountCreated)[0]
		if e.Actor != app.ActorOperatorCLI {
			t.Errorf("%s: the event's actor %v, want the operator", a.Username, e.Actor)
		}
	}
	if _, err := w.accounts.SignOutEveryone(ctx, 0); err == nil {
		t.Error("SignOutEveryone by no actor: no error")
	}
	// The actor is refused as a bug before any account is read, so also
	// where there is none.
	if _, err := newWorld(t).accounts.SignOutEveryone(ctx, 0); err == nil || !strings.Contains(err.Error(), "bug in Pisati") {
		t.Errorf("SignOutEveryone by no actor, with no account = %v; want the bug's error", err)
	}
}

// TestSignOutEveryoneInBatches checks every account is signed out, and
// gets its event, however many there are, rowBatch accounts in each
// transaction: the 501st's refusal leaves the first 500 signed out, and
// stops the rest.
func TestSignOutEveryoneInBatches(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	const many, refused = 1203, 500
	var ids []auth.UserID
	if err := w.store.InTx(ctx, func(q *storedb.Queries) error {
		for i := range many {
			var b [16]byte
			if _, err := rand.Read(b[:]); err != nil {
				return err
			}
			public, err := account.NewPublicID(b)
			if err != nil {
				return err
			}
			id, err := q.InsertUser(ctx, storedb.InsertUserParams{
				PublicID: public.String(), Username: fmt.Sprintf("u%04d", i), Role: "user", State: "active",
				Origin: "cli", WebauthnHandle: b[:], CreatedAt: ms(start),
			})
			if err != nil {
				return err
			}
			ids = append(ids, auth.UserID(id))
			if _, err := insertRawSession(ctx, q, auth.UserID(id), ms(start), ms(start.Add(time.Hour))); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	exec(t, w.store, fmt.Sprintf(`CREATE TRIGGER refuse_one BEFORE DELETE ON sessions WHEN old.user_id = %d
		BEGIN SELECT RAISE(ABORT, 'refused'); END`, ids[refused]))
	n, err := w.accounts.SignOutEveryone(ctx, app.ActorOperatorCLI)
	if err == nil || n != refused {
		t.Errorf("SignOutEveryone = %d, %v; want %d and the refusal", n, err, refused)
	}
	if left := countSessions(t, w.store); left != many-refused {
		t.Errorf("%d sessions left, want %d: the batches before the refusal stay committed", left, many-refused)
	}
	if e := count(t, w.store, `SELECT count(*) FROM security_events WHERE kind = 'signed-out-everywhere'`); e != refused {
		t.Errorf("%d accounts have the event, want the %d signed out", e, refused)
	}

	exec(t, w.store, `DROP TRIGGER refuse_one`)
	if n, err := w.accounts.SignOutEveryone(ctx, app.ActorOperatorCLI); err != nil || n != many-refused {
		t.Errorf("SignOutEveryone again = %d, %v; want the other %d", n, err, many-refused)
	}
	if left := countSessions(t, w.store); left != 0 {
		t.Errorf("%d sessions left, want none", left)
	}
	if e := count(t, w.store, `SELECT count(DISTINCT user_id) FROM security_events WHERE kind = 'signed-out-everywhere'`); e != many {
		t.Errorf("%d accounts have the event, want every one of the %d", e, many)
	}
}

// TestAccountsRefuseARowPisatiNeverWrote: an account's row holding what
// Pisati never writes, as when the database was changed by hand, is an
// error wherever it is read, never an account misread: a username that
// is no username, a public ID Pisati does not make, and an ID that is not
// above 0. Deleting such an account is refused too, and deletes nothing.
func TestAccountsRefuseARowPisatiNeverWrote(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change string
		// findable is whether the row is found by its username, which a
		// username that is no username is not.
		findable bool
		// ownRow is whether change adds a row of its own, the account
		// named zero with the ID 0, rather than changing alice's: its one
		// argument is then a good public ID, not alice's ID.
		ownRow bool
	}{
		"a username that is no username":   {`UPDATE users SET username = 'Not A Name' WHERE id = ?`, false, false},
		"a public ID Pisati does not make": {`UPDATE users SET public_id = 'short' WHERE id = ?`, true, false},
		"an ID that is not above 0": {`INSERT INTO users (id, public_id, username, role, state, origin, webauthn_handle,
			created_at) SELECT 0, ?, 'zero', 'user', 'active', 'cli', x'00', 1`, true, true},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			a := w.create(t, "alice", account.RoleUser, app.OriginCLI)
			id, u := a.ID, a.Username
			if c.ownRow {
				// A row like any other Pisati writes, a good public ID among
				// them, but for its ID.
				var b [16]byte
				b[0] = 1
				public, err := account.NewPublicID(b)
				if err != nil {
					t.Fatal(err)
				}
				exec(t, w.store, c.change, public.String())
				id, u = 0, username(t, "zero")
			} else {
				exec(t, w.store, c.change, a.ID)
			}
			if got, ok, err := w.accounts.Get(t.Context(), id); err == nil {
				t.Errorf("Get = %+v, %t, no error; want the row refused", got, ok)
			}
			if !c.findable {
				return
			}
			if got, ok, err := w.accounts.Find(t.Context(), u); err == nil {
				t.Errorf("Find = %+v, %t, no error; want the row refused", got, ok)
			}
			if err := w.accounts.Delete(t.Context(), &app.DeleteByOperator{Username: u}); err == nil || isNotFound(err) {
				t.Errorf("Delete = %v, want the row refused", err)
			}
			if n := count(t, w.store, `SELECT count(*) FROM username_tombstones`); n != 0 {
				t.Errorf("%d tombstones after the refused deletion, want none", n)
			}
		})
	}
}

// TestInviteOriginNeedsAnInvite: an account of the invite origin is made
// only with the invite that makes it, as Signups makes one; asked for
// without one, Create is refused as a bug, and makes nothing.
func TestInviteOriginNeedsAnInvite(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	_, err := w.accounts.Create(t.Context(), app.ActorAccount, app.NewAccount{
		Username: username(t, "ivo"), Role: account.RoleUser, State: account.StateActive, Origin: app.OriginInvite,
	})
	if err == nil || !strings.Contains(err.Error(), "with the invite that makes it") {
		t.Errorf("Create of an invite's account with no invite: %v, want the refusal of a bug", err)
	}
	if n := count(t, w.store, `SELECT count(*) FROM users WHERE username = 'ivo'`); n != 0 {
		t.Errorf("%d accounts made, want none", n)
	}
}

// TestAccountsUseTheSitesWays: Accounts judge a reset by how the site
// lets an account sign in, the ways serve gives them: while password
// sign-in is off, the password alone of an account that keeps a passkey
// is not reset, as its link would set up nothing, since the enrolment
// page then offers it nothing; while it is on, it is.
func TestAccountsUseTheSitesWays(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name      string
		passwords config.PasswordSignIn
		refused   bool
	}{
		{"password sign-in off", config.PasswordSignInOff, true},
		{"password sign-in on", config.PasswordSignInOn, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ways := testWays(t)
			ways.Passwords = tc.passwords
			s, _ := newStore(t)
			w := newSignInWorldWays(t, s, newFakeClock(at).now, newCheapVerifier(t), ways)
			kim := w.passwordAlone(t, "kim")
			w.passkey(t, kim.ID)
			_, _, err := w.accounts.Reset(t.Context(), app.ActorOperatorCLI, kim.Username, app.ResetPassword,
				app.ResetWhenLinkUsed)
			links := count(t, s, `SELECT count(*) FROM one_time_links WHERE user_id = ?`, kim.ID)
			switch {
			case tc.refused && (!isConflict(err) || !errors.Is(err, app.ErrResetSetsUpNothing) ||
				!errors.Is(err, app.ErrResetNeedsMethods)):
				t.Errorf("Reset = %v, want a *ConflictError wrapping ErrResetSetsUpNothing and ErrResetNeedsMethods", err)
			case tc.refused && links != 0:
				t.Errorf("a refused reset made %d links, want none", links)
			case !tc.refused && (err != nil || links != 1):
				t.Errorf("Reset = %v with %d links, want one link", err, links)
			}
		})
	}
}
