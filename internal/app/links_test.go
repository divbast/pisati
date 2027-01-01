// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/store"
)

// linkWorld is an enrolment world with the one-time links, which log to
// linkLogs.
type linkWorld struct {
	*enrolWorld
	links    *app.Links
	linkLogs *logBuffer
}

func newLinkWorld(t *testing.T) *linkWorld {
	t.Helper()
	w := &linkWorld{enrolWorld: newEnrolWorld(t), linkLogs: &logBuffer{}}
	var err error
	if w.links, err = app.NewLinks(w.linksDeps(t)); err != nil {
		t.Fatalf("NewLinks: %v", err)
	}
	return w
}

// linksDeps returns what the world's links are made from.
func (w *linkWorld) linksDeps(t testing.TB) app.LinksDeps {
	t.Helper()
	return app.LinksDeps{
		Store: w.s, Sessions: w.sessions, Log: w.log, Throttle: w.throttle,
		Logger: slog.New(slog.NewJSONHandler(w.linkLogs, nil)), Clock: w.now, Ways: w.ways,
	}
}

// created makes the account name with the role r and a one-time link that
// sets it up, as pisati user create does, failing the test on an error.
func (w *linkWorld) created(t *testing.T, name string, r account.Role) (account.Account, app.IssuedLink) {
	t.Helper()
	a, link, err := w.accounts.CreateWithLink(t.Context(), app.ActorOperatorCLI, app.NewAccount{
		Username: username(t, name), Role: r, State: account.StateActive, Origin: app.OriginCLI,
	})
	if err != nil {
		t.Fatalf("CreateWithLink(%s): %v", name, err)
	}
	return a, link
}

// reset makes the link that resets name as k says, as pisati user reset
// does, failing the test on an error.
func (w *linkWorld) reset(t *testing.T, name string, k app.ResetKind) app.IssuedLink {
	t.Helper()
	_, link, err := w.accounts.Reset(t.Context(), app.ActorOperatorCLI, username(t, name), k, app.ResetWhenLinkUsed)
	if err != nil {
		t.Fatalf("Reset(%s, %s): %v", name, k, err)
	}
	return link
}

// resetAtOnce resets name as k says, at once, and makes the link that sets
// it up again, as pisati user reset --now does, failing the test on an
// error.
func (w *linkWorld) resetAtOnce(t *testing.T, name string, k app.ResetKind) app.IssuedLink {
	t.Helper()
	_, link, err := w.accounts.Reset(t.Context(), app.ActorOperatorCLI, username(t, name), k, app.ResetAtOnce)
	if err != nil {
		t.Fatalf("Reset(%s, %s, at once): %v", name, k, err)
	}
	return link
}

// use spends link from firefoxOnMac, with no session and no device
// cookie, failing the test on an error, and returns what it gives.
func (w *linkWorld) use(t *testing.T, link app.IssuedLink) app.UsedLink {
	t.Helper()
	used, err := w.links.Use(t.Context(), link.Token, app.Session{}, firefoxOnMac, app.DeviceCookie{})
	if err != nil {
		t.Fatalf("Use: %v", err)
	}
	return used
}

// wantDead fails the test unless the link t names neither shows nor
// spends: a *app.NotFoundError each time.
func (w *linkWorld) wantDead(t *testing.T, what string, tok auth.Token) {
	t.Helper()
	if v, err := w.links.Check(t.Context(), tok); !isNotFound(err) {
		t.Errorf("%s: Check = %+v, %v; want *app.NotFoundError", what, v, err)
	}
	if _, err := w.links.Use(t.Context(), tok, app.Session{}, firefoxOnMac, app.DeviceCookie{}); !isNotFound(err) {
		t.Errorf("%s: Use = %v, want *app.NotFoundError", what, err)
	}
}

// wantRecord fails the test unless logs holds a record with the message
// msg whose fields hold want.
func wantRecord(t *testing.T, logs *logBuffer, msg string, want map[string]string) {
	t.Helper()
	for line := range strings.Lines(logs.String()) {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("a log line is not JSON: %v: %s", err, line)
		}
		if rec["msg"] != msg {
			continue
		}
		if !slices.ContainsFunc(slices.Collect(maps.Keys(want)), func(k string) bool { return rec[k] != want[k] }) {
			return
		}
	}
	t.Errorf("no record %q with %v in:\n%s", msg, want, logs)
}

// stateDirOf returns the directory that holds s's database.
func stateDirOf(t *testing.T, s *store.Store) string {
	t.Helper()
	var file string
	if err := s.DB().QueryRowContext(t.Context(), `SELECT file FROM pragma_database_list WHERE name = 'main'`).
		Scan(&file); err != nil {
		t.Fatal(err)
	}
	return filepath.Dir(file)
}

// devicesOf returns how many device rows the account user has.
func (w *linkWorld) devicesOf(t *testing.T, user auth.UserID) int {
	t.Helper()
	return count(t, w.s, `SELECT count(*) FROM device_cookies WHERE user_id = ?`, user)
}

// resets returns the kinds of user's reset events, oldest first, each
// with its actor.
func (w *linkWorld) resets(t *testing.T, user auth.UserID) []string {
	t.Helper()
	events, err := w.log.All(t.Context(), user)
	if err != nil {
		t.Fatalf("All: %v", err)
	}
	var out []string
	for _, e := range events {
		if e.Kind == app.EventReset {
			k, _ := e.Detail.Reset()
			out = append(out, k.String()+" by "+e.Actor.String())
		}
	}
	return out
}

// TestCreateWithLink: the account is made by the operator, with no
// sign-in method, and its link in the same transaction: 43 characters of
// token, working for 24 hours, of which the database keeps the SHA-256
// alone. Its page names the account.
func TestCreateWithLink(t *testing.T) {
	t.Parallel()
	w := newLinkWorld(t)
	a, link := w.created(t, "lena", account.RoleAdmin)
	if a.Methods != (account.Methods{}) || a.Role != account.RoleAdmin || a.State != account.StateActive {
		t.Errorf("the account is %+v, want an active admin with no method", a)
	}
	if got := count(t, w.s, `SELECT count(*) FROM users WHERE id = ? AND origin = 'cli' AND enrolled_at IS NULL`, a.ID); got != 1 {
		t.Error("the account is not one the CLI made, not yet set up")
	}
	if n := len(link.Token.Reveal()); n != 43 {
		t.Errorf("the token is %d characters, want 43", n)
	}
	if !link.Expires.Equal(a.Created.Add(24*time.Hour)) || link.Expires.Location() != time.UTC {
		t.Errorf("the link expires %v, want 24 hours after the account, %v, in UTC", link.Expires, a.Created)
	}
	digest := link.Token.Digest()
	var stored []byte
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT token_hash FROM one_time_links WHERE user_id = ?`, a.ID).
		Scan(&stored); err != nil {
		t.Fatal(err)
	}
	raw := []byte(link.Token.Reveal())
	if !slices.Equal(stored, digest[:]) || slices.Equal(stored, raw) {
		t.Errorf("the database holds %x for the link, want its token's SHA-256 alone", stored)
	}
	wantNowhere(t, stateDirOf(t, w.s), "the link's token", raw)
	v, err := w.links.Check(t.Context(), link.Token)
	if err != nil || v.Username != a.Username || v.Purpose != app.LinkEnrol {
		t.Errorf("Check = %+v, %v; want lena's set-up", v, err)
	}
	if got := w.loggedOf(t, a.ID); len(got) != 0 {
		t.Errorf("the account's log holds %v beside its making", got)
	}
}

// TestCreateOwnerOnlyWhenNone: an owner is made with its link only while
// the site has none; a second is a *app.ConflictError wrapping ErrOwnerExists,
// and makes neither an account nor a link.
func TestCreateOwnerOnlyWhenNone(t *testing.T) {
	t.Parallel()
	w := newLinkWorld(t)
	owner, _ := w.created(t, "olga", account.RoleOwner)
	if owner.Role != account.RoleOwner {
		t.Fatalf("the first owner is %s", owner.Role)
	}
	_, link, err := w.accounts.CreateWithLink(t.Context(), app.ActorOperatorCLI, app.NewAccount{
		Username: username(t, "oscar"), Role: account.RoleOwner, State: account.StateActive, Origin: app.OriginCLI,
	})
	if _, ok := errors.AsType[*app.ConflictError](err); !ok || !errors.Is(err, app.ErrOwnerExists) {
		t.Errorf("a second owner: %v, want *app.ConflictError wrapping ErrOwnerExists", err)
	}
	if link.Token.Reveal() != "" || count(t, w.s, `SELECT count(*) FROM users`) != 1 ||
		count(t, w.s, `SELECT count(*) FROM one_time_links`) != 1 {
		t.Error("the refused owner left an account or a link behind")
	}
	_, _, err = w.accounts.CreateWithLink(t.Context(), app.ActorOperatorCLI, app.NewAccount{
		Username: username(t, "olga"), Role: account.RoleUser, State: account.StateActive, Origin: app.OriginCLI,
	})
	if inv, ok := errors.AsType[*app.InvalidError](err); !ok || inv.Field != app.FieldUsername || inv.Reason != app.Taken {
		t.Errorf("a taken name: %v, want *app.InvalidError of username, taken", err)
	}
	if count(t, w.s, `SELECT count(*) FROM one_time_links`) != 1 {
		t.Error("the taken name made a link")
	}
}

// TestLinkGetDoesNotSpend and TestLinkPostSpends, in app: Check changes
// nothing, however often; Use spends the link, which is dead after it,
// and starts a session that may only enrol, with a device cookie for the
// browser; the operator's log tells of it, never of the token.
func TestLinkCheckThenUse(t *testing.T) {
	t.Parallel()
	w := newLinkWorld(t)
	a, link := w.created(t, "luca", account.RoleUser)
	for range 2 {
		if _, err := w.links.Check(t.Context(), link.Token); err != nil {
			t.Fatalf("Check: %v", err)
		}
	}
	used := w.use(t, link)
	sess := w.session(t, used.Session.Value)
	if got, _ := sess.User(); got != a.ID || sess.Method() != auth.MethodEnrolment || sess.Scope() != account.ScopeEnrol {
		t.Errorf("the link's session is of %d, %s, scope %d; want luca's, enrolment, Enrol", got, sess.Method(), sess.Scope())
	}
	if used.Session.Name != "__Host-sid" || used.Session.MaxAge <= 0 {
		t.Errorf("the session cookie is %s for %d s", used.Session.Name, used.Session.MaxAge)
	}
	w.wantDevice(t, used.Device, a.ID)
	wantRecord(t, w.sessionLogs, "session started", map[string]string{
		"account": a.PublicID.String(), "session": sess.PublicID().String(), "method": "enrolment",
	})
	w.wantDead(t, "a link used", link.Token)
	wantRecord(t, w.linkLogs, "one-time link used, and its browser sent to set up how the account signs in",
		map[string]string{"level": "INFO", "account": a.PublicID.String(), "purpose": "enrol"})
	for _, logs := range []*logBuffer{w.linkLogs, w.sessionLogs, w.logs} {
		if strings.Contains(logs.String(), link.Token.Reveal()) {
			t.Errorf("a log holds the token: %s", logs)
		}
	}
	w.wantDead(t, "the zero token", auth.Token{})
}

// TestLinkExpires: a link works for 24 hours, to the millisecond, and is
// dead after; the sweep then deletes it.
func TestLinkExpires(t *testing.T) {
	t.Parallel()
	inBubble(t, func(t *testing.T, s *store.Store) {
		w := &linkWorld{
			enrolWorld: &enrolWorld{signInWorld: newSignInWorldOn(t, s, time.Now, newCheapVerifier(t))},
			linkLogs:   &logBuffer{},
		}
		var err error
		if w.links, err = app.NewLinks(w.linksDeps(t)); err != nil {
			t.Fatal(err)
		}
		_, link := w.created(t, "edda", account.RoleUser)
		time.Sleep(app.LinkLifetime - time.Millisecond)
		if _, err := w.links.Check(t.Context(), link.Token); err != nil {
			t.Errorf("Check a millisecond before 24 hours: %v", err)
		}
		if n, err := w.links.Sweep(t.Context()); n != 0 || err != nil {
			t.Errorf("Sweep before the end = %d, %v; want 0", n, err)
		}
		time.Sleep(time.Millisecond)
		w.wantDead(t, "a link 24 hours old", link.Token)
		if n, err := w.links.Sweep(t.Context()); n != 1 || err != nil {
			t.Errorf("Sweep at the end = %d, %v; want 1", n, err)
		}
	})
}

// TestNewLinkCancelsOld: an account has one link at most: a reset's link
// kills the link before it, and a second reset the first's.
func TestNewLinkCancelsOld(t *testing.T) {
	t.Parallel()
	w := newLinkWorld(t)
	_, first := w.created(t, "nina", account.RoleUser)
	second := w.reset(t, "nina", app.ResetMethods)
	w.wantDead(t, "the link a reset replaced", first.Token)
	third := w.reset(t, "nina", app.ResetMethods)
	w.wantDead(t, "the reset link a second replaced", second.Token)
	if v, err := w.links.Check(t.Context(), third.Token); err != nil || v.Purpose != app.LinkMethods {
		t.Errorf("Check of the last = %+v, %v; want a reset of every method", v, err)
	}
	if got := count(t, w.s, `SELECT count(*) FROM one_time_links`); got != 1 {
		t.Errorf("%d links are stored, want 1", got)
	}
}

// resetWorld is a link world whose account rae signs in with a password,
// an app and its codes, is set up, has two sessions, two browsers that
// signed in to it, and is left a pending second step.
type resetWorld struct {
	*linkWorld
	rae    account.Account
	key    auth.TOTPKey
	codes  []auth.RecoveryCode
	before []string
	// step is a second step after rae's password, and providerStep one
	// after the provider, each begun and unfinished.
	step, providerStep auth.Token
	// device is the device cookie of the last browser that signed in.
	device app.DeviceCookie
}

func newResetWorld(t *testing.T) *resetWorld {
	t.Helper()
	w := &resetWorld{linkWorld: newLinkWorld(t)}
	w.rae = w.account(t, "rae", account.RoleUser, account.StateActive)
	w.password(t, w.rae.ID, alicePhrase)
	w.key, w.codes = w.totp(t, w.rae.ID), w.recoveryCodes(t, w.rae.ID)
	for range 2 {
		w.before = append(w.before, renewWith(t, w.sessions, w.rae.ID, auth.MethodPasswordTOTP,
			firefoxOnMac).Value)
		c, err := w.throttle.Succeed(t.Context(), w.rae.ID, app.DeviceCookie{})
		if err != nil {
			t.Fatal(err)
		}
		w.device = w.wantDevice(t, c, w.rae.ID)
	}
	w.step = w.toSecondStep(t, "rae", auth.Token{})
	provider, err := w.flows.Start(t.Context(), auth.Token{}, app.FlowSecondStep, app.ForUser(w.rae.ID), chromeOnLinux,
		&app.SecondStepState{First: app.FirstProvider})
	if err != nil {
		t.Fatal(err)
	}
	w.providerStep = token(t, provider.Value)
	return w
}

// providerStepLive reports whether the world's second step after the
// provider is still live.
func (w *resetWorld) providerStepLive(t *testing.T) bool {
	t.Helper()
	_, live, err := w.flows.Load(t.Context(), w.providerStep, app.FlowSecondStep)
	if err != nil {
		t.Fatal(err)
	}
	return live
}

// TestResetChangesNothingUntilUsed: a reset makes a link and nothing
// else: the password, the app, the codes, the sessions, the browsers and
// a pending second step stay, and nothing is recorded. Spending the link
// then, in one transaction, removes the password alone, ends every
// session and the pending second step, forgets every browser but the
// link's, which gets a device cookie, and records the reset, by the
// operator, with no notice yet.
func TestResetChangesNothingUntilUsed(t *testing.T) {
	t.Parallel()
	w := newResetWorld(t)
	link := w.reset(t, "rae", app.ResetPassword)
	if count(t, w.s, `SELECT count(*) FROM users WHERE id = ? AND password_hash IS NOT NULL AND totp_secret IS NOT NULL`,
		w.rae.ID) != 1 || w.sessionsOf(t, w.rae.ID) != 2 || w.devicesOf(t, w.rae.ID) != 2 || len(w.resets(t, w.rae.ID)) != 0 {
		t.Fatal("the reset changed the account before its link was used")
	}
	if r := w.attempt(t, attemptOf("rae", alicePhrase, firefoxOnMac)); !isNeed(r) {
		t.Errorf("the password after the reset, before its link: %T, want the second step still", r)
	}

	used := w.use(t, link)
	if count(t, w.s, `SELECT count(*) FROM users WHERE id = ? AND password_hash IS NULL AND totp_secret IS NOT NULL`,
		w.rae.ID) != 1 {
		t.Error("the link did not remove the password alone")
	}
	if got := count(t, w.s, `SELECT count(*) FROM recovery_codes WHERE user_id = ?`, w.rae.ID); got != len(w.codes) {
		t.Errorf("%d recovery codes are left, want the %d the app keeps", got, len(w.codes))
	}
	for _, v := range w.before {
		wantNoSession(t, w.sessions, v, "a session from before the link")
	}
	wantRecord(t, w.sessionLogs, "session ended", map[string]string{
		"account": w.rae.PublicID.String(), "reason": "the account's sign-in was reset with a one-time link",
	})
	if got := w.sessionsOf(t, w.rae.ID); got != 1 {
		t.Errorf("rae has %d sessions, want the link's alone", got)
	}
	if got := w.devicesOf(t, w.rae.ID); got != 1 {
		t.Errorf("rae has %d device rows, want the link's browser's alone", got)
	}
	w.wantDevice(t, used.Device, w.rae.ID)
	if r := w.second(t, w.step, w.totpCode(t, w.key), firefoxOnMac); !isStartOver(r) {
		t.Errorf("the second step begun before the link: %T, want *app.StartOver", r)
	}
	if !w.providerStepLive(t) {
		t.Error("a reset of the password ended the second step after the provider, which proved no password")
	}
	if got := w.resets(t, w.rae.ID); !slices.Equal(got, []string{"password by operator-cli"}) {
		t.Errorf("the resets recorded are %q, want one of the password, by the operator", got)
	}
	if got := w.noticesOf(t, w.rae.ID); !slices.Equal(got, []string{"second-step-failed"}) {
		t.Errorf("the notices are %q, want the ended second step's alone: the re-enrolment raises the change's", got)
	}
}

// isNeed reports whether r asks for a second factor.
func isNeed(r app.Result) bool {
	_, ok := r.(*app.NeedSecondFactor)
	return ok
}

// isStartOver reports whether r starts over.
func isStartOver(r app.Result) bool {
	_, ok := r.(*app.StartOver)
	return ok
}

// knownDevice reports whether a row of the account user still holds one of
// device's tokens, which a browser's counter is judged by in place of the
// name's.
func (w *resetWorld) knownDevice(t *testing.T, device app.DeviceCookie) bool {
	t.Helper()
	for _, d := range device.Digests() {
		if count(t, w.s, `SELECT count(*) FROM device_cookies WHERE token_hash = ? AND user_id = ?`, d[:], w.rae.ID) > 0 {
			return true
		}
	}
	return false
}

// TestResetNowClearsAtOnce: a reset of the password at once removes it
// then, in one transaction with the rest: the old password no longer
// signs in, every session ends, every browser is forgotten, so its device
// cookie exempts it from nothing, and the pending second step after the
// password ends, with its notice. The reset is recorded then, once, by the
// operator. The link then sets a new password: its spend records no second
// reset, and the re-enrolment raises exactly one method-changed.
func TestResetNowClearsAtOnce(t *testing.T) {
	t.Parallel()
	w := newResetWorld(t)
	link := w.resetAtOnce(t, "rae", app.ResetPassword)
	if count(t, w.s, `SELECT count(*) FROM users WHERE id = ? AND password_hash IS NULL AND totp_secret IS NOT NULL`,
		w.rae.ID) != 1 {
		t.Error("a reset at once kept the password, or took the app")
	}
	if r := w.attempt(t, attemptOf("rae", alicePhrase, firefoxOnMac)); !isWrong(r) {
		t.Errorf("the old password after a reset at once: %T, want *app.WrongCredentials", r)
	}
	for _, v := range w.before {
		wantNoSession(t, w.sessions, v, "a session from before the reset")
	}
	if got := w.sessionsOf(t, w.rae.ID); got != 0 {
		t.Errorf("rae has %d sessions after a reset at once, want none", got)
	}
	if w.knownDevice(t, w.device) || w.devicesOf(t, w.rae.ID) != 0 {
		t.Error("a browser rae signed in from is still known after a reset at once")
	}
	if r := w.second(t, w.step, w.totpCode(t, w.key), firefoxOnMac); !isStartOver(r) {
		t.Errorf("the second step begun before the reset: %T, want *app.StartOver", r)
	}
	if !w.providerStepLive(t) {
		t.Error("a reset of the password ended the second step after the provider")
	}
	wantRecord(t, w.sessionLogs, "session ended", map[string]string{
		"account": w.rae.PublicID.String(), "reason": "the account's sign-in was reset at once by the operator",
	})
	if got := w.resets(t, w.rae.ID); !slices.Equal(got, []string{"password by operator-cli"}) {
		t.Errorf("the resets recorded are %q, want one of the password, by the operator, at the reset", got)
	}
	if got := w.noticesOf(t, w.rae.ID); !slices.Equal(got, []string{"second-step-failed"}) {
		t.Errorf("the notices are %q, want the ended second step's alone", got)
	}

	used := w.use(t, link)
	if got := w.resets(t, w.rae.ID); len(got) != 1 {
		t.Errorf("the link's spend recorded another reset: %q", got)
	}
	w.wantDevice(t, used.Device, w.rae.ID)
	if v, err := w.enrol.View(w.session(t, used.Session.Value)); err != nil || v.Missing != account.MissingPassword {
		t.Fatalf("View = %+v, %v; want a new password alone", v, err)
	}
	r, err := w.enrol.SetPassword(t.Context(), w.session(t, used.Session.Value), newPhrase, newPhrase)
	if _, ok := r.(*app.SignInNext); err != nil || !ok {
		t.Fatalf("SetPassword = %T, %v; want *app.SignInNext", r, err)
	}
	if got := w.noticesOf(t, w.rae.ID); !slices.Equal(got, []string{"second-step-failed", "method-changed"}) {
		t.Errorf("the notices are %q, want the ended step's and exactly one method-changed", got)
	}
}

// resetTimes returns the kind and the time of each of user's reset events,
// oldest first.
func (w *linkWorld) resetTimes(t *testing.T, user auth.UserID) ([]app.ResetKind, []time.Time) {
	t.Helper()
	events, err := w.log.All(t.Context(), user)
	if err != nil {
		t.Fatalf("All: %v", err)
	}
	var kinds []app.ResetKind
	var at []time.Time
	for _, e := range events {
		if e.Kind == app.EventReset {
			k, _ := e.Detail.Reset()
			kinds, at = append(kinds, k), append(at, e.At)
		}
	}
	return kinds, at
}

// TestResetNowAfterASpentLink: a reset at once after an older reset's link
// was spent, which left nothing to remove, is recorded all the same: two
// resets in all, each when it took effect, by the operator.
func TestResetNowAfterASpentLink(t *testing.T) {
	t.Parallel()
	w := newResetWorld(t)
	w.use(t, w.reset(t, "rae", app.ResetPassword))
	w.clock.set(w.now().Add(time.Minute))
	w.resetAtOnce(t, "rae", app.ResetPassword)
	kinds, at := w.resetTimes(t, w.rae.ID)
	if !slices.Equal(kinds, []app.ResetKind{app.ResetPassword, app.ResetPassword}) || len(at) != 2 || !at[0].Before(at[1]) {
		t.Errorf("the resets are %v at %v, want two of the password, the spend's first, then the one at once", kinds, at)
	}
	if got := w.resets(t, w.rae.ID); !slices.Equal(got, []string{"password by operator-cli", "password by operator-cli"}) {
		t.Errorf("the resets recorded are %q, want both by the operator", got)
	}
}

// TestResetNowStopsAnInterceptedLink: an account part-way through setting
// up after its link was spent elsewhere, as by someone who intercepted
// it, is reset at once all the same: the reset is recorded, and the
// set-up's session and its browser's device row end. The new link's spend
// records no third reset, and the re-enrolment raises one method-changed.
func TestResetNowStopsAnInterceptedLink(t *testing.T) {
	t.Parallel()
	w := newResetWorld(t)
	link := w.reset(t, "rae", app.ResetPassword)
	intercepted, err := w.links.Use(t.Context(), link.Token, app.Session{}, chromeOnLinux, app.DeviceCookie{})
	if err != nil {
		t.Fatalf("Use: %v", err)
	}
	device := w.wantDevice(t, intercepted.Device, w.rae.ID)
	again := w.resetAtOnce(t, "rae", app.ResetPassword)
	if got := w.resets(t, w.rae.ID); len(got) != 2 {
		t.Errorf("the resets recorded are %q, want the spend's and the one at once", got)
	}
	wantNoSession(t, w.sessions, intercepted.Session.Value, "the intercepted link's session")
	if w.knownDevice(t, device) {
		t.Error("the intercepted link's browser is still known after a reset at once")
	}
	used := w.use(t, again)
	if got := w.resets(t, w.rae.ID); len(got) != 2 {
		t.Errorf("the spend of the link of a reset at once recorded another: %q", got)
	}
	r, err := w.enrol.SetPassword(t.Context(), w.session(t, used.Session.Value), newPhrase, newPhrase)
	if _, ok := r.(*app.SignInNext); err != nil || !ok {
		t.Fatalf("SetPassword = %T, %v; want *app.SignInNext", r, err)
	}
	if got := w.noticesOf(t, w.rae.ID); !slices.Equal(got, []string{"second-step-failed", "method-changed"}) {
		t.Errorf("the notices are %q, want the first spend's ended step's and exactly one method-changed", got)
	}
}

// TestResetNowOfANewAccount: a reset of every method at once of an account
// never set up, which holds nothing to remove, is recorded all the same.
func TestResetNowOfANewAccount(t *testing.T) {
	t.Parallel()
	w := newLinkWorld(t)
	a, _ := w.created(t, "nell", account.RoleUser)
	link := w.resetAtOnce(t, "nell", app.ResetMethods)
	if got := w.resets(t, a.ID); !slices.Equal(got, []string{"methods by operator-cli"}) {
		t.Errorf("the resets recorded are %q, want one of every method, by the operator", got)
	}
	w.use(t, link)
	if got := w.resets(t, a.ID); len(got) != 1 {
		t.Errorf("the spend of the link recorded another reset: %q", got)
	}
}

// TestResetNowMethods: a reset of every method at once removes them all
// then, ends both second steps, and is recorded once; the link leads to a
// first method, and its finish raises exactly one method-changed.
func TestResetNowMethods(t *testing.T) {
	t.Parallel()
	w := newResetWorld(t)
	w.passkey(t, w.rae.ID)
	w.provider(t, w.rae.ID)
	link := w.resetAtOnce(t, "rae", app.ResetMethods)
	if got := count(t, w.s, `SELECT
		(SELECT count(*) FROM users WHERE id = ?1 AND (password_hash IS NOT NULL OR totp_secret IS NOT NULL)) +
		(SELECT count(*) FROM recovery_codes WHERE user_id = ?1) + (SELECT count(*) FROM passkeys WHERE user_id = ?1) +
		(SELECT count(*) FROM oidc_identities WHERE user_id = ?1)`, w.rae.ID); got != 0 {
		t.Errorf("%d of rae's sign-in methods are left after a reset at once, want none", got)
	}
	if w.providerStepLive(t) || w.sessionsOf(t, w.rae.ID) != 0 || w.devicesOf(t, w.rae.ID) != 0 {
		t.Error("a reset of every method at once kept a second step, a session or a browser")
	}
	used := w.use(t, link)
	if got := w.resets(t, w.rae.ID); !slices.Equal(got, []string{"methods by operator-cli"}) {
		t.Errorf("the resets recorded are %q, want one of every method, by the operator", got)
	}
	if v, err := w.enrol.View(w.session(t, used.Session.Value)); err != nil || v.Missing != account.MissingFirstMethod {
		t.Fatalf("View = %+v, %v; want a first method to choose", v, err)
	}
	w.setPassword(t, used.Session.Value)
	_, tok, key := w.startTOTP(t, used.Session.Value, auth.Token{})
	w.confirm(t, used.Session.Value, tok, key)
	if _, ok := w.finish(t, used.Session.Value, tok, w.wantDevice(t, used.Device, w.rae.ID)).(*app.SignInNext); !ok {
		t.Fatal("the finish after a reset at once signs its session in, want *app.SignInNext")
	}
	if got := w.noticesOf(t, w.rae.ID); !slices.Equal(got, []string{"second-step-failed", "method-changed"}) {
		t.Errorf("the notices are %q, want the ended step's and exactly one method-changed", got)
	}
}

// TestResetPassword: the link of a password reset leads to a new password
// alone, which the account sets beside the app it keeps; the session then
// ends, as nothing signs in through a link, and the browser signs in with
// the new password and the app's code, to a full session. The change
// raises one notice.
func TestResetPassword(t *testing.T) {
	t.Parallel()
	w := newResetWorld(t)
	used := w.use(t, w.reset(t, "rae", app.ResetPassword))
	v, err := w.enrol.View(w.session(t, used.Session.Value))
	if err != nil || v.Missing != account.MissingPassword || !slices.Equal(v.Offers, []app.EnrolChoice{app.ChoosePassword}) {
		t.Fatalf("View = %+v, %v; want a new password alone", v, err)
	}
	r, err := w.enrol.SetPassword(t.Context(), w.session(t, used.Session.Value), newPhrase, newPhrase)
	if err != nil {
		t.Fatalf("SetPassword: %v", err)
	}
	next, ok := r.(*app.SignInNext)
	if !ok || next.Session.MaxAge >= 0 || next.Session.Name != "__Host-sid" {
		t.Fatalf("SetPassword = %#v, want *app.SignInNext expiring the session cookie", r)
	}
	wantNoSession(t, w.sessions, used.Session.Value, "the link's session once the password is set")
	wantRecord(t, w.sessionLogs, "session ended", map[string]string{
		"account": w.rae.PublicID.String(), "reason": "set up from a one-time link, so the browser signs in next",
	})

	a := attemptOf("rae", newPhrase, firefoxOnMac)
	need, ok := w.attempt(t, a).(*app.NeedSecondFactor)
	if !ok {
		t.Fatal("the new password does not lead to the second step")
	}
	w.wantSignedIn(t, w.second(t, token(t, need.Flow.Value), w.totpCode(t, w.key), firefoxOnMac), w.rae.ID,
		auth.MethodPasswordTOTP, account.ScopeFull)
	if r := w.attempt(t, attemptOf("rae", alicePhrase, firefoxOnMac)); !isWrong(r) {
		t.Errorf("the old password after the reset: %T, want *app.WrongCredentials", r)
	}
	if got := w.noticesOf(t, w.rae.ID); !slices.Equal(got, []string{"second-step-failed", "method-changed"}) {
		t.Errorf("the notices are %q, want the ended step's and exactly one method-changed", got)
	}
}

// isWrong reports whether r refuses the password.
func isWrong(r app.Result) bool {
	_, ok := r.(*app.WrongCredentials)
	return ok
}

// TestResetPasswordBesidePasskey: the password of an account that signs in
// with a passkey beside it, with or without an app, is reset alone: the
// link's session is offered a new password, which ends it, so that the
// browser signs in next with the new password, which leads to the second
// factor the account kept; and the change raises one notice.
func TestResetPasswordBesidePasskey(t *testing.T) {
	t.Parallel()
	w := newResetWorld(t)
	petra := w.account(t, "petra", account.RoleUser, account.StateActive)
	w.password(t, petra.ID, alicePhrase)
	w.totp(t, petra.ID)
	w.passkey(t, petra.ID)
	pia := w.account(t, "pia", account.RoleUser, account.StateActive)
	w.password(t, pia.ID, alicePhrase)
	w.passkey(t, pia.ID)
	for _, a := range []account.Account{petra, pia} {
		used := w.use(t, w.reset(t, a.Username.String(), app.ResetPassword))
		v, err := w.enrol.View(w.session(t, used.Session.Value))
		if err != nil || v.Missing != account.MissingNothing || !slices.Equal(v.Offers, []app.EnrolChoice{app.ChoosePassword}) {
			t.Fatalf("%s: View = %+v, %v; want a new password alone", a.Username, v, err)
		}
		r, err := w.enrol.SetPassword(t.Context(), w.session(t, used.Session.Value), newPhrase, newPhrase)
		if next, ok := r.(*app.SignInNext); err != nil || !ok || next.Session.MaxAge >= 0 {
			t.Fatalf("%s: SetPassword = %#v, %v; want *app.SignInNext expiring the session", a.Username, r, err)
		}
		wantNoSession(t, w.sessions, used.Session.Value, "the link's session once the password is set")
		if got := w.noticesOf(t, a.ID); !slices.Equal(got, []string{"method-changed"}) {
			t.Errorf("%s: the notices are %q, want exactly one method-changed", a.Username, got)
		}
	}
	if _, ok := w.attempt(t, attemptOf("petra", newPhrase, firefoxOnMac)).(*app.NeedSecondFactor); !ok {
		t.Error("petra's new password does not lead to her app's code")
	}
	if _, ok := w.attempt(t, attemptOf("pia", newPhrase, firefoxOnMac)).(*app.NeedPasskey); !ok {
		t.Error("pia's new password does not lead to her passkey")
	}
	link := w.reset(t, "petra", app.ResetPassword)
	used := w.use(t, link)
	if _, err := w.enrol.ProveTOTP(t.Context(), w.session(t, used.Session.Value), w.totpCode(t, w.key),
		app.DeviceCookie{}, auth.Token{}); !isForbidden(err) {
		t.Errorf("a link's session proving the app: %v, want *app.ForbiddenError", err)
	}
}

// TestResetMethods: the link of a reset of every method removes the
// password, the app, its codes, the passkeys and the provider links, and
// leads to choosing a first method again; the password, the app and the
// codes set up then end the session, with a device cookie, and raise one
// notice.
func TestResetMethods(t *testing.T) {
	t.Parallel()
	w := newResetWorld(t)
	w.passkey(t, w.rae.ID)
	w.provider(t, w.rae.ID)
	used := w.use(t, w.reset(t, "rae", app.ResetMethods))
	if got := count(t, w.s, `SELECT
		(SELECT count(*) FROM users WHERE id = ?1 AND (password_hash IS NOT NULL OR totp_secret IS NOT NULL)) +
		(SELECT count(*) FROM recovery_codes WHERE user_id = ?1) + (SELECT count(*) FROM passkeys WHERE user_id = ?1) +
		(SELECT count(*) FROM oidc_identities WHERE user_id = ?1)`, w.rae.ID); got != 0 {
		t.Errorf("%d of rae's sign-in methods are left, want none", got)
	}
	v, err := w.enrol.View(w.session(t, used.Session.Value))
	if err != nil || v.Missing != account.MissingFirstMethod ||
		!slices.Equal(v.Offers, []app.EnrolChoice{app.ChoosePasskey, app.ChoosePasswordTOTP}) {
		t.Fatalf("View = %+v, %v; want a choice of a first method", v, err)
	}
	if w.providerStepLive(t) {
		t.Error("a reset of every method kept the second step after the provider")
	}
	if got := w.resets(t, w.rae.ID); !slices.Equal(got, []string{"methods by operator-cli"}) {
		t.Errorf("the resets recorded are %q, want one of every method, by the operator", got)
	}
	w.setPassword(t, used.Session.Value)
	_, tok, key := w.startTOTP(t, used.Session.Value, auth.Token{})
	w.confirm(t, used.Session.Value, tok, key)
	device := w.wantDevice(t, used.Device, w.rae.ID)
	next, ok := w.finish(t, used.Session.Value, tok, device).(*app.SignInNext)
	if !ok || next.Session.MaxAge >= 0 {
		t.Fatalf("Finish = %#v, want *app.SignInNext expiring the session cookie", next)
	}
	w.wantDevice(t, next.Device, w.rae.ID)
	wantNoSession(t, w.sessions, used.Session.Value, "the link's session once set up")
	if got := w.noticesOf(t, w.rae.ID); !slices.Equal(got, []string{"second-step-failed", "method-changed"}) {
		t.Errorf("the notices are %q, want the ended step's and exactly one method-changed", got)
	}
}

// TestLinkEnrolmentSignsNoOneIn: a new account's link leads to the
// enrolment, whose finish ends the session, with no notice, as a first
// enrolment changes nothing to warn of; the account is set up.
func TestLinkEnrolmentSignsNoOneIn(t *testing.T) {
	t.Parallel()
	w := newLinkWorld(t)
	a, link := w.created(t, "ines", account.RoleUser)
	used := w.use(t, link)
	w.setPassword(t, used.Session.Value)
	_, tok, key := w.startTOTP(t, used.Session.Value, auth.Token{})
	w.confirm(t, used.Session.Value, tok, key)
	if _, ok := w.finish(t, used.Session.Value, tok, w.wantDevice(t, used.Device, a.ID)).(*app.SignInNext); !ok {
		t.Fatal("the finish of a link's enrolment signs its session in, want *app.SignInNext")
	}
	if !w.enrolled(t, a.ID) || w.sessionsOf(t, a.ID) != 0 || len(w.noticesOf(t, a.ID)) != 0 {
		t.Error("the account is not set up, keeps a session, or has a notice")
	}
	if len(w.resets(t, a.ID)) != 0 {
		t.Error("a new account's link recorded a reset")
	}
}

// TestSecondLinkSessionCannotSkipPassword: a link's session sets a
// password it may skip proving again, as it set it; a later link ends that
// session and removes the password, so the next session proves nothing
// it never set, and the first can take no further step.
func TestSecondLinkSessionCannotSkipPassword(t *testing.T) {
	t.Parallel()
	w := newLinkWorld(t)
	a, link := w.created(t, "kai", account.RoleUser)
	first := w.use(t, link).Session.Value
	w.setPassword(t, first)
	_, tok, _ := w.startTOTP(t, first, auth.Token{})
	second := w.use(t, w.reset(t, "kai", app.ResetMethods)).Session.Value
	wantNoSession(t, w.sessions, first, "the first link's session after the second link")
	if count(t, w.s, `SELECT count(*) FROM users WHERE id = ? AND password_hash IS NULL`, a.ID) != 1 {
		t.Fatal("the second link kept the password the first link's session set")
	}
	sess := w.session(t, second)
	if v, err := w.enrol.View(sess); err != nil || v.Missing != account.MissingFirstMethod {
		t.Errorf("the second session's View = %+v, %v; want a first method to choose", v, err)
	}
	_, _, err := w.enrol.StartTOTP(t.Context(), sess, tok)
	wantForbidden(t, "the second session starting an app beside no password", err)
	if _, err := w.enrol.Codes(t.Context(), sess, tok); err == nil {
		t.Error("the second session took up the first's set-up")
	}
}

// TestLinkUseEndsTheBrowsersSession: the browser's own session, of
// another account, ends as a sign-in ends it; and any other session of
// the link's account ends, so that the link's is the one session that may
// set it up.
func TestLinkUseEndsTheBrowsersSession(t *testing.T) {
	t.Parallel()
	w := newLinkWorld(t)
	other := w.account(t, "otto", account.RoleUser, account.StateActive)
	before := renewWith(t, w.sessions, other.ID, auth.MethodPasskey, firefoxOnMac).Value
	ulla, link := w.created(t, "ulla", account.RoleUser)
	earlier := renewWith(t, w.sessions, ulla.ID, auth.MethodEnrolment, firefoxOnMac).Value
	if _, err := w.links.Use(t.Context(), link.Token, w.session(t, before), firefoxOnMac, app.DeviceCookie{}); err != nil {
		t.Fatalf("Use: %v", err)
	}
	wantNoSession(t, w.sessions, before, "the browser's session of another account")
	wantNoSession(t, w.sessions, earlier, "an earlier session of the link's account")
	if got := w.sessionsOf(t, ulla.ID); got != 1 {
		t.Errorf("ulla has %d sessions, want the link's alone", got)
	}
	wantRecord(t, w.sessionLogs, "session ended", map[string]string{
		"account": ulla.PublicID.String(), "reason": "a one-time link of the account was used",
	})
	wantRecord(t, w.sessionLogs, "session ended", map[string]string{
		"account": other.PublicID.String(), "reason": "the browser signed in again",
	})
}

// TestLinkOfATurnedOffAccount: a link works only while its account is on:
// turned off, it neither shows nor spends, and once on again it works.
func TestLinkOfATurnedOffAccount(t *testing.T) {
	t.Parallel()
	w := newLinkWorld(t)
	_, link := w.created(t, "tove", account.RoleUser)
	if err := w.accounts.Disable(t.Context(), app.ByOperator{}, username(t, "tove")); err != nil {
		t.Fatal(err)
	}
	w.wantDead(t, "the link of an account turned off", link.Token)
	if err := w.accounts.Enable(t.Context(), app.ByOperator{}, username(t, "tove")); err != nil {
		t.Fatal(err)
	}
	w.use(t, link)
}

// TestResetRefusedWithoutSecondFactor: the password alone is reset only
// for an account that keeps a second factor to sign in with beside a new
// password; one with a password alone, and one with no password, are told
// to reset every method, which is allowed, each told which it is. An account turned off is
// refused, and nothing is made for any refusal.
func TestResetRefusedWithoutSecondFactor(t *testing.T) {
	t.Parallel()
	w := newLinkWorld(t)
	alone := w.account(t, "pia", account.RoleUser, account.StateActive)
	w.password(t, alone.ID, alicePhrase)
	keyOnly := w.account(t, "pete", account.RoleUser, account.StateActive)
	w.passkey(t, keyOnly.ID)
	for name, why := range map[string]error{"pia": app.ErrResetNoSecondFactor, "pete": app.ErrResetNoPassword} {
		_, link, err := w.accounts.Reset(t.Context(), app.ActorOperatorCLI, username(t, name), app.ResetPassword, app.ResetWhenLinkUsed)
		if _, ok := errors.AsType[*app.ConflictError](err); !ok || !errors.Is(err, app.ErrResetNeedsMethods) || !errors.Is(err, why) {
			t.Errorf("a reset of %s's password alone: %v, want *app.ConflictError wrapping ErrResetNeedsMethods and %v", name,
				err, why)
		}
		if link.Token.Reveal() != "" || count(t, w.s, `SELECT count(*) FROM one_time_links`) != 0 {
			t.Errorf("the refusal for %s made a link", name)
		}
	}
	for _, name := range []string{"pia", "pete"} {
		w.reset(t, name, app.ResetMethods)
	}
	// A passkey alone is something a reset of every method removes, and
	// records.
	w.use(t, w.reset(t, "pete", app.ResetMethods))
	if got := w.resets(t, keyOnly.ID); !slices.Equal(got, []string{"methods by operator-cli"}) {
		t.Errorf("the spend of a reset of pete's passkey recorded %q, want one reset of every method", got)
	}
	off := w.account(t, "olaf", account.RoleUser, account.StateActive)
	w.password(t, off.ID, alicePhrase)
	w.totp(t, off.ID)
	if err := w.accounts.Disable(t.Context(), app.ByOperator{}, username(t, "olaf")); err != nil {
		t.Fatal(err)
	}
	for _, at := range []app.ResetTime{app.ResetWhenLinkUsed, app.ResetAtOnce} {
		for _, k := range []app.ResetKind{app.ResetPassword, app.ResetMethods} {
			_, _, err := w.accounts.Reset(t.Context(), app.ActorOperatorCLI, username(t, "olaf"), k, at)
			if _, ok := errors.AsType[*app.ConflictError](err); !ok || !errors.Is(err, app.ErrResetTurnedOff) {
				t.Errorf("a reset (%s, %s) of an account turned off: %v, want *app.ConflictError wrapping ErrResetTurnedOff", k, at,
					err)
			}
		}
	}
	if count(t, w.s, `SELECT count(*) FROM users WHERE id = ? AND password_hash IS NOT NULL AND totp_secret IS NOT NULL`,
		off.ID) != 1 {
		t.Error("a refused reset at once changed the account turned off")
	}
	_, _, err := w.accounts.Reset(t.Context(), app.ActorOperatorCLI, username(t, "pia"), app.ResetPassword, app.ResetAtOnce)
	if !errors.Is(err, app.ErrResetNeedsMethods) {
		t.Errorf("a reset at once of pia's password alone: %v, want ErrResetNeedsMethods", err)
	}
	if count(t, w.s, `SELECT count(*) FROM users WHERE id = ? AND password_hash IS NOT NULL`, alone.ID) != 1 {
		t.Error("a refused reset at once removed pia's password")
	}
	if _, _, err := w.accounts.Reset(t.Context(), app.ActorOperatorCLI, username(t, "nobody-here"), app.ResetMethods, app.ResetWhenLinkUsed); !isNotFound(err) {
		t.Errorf("a reset of no account: %v, want *app.NotFoundError", err)
	}
	for name, call := range map[string]func() error{
		"no kind": func() error {
			_, _, err := w.accounts.Reset(t.Context(), app.ActorOperatorCLI, username(t, "pia"), 0, app.ResetWhenLinkUsed)
			return err
		},
		"no time": func() error {
			_, _, err := w.accounts.Reset(t.Context(), app.ActorOperatorCLI, username(t, "pia"), app.ResetMethods, 0)
			return err
		},
		"the account as actor": func() error {
			_, _, err := w.accounts.Reset(t.Context(), app.ActorAccount, username(t, "pia"), app.ResetMethods, app.ResetWhenLinkUsed)
			return err
		},
	} {
		err := call()
		if _, ok := errors.AsType[app.Error](err); err == nil || ok {
			t.Errorf("%s: %v, want a bug's error", name, err)
		}
	}
}

// TestLinkSessionNeverProves: a session a link started never proves an
// app's code into a session that signs in, even of an account that holds
// a password and an app.
func TestLinkSessionNeverProves(t *testing.T) {
	t.Parallel()
	w := newResetWorld(t)
	used := w.use(t, w.reset(t, "rae", app.ResetPassword))
	w.password(t, w.rae.ID, newPhrase)
	_, err := w.enrol.ProveTOTP(t.Context(), w.session(t, used.Session.Value), w.totpCode(t, w.key), app.DeviceCookie{},
		auth.Token{})
	wantForbidden(t, "a link's session proving the app", err)
}

// TestResetEventReadByKind: a reset's detail is read as its kind; a reset
// with none, or with one of no kind, is an error.
func TestResetEventReadByKind(t *testing.T) {
	t.Parallel()
	w := newLinkWorld(t)
	a := w.account(t, "rhea", account.RoleUser, account.StateActive)
	for _, detail := range []sql.NullString{{}, {String: "root", Valid: true}} {
		// Signed, so that the chain vouches for the row, and All, as the
		// export reads the log, refuses it, as Pisati never writes one;
		// each case on an account of its own, whose chain holds.
		b := w.account(t, "rhea-"+strconv.FormatBool(detail.Valid), account.RoleUser, account.StateActive)
		appendSigned(t, w.s, w.logKey, b.ID, w.now(), "reset", detail)
		if got, err := w.log.All(t.Context(), b.ID); err == nil {
			t.Errorf("All with a reset of the detail %v = %v, want an error", detail, got)
		}
	}
	for _, record := range []app.Event{
		{Kind: app.EventReset, Actor: app.ActorOperatorCLI},
		{Kind: app.EventExported, Detail: app.DetailReset(app.ResetPassword), Actor: app.ActorAccount},
	} {
		if err := w.log.Record(t.Context(), a.ID, record); err == nil {
			t.Errorf("Record(%+v) = nil, want a bug's error", record)
		}
	}
}

// TestNewLinksRefusesMissingDeps: each dependency missing is named.
func TestNewLinksRefusesMissingDeps(t *testing.T) {
	t.Parallel()
	w := newLinkWorld(t)
	full := w.linksDeps(t)
	for name, d := range map[string]app.LinksDeps{
		"Store":    {Sessions: full.Sessions, Log: full.Log, Throttle: full.Throttle, Logger: full.Logger, Clock: full.Clock},
		"Sessions": {Store: full.Store, Log: full.Log, Throttle: full.Throttle, Logger: full.Logger, Clock: full.Clock},
		"Log":      {Store: full.Store, Sessions: full.Sessions, Throttle: full.Throttle, Logger: full.Logger, Clock: full.Clock},
		"Throttle": {Store: full.Store, Sessions: full.Sessions, Log: full.Log, Logger: full.Logger, Clock: full.Clock},
		"Logger":   {Store: full.Store, Sessions: full.Sessions, Log: full.Log, Throttle: full.Throttle, Clock: full.Clock},
		"Clock":    {Store: full.Store, Sessions: full.Sessions, Log: full.Log, Throttle: full.Throttle, Logger: full.Logger},
	} {
		if l, err := app.NewLinks(d); err == nil || !strings.Contains(err.Error(), "LinksDeps."+name) {
			t.Errorf("NewLinks without %s = %v, %v; want an error naming it", name, l, err)
		}
	}
	var none *app.Links
	if err := none.Made(); err == nil {
		t.Error("a nil Links is made, want an error")
	}
	if _, err := (&app.Links{}).Check(t.Context(), auth.Token{}); err == nil || isNotFound(err) {
		t.Errorf("the zero Links' Check = %v, want a bug's error", err)
	}
}

// TestLinkPostedAgainFromItsSession: a one-time link posted again from
// the session it started, as when the browser sends its form again once
// it has that session's cookie, is the zero UsedLink, which changes
// nothing and leaves the session to go on setting the account up; from
// any other session, or none, it is a link that does not work.
func TestLinkPostedAgainFromItsSession(t *testing.T) {
	t.Parallel()
	w := newLinkWorld(t)
	alice, link := w.created(t, "alice", account.RoleUser)
	used := w.use(t, link)
	s := loaded(t, w.sessions, used.Session.Value, "the session the link started")
	again, err := w.links.Use(t.Context(), link.Token, s, firefoxOnMac, app.DeviceCookie{})
	if err != nil || again.Session.Name != "" || again.Device.Name != "" || again.SignIn {
		t.Errorf("the link posted again from its session: %+v, %v; want the zero UsedLink", again, err)
	}
	loaded(t, w.sessions, used.Session.Value, "the session the link started, once the link is posted again")
	other := loaded(t, w.sessions, renewWith(t, w.sessions, alice.ID, auth.MethodEnrolment, firefoxOnMac).Value,
		"another session of the account")
	for what, prev := range map[string]app.Session{"no session": {}, "another session": other} {
		if _, err := w.links.Use(t.Context(), link.Token, prev, firefoxOnMac, app.DeviceCookie{}); !isNotFound(err) {
			t.Errorf("the link posted again from %s: %v, want *app.NotFoundError", what, err)
		}
	}
}
