// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"encoding/base64"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
)

// setupSeed is the setup token the tests' operator gives: text, so that a
// leak of it is easy to see, spelt in base64 at run time, so that no
// spelling of a token sits in the source.
const setupSeed = "app-setup-token-for-the-tests-32"

// setupTyped is the setup token as the operator gives it to the visitor,
// and as the visitor types it.
func setupTyped() string {
	return base64.StdEncoding.EncodeToString([]byte(setupSeed))
}

// setupToken returns the setup token setupTyped spells.
func setupToken(t testing.TB) auth.SetupToken {
	t.Helper()
	tok, err := auth.ParseSetupToken([]byte(setupTyped() + "\n"))
	if err != nil {
		t.Fatalf("ParseSetupToken: %v", err)
	}
	return tok
}

// setupWorld is an enrolment world with the setup page's use case, given
// tok, which logs to setupLogs.
type setupWorld struct {
	*enrolWorld
	setup     *app.Setup
	setupLogs *logBuffer
}

func newSetupWorld(t *testing.T, tok auth.SetupToken) *setupWorld {
	t.Helper()
	w := &setupWorld{enrolWorld: newEnrolWorld(t), setupLogs: &logBuffer{}}
	var err error
	if w.setup, err = app.NewSetup(w.setupDeps(tok)); err != nil {
		t.Fatalf("NewSetup: %v", err)
	}
	return w
}

// setupDeps returns what the world's setup is made from, given tok.
func (w *setupWorld) setupDeps(tok auth.SetupToken) app.SetupDeps {
	return app.SetupDeps{
		Store: w.s, Accounts: w.accounts, Sessions: w.sessions, Token: tok,
		Logger: slog.New(slog.NewJSONHandler(w.setupLogs, nil)),
	}
}

// begin makes the owner name with the right token, from firefoxOnMac with
// no session, failing the test on an error, and returns the owner and the
// value of its session's cookie.
func (w *setupWorld) begin(t *testing.T, name string) (account.Account, string) {
	t.Helper()
	c, err := w.setup.Begin(t.Context(), setupTyped(), name, app.Session{}, firefoxOnMac)
	if err != nil {
		t.Fatalf("Begin(%s): %v", name, err)
	}
	a, ok, err := w.accounts.Find(t.Context(), username(t, name))
	if err != nil || !ok {
		t.Fatalf("Find(%s) after Begin = %v, %v", name, ok, err)
	}
	return a, c.Value
}

// done returns what Done says, failing the test on an error.
func (w *setupWorld) done(t *testing.T) bool {
	t.Helper()
	d, err := w.setup.Done(t.Context())
	if err != nil {
		t.Fatalf("Done: %v", err)
	}
	return d
}

// count returns what query, a count, finds in the world's database.
func (w *setupWorld) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := w.s.DB().QueryRowContext(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

// wantSetupInvalid fails the test unless err is an *app.InvalidError of
// field with reason.
func wantSetupInvalid(t *testing.T, what string, err error, field app.Field, reason app.Reason) {
	t.Helper()
	inv, ok := errors.AsType[*app.InvalidError](err)
	if !ok || inv.Field != field || inv.Reason != reason {
		t.Errorf("%s: %v, want *app.InvalidError of %s that %s", what, err, field, reason)
	}
}

// wantOwnerExists fails the test unless err is a *app.ConflictError wrapping
// app.ErrOwnerExists.
func wantOwnerExists(t *testing.T, what string, err error) {
	t.Helper()
	if _, ok := errors.AsType[*app.ConflictError](err); !ok || !errors.Is(err, app.ErrOwnerExists) {
		t.Errorf("%s: %v, want *app.ConflictError wrapping app.ErrOwnerExists", what, err)
	}
}

func TestNewSetupRefuses(t *testing.T) {
	t.Parallel()

	_, err := app.NewSetup(app.SetupDeps{})
	for _, field := range []string{"SetupDeps.Store", "SetupDeps.Accounts", "SetupDeps.Sessions", "SetupDeps.Logger"} {
		if err == nil || !strings.Contains(err.Error(), field) {
			t.Errorf("NewSetup with nothing: %v, want an error naming %s", err, field)
		}
	}

	var zero app.Setup
	if zero.Made() == nil || zero.HasToken() {
		t.Errorf("the zero Setup is made, or has a token: %v, %t", zero.Made(), zero.HasToken())
	}
	if _, err := zero.Done(t.Context()); err == nil {
		t.Error("the zero Setup's Done succeeded")
	}
	if _, err := zero.Begin(t.Context(), setupTyped(), "owen", app.Session{}, firefoxOnMac); err == nil {
		t.Error("the zero Setup's Begin succeeded")
	}
	var none *app.Setup
	if none.Made() == nil || none.HasToken() {
		t.Error("a nil Setup is made, or has a token")
	}

	// With no setup token, there is no setup page to set up from.
	w := newSetupWorld(t, auth.SetupToken{})
	if w.setup.HasToken() {
		t.Error("a Setup given the zero SetupToken has a token")
	}
	for _, typed := range []string{"", setupTyped()} {
		if _, err := w.setup.Begin(t.Context(), typed, "owen", app.Session{}, firefoxOnMac); !isNotFound(err) {
			t.Errorf("Begin(%q) with no setup token: %v, want *app.NotFoundError", typed, err)
		}
	}
	if n := w.count(t, `SELECT count(*) FROM users`); n != 0 {
		t.Errorf("%d accounts made with no setup token", n)
	}
}

// TestSetupChecksTheTokenFirst gives a wrong setup token with names of
// each kind: each is the same *app.InvalidError of the token, so that a wrong
// token tells nothing of the name, makes nothing, and is told to the
// operator once, never with what was typed.
func TestSetupChecksTheTokenFirst(t *testing.T) {
	t.Parallel()

	w := newSetupWorld(t, setupToken(t))
	w.newcomer(t, "taken", account.StateActive)
	right := setupTyped()
	other := base64.StdEncoding.EncodeToString([]byte("not-the-setup-token-it-was-given"))
	wrong := []string{"", "\n", other, right[:30], right + "x", strings.ToLower(right)}
	names := []string{"owen", "Bad_Name", "x", "admin", "taken", ""}
	for _, typed := range wrong {
		for _, name := range names {
			_, err := w.setup.Begin(t.Context(), typed, name, app.Session{}, firefoxOnMac)
			wantSetupInvalid(t, "a wrong token and the name "+name, err, app.FieldToken, app.Wrong)
		}
	}
	if n := w.count(t, `SELECT count(*) FROM users`); n != 1 {
		t.Errorf("%d accounts after wrong tokens, want only taken's", n)
	}
	logged := w.setupLogs.String()
	if got, want := strings.Count(logged, `"msg":"wrong setup token typed on the setup page"`), len(wrong)*len(names); got != want ||
		strings.Count(logged, `"level":"WARN"`) != want || strings.Count(logged, "\n") != want {
		t.Errorf("the operator's log holds %d records of a wrong token, want %d, each a warning, and no other:\n%s", got, want, logged)
	}
	for _, typed := range append(wrong[2:], right, setupSeed) {
		if strings.Contains(logged, typed) {
			t.Errorf("the operator's log holds what was typed, %q:\n%s", typed, logged)
		}
	}
	if w.done(t) {
		t.Error("Done after wrong tokens")
	}
}

func TestSetupBegin(t *testing.T) {
	t.Parallel()

	w := newSetupWorld(t, setupToken(t))
	taken, _ := w.newcomer(t, "taken", account.StateActive)
	right := setupTyped()

	// The right token, with a name that cannot be the owner's.
	for _, c := range []struct {
		name   string
		reason app.Reason
		cause  error
	}{
		{"Bad_Name", app.Malformed, account.ErrUsernameForm},
		{"x", app.Malformed, account.ErrUsernameLength},
		{"", app.Malformed, account.ErrUsernameLength},
		{"admin", app.NotAllowed, account.ErrUsernameReserved},
		{"taken", app.Taken, nil},
	} {
		_, err := w.setup.Begin(t.Context(), right, c.name, app.Session{}, firefoxOnMac)
		wantSetupInvalid(t, "the name "+c.name, err, app.FieldUsername, c.reason)
		if c.cause != nil && !errors.Is(err, c.cause) {
			t.Errorf("the name %s: %v, want it to wrap %v", c.name, err, c.cause)
		}
	}
	if n := w.count(t, `SELECT count(*) FROM users`); n != 1 {
		t.Errorf("%d accounts after names refused, want only taken's", n)
	}

	// The right token, as the operator's file holds it or in the other
	// alphabet, and a name: the owner, and its first session, which ends
	// the browser's own.
	prevValue := renewWith(t, w.sessions, taken.ID, auth.MethodEnrolment, firefoxOnMac).Value
	prev := w.session(t, prevValue)
	c, err := w.setup.Begin(t.Context(), right+"\n", "Owner-Name", prev, firefoxOnMac)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	if c.Name != w.sessions.CookieName() || c.Value == "" {
		t.Errorf("Begin gave the cookie %q, want the session cookie %q", c.Name, w.sessions.CookieName())
	}
	owner, ok, err := w.accounts.Find(t.Context(), username(t, "owner-name"))
	if err != nil || !ok {
		t.Fatalf("Find(owner-name) = %v, %v", ok, err)
	}
	if owner.Role != account.RoleOwner || owner.State != account.StateActive || owner.Methods != (account.Methods{}) {
		t.Errorf("the owner is %s, %s, with %+v, want an active owner with no sign-in method", owner.Role, owner.State, owner.Methods)
	}
	if n := w.count(t, `SELECT count(*) FROM users WHERE id = ? AND origin = 'setup' AND enrolled_at IS NULL`, owner.ID); n != 1 {
		t.Error("the owner is not of the origin setup, not yet set up")
	}
	if n := w.count(t, `SELECT count(*) FROM security_events WHERE user_id = ? AND kind = 'account-created' AND actor = 'account'`,
		owner.ID); n != 1 {
		t.Errorf("the owner's security log records %d account-created by the account, want 1", n)
	}
	s := w.session(t, c.Value)
	if id, _ := s.User(); id != owner.ID || s.Method() != auth.MethodEnrolment || s.Scope() != account.ScopeEnrol {
		t.Errorf("the session is of %d, %s, scope %d; want the owner's, enrolment, enrol", id, s.Method(), s.Scope())
	}
	wantNoSession(t, w.sessions, prevValue, "the browser's session before the setup")
	if n := w.count(t, `SELECT count(*) FROM sessions WHERE user_id = ?`, taken.ID); n != 1 {
		t.Errorf("taken has %d sessions, want 1: the browser's own ended, and no other", n)
	}
	setupBeginCheckLogs(t, w, owner, right, c.Value)
	if w.done(t) {
		t.Error("Done before the owner has set up how it signs in")
	}

	// A second owner, whatever its name, while there is one.
	for _, name := range []string{"second", "Bad_Name", "taken"} {
		_, err := w.setup.Begin(t.Context(), right, name, app.Session{}, firefoxOnMac)
		wantOwnerExists(t, "a second owner, "+name, err)
	}
	if n := w.count(t, `SELECT count(*) FROM users`); n != 2 {
		t.Errorf("%d accounts, want taken and the owner", n)
	}
}

// setupBeginCheckLogs checks the logs once Begin made owner with right,
// the setup token, and gave its session the ID value: the operator's log
// tells of the owner once, by its public ID, the session records of the
// browser's session ended and the owner's started, and no log holds the
// token or the session's ID.
func setupBeginCheckLogs(t *testing.T, w *setupWorld, owner account.Account, right, value string) {
	t.Helper()
	logged := w.setupLogs.String()
	if !strings.Contains(logged, `"msg":"site's owner made on the setup page, and its browser sent to set up how the owner signs in"`) ||
		!strings.Contains(logged, `"account":"`+owner.PublicID.String()+`"`) || strings.Count(logged, `"level":"INFO"`) != 1 {
		t.Errorf("the operator's log does not tell of the owner, by its public ID, once:\n%s", logged)
	}
	sessions := w.sessionLogs.String()
	if !strings.Contains(sessions, `"reason":"the browser signed in again"`) ||
		!strings.Contains(sessions, `"msg":"session started","account":"`+owner.PublicID.String()+`"`) {
		t.Errorf("the session records do not tell of the browser's session ended and the owner's started:\n%s", sessions)
	}
	for _, out := range []string{logged, sessions, w.logs.String()} {
		if strings.Contains(out, right) || strings.Contains(out, setupSeed) || strings.Contains(out, value) {
			t.Errorf("a log holds the setup token or the session's ID:\n%s", out)
		}
	}
}

// TestSetupOwnerEnrolsAsAnyAccount follows the owner the setup page made
// through its enrolment: a password, an authenticator app and recovery
// codes, whose finish signs it in, with a full session and a device
// cookie, as any account's first enrolment does, and sets the site up.
func TestSetupOwnerEnrolsAsAnyAccount(t *testing.T) {
	t.Parallel()

	w := newSetupWorld(t, setupToken(t))
	owner, value := w.begin(t, "owen")
	w.setPassword(t, value)
	_, tok, key := w.startTOTP(t, value, auth.Token{})
	w.confirm(t, value, tok, key)
	w.codes(t, value, tok)
	r := w.finish(t, value, tok, app.DeviceCookie{})
	in, ok := r.(*app.SignedIn)
	if !ok {
		t.Fatalf("Finish = %T, want *app.SignedIn", r)
	}
	if in.Scope != account.ScopeFull || in.Session.Value == "" || in.Device.Value == "" {
		t.Errorf("Finish signed in with the scope %d, a session %t and a device cookie %t; want full, both",
			in.Scope, in.Session.Value != "", in.Device.Value != "")
	}
	if s := w.session(t, in.Session.Value); s.Method() != auth.MethodPasswordTOTP {
		t.Errorf("the owner's session is of %s, want password+totp", s.Method())
	}
	if !w.enrolled(t, owner.ID) || !w.done(t) {
		t.Error("the owner is not set up, or the site is not, once it has finished")
	}
	_, err := w.setup.Begin(t.Context(), setupTyped(), "second", app.Session{}, firefoxOnMac)
	wantOwnerExists(t, "a second owner once the first is set up", err)
}

// TestSetupDone reads whether the site is set up: not with no owner, nor
// with one not yet set up, which pisati user create may have made too;
// once one has set up how it signs in, and from then on without reading
// the database again.
func TestSetupDone(t *testing.T) {
	t.Parallel()

	w := newSetupWorld(t, setupToken(t))
	if w.done(t) {
		t.Error("Done with no account")
	}
	owner, err := w.accounts.Create(t.Context(), app.ActorOperatorCLI, app.NewAccount{
		Username: username(t, "olga"), Role: account.RoleOwner, State: account.StateActive, Origin: app.OriginCLI,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Read each time while the site is not set up.
	for range 2 {
		if w.done(t) {
			t.Error("Done with an owner not yet set up")
		}
	}
	_, err = w.setup.Begin(t.Context(), setupTyped(), "owen", app.Session{}, firefoxOnMac)
	wantOwnerExists(t, "an owner the command line made", err)

	exec(t, w.s, `UPDATE users SET enrolled_at = ? WHERE id = ?`, ms(w.now()), owner.ID)
	if !w.done(t) {
		t.Error("Done = false once the owner is set up")
	}
	// Cached: a Setup that has found the site set up reads no more.
	exec(t, w.s, `UPDATE users SET enrolled_at = NULL WHERE id = ?`, owner.ID)
	if !w.done(t) {
		t.Error("Done = false after it found the site set up")
	}
	fresh, err := app.NewSetup(w.setupDeps(setupToken(t)))
	if err != nil {
		t.Fatal(err)
	}
	if d, err := fresh.Done(t.Context()); err != nil || d {
		t.Errorf("a new Setup's Done = %t, %v; want it to read the database, false", d, err)
	}
}

// state returns what State says, failing the test on an error.
func (w *setupWorld) state(t *testing.T) app.SiteState {
	t.Helper()
	st, err := w.setup.State(t.Context())
	if err != nil {
		t.Fatalf("State: %v", err)
	}
	return st
}

// TestSetupState reads how far the site is set up: no owner, though other
// accounts; an owner the command line made, not yet set up; and the owner
// set up, from then on without reading the database again, as Done.
func TestSetupState(t *testing.T) {
	t.Parallel()

	w := newSetupWorld(t, auth.SetupToken{})
	if got := w.state(t); got != app.SiteNoOwner {
		t.Errorf("State with no account = %d, want SiteNoOwner", got)
	}
	w.newcomer(t, "uma", account.StateActive)
	if got := w.state(t); got != app.SiteNoOwner {
		t.Errorf("State with an account but no owner = %d, want SiteNoOwner", got)
	}
	owner, err := w.accounts.Create(t.Context(), app.ActorOperatorCLI, app.NewAccount{
		Username: username(t, "olga"), Role: account.RoleOwner, State: account.StateActive, Origin: app.OriginCLI,
	})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if got := w.state(t); got != app.SiteOwnerNotSetUp {
			t.Errorf("State with an owner not yet set up = %d, want SiteOwnerNotSetUp", got)
		}
	}
	exec(t, w.s, `UPDATE users SET enrolled_at = ? WHERE id = ?`, ms(w.now()), owner.ID)
	if got := w.state(t); got != app.SiteSetUp || !w.done(t) {
		t.Errorf("State once the owner is set up = %d, Done %t; want SiteSetUp, true", got, w.done(t))
	}
	exec(t, w.s, `UPDATE users SET enrolled_at = NULL WHERE id = ?`, owner.ID)
	if got := w.state(t); got != app.SiteSetUp {
		t.Errorf("State after it found the site set up = %d, want SiteSetUp", got)
	}
}

// TestSetupAbandonedFreesThePlace leaves the owner the setup page made
// without setting it up: until UnenrolledLimit after its making, a second
// owner is refused; then the sweep of accounts never set up takes it, and
// setup works again.
func TestSetupAbandonedFreesThePlace(t *testing.T) {
	t.Parallel()

	w := newSetupWorld(t, setupToken(t))
	first, value := w.begin(t, "owen")
	w.clock.set(at.Add(app.UnenrolledLimit - time.Millisecond))
	if n, err := w.accounts.SweepUnenrolled(t.Context()); err != nil || n != 0 {
		t.Errorf("SweepUnenrolled before the limit = %d, %v; want 0, nil", n, err)
	}
	_, err := w.setup.Begin(t.Context(), setupTyped(), "second", app.Session{}, firefoxOnMac)
	wantOwnerExists(t, "a second owner before the first is swept", err)

	w.clock.set(at.Add(app.UnenrolledLimit))
	if n, err := w.accounts.SweepUnenrolled(t.Context()); err != nil || n != 1 {
		t.Errorf("SweepUnenrolled at the limit = %d, %v; want 1, nil", n, err)
	}
	if _, ok, err := w.accounts.Get(t.Context(), first.ID); err != nil || ok {
		t.Errorf("the abandoned owner is still there: %v, %v", ok, err)
	}
	wantNoSession(t, w.sessions, value, "the abandoned owner's session")
	second, _ := w.begin(t, "second")
	if second.Role != account.RoleOwner || w.done(t) {
		t.Errorf("the second owner is %s, and the site set up %t; want an owner, not yet", second.Role, w.done(t))
	}
}

// TestSetupRaceOneOwner sends two right setup tokens at once, with
// different names: one makes the owner, and the other is told the site
// has one, never a failure of the server's.
func TestSetupRaceOneOwner(t *testing.T) {
	t.Parallel()

	for range 5 {
		w := newSetupWorld(t, setupToken(t))
		errs := make([]error, 2)
		var start, wg sync.WaitGroup
		start.Add(1)
		for i, name := range []string{"first", "second"} {
			wg.Go(func() {
				start.Wait()
				_, errs[i] = w.setup.Begin(t.Context(), setupTyped(), name, app.Session{}, firefoxOnMac)
			})
		}
		start.Done()
		wg.Wait()
		won, lost := 0, 0
		for _, err := range errs {
			switch {
			case err == nil:
				won++
			case errors.Is(err, app.ErrOwnerExists):
				wantOwnerExists(t, "the second of two at once", err)
				lost++
			default:
				t.Errorf("one of two at once: %v, want nil or *app.ConflictError", err)
			}
		}
		if won != 1 || lost != 1 {
			t.Errorf("of two at once, %d made the owner and %d were refused, want one each", won, lost)
		}
		if n := w.count(t, `SELECT count(*) FROM users WHERE role = 'owner'`); n != 1 {
			t.Errorf("%d owners after two at once, want 1", n)
		}
	}
}
