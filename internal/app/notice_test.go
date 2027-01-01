// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
)

// Agents beside firefoxOnMac, safariOnIOS and chromeOnLinux.
var (
	edgeOnWindows  = auth.Agent{Browser: auth.BrowserEdge, System: auth.SystemWindows}
	operaOnAndroid = auth.Agent{Browser: auth.BrowserOpera, System: auth.SystemAndroid}
)

// agentNotice is one notice as the database holds it.
type agentNotice struct {
	kind, browser, system string
	at, expires           time.Time
}

// agentNoticesOf returns the notices of user, oldest first.
func (w *signInWorld) agentNoticesOf(t *testing.T, user auth.UserID) []agentNotice {
	t.Helper()
	rows, err := w.s.DB().QueryContext(t.Context(), `SELECT kind, coalesce(agent_browser, ''), coalesce(agent_system, ''),
		created_at, expires_at FROM notices WHERE user_id = ? ORDER BY id`, user)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			t.Error(err)
		}
	}()
	var out []agentNotice
	for rows.Next() {
		var n agentNotice
		var at, expires int64
		if err := rows.Scan(&n.kind, &n.browser, &n.system, &at, &expires); err != nil {
			t.Fatal(err)
		}
		n.at, n.expires = time.UnixMilli(at).UTC(), time.UnixMilli(expires).UTC()
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// wantNotices fails the test unless user's notices are exactly want, in
// order.
func (w *signInWorld) wantNotices(t *testing.T, what string, user auth.UserID, want ...agentNotice) {
	t.Helper()
	if got := w.agentNoticesOf(t, user); !slices.Equal(got, want) {
		t.Errorf("%s: notices %+v, want %+v", what, got, want)
	}
}

// failedRow is the notice of a password whose second step was never
// finished, begun at at from agent.
func failedRow(at time.Time, agent auth.Agent) agentNotice {
	return agentNotice{
		kind: "second-step-failed", browser: agent.Browser.String(), system: agent.System.String(), at: at.UTC(),
		expires: at.Add(app.NoticeWindow).UTC(),
	}
}

// newBrowserRow is the notice of a sign-in from a new browser, agent, at
// at.
func newBrowserRow(at time.Time, agent auth.Agent) agentNotice {
	r := failedRow(at, agent)
	r.kind = "new-browser"
	return r
}

// TestSecondStepFailedWhenTriesRunOut: a right password whose wrong codes
// use up the second step's tries raises one notice, naming when the
// password was given and the browser that gave it.
func TestSecondStepFailedWhenTriesRunOut(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	alice, _, _ := w.alice(t)
	began := w.now()
	tok := w.toSecondStep(t, "alice", auth.Token{})
	w.clock.set(began.Add(time.Minute))
	for range app.SecondStepTries - 1 {
		w.second(t, tok, w.wrongCode(t), safariOnIOS)
		w.wantNotices(t, "a wrong code with tries left", alice.ID)
	}
	wantResult(t, "the last try", w.second(t, tok, w.wrongCode(t), safariOnIOS), &app.StartOver{})
	w.wantNotices(t, "the tries used up", alice.ID, failedRow(began, firefoxOnMac))

	// The step is over: a code on it raises nothing more, nor does its
	// sweep, as it was spent.
	w.second(t, tok, w.wrongCode(t), safariOnIOS)
	w.clock.set(began.Add(app.SecondStepLifetime))
	if _, err := w.flows.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	w.wantNotices(t, "the spent step swept", alice.ID, failedRow(began, firefoxOnMac))
}

// TestSecondStepFailedWhenExpiredUnused: the flow sweep raises a notice
// for each account with an unspent second step it deletes, one an account
// in its transaction, and none for a step that signed in or whose tries
// ran out.
func TestSecondStepFailedWhenExpiredUnused(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	began := w.now()
	alice, _, _ := w.alice(t)
	unused := func(name string) account.Account {
		t.Helper()
		a := w.account(t, name, account.RoleUser, account.StateActive)
		w.password(t, a.ID, alicePhrase)
		w.totp(t, a.ID)
		return a
	}
	// alice gives her password and nothing more; carol two wrong codes;
	// bob his password in two browsers.
	w.toSecondStep(t, "alice", auth.Token{})
	carol := unused("carol")
	tok := w.toSecondStep(t, "carol", auth.Token{})
	w.second(t, tok, w.wrongCode(t), firefoxOnMac)
	w.second(t, tok, w.wrongCode(t), firefoxOnMac)
	bob := unused("bob")
	w.toSecondStep(t, "bob", auth.Token{})
	w.toSecondStep(t, "bob", auth.Token{})
	// dave signs in; erin's tries run out.
	dave := unused("dave")
	key := w.totp(t, dave.ID)
	tok = w.toSecondStep(t, "dave", auth.Token{})
	w.wantSignedIn(t, w.second(t, tok, w.totpCode(t, key), firefoxOnMac), dave.ID, auth.MethodPasswordTOTP,
		account.ScopeFull)
	erin := unused("erin")
	tok = w.toSecondStep(t, "erin", auth.Token{})
	for range app.SecondStepTries {
		w.second(t, tok, w.wrongCode(t), firefoxOnMac)
	}

	w.clock.set(began.Add(app.SecondStepLifetime - time.Millisecond))
	if n, err := w.flows.Sweep(t.Context()); err != nil || n != 0 {
		t.Fatalf("Sweep before any expired = %d, %v; want 0", n, err)
	}
	for _, a := range []account.Account{alice, carol, bob, dave} {
		w.wantNotices(t, "before the sweep, "+a.Username.String(), a.ID)
	}
	w.clock.set(began.Add(app.SecondStepLifetime))
	if n, err := w.flows.Sweep(t.Context()); err != nil || n != 6 {
		t.Fatalf("Sweep = %d, %v; want the 6 steps", n, err)
	}
	for _, a := range []account.Account{alice, carol, bob} {
		w.wantNotices(t, "after the sweep, "+a.Username.String(), a.ID, failedRow(began, firefoxOnMac))
	}
	w.wantNotices(t, "dave, who signed in", dave.ID)
	w.wantNotices(t, "erin, whose tries ran out", erin.ID, failedRow(began, firefoxOnMac))

	// Only a second step tells of a password: a set-up left unfinished
	// raises nothing when it is swept.
	if _, err := w.flows.Start(t.Context(), auth.Token{}, app.FlowTOTPSetup, app.ForUser(dave.ID), firefoxOnMac,
		totpSetup(t)); err != nil {
		t.Fatal(err)
	}
	w.clock.set(w.now().Add(app.TOTPSetupLifetime))
	if n, err := w.flows.Sweep(t.Context()); err != nil || n != 1 {
		t.Fatalf("Sweep of the set-up = %d, %v; want 1", n, err)
	}
	w.wantNotices(t, "dave's set-up swept", dave.ID)
}

// TestNewBrowserNotice: a sign-in from a browser with no device row for
// the account raises a notice naming the browser, but the account's first
// sign-in ever, a browser that has signed in to it before, and one
// already signed in to it, as the one it was set up in, raise none.
func TestNewBrowserNotice(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	alice, key, codes := w.alice(t)
	signIn := func(what string, c app.CodeAttempt) *app.SignedIn {
		t.Helper()
		w.clock.set(w.now().Add(time.Minute))
		c.Flow = w.toSecondStep(t, "alice", auth.Token{})
		if c.Code == nil {
			c.Code = w.totpCode(t, key)
		}
		r := w.secondWith(t, c)
		in, ok := r.(*app.SignedIn)
		if !ok {
			t.Fatalf("%s = %T, want *app.SignedIn", what, r)
		}
		return in
	}
	ff := signIn("the first sign-in ever", app.CodeAttempt{Agent: firefoxOnMac})
	w.wantNotices(t, "the first sign-in ever", alice.ID)
	ffDevice := w.wantDevice(t, ff.Device, alice.ID)
	signIn("again from the same browser", app.CodeAttempt{Agent: firefoxOnMac, Device: ffDevice})
	w.wantNotices(t, "a browser that has signed in before", alice.ID)

	before := w.now()
	in := signIn("from a new browser", app.CodeAttempt{Agent: safariOnIOS})
	at := before.Add(time.Minute)
	w.wantNotices(t, "a new browser", alice.ID, newBrowserRow(at, safariOnIOS))
	signIn("the new browser again", app.CodeAttempt{Agent: safariOnIOS, Device: w.wantDevice(t, in.Device, alice.ID)})
	w.wantNotices(t, "the new browser again", alice.ID, newBrowserRow(at, safariOnIOS))

	// A browser signed in to alice, with no device row of hers, as the one
	// she sets up how she signs in from after a reset: none.
	sess, _, err := w.sessions.Load(t.Context(), token(t, renewWith(t, w.sessions, alice.ID, auth.MethodEnrolment,
		chromeOnLinux).Value))
	if err != nil {
		t.Fatal(err)
	}
	signIn("a browser already signed in to alice", app.CodeAttempt{Agent: chromeOnLinux, Session: sess})
	w.wantNotices(t, "a browser already signed in", alice.ID, newBrowserRow(at, safariOnIOS))
	// Nor one the throttle gave a device cookie, as a sign-in it never
	// judged, or a set-up, does.
	cookie, err := w.throttle.Succeed(t.Context(), alice.ID, app.DeviceCookie{})
	if err != nil {
		t.Fatal(err)
	}
	signIn("a browser given its device cookie", app.CodeAttempt{Agent: edgeOnWindows, Device: w.wantDevice(t, cookie, alice.ID)})
	w.wantNotices(t, "a browser given its device cookie", alice.ID, newBrowserRow(at, safariOnIOS))

	// A browser signed in to another account is new to alice.
	bob := w.passwordAlone(t, "bob")
	sess, _, err = w.sessions.Load(t.Context(), token(t, renewWith(t, w.sessions, bob.ID, auth.MethodPasskey,
		chromeOnLinux).Value))
	if err != nil {
		t.Fatal(err)
	}
	before = w.now()
	signIn("a browser signed in to bob", app.CodeAttempt{Agent: chromeOnLinux, Session: sess})
	second := newBrowserRow(before.Add(time.Minute), chromeOnLinux)
	w.wantNotices(t, "a browser signed in to bob", alice.ID, newBrowserRow(at, safariOnIOS), second)

	// A recovery code from a new browser: each of the two notices, one of
	// each kind.
	before = w.now()
	signIn("a recovery code from a new browser", app.CodeAttempt{Agent: operaOnAndroid, Code: &app.RecoveryCode{Code: codes[0]}})
	rows := w.agentNoticesOf(t, alice.ID)
	if len(rows) != 4 || rows[2].kind != "recovery" || rows[3] != newBrowserRow(before.Add(time.Minute), operaOnAndroid) {
		t.Errorf("after a recovery code from a new browser, notices %+v; want a recovery one and a new browser's", rows)
	}
}

// TestNewBrowserNoticeOnFirstSignIn: a new account's first sign-in raises
// no notice, whatever browser it comes from, and records when it was.
func TestNewBrowserNoticeOnFirstSignIn(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	alice, key, _ := w.alice(t)
	if n := count(t, w.s, `SELECT count(*) FROM users WHERE id = ? AND first_signed_in_at IS NULL`, alice.ID); n != 1 {
		t.Fatal("alice has a first sign-in before she signed in")
	}
	tok := w.toSecondStep(t, "alice", auth.Token{})
	w.wantSignedIn(t, w.second(t, tok, w.totpCode(t, key), safariOnIOS), alice.ID, auth.MethodPasswordTOTP,
		account.ScopeFull)
	w.wantNotices(t, "the first sign-in", alice.ID)
	if n := count(t, w.s, `SELECT count(*) FROM users WHERE id = ? AND first_signed_in_at = ?`, alice.ID, ms(w.now())); n != 1 {
		t.Error("alice's first sign-in is not recorded at its time")
	}
	// A password alone, which signs a password-only account in to enrol,
	// counts as its first.
	dave := w.passwordAlone(t, "dave")
	w.browser(t, "dave", dave.ID)
	w.browser(t, "dave", dave.ID)
	w.wantNotices(t, "dave's second browser", dave.ID, newBrowserRow(w.now(), firefoxOnMac))
}

// TestNewBrowserNoticeOnceForADoubleSubmit: of two submits of one right
// code from a new browser, the one that signs in raises the notice, and
// the one that finds the step done raises none.
func TestNewBrowserNoticeOnceForADoubleSubmit(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	alice, key, _ := w.alice(t)
	tok := w.toSecondStep(t, "alice", auth.Token{})
	w.wantSignedIn(t, w.second(t, tok, w.totpCode(t, key), firefoxOnMac), alice.ID, auth.MethodPasswordTOTP,
		account.ScopeFull)
	w.clock.set(w.now().Add(time.Minute))
	tok = w.toSecondStep(t, "alice", auth.Token{})
	code := w.totpCode(t, key)
	var mu sync.Mutex
	var results []app.Result
	together(t, 2, func() {
		r, err := w.signIn.SecondFactor(t.Context(), app.CodeAttempt{Flow: tok, Code: code, Agent: safariOnIOS})
		if err != nil {
			t.Errorf("SecondFactor: %v", err)
		}
		mu.Lock()
		defer mu.Unlock()
		results = append(results, r)
	})
	done := 0
	for _, r := range results {
		if sameResult(r, &app.AlreadyDone{}) {
			done++
		}
	}
	if done != 1 {
		t.Errorf("results %v, want one sign-in and one step done", results)
	}
	w.wantNotices(t, "a double submit from a new browser", alice.ID, newBrowserRow(w.now(), safariOnIOS))
}

// TestSecondStepFailedOnlyAfterAPassword: a second step after the OIDC
// provider tells of no password: neither its tries running out nor its
// expiry raises the notice.
func TestSecondStepFailedOnlyAfterAPassword(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	alice, _, _ := w.alice(t)
	provider := func() auth.Token {
		t.Helper()
		c, err := w.flows.Start(t.Context(), auth.Token{}, app.FlowSecondStep, app.ForUser(alice.ID), firefoxOnMac,
			&app.SecondStepState{First: app.FirstProvider})
		if err != nil {
			t.Fatal(err)
		}
		return token(t, c.Value)
	}
	tok := provider()
	for range app.SecondStepTries {
		w.second(t, tok, w.wrongCode(t), firefoxOnMac)
	}
	w.wantNotices(t, "the provider's step, its tries run out", alice.ID)
	provider()
	w.clock.set(w.now().Add(app.SecondStepLifetime))
	if n, err := w.flows.Sweep(t.Context()); err != nil || n != 2 {
		t.Fatalf("Sweep = %d, %v; want the 2 steps", n, err)
	}
	w.wantNotices(t, "the provider's step expired", alice.ID)
}

// TestSecondStepFailedWhenReplaced: a second step after a right password
// that a new flow replaces in the same browser, other than a new second
// step for the same account, raises the notice as its expiry would have;
// a spent step's replacement, and the same account's new one, raise none.
// Once the browser's flows, each replacing the one before, end in a
// sign-in to the account, the notice is withdrawn: its own person signed
// in there.
func TestSecondStepFailedWhenReplaced(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	alice, key, _ := w.alice(t)
	bob := w.account(t, "bob", account.RoleUser, account.StateActive)
	w.password(t, bob.ID, alicePhrase)
	w.totp(t, bob.ID)
	began := w.now()

	// alice gives her password again in the same browser: no notice.
	first := w.toSecondStep(t, "alice", auth.Token{})
	w.clock.set(began.Add(time.Second))
	again := w.toSecondStep(t, "alice", first)
	w.wantNotices(t, "alice's step replaced by her own", alice.ID)

	// bob's password in that browser replaces alice's step: she is told.
	w.clock.set(began.Add(2 * time.Second))
	bobs := w.toSecondStep(t, "bob", again)
	w.wantNotices(t, "alice's step replaced by bob's", alice.ID, failedRow(began.Add(time.Second), firefoxOnMac))
	w.wantNotices(t, "bob's own step", bob.ID)

	// A step that signed in is spent: its replacement tells of nothing.
	w.clock.set(began.Add(time.Minute))
	tok := w.toSecondStep(t, "alice", bobs)
	w.wantNotices(t, "bob's step replaced by alice's", bob.ID, failedRow(began.Add(2*time.Second), firefoxOnMac))
	w.wantSignedIn(t, w.second(t, tok, w.totpCode(t, key), firefoxOnMac), alice.ID, auth.MethodPasswordTOTP,
		account.ScopeFull)
	w.wantNotices(t, "alice signed in in that browser", alice.ID)
	w.toSecondStep(t, "bob", tok)
	w.wantNotices(t, "alice's spent step replaced", alice.ID)

	// A flow of another kind for the same account replaces the step too.
	w.clock.set(began.Add(2 * time.Minute))
	step := w.toSecondStep(t, "alice", auth.Token{})
	if _, err := w.flows.Start(t.Context(), step, app.FlowTOTPSetup, app.ForUser(alice.ID), firefoxOnMac,
		totpSetup(t)); err != nil {
		t.Fatal(err)
	}
	w.wantNotices(t, "alice's step replaced by a set-up", alice.ID, failedRow(began.Add(2*time.Minute), firefoxOnMac))
}
