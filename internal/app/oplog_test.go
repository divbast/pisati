// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
)

// The messages the operator's log tells a sign-in's step and a
// session's life with.
const (
	refused  = "sign-in refused, and counted as a failed try for its name or its browser"
	heldBack = "sign-in held back, as too many tries failed before it, and told to wait"
	started  = "session started"
	rotated  = "session given a new ID"
	ended    = "session ended"
)

// records returns each record logs holds, as JSON decodes it, with its
// time left out, failing the test on a line that is not one record.
func records(t *testing.T, logs *logBuffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	for line := range strings.Lines(logs.String()) {
		var r map[string]any
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("the log holds %q, which is not one JSON record: %v", line, err)
		}
		delete(r, "time")
		out = append(out, r)
	}
	return out
}

// since returns the records logs holds past the first n.
func since(t *testing.T, logs *logBuffer, n int) []map[string]any {
	t.Helper()
	return records(t, logs)[n:]
}

// stepRecord returns the record a sign-in's step is logged with: msg, at
// warn level, for step and acct, the account's public ID or "unknown
// name", with known and failures; and wait, when it is not "", as the
// wait of one held back.
func stepRecord(msg, step, acct string, known bool, failures int, wait string) map[string]any {
	r := map[string]any{
		"level": "WARN", "msg": msg, "step": step, "account": acct, "device_known": known,
		"failures": float64(failures),
	}
	if wait != "" {
		r["retry_after"] = wait
	}
	return r
}

// wantRecords fails the test unless got is exactly want, in order.
func wantRecords(t *testing.T, what string, got []map[string]any, want ...map[string]any) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%s logged %d records, want %d:\n%v", what, len(got), len(want), got)
		return
	}
	for i := range want {
		if !maps.Equal(got[i], want[i]) {
			t.Errorf("%s: record %d is\n%v\nwant\n%v", what, i+1, got[i], want[i])
		}
	}
}

func TestSignInLogsRefusalsAndWaits(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	alice, key, _ := w.alice(t)
	dave := w.passwordAlone(t, "dave")
	aliceID, daveID := alice.PublicID.String(), dave.PublicID.String()

	n := 0
	step := func(what string, r app.Result, want ...map[string]any) {
		t.Helper()
		got := since(t, w.logs, n)
		n += len(got)
		wantRecords(t, what, got, want...)
		_ = r
	}

	step("a wrong password for a name no account has", w.attempt(t, attemptOf("zoe", "a guess", firefoxOnMac)),
		stepRecord(refused, "password", "unknown name", false, 1, ""))
	step("a wrong password for alice", w.attempt(t, attemptOf("alice", "a guess", firefoxOnMac)),
		stepRecord(refused, "password", aliceID, false, 1, ""))
	step("alice's right password, which a second step follows", w.attempt(t, attemptOf("alice", alicePhrase, firefoxOnMac)))

	// A browser that has signed in to dave is judged by its own counter:
	// its failure leaves dave's name as it was.
	device := w.browser(t, "dave", dave.ID)
	step("dave's sign-in", nil)
	step("a wrong password for dave from his browser", w.attempt(t, from("dave", "a guess", device)),
		stepRecord(refused, "password", daveID, true, 0, ""))
	step("a wrong password for dave from another", w.attempt(t, from("dave", "a guess", app.DeviceCookie{})),
		stepRecord(refused, "password", daveID, false, 1, ""))
	// Failures whose last is a day old count for nothing, as the name's
	// policy forgets them: so the record says, when the browser's own
	// counter judged the attempt and the name's was left as it was.
	w.setFailuresAt(t, "dave", 3, w.now().Add(-24*time.Hour))
	step("a wrong password for dave from his browser, his name's failures forgotten",
		w.attempt(t, from("dave", "a guess", device)), stepRecord(refused, "password", daveID, true, 0, ""))

	// The second step: each wrong code, the last of the tries too.
	tok := w.toSecondStep(t, "alice", auth.Token{})
	n = len(records(t, w.logs))
	for i := range app.SecondStepTries {
		w.second(t, tok, w.wrongCode(t), firefoxOnMac)
		step("a wrong code", nil, stepRecord(refused, "code", aliceID, false, 2+i, ""))
	}
	// A step that had ended is no failure.
	w.second(t, tok, w.totpCode(t, key), firefoxOnMac)
	step("a code for a step whose tries ran out", nil)

	// Held back at the password, before any hashing, and at the code.
	w.setFailures(t, "zoe", 6)
	step("zoe held back", w.attempt(t, attemptOf("zoe", "a guess", firefoxOnMac)),
		stepRecord(heldBack, "password", "unknown name", false, 6, "2s"))
	w.clock.set(w.now().Add(time.Hour))
	tok = w.toSecondStep(t, "alice", auth.Token{})
	n = len(records(t, w.logs))
	w.setFailures(t, "alice", 9)
	w.second(t, tok, w.totpCode(t, key), firefoxOnMac)
	step("alice's code held back", nil, stepRecord(heldBack, "code", aliceID, false, 9, "16s"))

	// The right code signs in, once the wait has passed, which logs no
	// warning.
	w.clock.set(w.now().Add(time.Minute))
	w.wantSignedIn(t, w.second(t, tok, w.totpCode(t, key), firefoxOnMac), alice.ID, auth.MethodPasswordTOTP,
		account.ScopeFull)
	step("alice's sign-in", nil)

	// Never the name typed, a password or a code: the name looked for as
	// a whole value, which no public ID can hold by chance.
	wantNoName(t, w.logs.String(), "zoe")
	for _, secret := range []string{"a guess", alicePhrase} {
		if strings.Contains(w.logs.String(), secret) {
			t.Errorf("the log holds %q:\n%s", secret, w.logs)
		}
	}
}

// TestRefusedSignInLogsAsWrong: a turned-off or pending account's right
// password and right code are logged exactly as a wrong password and a
// wrong code are, by the same branch.
func TestRefusedSignInLogsAsWrong(t *testing.T) {
	t.Parallel()
	for _, state := range []account.State{account.StatePending, account.StateDisabled} {
		t.Run(state.String(), func(t *testing.T) {
			w := newSignInWorld(t)
			// Two accounts alike, but that one's password and code are
			// right, and the other's wrong.
			right := w.account(t, "rita", account.RoleUser, state)
			wrong := w.account(t, "will", account.RoleUser, state)
			keys := map[auth.UserID]auth.TOTPKey{}
			for _, a := range []account.Account{right, wrong} {
				w.password(t, a.ID, alicePhrase)
				keys[a.ID] = w.totp(t, a.ID)
			}
			// Each one's records, with its own public ID read the same.
			logsOf := func(a account.Account, do func()) []map[string]any {
				t.Helper()
				n := len(records(t, w.logs))
				do()
				got := since(t, w.logs, n)
				for _, r := range got {
					if r["account"] == a.PublicID.String() {
						r["account"] = "the account"
					}
				}
				return got
			}
			gotRight := logsOf(right, func() {
				tok := w.toSecondStep(t, "rita", auth.Token{})
				w.second(t, tok, w.totpCode(t, keys[right.ID]), firefoxOnMac)
			})
			gotWrong := logsOf(wrong, func() {
				w.attempt(t, attemptOf("will", "not will's phrase", firefoxOnMac))
				tok := w.toSecondStep(t, "will", auth.Token{})
				w.second(t, tok, w.wrongCode(t), firefoxOnMac)
			})
			// rita's password was right, so it logs nothing; will's wrong one
			// logs a refusal, which counts one failure, so his code's record
			// counts two. rita's right code is logged as his wrong one is.
			wantRecords(t, "rita's right code", gotRight, stepRecord(refused, "code", "the account", false, 1, ""))
			wantRecords(t, "will's wrong password and code", gotWrong,
				stepRecord(refused, "password", "the account", false, 1, ""),
				stepRecord(refused, "code", "the account", false, 2, ""))

			// A password alone: a right one is logged exactly as a wrong one.
			pete := w.account(t, "pete", account.RoleUser, state)
			paul := w.account(t, "paul", account.RoleUser, state)
			for _, a := range []account.Account{pete, paul} {
				w.password(t, a.ID, alicePhrase)
			}
			wantRecords(t, "pete's right password alone",
				logsOf(pete, func() { w.attempt(t, attemptOf("pete", alicePhrase, firefoxOnMac)) }),
				stepRecord(refused, "password", "the account", false, 1, ""))
			wantRecords(t, "paul's wrong password",
				logsOf(paul, func() { w.attempt(t, attemptOf("paul", "not paul's phrase", firefoxOnMac)) }),
				stepRecord(refused, "password", "the account", false, 1, ""))
		})
	}
}

// sessionRecord returns the record of a session's life, msg, at info
// level, of the session public and its account acct, with the rest of
// fields.
func sessionRecord(msg, acct, public string, fields ...string) map[string]any {
	r := map[string]any{"level": "INFO", "msg": msg, "account": acct, "session": public}
	for i := 0; i+1 < len(fields); i += 2 {
		r[fields[i]] = fields[i+1]
	}
	return r
}

// publicOf returns the public ID of the session whose cookie is c.
func publicOf(t *testing.T, s *app.Sessions, c string) string {
	t.Helper()
	sess, ok, err := s.Load(t.Context(), token(t, c))
	if err != nil || !ok {
		t.Fatalf("Load = %t, %v; want the session", ok, err)
	}
	return sess.PublicID().String()
}

func TestSessionLifeLogged(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	alice, key, _ := w.alice(t)
	bob := w.passwordAlone(t, "bob")
	aliceID, bobID := alice.PublicID.String(), bob.PublicID.String()
	n := 0
	next := func(what string, want ...map[string]any) {
		t.Helper()
		got := since(t, w.sessionLogs, n)
		n += len(got)
		wantRecords(t, what, got, want...)
	}

	c, err := w.sessions.Renew(t.Context(), alice.ID, auth.MethodPasskey, firefoxOnMac)
	if err != nil {
		t.Fatal(err)
	}
	first := publicOf(t, w.sessions, c.Value)
	next("Renew", sessionRecord(started, aliceID, first, "method", "passkey"))

	sess, _, err := w.sessions.Load(t.Context(), token(t, c.Value))
	if err != nil {
		t.Fatal(err)
	}
	for _, mark := range []struct {
		su   app.StepUpMark
		word string
	}{{app.StepUpKept, "kept"}, {app.StepUpNow, "now"}, {app.StepUpNone, "cleared"}, {app.StepUpKept, "none, as before"}} {
		if c, err = w.sessions.Rotate(t.Context(), sess, auth.MethodPasskey, mark.su); err != nil {
			t.Fatal(err)
		}
		next("Rotate with "+mark.word, sessionRecord(rotated, aliceID, first, "method", "passkey", "step_up", mark.word))
		if sess, _, err = w.sessions.Load(t.Context(), token(t, c.Value)); err != nil {
			t.Fatal(err)
		}
	}

	// A sign-in from alice's browser ends that session, once its
	// transaction has committed.
	tok := w.toSecondStep(t, "alice", auth.Token{})
	in := w.wantSignedIn(t, w.secondWith(t, app.CodeAttempt{
		Flow: tok, Code: w.totpCode(t, key), Agent: firefoxOnMac, Session: sess,
	}), alice.ID, auth.MethodPasswordTOTP, account.ScopeFull)
	second := publicOf(t, w.sessions, in.Session.Value)
	next("a sign-in in the session's browser",
		sessionRecord(ended, aliceID, first, "reason", "the browser signed in again"),
		sessionRecord(started, aliceID, second, "method", "password+totp"))

	sess, _, err = w.sessions.Load(t.Context(), token(t, in.Session.Value))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.sessions.Destroy(t.Context(), sess); err != nil {
		t.Fatal(err)
	}
	next("Destroy", sessionRecord(ended, aliceID, second, "reason", "signed out"))
	if _, err := w.sessions.Destroy(t.Context(), sess); err != nil {
		t.Fatal(err)
	}
	next("Destroy of a session ended already")

	// Expiry, at a load and by the sweep.
	c1 := renew(t, w.sessions, bob.ID)
	c2 := renew(t, w.sessions, bob.ID)
	p1, p2 := publicOf(t, w.sessions, c1.Value), publicOf(t, w.sessions, c2.Value)
	n = len(records(t, w.sessionLogs))
	w.clock.set(w.now().Add(auth.IdleLimit))
	wantNoSession(t, w.sessions, c1.Value, "idle for an hour")
	next("a load of an expired session", sessionRecord(ended, bobID, p1, "reason", "expired"))
	if got, err := w.sessions.Sweep(t.Context()); err != nil || got != 1 {
		t.Fatalf("Sweep = %d, %v; want 1", got, err)
	}
	next("the sweep", sessionRecord(ended, bobID, p2, "reason", "expired"))

	// The cap: the 51st sign-in ends the session used least recently, of
	// those last used at once the one made first.
	cookies := make([]string, 0, app.SessionsPerAccount)
	for range app.SessionsPerAccount {
		cookies = append(cookies, renew(t, w.sessions, bob.ID).Value)
	}
	oldest := publicOf(t, w.sessions, cookies[0])
	n = len(records(t, w.sessionLogs))
	newest := renew(t, w.sessions, bob.ID)
	got := since(t, w.sessionLogs, n)
	n += len(got)
	wantRecords(t, "the 51st session", got,
		sessionRecord(started, bobID, publicOf(t, w.sessions, newest.Value), "method", "passkey"),
		sessionRecord(ended, bobID, oldest, "reason", "the account had more sessions than it may have"))

	// Signed out everywhere, by the operator, and turned off.
	if _, err := w.accounts.SignOutUser(t.Context(), app.ByOperator{}, bob.Username); err != nil {
		t.Fatal(err)
	}
	if got := since(t, w.sessionLogs, n); len(got) != app.SessionsPerAccount {
		t.Errorf("signing bob out everywhere logged %d records, want %d", len(got), app.SessionsPerAccount)
	} else {
		for _, r := range got {
			if r["msg"] != ended || r["account"] != bobID || r["reason"] != "signed out everywhere" {
				t.Errorf("signing bob out everywhere logged %v", r)
			}
		}
		n += len(got)
	}
	c = renew(t, w.sessions, bob.ID)
	p := publicOf(t, w.sessions, c.Value)
	n = len(records(t, w.sessionLogs))
	if err := w.accounts.Disable(t.Context(), app.ByOperator{}, bob.Username); err != nil {
		t.Fatal(err)
	}
	next("turning bob off", sessionRecord(ended, bobID, p, "reason", "account turned off"))

	// An account never set up is swept with its sessions.
	sally, err := w.accounts.Create(t.Context(), app.ActorAccount, app.NewAccount{
		Username: username(t, "sally"), Role: account.RoleUser, State: account.StateActive, Origin: app.OriginSignup,
	})
	if err != nil {
		t.Fatal(err)
	}
	c = renewWith(t, w.sessions, sally.ID, auth.MethodEnrolment, firefoxOnMac)
	p = publicOf(t, w.sessions, c.Value)
	n = len(records(t, w.sessionLogs))
	w.clock.set(w.now().Add(app.UnenrolledLimit))
	if got, err := w.accounts.SweepUnenrolled(t.Context()); err != nil || got != 1 {
		t.Fatalf("SweepUnenrolled = %d, %v; want sally", got, err)
	}
	next("the sweep of accounts never set up", sessionRecord(ended, sally.PublicID.String(), p, "reason",
		"account never set up"))

	// Never a session's ID.
	for _, value := range append(cookies, c.Value, c1.Value, c2.Value, in.Session.Value) {
		if strings.Contains(w.sessionLogs.String(), value) {
			t.Fatalf("the log holds a session's ID:\n%s", w.sessionLogs)
		}
	}
}

// TestSessionLifeLoggedOnlyOnceCommitted: a sign-in whose transaction
// rolls back logs no session it would have started or ended.
func TestSessionLifeLoggedOnlyOnceCommitted(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	_, key, _ := w.alice(t)
	bob := w.passwordAlone(t, "bob")
	c := renew(t, w.sessions, bob.ID)
	sess, _, err := w.sessions.Load(t.Context(), token(t, c.Value))
	if err != nil {
		t.Fatal(err)
	}
	// The sign-in's last write fails, after it has ended bob's session and
	// started alice's.
	exec(t, w.s, `CREATE TRIGGER refuse_sign_in BEFORE INSERT ON security_events WHEN new.kind = 'signed-in'
		BEGIN SELECT RAISE(ABORT, 'refused'); END`)
	tok := w.toSecondStep(t, "alice", auth.Token{})
	n := len(records(t, w.sessionLogs))
	if _, err := w.signIn.SecondFactor(t.Context(), app.CodeAttempt{
		Flow: tok, Code: w.totpCode(t, key), Agent: firefoxOnMac, Session: sess,
	}); err == nil {
		t.Fatal("SecondFactor whose security event the database refuses = nil error, want one")
	}
	if got := since(t, w.sessionLogs, n); len(got) != 0 {
		t.Errorf("a sign-in rolled back logged %v, want nothing", got)
	}
	if n := w.sessionsOf(t, bob.ID); n != 1 {
		t.Errorf("bob has %d sessions, want his one: the sign-in rolled back", n)
	}

	// Turning bob off ends his session, but the transaction fails at its
	// last write: nothing is logged of it.
	exec(t, w.s, `CREATE TRIGGER refuse_disabled BEFORE INSERT ON security_events WHEN new.kind = 'disabled'
		BEGIN SELECT RAISE(ABORT, 'refused'); END`)
	n = len(records(t, w.sessionLogs))
	if err := w.accounts.Disable(t.Context(), app.ByOperator{}, bob.Username); err == nil {
		t.Fatal("Disable whose security event the database refuses = nil error, want one")
	}
	if got := since(t, w.sessionLogs, n); len(got) != 0 {
		t.Errorf("turning bob off, rolled back, logged %v, want nothing", got)
	}
	if n := w.sessionsOf(t, bob.ID); n != 1 {
		t.Errorf("bob has %d sessions, want his one: turning him off rolled back", n)
	}
}

// endedID reports whether the session cookie value names a session that has
// ended, as Sessions.Ended says, failing the test on an error.
func endedID(t *testing.T, s *app.Sessions, value string) bool {
	t.Helper()
	got, err := s.Ended(t.Context(), token(t, value))
	if err != nil {
		t.Fatalf("Ended: %v", err)
	}
	return got
}

// TestEndedSessionsRemembered: an ID whose session ended, whatever ended
// it, or that a new ID replaced, is known as ended until its cookie's life
// ends, the session's absolute lifetime after it was made; an ID never
// issued is not; and the sweep forgets them then, writing nothing when
// nothing is due.
func TestEndedSessionsRemembered(t *testing.T) {
	t.Parallel()
	s, dir := newStore(t)
	c := newFakeClock(at)
	w := newSignInWorldOn(t, s, c.now, newCheapVerifier(t))
	w.clock = c
	bob := w.passwordAlone(t, "bob")
	made := w.now()
	loaded := func(value string) app.Session {
		t.Helper()
		sess, ok, err := w.sessions.Load(t.Context(), token(t, value))
		if err != nil || !ok {
			t.Fatalf("Load = %t, %v; want the session", ok, err)
		}
		return sess
	}

	signedOut := renew(t, w.sessions, bob.ID).Value
	if _, err := w.sessions.Destroy(t.Context(), loaded(signedOut)); err != nil {
		t.Fatal(err)
	}
	rotated := renew(t, w.sessions, bob.ID).Value
	if _, err := w.sessions.Rotate(t.Context(), loaded(rotated), auth.MethodPasskey, app.StepUpKept); err != nil {
		t.Fatal(err)
	}
	everywhere := renew(t, w.sessions, bob.ID).Value
	if _, err := w.accounts.SignOutUser(t.Context(), app.ByOperator{}, bob.Username); err != nil {
		t.Fatal(err)
	}
	idle := renew(t, w.sessions, bob.ID).Value
	var b [32]byte
	b[0] = 1
	forged, err := auth.NewToken(b)
	if err != nil {
		t.Fatal(err)
	}
	for what, value := range map[string]string{"signed out": signedOut, "rotated away": rotated, "signed out everywhere": everywhere} {
		if !endedID(t, w.sessions, value) {
			t.Errorf("a session %s is not known as ended", what)
		}
	}
	if endedID(t, w.sessions, forged.Reveal()) {
		t.Error("an ID never issued is known as ended")
	}
	if got, err := w.sessions.Ended(t.Context(), auth.Token{}); err != nil || got {
		t.Errorf("Ended of the zero Token = %t, %v; want false", got, err)
	}
	// Each is kept until the session's absolute lifetime after it was made.
	if n := count(t, w.s, `SELECT count(*) FROM ended_sessions WHERE ends_at = ?`, ms(made.Add(auth.AbsoluteLimit))); n != 4 {
		t.Errorf("%d ended IDs kept until 24 hours after their sessions began, want 4", n)
	}
	// The session list and the cap see none of them.
	if infos, err := w.sessions.List(t.Context(), bob.ID); err != nil || len(infos) != 1 {
		t.Errorf("List = %d sessions, %v; want the idle one alone", len(infos), err)
	}

	w.clock.set(made.Add(auth.IdleLimit))
	wantNoSession(t, w.sessions, idle, "idle for an hour")
	if !endedID(t, w.sessions, idle) {
		t.Error("a session expired at its load is not known as ended")
	}

	// Nothing due: the sweep writes nothing.
	before := fileBytes(t, dir)
	if n, err := w.sessions.SweepEnded(t.Context()); err != nil || n != 0 {
		t.Errorf("SweepEnded with nothing due = %d, %v; want 0", n, err)
	}
	if after := fileBytes(t, dir); !bytes.Equal(before, after) {
		t.Error("SweepEnded with nothing due changed the database's files")
	}

	w.clock.set(made.Add(auth.AbsoluteLimit - time.Millisecond))
	if !endedID(t, w.sessions, signedOut) {
		t.Error("a millisecond before its cookie's life ends, a signed-out session is not known as ended")
	}
	w.clock.set(made.Add(auth.AbsoluteLimit))
	for _, value := range []string{signedOut, rotated, everywhere, idle} {
		if endedID(t, w.sessions, value) {
			t.Error("once its cookie's life has ended, an ID is still known as ended")
		}
	}
	if n, err := w.sessions.SweepEnded(t.Context()); err != nil || n != 5 {
		t.Errorf("SweepEnded = %d, %v; want the 5 ended IDs", n, err)
	}
	if n := count(t, w.s, `SELECT count(*) FROM ended_sessions`); n != 0 {
		t.Errorf("%d ended IDs left, want none", n)
	}
}

// TestSweepEndedInBatches: the sweep of ended IDs commits 500 at a time,
// those whose cookies' life ended first first: of 1,203, the 501st of
// which the database refuses to delete, the first 500 stay deleted.
func TestSweepEndedInBatches(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	const many, refused = 1203, 500
	start := w.now()
	exec(t, w.s, `WITH RECURSIVE n(i) AS (SELECT 0 UNION ALL SELECT i + 1 FROM n WHERE i < ? - 1)
		INSERT INTO ended_sessions (id_hash, ends_at) SELECT randomblob(32), ? + i FROM n`, many, ms(start))
	exec(t, w.s, fmt.Sprintf(`CREATE TRIGGER refuse_one BEFORE DELETE ON ended_sessions WHEN old.ends_at = %d
		BEGIN SELECT RAISE(ABORT, 'refused'); END`, ms(start)+refused))
	w.clock.set(start.Add(time.Hour))
	if n, err := w.sessions.SweepEnded(t.Context()); err == nil || n != refused {
		t.Errorf("SweepEnded = %d, %v; want %d and the refusal", n, err, refused)
	}
	if first := count(t, w.s, `SELECT min(ends_at) FROM ended_sessions`); int64(first) != ms(start)+refused {
		t.Errorf("the first ended ID left ends at %+d ms, want %+d: the oldest go first", int64(first)-ms(start), refused)
	}
	exec(t, w.s, `DROP TRIGGER refuse_one`)
	if n, err := w.sessions.SweepEnded(t.Context()); err != nil || n != many-refused {
		t.Errorf("SweepEnded after = %d, %v; want %d", n, err, many-refused)
	}
}

// TestEndedWhileTheExpiredRowStays: an expired session whose row a load
// could not delete is known as ended all the same.
func TestEndedWhileTheExpiredRowStays(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	bob := w.passwordAlone(t, "bob")
	c := renew(t, w.sessions, bob.ID)
	exec(t, w.s, `CREATE TRIGGER refuse_delete BEFORE DELETE ON sessions BEGIN SELECT RAISE(ABORT, 'delete refused'); END`)
	w.clock.set(w.now().Add(auth.IdleLimit))
	wantNoSession(t, w.sessions, c.Value, "idle for an hour, its delete refused")
	if !endedID(t, w.sessions, c.Value) {
		t.Error("an expired session still stored is not known as ended")
	}
}
