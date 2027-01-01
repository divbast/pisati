// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"crypto/rand"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/site"
)

// signupWorld is an enrolment world with the sign-up's and the invites'
// use cases, and the site's settings: the sign-up's records go to
// signupLogs, and the invites' to inviteLogs.
type signupWorld struct {
	*enrolWorld
	settings   *app.Settings
	signups    *app.Signups
	invites    *app.Invites
	signupLogs *logBuffer
	inviteLogs *logBuffer
}

func newSignupWorld(t *testing.T) *signupWorld {
	t.Helper()
	w := &signupWorld{enrolWorld: newEnrolWorld(t), signupLogs: &logBuffer{}, inviteLogs: &logBuffer{}}
	var err error
	if w.settings, err = app.NewSettings(w.s, w.now, slog.New(slog.NewJSONHandler(w.inviteLogs, nil)), site.ModeMulti, baseURL(t, httpsBase)); err != nil {
		t.Fatalf("NewSettings: %v", err)
	}
	if w.signups, err = app.NewSignups(w.signupDeps()); err != nil {
		t.Fatalf("NewSignups: %v", err)
	}
	if w.invites, err = app.NewInvites(w.invitesDeps()); err != nil {
		t.Fatalf("NewInvites: %v", err)
	}
	return w
}

// signupDeps returns what the world's sign-up is made from.
func (w *signupWorld) signupDeps() app.SignupDeps {
	return app.SignupDeps{
		Store: w.s, Accounts: w.accounts, Sessions: w.sessions,
		Logger: slog.New(slog.NewJSONHandler(w.signupLogs, nil)), Clock: w.now,
	}
}

// invitesDeps returns what the world's invites are made from.
func (w *signupWorld) invitesDeps() app.InvitesDeps {
	return app.InvitesDeps{
		Store: w.s, Logger: slog.New(slog.NewJSONHandler(w.inviteLogs, nil)), Clock: w.now, Rand: rand.Reader, Flows: w.flows,
	}
}

// mode sets the site's sign-up mode to m, and who may make invites to by,
// failing the test on an error.
func (w *signupWorld) mode(t *testing.T, m account.SignupMode, by account.InviteMakers) {
	t.Helper()
	if err := w.settings.Set(t.Context(), account.Settings{Signup: m, Invites: by}); err != nil {
		t.Fatalf("Set: %v", err)
	}
}

// form returns the form of a visitor who signs up as name with note, and
// the invite tok, from firefoxOnMac with no session.
func form(name, note string, tok auth.Token) app.SignupForm {
	return app.SignupForm{Username: name, Note: note, Invite: tok, Agent: firefoxOnMac}
}

// signUp signs up with f, failing the test on an error, and returns the
// account made and the value of its session's cookie.
func (w *signupWorld) signUp(t *testing.T, f app.SignupForm) (account.Account, string) {
	t.Helper()
	c, err := w.signups.Begin(t.Context(), f)
	if err != nil {
		t.Fatalf("Begin(%s): %v", f.Username, err)
	}
	if c.Name != "__Host-sid" || c.Value == "" || c.MaxAge <= 0 {
		t.Errorf("Begin(%s) gave the cookie %s for %d s, want a session's", f.Username, c.Name, c.MaxAge)
	}
	a, ok, err := w.accounts.Find(t.Context(), username(t, strings.TrimSpace(f.Username)))
	if err != nil || !ok {
		t.Fatalf("Find(%s) after Begin = %v, %v", f.Username, ok, err)
	}
	return a, c.Value
}

// row is what the users table holds of the account name: its state,
// origin and note, NULL as "", and the invite that made it, 0 for none.
type userRow struct {
	state, origin, note string
	invite              int64
}

func (w *signupWorld) row(t *testing.T, name string) (userRow, bool) {
	t.Helper()
	var r userRow
	err := w.s.DB().QueryRowContext(t.Context(), `
		SELECT state, origin, coalesce(application_note, ''), coalesce(invite_id, 0) FROM users WHERE username = ?`,
		name).Scan(&r.state, &r.origin, &r.note, &r.invite)
	if err != nil {
		return userRow{}, false
	}
	return r, true
}

// accounts returns how many accounts there are.
func (w *signupWorld) accountCount(t *testing.T) int {
	t.Helper()
	return count(t, w.s, `SELECT count(*) FROM users`)
}

// enrolFully sets up how the account of the session value signs in: a
// password, an app and its codes, then the finish, and returns what the
// finish comes to and the app's key.
func (w *signupWorld) enrolFully(t *testing.T, value string) (app.Result, auth.TOTPKey) {
	t.Helper()
	w.setPassword(t, value)
	_, tok, key := w.startTOTP(t, value, auth.Token{})
	w.confirm(t, value, tok, key)
	return w.finish(t, value, tok, app.DeviceCookie{}), key
}

// applications returns every application, as List gives them.
func (w *signupWorld) applications(t *testing.T) []app.Application {
	t.Helper()
	var all []app.Application
	if err := w.signups.List(t.Context(), func(a app.Application) error {
		all = append(all, a)
		return nil
	}); err != nil {
		t.Fatalf("List: %v", err)
	}
	return all
}

// names returns the usernames of list.
func names(list []app.Application) []string {
	out := make([]string, 0, len(list))
	for _, a := range list {
		out = append(out, a.Username.String())
	}
	return out
}

func TestNewSignupsRefuses(t *testing.T) {
	t.Parallel()

	w := newSignupWorld(t)
	full := w.signupDeps()
	for field, unset := range map[string]func(*app.SignupDeps){
		"Store":    func(d *app.SignupDeps) { d.Store = nil },
		"Accounts": func(d *app.SignupDeps) { d.Accounts = nil },
		"Sessions": func(d *app.SignupDeps) { d.Sessions = nil },
		"Logger":   func(d *app.SignupDeps) { d.Logger = nil },
		"Clock":    func(d *app.SignupDeps) { d.Clock = nil },
	} {
		d := full
		unset(&d)
		if s, err := app.NewSignups(d); err == nil || s != nil || !strings.Contains(err.Error(), "SignupDeps."+field) {
			t.Errorf("NewSignups without %s = %v, %v; want an error naming SignupDeps.%s", field, s, err, field)
		}
	}
	var zero app.Signups
	if zero.Made() == nil {
		t.Error("the zero Signups is made")
	}
	if _, err := zero.Begin(t.Context(), form("sam", "", auth.Token{})); err == nil {
		t.Error("the zero Signups' Begin succeeded")
	}
	if err := zero.Approve(t.Context(), app.ByOperator{}, username(t, "sam")); err == nil {
		t.Error("the zero Signups' Approve succeeded")
	}
	var none *app.Signups
	if none.Made() == nil {
		t.Error("a nil Signups is made")
	}
}

// TestSignupClosed: with sign-up closed, the default, a visitor with no
// invite gets *ForbiddenError, whatever name it gives, and nothing is made.
func TestSignupClosed(t *testing.T) {
	t.Parallel()

	w := newSignupWorld(t)
	w.newcomer(t, "taken", account.StateActive)
	for _, name := range []string{"sam", "Bad_Name", "x", "admin", "taken", ""} {
		_, err := w.signups.Begin(t.Context(), form(name, "a note", auth.Token{}))
		wantForbidden(t, "a closed sign-up as "+name, err)
	}
	if n := w.accountCount(t); n != 1 {
		t.Errorf("%d accounts after a closed sign-up, want only taken's", n)
	}
}

// TestSignupOpen: with sign-up open, a visitor gets an active account at
// once, of origin signup, holding no note, and a session that may only
// set it up, of MethodEnrolment, in place of the browser's own; the
// account then sets up how it signs in and is signed in fully. A name
// taken, or kept by a deleted account, is Taken; one of the wrong form
// Malformed; and a reserved one NotAllowed.
func TestSignupOpen(t *testing.T) {
	t.Parallel()

	w := newSignupWorld(t)
	w.mode(t, account.SignupOpen, account.InvitesByAdmins)
	other, _ := w.newcomer(t, "other", account.StateActive)
	prev := renewWith(t, w.sessions, other.ID, auth.MethodPasskey, firefoxOnMac)
	f := form("Sam", "a note an open sign-up never asks for", auth.Token{})
	f.Session = w.session(t, prev.Value)
	sam, value := w.signUp(t, f)
	if sam.State != account.StateActive || sam.Role != account.RoleUser || sam.Username.String() != "sam" {
		t.Errorf("the account is %+v, want the active user sam", sam)
	}
	if r, _ := w.row(t, "sam"); r.origin != "signup" || r.note != "" || r.invite != 0 {
		t.Errorf("the account's row is %+v, want origin signup, no note and no invite", r)
	}
	sess := w.session(t, value)
	if got, _ := sess.User(); got != sam.ID || sess.Method() != auth.MethodEnrolment || sess.Scope() != account.ScopeEnrol {
		t.Errorf("the session is of %d by %s, scope %d; want sam's, an enrolment", got, sess.Method(), sess.Scope())
	}
	wantNoSession(t, w.sessions, prev.Value, "the browser's own session after the sign-up")
	w.wantEvents(t, "the new account", sam.ID)
	if n := count(t, w.s, `SELECT count(*) FROM security_events WHERE user_id = ? AND kind = 'account-created' AND actor = 'account'`,
		sam.ID); n != 1 {
		t.Errorf("%d account-created events by the account, want 1", n)
	}
	r, key := w.enrolFully(t, value)
	w.wantFinished(t, r, sam.ID, auth.MethodPasswordTOTP, account.ScopeFull)
	// The next step's code: the one that confirmed the app is spent.
	w.clock.set(at.Add(time.Minute))
	w.signInFully(t, "sam", key, firefoxOnMac, app.DeviceCookie{})

	exec(t, w.s, `INSERT INTO username_tombstones (username) VALUES ('gone')`)
	for name, want := range map[string]app.Reason{
		"sam": app.Taken, "SAM": app.Taken, "other": app.Taken, "gone": app.Taken,
		"Bad_Name": app.Malformed, "x": app.Malformed, "": app.Malformed, "admin": app.NotAllowed,
	} {
		_, err := w.signups.Begin(t.Context(), form(name, "", auth.Token{}))
		wantSetupInvalid(t, "an open sign-up as "+name, err, app.FieldUsername, want)
	}
	if n := w.accountCount(t); n != 2 {
		t.Errorf("%d accounts, want other and sam alone", n)
	}
	logged := w.signupLogs.String()
	if strings.Count(logged, `"msg":"account made by sign-up, and its browser sent to set up how it signs in"`) != 1 ||
		!strings.Contains(logged, `"account":"`+sam.PublicID.String()+`"`) || !strings.Contains(logged, `"origin":"signup"`) ||
		strings.Count(logged, "\n") != 1 {
		t.Errorf("the operator's log, want one record of sam's sign-up with its public ID:\n%s", logged)
	}
	if !strings.Contains(w.sessionLogs.String(), `"reason":"the browser signed in again"`) {
		t.Errorf("the session records do not tell of the browser's own session ending:\n%s", w.sessionLogs)
	}
}

// TestSignupApproval: with sign-up by approval, an applicant writes a
// note of 1 to 500 characters, and its account is made pending, holding
// the note; it sets up how it signs in, and its enrolment ends on
// *Waiting, with no session. It is then listed as an application. An
// approval makes it active, which its security log records as approved,
// by the operator, and it signs in; a decline erases it, leaving no
// tombstone, so that its name is free again.
func TestSignupApproval(t *testing.T) {
	t.Parallel()

	w := newSignupWorld(t)
	w.mode(t, account.SignupApproval, account.InvitesByAdmins)
	for _, c := range []struct {
		note string
		want app.Reason
	}{
		{"", app.Required},
		{" \n\t ", app.Required},
		{strings.Repeat("n", 501), app.TooLong},
		{"a\x1bb", app.Malformed},
		{"caf\xe9", app.Malformed},
	} {
		_, err := w.signups.Begin(t.Context(), form("pat", c.note, auth.Token{}))
		wantSetupInvalid(t, "an application with the note "+c.note, err, app.FieldNote, c.want)
	}
	// A name and a note both wrong are both said.
	_, err := w.signups.Begin(t.Context(), form("Bad_Name", "", auth.Token{}))
	wantSetupInvalid(t, "a wrong name and no note", err, app.FieldUsername, app.Malformed)
	if !slices.ContainsFunc(invalidsOf(err), func(inv *app.InvalidError) bool { return inv.Field == app.FieldNote && inv.Reason == app.Required }) {
		t.Errorf("a wrong name and no note: %v, want the note's *app.InvalidError too", err)
	}
	if n := w.accountCount(t); n != 0 {
		t.Fatalf("%d accounts after refused applications", n)
	}

	note := strings.Repeat("é", 500)
	pat, value := w.signUp(t, form("pat", note, auth.Token{}))
	if pat.State != account.StatePending {
		t.Errorf("the applicant's account is %s, want pending", pat.State)
	}
	if r, _ := w.row(t, "pat"); r.origin != "signup" || r.note != note {
		t.Errorf("the applicant's row is %+v, want origin signup and its note", r)
	}
	if got := w.applications(t); len(got) != 0 {
		t.Errorf("an applicant not yet set up is listed: %v", names(got))
	}
	r, key := w.enrolFully(t, value)
	if _, ok := r.(*app.Waiting); !ok {
		t.Fatalf("the applicant's finish = %T, want *app.Waiting", r)
	}
	wantNoSession(t, w.sessions, value, "the applicant's session after its enrolment")
	if n := count(t, w.s, `SELECT count(*) FROM notices WHERE user_id = ?`, pat.ID); n != 0 {
		t.Errorf("the applicant's enrolment raised %d notices, want none", n)
	}
	got := w.applications(t)
	if len(got) != 1 || got[0].Username != pat.Username || got[0].Note.String() != note || !got[0].Applied.Equal(pat.Created) {
		t.Fatalf("the applications are %+v, want pat's with its note", got)
	}
	// The right password and code sign no applicant in: the code gets
	// what a wrong one gets.
	w.clock.set(at.Add(time.Minute))
	need, ok := w.attempt(t, attemptOf("pat", newPhrase, firefoxOnMac)).(*app.NeedSecondFactor)
	if !ok {
		t.Fatal("the applicant's password asks for no code")
	}
	if res := w.secondWith(t, app.CodeAttempt{
		Flow: token(t, need.Flow.Value), Code: w.totpCode(t, key),
		Agent: firefoxOnMac,
	}); !isWrongCode(res) {
		t.Errorf("the applicant's sign-in with the right code = %T, want what a wrong code gets", res)
	}

	if err := w.signups.Approve(t.Context(), app.ByOperator{}, pat.Username); err != nil {
		t.Fatalf("Approve: %v", err)
	}
	if a, ok, err := w.accounts.Find(t.Context(), pat.Username); err != nil || !ok || a.State != account.StateActive {
		t.Errorf("the approved account is %s (%t, %v), want active", a.State, ok, err)
	}
	if n := count(t, w.s, `SELECT count(*) FROM security_events WHERE user_id = ? AND kind = 'approved' AND actor = 'operator-cli'`,
		pat.ID); n != 1 {
		t.Errorf("%d approved events by the operator, want 1", n)
	}
	if got := w.applications(t); len(got) != 0 {
		t.Errorf("an approved account is still listed: %v", names(got))
	}
	w.signInFully(t, "pat", key, firefoxOnMac, app.DeviceCookie{})

	// A second applicant, declined: erased, its name free again.
	quinn, value := w.signUp(t, form("quinn", "Hello.", auth.Token{}))
	w.enrolFully(t, value)
	if err := w.signups.Decline(t.Context(), app.ByOperator{}, quinn.Username); err != nil {
		t.Fatalf("Decline: %v", err)
	}
	if _, ok := w.row(t, "quinn"); ok {
		t.Error("the declined account is still there")
	}
	if n := count(t, w.s, `SELECT count(*) FROM username_tombstones`); n != 0 {
		t.Errorf("%d tombstones after a decline, want none: an application was never public", n)
	}
	if n := count(t, w.s, `SELECT count(*) FROM security_events WHERE user_id = ?`, quinn.ID); n != 0 {
		t.Errorf("%d events of the declined account are left", n)
	}
	again, _ := w.signUp(t, form("quinn", "Hello again.", auth.Token{}))
	if again.ID == quinn.ID {
		t.Error("the name's new account has the declined one's ID")
	}
}

// isWrongCode reports whether r is what a wrong code gets.
func isWrongCode(r app.Result) bool {
	_, ok := r.(*app.WrongCode)
	return ok
}

// invalidsOf returns every *app.InvalidError err holds, through its joins and
// the errors that wrap several.
func invalidsOf(err error) []*app.InvalidError {
	if j, ok := err.(interface{ Unwrap() []error }); ok {
		var out []*app.InvalidError
		for _, e := range j.Unwrap() {
			out = append(out, invalidsOf(e)...)
		}
		return out
	}
	if inv, ok := errors.AsType[*app.InvalidError](err); ok {
		return []*app.InvalidError{inv}
	}
	return nil
}

// TestSignupListOnlyEnrolled: the applications are the pending accounts
// that have set up how they sign in, the oldest first: not one still
// setting up, nor an active or a turned-off account.
func TestSignupListOnlyEnrolled(t *testing.T) {
	t.Parallel()

	w := newSignupWorld(t)
	w.mode(t, account.SignupApproval, account.InvitesByAdmins)
	enrolled := func(name string) account.Account {
		a, value := w.signUp(t, form(name, "I am "+name+".", auth.Token{}))
		w.enrolFully(t, value)
		return a
	}
	enrolled("una")
	w.clock.set(at.Add(time.Minute))
	w.signUp(t, form("unready", "Not set up yet.", auth.Token{}))
	enrolled("vera")
	active, _ := w.newcomer(t, "active", account.StateActive)
	exec(t, w.s, `UPDATE users SET enrolled_at = 1 WHERE id = ?`, active.ID)
	off, err := w.accounts.Create(t.Context(), app.ActorOperatorCLI, app.NewAccount{
		Username: username(t, "off"), Role: account.RoleUser, State: account.StateDisabled, Origin: app.OriginCLI,
	})
	if err != nil {
		t.Fatal(err)
	}
	exec(t, w.s, `UPDATE users SET enrolled_at = 1 WHERE id = ?`, off.ID)
	if got := names(w.applications(t)); !slices.Equal(got, []string{"una", "vera"}) {
		t.Errorf("the applications are %q, want una then vera", got)
	}
	// The ones List does not show are not applications to approve or
	// decline either.
	for _, name := range []string{"unready", "active", "off"} {
		for what, run := range map[string]func(account.Username) error{
			"Approve": func(u account.Username) error { return w.signups.Approve(t.Context(), app.ByOperator{}, u) },
			"Decline": func(u account.Username) error { return w.signups.Decline(t.Context(), app.ByOperator{}, u) },
		} {
			err := run(username(t, name))
			if _, ok := errors.AsType[*app.ConflictError](err); !ok || !errors.Is(err, app.ErrNoApplication) {
				t.Errorf("%s(%s) = %v, want *app.ConflictError wrapping app.ErrNoApplication", what, name, err)
			}
		}
		if _, ok := w.row(t, name); !ok {
			t.Errorf("%s is gone after a refused decline", name)
		}
	}
	if err := w.signups.Approve(t.Context(), app.ByOperator{}, username(t, "nobody-here")); !isNotFound(err) {
		t.Errorf("Approve of no account = %v, want *app.NotFoundError", err)
	}
	if err := w.signups.Decline(t.Context(), app.ByOperator{}, username(t, "nobody-here")); !isNotFound(err) {
		t.Errorf("Decline of no account = %v, want *app.NotFoundError", err)
	}
	// More than a batch is read in batches, the oldest first.
	exec(t, w.s, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 600)
		INSERT INTO users (public_id, username, role, state, origin, webauthn_handle, application_note, created_at, enrolled_at)
		SELECT printf('%026d', i), printf('many-%03d', i), 'user', 'pending', 'signup', randomblob(32), 'Hi.', 10000000 - i, 1 FROM n`)
	all := w.applications(t)
	if len(all) != 602 || all[0].Username.String() != "many-600" || all[599].Username.String() != "many-001" {
		t.Errorf("List gave %d applications, the first %s; want 602, many-600 first", len(all), all[0].Username)
	}
}

// TestSignupUsernameRace: two visitors who sign up as alice at once make
// one account: the other is told the name is taken.
func TestSignupUsernameRace(t *testing.T) {
	t.Parallel()
	for range 5 {
		w := newSignupWorld(t)
		w.mode(t, account.SignupOpen, account.InvitesByAdmins)
		var made, taken, other int
		results := make(chan error, 2)
		together(t, 2, func() {
			_, err := w.signups.Begin(t.Context(), form("alice", "", auth.Token{}))
			results <- err
		})
		close(results)
		for err := range results {
			inv, ok := errors.AsType[*app.InvalidError](err)
			switch {
			case err == nil:
				made++
			case ok && inv.Field == app.FieldUsername && inv.Reason == app.Taken:
				taken++
			default:
				other++
				t.Errorf("a sign-up of two at once: %v", err)
			}
		}
		if made != 1 || taken != 1 || other != 0 || w.accountCount(t) != 1 {
			t.Errorf("of two at once, %d made alice and %d were told it is taken; want 1 and 1", made, taken)
		}
	}
}
