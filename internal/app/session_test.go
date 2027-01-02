// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// oneDay is a new session cookie's Max-Age: its absolute lifetime, in
// seconds.
const oneDay = 24 * 60 * 60

// safariOnIOS is an agent other than firefoxOnMac.
var safariOnIOS = auth.Agent{Browser: auth.BrowserSafari, System: auth.SystemIOS}

// insertRawSession stores, through q, a session of user with a random ID
// hash and public ID, created and last seen at seen and expiring at
// expires, and returns its ID hash.
func insertRawSession(ctx context.Context, q *storedb.Queries, user auth.UserID, seen, expires int64) ([]byte, error) {
	id := make([]byte, 32)
	if _, err := rand.Read(id); err != nil {
		return nil, err
	}
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return nil, err
	}
	public, err := account.NewPublicID(b)
	if err != nil {
		return nil, err
	}
	return id, q.InsertSession(ctx, storedb.InsertSessionParams{
		PublicID: public.String(), IDHash: id, UserID: int64(user), Method: "passkey", RoleSeen: "user",
		AgentBrowser: "firefox", AgentSystem: "macos", SignedInAt: seen, CreatedAt: seen, LastSeenAt: seen,
		ExpiresAt: expires,
	})
}

// userSessions returns how many rows the sessions table holds of user.
func userSessions(t *testing.T, s *store.Store, user auth.UserID) int {
	t.Helper()
	return count(t, s, `SELECT count(*) FROM sessions WHERE user_id = ?`, user)
}

func TestNewSessionCookie(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		base, name string
		secure     bool
	}{
		{base: httpsBase, name: "__Host-sid", secure: true},
		{base: "https://localhost:8443", name: "__Host-sid", secure: true},
		{base: localBase, name: "pisati-sid", secure: false},
		{base: "http://127.0.0.1:8080", name: "pisati-sid", secure: false},
		{base: "http://[::1]:8080", name: "pisati-sid", secure: false},
	} {
		t.Run(tc.base, func(t *testing.T) {
			s, dir := newStore(t)
			addUsers(t, s, 7)
			sessions := newSessions(t, s, time.Now, tc.base)
			c := renew(t, sessions, 7)

			if c.Name != tc.name || c.Path != "/" || c.Domain != "" || c.Secure != tc.secure ||
				!c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.MaxAge != oneDay ||
				!c.Expires.IsZero() || c.Partitioned {
				t.Errorf("Renew's cookie = %+v, want %s, Path=/, no Domain, Secure %t, HttpOnly, SameSite=Lax, Max-Age %d and nothing else",
					c, tc.name, tc.secure, oneDay)
			}
			want := tc.name + "=" + c.Value + "; Path=/; Max-Age=86400; HttpOnly; SameSite=Lax"
			if tc.secure {
				want = tc.name + "=" + c.Value + "; Path=/; Max-Age=86400; HttpOnly; Secure; SameSite=Lax"
			}
			if got := c.String(); got != want {
				t.Errorf("Set-Cookie: %s, want %s", got, want)
			}
			if name := sessions.CookieName(); name != tc.name {
				t.Errorf("CookieName() = %q, want %q", name, tc.name)
			}
			wantUser(t, sessions, c.Value, 7, "just made")

			// Only the ID's SHA-256 reaches the database: not the ID, and
			// not the cookie value that spells it, in any file SQLite
			// writes.
			id := idOf(t, c.Value)
			if r := mustRow(t, s, c.Value, "just made"); r.user != 7 {
				t.Errorf("row's user_id = %d, want 7", r.user)
			}
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := root.Close(); err != nil {
					t.Error(err)
				}
			})
			files, err := fs.Glob(root.FS(), "pisati.db*")
			if err != nil || len(files) == 0 {
				t.Fatalf("the database files: %v, %v", files, err)
			}
			for _, f := range files {
				content, err := root.ReadFile(f)
				if err != nil {
					t.Fatal(err)
				}
				if bytes.Contains(content, id) {
					t.Errorf("%s holds the raw session ID", f)
				}
				if bytes.Contains(content, []byte(c.Value)) {
					t.Errorf("%s holds the session cookie's value", f)
				}
			}
		})
	}
}

func TestNewSessionsRefuses(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	base := baseURL(t, httpsBase)
	discard := slog.New(slog.DiscardHandler)
	for _, tc := range []struct {
		name  string
		store *store.Store
		clock func() time.Time
		rnd   io.Reader
		base  config.BaseURL
		log   *slog.Logger
	}{
		{name: "nil store", clock: time.Now, rnd: rand.Reader, base: base, log: discard},
		{name: "zero store", store: &store.Store{}, clock: time.Now, rnd: rand.Reader, base: base, log: discard},
		{name: "nil clock", store: s, rnd: rand.Reader, base: base, log: discard},
		{name: "nil random source", store: s, clock: time.Now, base: base, log: discard},
		{name: "zero base URL", store: s, clock: time.Now, rnd: rand.Reader, log: discard},
		{name: "nil logger", store: s, clock: time.Now, rnd: rand.Reader, base: base},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := app.NewSessions(tc.store, tc.clock, tc.rnd, tc.base, app.SignInWays{}, tc.log)
			if err == nil || got != nil {
				t.Errorf("NewSessions = %v, %v; want nil and an error", got, err)
			}
		})
	}

	t.Run("the zero Sessions", func(t *testing.T) {
		var zero app.Sessions
		ctx := t.Context()
		someToken := token(t, strings.Repeat("Q", 43))
		if _, _, err := zero.Load(ctx, someToken); err == nil {
			t.Error("Load on the zero Sessions: no error")
		}
		if _, err := zero.Renew(ctx, 1, auth.MethodPasskey, firefoxOnMac); err == nil {
			t.Error("Renew on the zero Sessions: no error")
		}
		if _, err := zero.Rotate(ctx, app.Session{}, auth.MethodPasskey, app.StepUpKept); err == nil {
			t.Error("Rotate on the zero Sessions: no error")
		}
		if _, err := zero.Destroy(ctx, app.Session{}); err == nil {
			t.Error("Destroy on the zero Sessions: no error")
		}
		if _, err := zero.List(ctx, 1); err == nil {
			t.Error("List on the zero Sessions: no error")
		}
		if _, err := zero.Sweep(ctx); err == nil {
			t.Error("Sweep on the zero Sessions: no error")
		}
	})
}

func TestRenewRefusesWithoutRandomness(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	addUsers(t, s, 1)
	for name, rnd := range map[string]io.Reader{
		"failing":                    failingRand{},
		"short of the ID":            &shortRand{n: 31},
		"short of the public ID":     &shortRand{n: 32 + 15},
		"all zero for the ID":        bytes.NewReader(make([]byte, 48)),
		"all zero for the public ID": bytes.NewReader(append(bytes.Repeat([]byte{1}, 32), make([]byte, 16)...)),
	} {
		t.Run(name, func(t *testing.T) {
			sessions, err := app.NewSessions(s, time.Now, rnd, baseURL(t, httpsBase), app.SignInWays{}, slog.New(slog.DiscardHandler))
			if err != nil {
				t.Fatal(err)
			}
			if c, err := sessions.Renew(t.Context(), 1, auth.MethodPasskey, firefoxOnMac); err == nil {
				t.Errorf("Renew = %v, nil; want an error", c)
			}
			if n := countSessions(t, s); n != 0 {
				t.Errorf("%d sessions stored, want 0", n)
			}
		})
	}
}

// TestRenewRecordsMethodAgentTime checks a session records how it signed
// in, when, from which browser and system, the account's role, and a
// step-up exactly when the method counts as one: never for a password
// alone, or the provider alone, whatever the account's role.
func TestRenewRecordsMethodAgentTime(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	uma := w.create(t, "uma", account.RoleUser, app.OriginCLI)
	ada := w.create(t, "ada", account.RoleAdmin, app.OriginCLI)
	for i, tc := range []struct {
		name    string
		acct    account.Account
		m       auth.Method
		spelt   string
		stepsUp bool
	}{
		{"a passkey", uma, auth.MethodPasskey, "passkey", true},
		{"a password and a code", ada, auth.MethodPasswordTOTP, "password+totp", true},
		{"the provider with its own second factor", uma, auth.MethodProviderMFA, "provider+mfa", true},
		{"the provider and a code", uma, auth.MethodProviderTOTP, "provider+totp", true},
		{"a password alone", uma, auth.MethodPassword, "password", false},
		{"the provider alone", uma, auth.MethodProvider, "provider", false},
		{"an admin's password alone", ada, auth.MethodPassword, "password", false},
		{"a password and a recovery code", uma, auth.MethodPasswordRecovery, "password+recovery", false},
		{"an enrolment", uma, auth.MethodEnrolment, "enrolment", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := start.Add(time.Duration(i) * time.Minute)
			w.clock.set(now)
			c := renewWith(t, w.sessions, tc.acct.ID, tc.m, safariOnIOS)
			r := mustRow(t, w.store, c.Value, tc.name)
			if r.user != int64(tc.acct.ID) || r.method != tc.spelt || r.roleSeen != tc.acct.Role.String() ||
				r.browser != "safari" || r.system != "ios" {
				t.Errorf("row %+v, want user %d, method %s, role %s, safari on ios", r, tc.acct.ID, tc.spelt, tc.acct.Role)
			}
			if r.signedIn != ms(now) || r.created != ms(now) || r.lastSeen != ms(now) ||
				r.expiresAt != ms(now.Add(auth.IdleLimit)) {
				t.Errorf("row %+v, want signed in, made and last seen at %d, expiring %d", r, ms(now), ms(now.Add(auth.IdleLimit)))
			}
			switch {
			case tc.stepsUp && (!r.stepUp.Valid || r.stepUp.Int64 != ms(now)):
				t.Errorf("step_up_at %+v, want %d: the method counts as a step-up", r.stepUp, ms(now))
			case !tc.stepsUp && r.stepUp.Valid:
				t.Errorf("step_up_at %d, want NULL: the method does not count as a step-up", r.stepUp.Int64)
			}
			if _, ok := account.ParsePublicID(r.publicID); !ok {
				t.Errorf("public_id %q is not a public ID", r.publicID)
			}
		})
	}
	ids := map[string]bool{}
	if err := func() error {
		rows, err := w.store.DB().QueryContext(t.Context(), `SELECT public_id FROM sessions`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return errors.Join(err, rows.Close())
			}
			ids[id] = true
		}
		return errors.Join(rows.Err(), rows.Close())
	}(); err != nil {
		t.Fatal(err)
	}
	if len(ids) != 9 {
		t.Errorf("%d public IDs among 9 sessions, want each its own", len(ids))
	}
}

func TestRenewRefuses(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	uma := w.create(t, "uma", account.RoleUser, app.OriginCLI)
	dee := w.create(t, "dee", account.RoleUser, app.OriginCLI)
	if err := w.accounts.Disable(t.Context(), app.ByOperator{}, dee.Username); err != nil {
		t.Fatal(err)
	}
	// Each but the account turned off is a bug in the caller, refused
	// before the database sees it; that one is a *ConflictError.
	for _, tc := range []struct {
		name  string
		user  auth.UserID
		m     auth.Method
		agent auth.Agent
	}{
		{"no method", uma.ID, 0, firefoxOnMac},
		{"a method outside the set", uma.ID, auth.MethodEnrolment + 1, firefoxOnMac},
		{"a recovered session, which only a rotation makes", uma.ID, auth.MethodRecovered, firefoxOnMac},
		{"a browser outside the set", uma.ID, auth.MethodPasskey, auth.Agent{Browser: auth.BrowserSamsung + 1}},
		{"a system outside the set", uma.ID, auth.MethodPasskey, auth.Agent{System: auth.SystemChromeOS + 1}},
		{"the zero user", 0, auth.MethodPasskey, firefoxOnMac},
		{"a user ID below 0", -1, auth.MethodPasskey, firefoxOnMac},
		{"no account", 999, auth.MethodPasskey, firefoxOnMac},
		{"an account turned off", dee.ID, auth.MethodPasskey, firefoxOnMac},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := w.sessions.Renew(t.Context(), tc.user, tc.m, tc.agent)
			_, conflict := errors.AsType[*app.ConflictError](err)
			switch {
			case err == nil:
				t.Errorf("Renew = %v, nil; want an error", c)
			case tc.user == dee.ID && !conflict:
				t.Errorf("Renew = %v, want *app.ConflictError", err)
			case tc.user != dee.ID && (conflict || !strings.Contains(err.Error(), "bug in Pisati")):
				t.Errorf("Renew = %v, want the error of a bug", err)
			}
		})
	}
	if n := countSessions(t, w.store); n != 0 {
		t.Errorf("%d sessions stored, want 0", n)
	}
	// An unknown browser on an unknown system is an agent like another.
	renewWith(t, w.sessions, uma.ID, auth.MethodPasskey, auth.Agent{})
}

// TestLoadCarriesAccountAndScope checks a loaded session holds its
// account as the database has it now, with its sign-in methods, and what
// it may do now: Scope and Fresh.
func TestLoadCarriesAccountAndScope(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	uma := w.create(t, "uma", account.RoleUser, app.OriginCLI)
	exec(t, w.store, `UPDATE users SET password_hash = 'stored', totp_secret = x'01' WHERE id = ?`, uma.ID)
	exec(t, w.store, `INSERT INTO passkeys (public_id, user_id, credential_id, credential, name, created_at)
		VALUES ('pk', ?, x'01', x'00', 'Passkey', 1)`, uma.ID)
	c := renewWith(t, w.sessions, uma.ID, auth.MethodPasswordTOTP, safariOnIOS)
	row := mustRow(t, w.store, c.Value, "just made")

	sess := loaded(t, w.sessions, c.Value, "just made")
	if got, want := sess.Account(), w.get(t, uma.ID); got != want {
		t.Errorf("Account() = %+v, want %+v", got, want)
	}
	if m := sess.Account().Methods; m != (account.Methods{Passkeys: 1, Password: true, TOTP: true}) {
		t.Errorf("Account().Methods = %+v, want a passkey, a password and TOTP", m)
	}
	if user, ok := sess.User(); !ok || user != uma.ID {
		t.Errorf("User() = %d, %t; want %d", user, ok, uma.ID)
	}
	if id, ok := account.ParsePublicID(row.publicID); !ok || sess.PublicID() != id {
		t.Errorf("PublicID() = %s, want the row's %s", sess.PublicID(), row.publicID)
	}
	if sess.Method() != auth.MethodPasswordTOTP || sess.Scope() != account.ScopeFull || sess.RotateDue() {
		t.Errorf("Method() = %s, Scope() = %d, RotateDue() = %t; want password+totp, full, false",
			sess.Method(), sess.Scope(), sess.RotateDue())
	}
	for _, tc := range []struct {
		after time.Duration
		fresh bool
	}{
		{0, true},
		{auth.StepUpWindow - time.Millisecond, true},
		{auth.StepUpWindow, false},
		{-time.Minute, false},
	} {
		if got := sess.Fresh(start.Add(tc.after)); got != tc.fresh {
			t.Errorf("Fresh %s after the sign-in = %t, want %t", tc.after, got, tc.fresh)
		}
	}

	t.Run("by the account's state, role and methods, as they are now", func(t *testing.T) {
		pam := w.createIn(t, "pam", account.RoleUser, account.StatePending, app.OriginSignup)
		ada := w.create(t, "ada", account.RoleAdmin, app.OriginCLI)
		// A recovered session is never signed in as one: it is a session of
		// a password and a recovery code, rotated once it has set up a new
		// second factor (rotateTo).
		for _, tc := range []struct {
			name     string
			acct     account.Account
			m        auth.Method
			rotateTo auth.Method
			scope    account.Scope
			fresh    bool
		}{
			{"a passkey", uma, auth.MethodPasskey, 0, account.ScopeFull, true},
			{"a password alone", uma, auth.MethodPassword, 0, account.ScopeEnrol, false},
			{"an admin's password alone", ada, auth.MethodPassword, 0, account.ScopeEnrol, false},
			{"a password and a recovery code", uma, auth.MethodPasswordRecovery, 0, account.ScopeRecover, false},
			{"a recovered session", uma, auth.MethodPasswordRecovery, auth.MethodRecovered, account.ScopeFull, false},
			{"an enrolment", uma, auth.MethodEnrolment, 0, account.ScopeEnrol, false},
			{"a pending account's passkey", pam, auth.MethodPasskey, 0, account.ScopeEnrol, true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				c := renewWith(t, w.sessions, tc.acct.ID, tc.m, firefoxOnMac)
				if tc.rotateTo != 0 {
					rotated, err := w.sessions.Rotate(t.Context(), loaded(t, w.sessions, c.Value, tc.name), tc.rotateTo, app.StepUpNone)
					if err != nil {
						t.Fatal(err)
					}
					c = rotated
				}
				sess := loaded(t, w.sessions, c.Value, tc.name)
				if sess.Scope() != tc.scope || sess.Fresh(start) != tc.fresh {
					t.Errorf("Scope() = %d, Fresh = %t; want %d, %t", sess.Scope(), sess.Fresh(start), tc.scope, tc.fresh)
				}
			})
		}
	})

	t.Run("a role changed after the sign-in makes a new ID due", func(t *testing.T) {
		c := renew(t, w.sessions, uma.ID)
		if err := w.accounts.SetRole(t.Context(), app.ByOperator{}, uma.Username, account.RoleTrusted); err != nil {
			t.Fatal(err)
		}
		sess := loaded(t, w.sessions, c.Value, "after the role change")
		if !sess.RotateDue() || sess.Account().Role != account.RoleTrusted {
			t.Errorf("RotateDue() = %t with the role %s; want true, trusted", sess.RotateDue(), sess.Account().Role)
		}
	})

	var zero app.Session
	if _, ok := zero.User(); ok || zero.Scope() != 0 || zero.Fresh(start) || zero.RotateDue() ||
		zero.PublicID() != (account.PublicID{}) || zero.Method() != 0 {
		t.Error("the zero Session is a session")
	}
}

// TestLoadNamesNoSession checks what Load finds for a Token that names no
// session: none, and for the zero Token without reading the database.
func TestLoadNamesNoSession(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	addUsers(t, s, 3)
	sessions := newSessions(t, s, time.Now, httpsBase)
	good := renew(t, sessions, 3).Value
	wantUser(t, sessions, good, 3, "the good value")
	wantNoSession(t, sessions, base64.RawURLEncoding.EncodeToString(hashOf(t, good)), "the ID's SHA-256 as an ID")
	if sess, ok, err := sessions.Load(t.Context(), auth.Token{}); ok || err != nil {
		t.Errorf("Load(zero Token) = %v, %t, %v; want no session", sess, ok, err)
	}
}

// FuzzRenewCookieLoads checks that the value of every cookie Renew makes,
// from the 48 bytes it draws (the ID's 32, then the public ID's 16, the
// first of id's), spells the ID as a Token, and loads its session.
func FuzzRenewCookieLoads(f *testing.F) {
	s, _ := newStore(f)
	addUsers(f, s, 1)
	base := baseURL(f, httpsBase)
	discard := slog.New(slog.DiscardHandler)
	f.Add([]byte{})
	f.Add(bytes.Repeat([]byte{1}, 48))
	f.Add(bytes.Repeat([]byte{0xff}, 48))
	f.Add(append(bytes.Repeat([]byte{0x7f}, 32), make([]byte, 16)...))
	f.Add(bytes.Repeat([]byte{0x80}, 49))
	f.Fuzz(func(t *testing.T, id []byte) {
		if len(id) < 48 || bytes.Equal(id[:32], make([]byte, 32)) || bytes.Equal(id[32:48], make([]byte, 16)) {
			return
		}
		id = id[:48]
		sessions, err := app.NewSessions(s, time.Now, bytes.NewReader(id), base, app.SignInWays{}, discard)
		if err != nil {
			t.Fatal(err)
		}
		c, err := sessions.Renew(t.Context(), 1, auth.MethodPasskey, firefoxOnMac)
		if err != nil {
			t.Fatalf("Renew: %v", err)
		}
		if want := base64.RawURLEncoding.EncodeToString(id[:32]); c.Value != want {
			t.Fatalf("Renew's cookie value %q, want %q", c.Value, want)
		}
		tok, ok := auth.ParseToken(c.Value)
		if !ok {
			t.Fatalf("ParseToken refused Renew's cookie value %q", c.Value)
		}
		sess, found, err := sessions.Load(t.Context(), tok)
		if err != nil || !found {
			t.Fatalf("Load(ParseToken(%q)) = %t, %v; want the session", c.Value, found, err)
		}
		if _, err := sessions.Destroy(t.Context(), sess); err != nil {
			t.Fatal(err)
		}
	})
}

func TestRenewGivesEachSessionItsOwnID(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	addUsers(t, s, 5)
	sessions := newSessions(t, s, time.Now, httpsBase)

	seen := map[string]bool{}
	var values []string
	for range 10 {
		c := renew(t, sessions, 5)
		if seen[c.Value] {
			t.Fatalf("Renew returned the same ID twice")
		}
		seen[c.Value] = true
		values = append(values, c.Value)
	}
	for _, v := range values {
		wantUser(t, sessions, v, 5, "each renewed")
	}

	first := loaded(t, sessions, values[0], "the first")
	gone, err := sessions.Destroy(t.Context(), first)
	if err != nil {
		t.Fatalf("Destroy: %v", err)
	}
	want := "__Host-sid=; Path=/; Max-Age=0; HttpOnly; Secure; SameSite=Lax"
	if got := gone.String(); got != want || gone.MaxAge >= 0 {
		t.Errorf("Destroy's cookie: %s (MaxAge %d), want %s", got, gone.MaxAge, want)
	}
	cleared := sessions.Clear()
	if got := cleared.String(); got != want {
		t.Errorf("Clear's cookie: %s, want %s", got, want)
	}
	wantNoSession(t, sessions, values[0], "destroyed")
	if _, ok := rowOf(t, s, values[0]); ok {
		t.Error("the destroyed session's row is still there")
	}
	for _, v := range values[1:] {
		wantUser(t, sessions, v, 5, "after another was destroyed")
	}

	// Destroying what is no session still expires the cookie.
	for _, sess := range []app.Session{first, {}} {
		c, err := sessions.Destroy(t.Context(), sess)
		if err != nil || c.String() != want {
			t.Errorf("Destroy(no session) = %s, %v; want %s, nil", c.String(), err, want)
		}
	}
}

// TestSessionCapEndsLeastRecent checks an account keeps at most
// app.SessionsPerAccount live sessions: the next sign-in ends the one
// least recently used, and expired ones, not yet swept, count for
// nothing.
func TestSessionCapEndsLeastRecent(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	uma := w.create(t, "uma", account.RoleUser, app.OriginCLI)
	vic := w.create(t, "vic", account.RoleUser, app.OriginCLI)
	vics := renew(t, w.sessions, vic.ID).Value
	if app.SessionsPerAccount != 50 {
		t.Fatalf("SessionsPerAccount = %d, want the approved 50", app.SessionsPerAccount)
	}
	var umas []string
	for i := range app.SessionsPerAccount {
		w.clock.set(start.Add(time.Duration(i) * time.Minute))
		umas = append(umas, renew(t, w.sessions, uma.ID).Value)
	}
	// The first is used again, so the second is the least recently used.
	w.clock.set(start.Add(time.Duration(app.SessionsPerAccount) * time.Minute))
	wantUser(t, w.sessions, umas[0], uma.ID, "the first, used again")
	if n := userSessions(t, w.store, uma.ID); n != app.SessionsPerAccount {
		t.Fatalf("%d sessions, want %d", n, app.SessionsPerAccount)
	}

	w.clock.set(start.Add(time.Duration(app.SessionsPerAccount+1) * time.Minute))
	newest := renew(t, w.sessions, uma.ID).Value
	if n := userSessions(t, w.store, uma.ID); n != app.SessionsPerAccount {
		t.Errorf("%d sessions after the 51st sign-in, want %d", n, app.SessionsPerAccount)
	}
	wantNoSession(t, w.sessions, umas[1], "the least recently used")
	wantUser(t, w.sessions, newest, uma.ID, "the newest")
	wantUser(t, w.sessions, umas[0], uma.ID, "the first, used since")
	for i, v := range umas[2:] {
		if _, ok := rowOf(t, w.store, v); !ok {
			t.Errorf("session %d is gone, want only the least recently used gone", i+2)
		}
	}
	wantUser(t, w.sessions, vics, vic.ID, "another account's")

	t.Run("expired sessions count for nothing", func(t *testing.T) {
		ctx := t.Context()
		now := w.clock.now()
		if err := w.store.InTx(ctx, func(q *storedb.Queries) error {
			for i := range app.SessionsPerAccount - 2 {
				if _, err := insertRawSession(ctx, q, vic.ID, ms(now)-int64(i), ms(now.Add(time.Hour))); err != nil {
					return err
				}
			}
			for range 5 {
				if _, err := insertRawSession(ctx, q, vic.ID, ms(now.Add(-auth.IdleLimit)), ms(now)); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		renew(t, w.sessions, vic.ID)
		if n := userSessions(t, w.store, vic.ID); n != app.SessionsPerAccount {
			t.Errorf("%d sessions, want the %d live ones", n, app.SessionsPerAccount)
		}
		if n := count(t, w.store, `SELECT count(*) FROM sessions WHERE user_id = ? AND expires_at <= ?`, vic.ID, ms(now)); n != 0 {
			t.Errorf("%d expired sessions are left, want them deleted", n)
		}
		wantUser(t, w.sessions, vics, vic.ID, "the first of the live ones")
	})
}

// TestRotateKeepsDismissals checks Rotate gives the session a new ID in
// its own row, so that the notices it dismissed stay dismissed, and what
// it keeps, sets and clears.
func TestRotateKeepsDismissals(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	uma := w.create(t, "uma", account.RoleUser, app.OriginCLI)
	c := renewWith(t, w.sessions, uma.ID, auth.MethodPasswordTOTP, safariOnIOS)
	before := mustRow(t, w.store, c.Value, "just made")
	exec(t, w.store, `INSERT INTO notices (id, public_id, user_id, kind, created_at, expires_at) VALUES (1, 'notice', ?, 'recovery', 1, ?)`,
		uma.ID, ms(start.Add(time.Hour)))
	exec(t, w.store, `INSERT INTO notice_dismissals (notice_id, session_id) VALUES (1, ?)`, before.id)

	sess := loaded(t, w.sessions, c.Value, "just made")
	later := start.Add(3 * time.Minute)
	w.clock.set(later)
	next, err := w.sessions.Rotate(ctx, sess, auth.MethodPasskey, app.StepUpNow)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	rotateCheckCookie(t, next, c.Value)
	wantNoSession(t, w.sessions, c.Value, "the old ID")
	after := mustRow(t, w.store, next.Value, "rotated")
	rotateCheckRow(t, before, after, later)
	if n := count(t, w.store, `SELECT count(*) FROM notice_dismissals WHERE session_id = ?`, after.id); n != 1 {
		t.Errorf("%d dismissals of the rotated session, want its 1 kept", n)
	}

	t.Run("the step-up kept, then cleared", func(t *testing.T) {
		ctx := t.Context()
		w.clock.set(later.Add(time.Minute))
		kept, err := w.sessions.Rotate(ctx, loaded(t, w.sessions, next.Value, "rotated"), auth.MethodPasskey, app.StepUpKept)
		if err != nil {
			t.Fatal(err)
		}
		if r := mustRow(t, w.store, kept.Value, "kept"); !r.stepUp.Valid || r.stepUp.Int64 != ms(later) {
			t.Errorf("step-up %+v, want %d kept", r.stepUp, ms(later))
		}
		cleared, err := w.sessions.Rotate(ctx, loaded(t, w.sessions, kept.Value, "kept"), auth.MethodRecovered, app.StepUpNone)
		if err != nil {
			t.Fatal(err)
		}
		if r := mustRow(t, w.store, cleared.Value, "cleared"); r.stepUp.Valid || r.method != "recovered" {
			t.Errorf("step-up %+v, method %s; want NULL, recovered", r.stepUp, r.method)
		}
		next = cleared
	})

	t.Run("the role seen is the account's now", func(t *testing.T) {
		ctx := t.Context()
		if err := w.accounts.SetRole(ctx, app.ByOperator{}, uma.Username, account.RoleTrusted); err != nil {
			t.Fatal(err)
		}
		due := loaded(t, w.sessions, next.Value, "after the role change")
		rotated, err := w.sessions.Rotate(ctx, due, due.Method(), app.StepUpKept)
		if err != nil {
			t.Fatal(err)
		}
		if loaded(t, w.sessions, rotated.Value, "rotated").RotateDue() {
			t.Error("RotateDue() after the rotation, want false")
		}
		if r := mustRow(t, w.store, rotated.Value, "rotated"); r.roleSeen != "trusted" {
			t.Errorf("role_seen %s, want trusted", r.roleSeen)
		}

		// The session as it was loaded before has an ID no longer its
		// own: rotating it again changes nothing.
		if _, err := w.sessions.Rotate(ctx, due, due.Method(), app.StepUpKept); !errors.Is(err, app.ErrSessionGone) {
			t.Errorf("Rotate of a session another rotation replaced = %v, want ErrSessionGone", err)
		}
		wantUser(t, w.sessions, rotated.Value, uma.ID, "after the second rotation was refused")
	})
}

// rotateCheckCookie checks next, the cookie Rotate gave in place of the
// one whose value is old: a new __Host-sid value, with the session
// cookie's attributes, for what is left of a day's lifetime 3 minutes in.
func rotateCheckCookie(t *testing.T, next http.Cookie, old string) {
	t.Helper()
	if next.Value == old || next.Name != "__Host-sid" || !next.HttpOnly || !next.Secure || next.Path != "/" ||
		next.SameSite != http.SameSiteLaxMode {
		t.Errorf("Rotate's cookie %s: want a new __Host-sid value, with the session cookie's attributes", next.String())
	}
	if want := oneDay - 3*60; next.MaxAge != want {
		t.Errorf("Rotate's cookie has Max-Age %d, want %d: what is left of the session's lifetime", next.MaxAge, want)
	}
}

// rotateCheckRow checks after, the session's row once Rotate signed it in
// with a passkey, stepped up at later: as before but its method and
// step-up.
func rotateCheckRow(t *testing.T, before, after sessionRow, later time.Time) {
	t.Helper()
	if after.id != before.id || after.publicID != before.publicID || after.user != before.user ||
		after.created != before.created || after.signedIn != before.signedIn || after.browser != before.browser ||
		after.system != before.system || after.roleSeen != before.roleSeen {
		t.Errorf("rotated row %+v, want %+v but its method and step-up", after, before)
	}
	if after.method != "passkey" || !after.stepUp.Valid || after.stepUp.Int64 != ms(later) {
		t.Errorf("rotated row's method %s, step-up %+v; want passkey, %d", after.method, after.stepUp, ms(later))
	}
}

func TestRotateRefuses(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	uma := w.create(t, "uma", account.RoleUser, app.OriginCLI)
	c := renew(t, w.sessions, uma.ID)
	sess := loaded(t, w.sessions, c.Value, "just made")
	for _, tc := range []struct {
		name string
		sess app.Session
		m    auth.Method
		mark app.StepUpMark
	}{
		{"the zero Session", app.Session{}, auth.MethodPasskey, app.StepUpKept},
		{"no method", sess, 0, app.StepUpKept},
		{"a method outside the set", sess, auth.MethodEnrolment + 1, app.StepUpKept},
		{"no step-up mark", sess, auth.MethodPasskey, 0},
		{"a mark outside the set", sess, auth.MethodPasskey, app.StepUpNone + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := w.sessions.Rotate(ctx, tc.sess, tc.m, tc.mark); err == nil || errors.Is(err, app.ErrSessionGone) {
				t.Errorf("Rotate = %v, %v; want an error that is not ErrSessionGone", got.String(), err)
			}
		})
	}
	wantUser(t, w.sessions, c.Value, uma.ID, "after the refusals")

	// A session that has ended since it was loaded is gone.
	if _, err := w.sessions.Destroy(ctx, sess); err != nil {
		t.Fatal(err)
	}
	if _, err := w.sessions.Rotate(ctx, sess, auth.MethodPasskey, app.StepUpKept); !errors.Is(err, app.ErrSessionGone) {
		t.Errorf("Rotate of an ended session = %v, want ErrSessionGone", err)
	}
	if n := countSessions(t, w.store); n != 0 {
		t.Errorf("%d sessions, want none", n)
	}
}

func TestListSessions(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	uma := w.create(t, "uma", account.RoleUser, app.OriginCLI)
	vic := w.create(t, "vic", account.RoleUser, app.OriginCLI)
	first := renewWith(t, w.sessions, uma.ID, auth.MethodPasskey, firefoxOnMac).Value
	w.clock.set(start.Add(2 * time.Minute))
	second := renewWith(t, w.sessions, uma.ID, auth.MethodPasskey, safariOnIOS).Value
	w.clock.set(start.Add(4 * time.Minute))
	third := renewWith(t, w.sessions, uma.ID, auth.MethodPasskey, auth.Agent{}).Value
	renew(t, w.sessions, vic.ID)
	if err := w.store.InTx(ctx, func(q *storedb.Queries) error {
		_, err := insertRawSession(ctx, q, uma.ID, ms(start), ms(start.Add(3*time.Minute)))
		return err
	}); err != nil {
		t.Fatal(err)
	}

	infoOf := func(value string, agent auth.Agent, created, seen time.Time) app.SessionInfo {
		t.Helper()
		id, ok := account.ParsePublicID(mustRow(t, w.store, value, "listed").publicID)
		if !ok {
			t.Fatal("a public ID that does not parse")
		}
		return app.SessionInfo{ID: id, Agent: agent, Created: created, LastSeen: seen}
	}
	wantList := func(when string, want ...app.SessionInfo) {
		t.Helper()
		got, err := w.sessions.List(ctx, uma.ID)
		if err != nil {
			t.Fatalf("%s: List: %v", when, err)
		}
		if len(got) != len(want) {
			t.Fatalf("%s: List = %+v, want %+v", when, got, want)
		}
		for i := range got {
			if got[i].ID != want[i].ID || got[i].Agent != want[i].Agent || !got[i].Created.Equal(want[i].Created) ||
				!got[i].LastSeen.Equal(want[i].LastSeen) {
				t.Errorf("%s: session %d = %+v, want %+v", when, i, got[i], want[i])
			}
			if got[i].Created.Location() != time.UTC || got[i].LastSeen.Location() != time.UTC {
				t.Errorf("%s: session %d's times are in %s and %s, want UTC", when, i, got[i].Created.Location(),
					got[i].LastSeen.Location())
			}
		}
	}
	a := infoOf(first, firefoxOnMac, start, start)
	b := infoOf(second, safariOnIOS, start.Add(2*time.Minute), start.Add(2*time.Minute))
	c := infoOf(third, auth.Agent{}, start.Add(4*time.Minute), start.Add(4*time.Minute))
	wantList("the most recently used first, the expired one left out", c, b, a)

	w.clock.set(start.Add(6 * time.Minute))
	wantUser(t, w.sessions, first, uma.ID, "the first, used again")
	a.LastSeen = start.Add(6 * time.Minute)
	wantList("the first used again", a, c, b)

	if got, err := w.sessions.List(ctx, 999); err != nil || len(got) != 0 {
		t.Errorf("List of no account = %v, %v; want none", got, err)
	}
}

func TestIdleAndAbsoluteExpiry(t *testing.T) {
	t.Parallel()
	t.Run("idle", func(t *testing.T) {
		inBubble(t, func(t *testing.T, s *store.Store) {
			addUsers(t, s, 4)
			sessions := newSessions(t, s, time.Now, httpsBase)
			start := time.Now()
			idle, used := renew(t, sessions, 4), renew(t, sessions, 4)
			if r := mustRow(t, s, idle.Value, "new"); r.created != ms(start) || r.lastSeen != ms(start) ||
				r.expiresAt != ms(start.Add(auth.IdleLimit)) {
				t.Errorf("new row: %+v, want created and last seen at %d, expiring %d",
					r, ms(start), ms(start.Add(auth.IdleLimit)))
			}

			time.Sleep(auth.IdleLimit - time.Millisecond)
			wantUser(t, sessions, used.Value, 4, "a millisecond short of the idle limit")
			touched := time.Now()
			time.Sleep(time.Millisecond)
			wantNoSession(t, sessions, idle.Value, "at the idle limit")
			if _, ok := rowOf(t, s, idle.Value); ok {
				t.Error("Load left the idle session's row")
			}
			wantUser(t, sessions, used.Value, 4, "used a millisecond ago")

			time.Sleep(time.Until(touched.Add(auth.IdleLimit)) - time.Millisecond)
			wantUser(t, sessions, used.Value, 4, "a millisecond short of its next idle limit")
		})
	})

	t.Run("absolute", func(t *testing.T) {
		inBubble(t, func(t *testing.T, s *store.Store) {
			addUsers(t, s, 9)
			sessions := newSessions(t, s, time.Now, httpsBase)
			start := time.Now()
			c := renew(t, sessions, 9)
			for time.Until(start.Add(auth.AbsoluteLimit)) > 50*time.Minute {
				time.Sleep(50 * time.Minute)
				wantUser(t, sessions, c.Value, 9, "used every 50 minutes")
				// The row expires when the first limit comes: an hour
				// after it was last seen, but never past a day.
				now := time.Now()
				want := min(ms(start.Add(auth.AbsoluteLimit)), ms(now.Add(auth.IdleLimit)))
				if r := mustRow(t, s, c.Value, "touched"); r.lastSeen != ms(now) || r.expiresAt != want {
					t.Errorf("touched row: %+v, want last seen at %d, expiring %d", r, ms(now), want)
				}
			}
			time.Sleep(time.Until(start.Add(auth.AbsoluteLimit)) - time.Millisecond)
			wantUser(t, sessions, c.Value, 9, "a millisecond short of a day")
			time.Sleep(time.Millisecond)
			wantNoSession(t, sessions, c.Value, "a day old, though used a millisecond ago")
			if _, ok := rowOf(t, s, c.Value); ok {
				t.Error("Load left the expired session's row")
			}
		})
	})
}

// TestSessionLifetimesAAL2 holds the session lifetimes to NIST SP 800-63B's
// AAL2: a session ends after an hour without use, and a day after it
// signed in, however much it is used. Its times are written out, so that
// a change to the limits fails here.
func TestSessionLifetimesAAL2(t *testing.T) {
	t.Parallel()
	t.Run("an hour without use", func(t *testing.T) {
		inBubble(t, func(t *testing.T, s *store.Store) {
			addUsers(t, s, 3)
			sessions := newSessions(t, s, time.Now, httpsBase)
			first, second := renew(t, sessions, 3), renew(t, sessions, 3)
			time.Sleep(59 * time.Minute)
			wantUser(t, sessions, first.Value, 3, "59 minutes without use")
			time.Sleep(time.Minute)
			wantNoSession(t, sessions, second.Value, "an hour without use")
		})
	})

	t.Run("used every 30 minutes", func(t *testing.T) {
		inBubble(t, func(t *testing.T, s *store.Store) {
			addUsers(t, s, 5)
			sessions := newSessions(t, s, time.Now, httpsBase)
			start := time.Now()
			c := renew(t, sessions, 5)
			for time.Until(start.Add(24*time.Hour)) > 30*time.Minute {
				time.Sleep(30 * time.Minute)
				wantUser(t, sessions, c.Value, 5, fmt.Sprintf("used after %s", time.Since(start)))
			}
			time.Sleep(time.Until(start.Add(24*time.Hour)) - time.Millisecond)
			wantUser(t, sessions, c.Value, 5, "a millisecond short of a day")
			time.Sleep(time.Millisecond)
			wantNoSession(t, sessions, c.Value, "a day after it signed in, though used a millisecond ago")
		})
	})
}

func TestLoadTouchesOncePerMinute(t *testing.T) {
	t.Parallel()
	inBubble(t, func(t *testing.T, s *store.Store) {
		addUsers(t, s, 2)
		sessions := newSessions(t, s, time.Now, httpsBase)
		start := time.Now()
		c := renew(t, sessions, 2)

		wantSeen := func(at time.Time, when string) {
			t.Helper()
			r := mustRow(t, s, c.Value, when)
			if r.lastSeen != ms(at) || r.expiresAt != ms(at.Add(auth.IdleLimit)) {
				t.Errorf("%s: row last seen at %+d ms, expiring at %+d ms; want %+d and %+d", when,
					r.lastSeen-ms(start), r.expiresAt-ms(start), ms(at)-ms(start), ms(at.Add(auth.IdleLimit))-ms(start))
			}
		}

		time.Sleep(time.Second)
		wantUser(t, sessions, c.Value, 2, "a second on")
		wantSeen(start, "a second on")
		time.Sleep(time.Minute - time.Second - time.Millisecond)
		wantUser(t, sessions, c.Value, 2, "a millisecond short of a minute")
		wantSeen(start, "a millisecond short of a minute")
		time.Sleep(time.Millisecond)
		wantUser(t, sessions, c.Value, 2, "a minute on")
		wantSeen(start.Add(time.Minute), "a minute on")
		for range 3 {
			time.Sleep(15 * time.Second)
			wantUser(t, sessions, c.Value, 2, "within the minute after the touch")
		}
		wantSeen(start.Add(time.Minute), "45 s after the touch")
		time.Sleep(15 * time.Second)
		wantUser(t, sessions, c.Value, 2, "a minute after the touch")
		wantSeen(start.Add(2*time.Minute), "a minute after the touch")
	})
}

func TestSweep(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	inBubble(t, func(t *testing.T, s *store.Store) {
		ctx := t.Context()
		addUsers(t, s, 1, 2, 3)
		sessions := newSessions(t, s, time.Now, httpsBase)
		start := time.Now()
		var old []string
		for range 3 {
			old = append(old, renew(t, sessions, 1).Value)
		}
		time.Sleep(10 * time.Minute)
		var young []string
		for range 2 {
			young = append(young, renew(t, sessions, 2).Value)
		}

		sweep := func(want int, when string) {
			t.Helper()
			n, err := sessions.Sweep(ctx)
			if err != nil {
				t.Fatalf("%s: Sweep: %v", when, err)
			}
			if n != want {
				t.Errorf("%s: Sweep removed %d sessions, want %d", when, n, want)
			}
		}

		time.Sleep(time.Until(start.Add(auth.IdleLimit)) - time.Millisecond)
		sweep(0, "a millisecond before the first expire")
		if n := countSessions(t, s); n != 5 {
			t.Errorf("%d sessions, want 5", n)
		}
		time.Sleep(time.Millisecond)
		sweep(3, "as the first expire")
		for _, v := range old {
			if _, ok := rowOf(t, s, v); ok {
				t.Error("an expired session's row is still there")
			}
		}
		for _, v := range young {
			mustRow(t, s, v, "ten minutes younger")
		}

		// More than one batch's worth, each deleted in a transaction of
		// its own.
		const many = 1203
		if err := s.InTx(ctx, func(q *storedb.Queries) error {
			for i := range many {
				if _, err := insertRawSession(ctx, q, 3, ms(start), ms(time.Now())-int64(i)); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		sweep(many, "past many")
		sweep(0, "again")
		if n := countSessions(t, s); n != 2 {
			t.Errorf("%d sessions, want the 2 younger", n)
		}
		for _, v := range young {
			wantUser(t, sessions, v, 2, "ten minutes younger, after the sweeps")
		}
	})
}

// TestSessionsConcurrent has many requests load, renew and destroy
// sessions at once, each load touching its session, while sweeps run:
// every one of them writes, and none may fail with SQLITE_BUSY.
func TestSessionsConcurrent(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	s, _ := newStore(t)
	const goroutines, loads = 50, 20
	for g := range goroutines {
		addUsers(t, s, auth.UserID(g+1))
	}
	start := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	// Each request has Sessions of its own, on the one store, whose clock
	// is 61 s on at each reading, so that every load finds a touch due.
	// A clock of its own keeps its session's 30 or so readings well
	// inside an hour, however the requests interleave, where one shared
	// clock would pass the idle limit between one request's loads. All
	// log to one buffer, so that a touch that failed under the load, which
	// Load logs and does not return, still fails the test.
	logs := &logBuffer{}
	perRequest := make([]*app.Sessions, goroutines)
	for g := range perRequest {
		var clockMillis atomic.Int64
		clockMillis.Store(start.UnixMilli())
		clock := func() time.Time {
			return time.UnixMilli(clockMillis.Add(61_000))
		}
		sessions, err := app.NewSessions(s, clock, rand.Reader, baseURL(t, httpsBase), app.SignInWays{},
			slog.New(slog.NewJSONHandler(logs, nil)))
		if err != nil {
			t.Fatalf("NewSessions: %v", err)
		}
		perRequest[g] = sessions
	}
	ctx := t.Context()

	// The sweeps read a clock of their own, which stays at the start, so
	// that they neither move the requests' clocks nor find a session
	// expired.
	sweeper, sweeperLogs := newLoggedSessions(t, s, func() time.Time { return start })

	var requests, sweeping sync.WaitGroup
	done := make(chan struct{})
	sweeping.Go(func() {
		for {
			select {
			case <-done:
				return
			case <-time.After(time.Millisecond):
			}
			if _, err := sweeper.Sweep(ctx); err != nil {
				t.Errorf("Sweep: %v", err)
				return
			}
		}
	})
	for g := range goroutines {
		user := auth.UserID(g + 1)
		sessions := perRequest[g]
		requests.Go(func() {
			c, err := sessions.Renew(ctx, user, auth.MethodPasskey, firefoxOnMac)
			if err != nil {
				t.Errorf("user %d: Renew: %v", user, err)
				return
			}
			tok, parsed := auth.ParseToken(c.Value)
			if !parsed {
				t.Errorf("user %d: ParseToken refused Renew's cookie", user)
				return
			}
			for i := range loads {
				sess, ok, err := sessions.Load(ctx, tok)
				if err != nil {
					t.Errorf("user %d: Load %d: %v", user, i, err)
					return
				}
				if got, signedIn := sess.User(); !ok || !signedIn || got != user {
					t.Errorf("user %d: Load %d = user %d (%t, %t)", user, i, got, ok, signedIn)
					return
				}
				// Every fifth request signs in again: a new session, and
				// the old one destroyed. The last two loads touch the
				// last session.
				if i%5 == 2 {
					next, err := sessions.Renew(ctx, user, auth.MethodPasskey, firefoxOnMac)
					if err != nil {
						t.Errorf("user %d: Renew %d: %v", user, i, err)
						return
					}
					if _, err := sessions.Destroy(ctx, sess); err != nil {
						t.Errorf("user %d: Destroy %d: %v", user, i, err)
						return
					}
					if tok, parsed = auth.ParseToken(next.Value); !parsed {
						t.Errorf("user %d: ParseToken refused Renew's cookie", user)
						return
					}
				}
			}
		})
	}
	requests.Wait()
	close(done)
	sweeping.Wait()
	if n := countSessions(t, s); n != goroutines {
		t.Errorf("%d sessions left, want one for each of %d users", n, goroutines)
	}
	var untouched int
	if err := s.DB().QueryRowContext(ctx,
		`SELECT count(*) FROM sessions WHERE last_seen_at <= created_at`).Scan(&untouched); err != nil {
		t.Fatal(err)
	}
	if untouched != 0 {
		t.Errorf("%d sessions never touched, want every one touched by its loads", untouched)
	}
	for _, l := range []*logBuffer{logs, sweeperLogs} {
		for line := range strings.Lines(l.String()) {
			if strings.Contains(line, `"level":"WARN"`) || strings.Contains(line, `"level":"ERROR"`) {
				t.Errorf("logged under the load %s; want nothing at warning or above", line)
			}
		}
	}
}

// holdWriteLock begins a write transaction on s, which takes the
// database's write lock at once and keeps it until the test commits or
// rolls it back, or ends.
func holdWriteLock(t *testing.T, s *store.Store) *sql.Tx {
	t.Helper()
	tx, err := s.DB().BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
			t.Error(err)
		}
	})
	return tx
}

// TestLoadWithTheWriteLockHeld holds the write lock for good. A load with
// no touch due writes nothing, and under WAL a reader never waits for a
// writer, so it is served at once: that is what writing at most once a
// minute buys. A load with a touch due waits SessionTouchLimit, then
// serves the session all the same and logs the failed touch once:
// SQLITE_BUSY never reaches the user. A synctest bubble sees the wait,
// which the driver makes with time.Sleep.
func TestLoadWithTheWriteLockHeld(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	addUsers(t, s, 6)
	start := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	clock := newFakeClock(start)
	sessions, logs := newLoggedSessions(t, s, clock.now)
	c := renew(t, sessions, 6)
	tok := token(t, c.Value)
	holdWriteLock(t, s)

	synctest.Test(t, func(t *testing.T) {
		clock.set(start.Add(time.Minute - time.Millisecond))
		began := time.Now()
		if sess, ok, err := sessions.Load(t.Context(), tok); err != nil || !ok {
			t.Errorf("Load with no touch due = %v, %t, %v; want the session", sess, ok, err)
		}
		if took := time.Since(began); took != 0 {
			t.Errorf("Load with no touch due took %s: it waited for the write lock", took)
		}
		wantLogged(t, logs, "session's last-seen time not saved", "WARN", 0, c.Value)

		clock.set(start.Add(time.Minute))
		began = time.Now()
		sess, ok, err := sessions.Load(t.Context(), tok)
		if took := time.Since(began); took < app.SessionTouchLimit || took > app.SessionTouchLimit+50*time.Millisecond {
			t.Errorf("Load with a touch due took %s, want %s", took, app.SessionTouchLimit)
		}
		if user, _ := sess.User(); err != nil || !ok || user != 6 {
			t.Errorf("Load with a touch due, past its limit = user %d, %t, %v; want user 6's session", user, ok, err)
		}
		wantLogged(t, logs, "session's last-seen time not saved", "WARN", 1, c.Value)
		if !strings.Contains(logs.String(), "locked") {
			t.Errorf("the failed touch's record does not say the database was locked:\n%s", logs)
		}
	})
}

// TestTouchNeverMovesLastSeenBack checks a touch decided on a row that
// another touch has moved on since writes nothing. The clock is read
// between the load's read of the row and its touch, so a later touch
// committed as it is read lands exactly there.
func TestTouchNeverMovesLastSeenBack(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	addUsers(t, s, 6)
	start := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	clock := newFakeClock(start)
	sessions := newSessions(t, s, clock.now, httpsBase)
	c := renew(t, sessions, 6)

	later := start.Add(90 * time.Second)
	touchLater := func() {
		clock.onRead.Store(nil)
		exec(t, s, `UPDATE sessions SET last_seen_at = ?, expires_at = ? WHERE id_hash = ?`,
			ms(later), ms(later.Add(auth.IdleLimit)), hashOf(t, c.Value))
	}
	clock.onRead.Store(&touchLater)
	clock.set(start.Add(61 * time.Second))
	wantUser(t, sessions, c.Value, 6, "touched at 61 s, after a touch at 90 s")
	if r := mustRow(t, s, c.Value, "after both touches"); r.lastSeen != ms(later) || r.expiresAt != ms(later.Add(auth.IdleLimit)) {
		t.Errorf("row last seen at %+d ms, expiring at %+d ms; want the later touch's %+d and %+d",
			r.lastSeen-ms(start), r.expiresAt-ms(start), ms(later)-ms(start), ms(later.Add(auth.IdleLimit))-ms(start))
	}
}

// TestLoadServesTheSessionWhenTheTouchFails has the database refuse every
// touch: the touch is bookkeeping, so the session is served, and the
// failure logged once, without the cookie.
func TestLoadServesTheSessionWhenTheTouchFails(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	addUsers(t, s, 4)
	start := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	clock := newFakeClock(start)
	sessions, logs := newLoggedSessions(t, s, clock.now)
	c := renew(t, sessions, 4)
	exec(t, s, `CREATE TRIGGER refuse_touch BEFORE UPDATE ON sessions BEGIN SELECT RAISE(ABORT, 'touch refused'); END`)

	clock.set(start.Add(time.Minute))
	wantUser(t, sessions, c.Value, 4, "a touch due, which fails")
	wantLogged(t, logs, "session's last-seen time not saved", "WARN", 1, c.Value)
	if r := mustRow(t, s, c.Value, "after the failed touch"); r.lastSeen != ms(start) {
		t.Errorf("row last seen at %+d ms, want unchanged", r.lastSeen-ms(start))
	}
}

// TestLoadSignsOutWhenTheExpiredDeleteFails has the database refuse to
// delete an expired session: it is still no session, and the failure is
// logged once; the sweep deletes the row later.
func TestLoadSignsOutWhenTheExpiredDeleteFails(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	addUsers(t, s, 4)
	start := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	clock := newFakeClock(start)
	sessions, logs := newLoggedSessions(t, s, clock.now)
	c := renew(t, sessions, 4)
	exec(t, s, `CREATE TRIGGER refuse_delete BEFORE DELETE ON sessions BEGIN SELECT RAISE(ABORT, 'delete refused'); END`)

	clock.set(start.Add(auth.IdleLimit))
	wantNoSession(t, sessions, c.Value, "idle for an hour, its delete failing")
	wantLogged(t, logs, "expired session not deleted", "WARN", 1, c.Value)
	mustRow(t, s, c.Value, "after the failed delete")

	exec(t, s, `DROP TRIGGER refuse_delete`)
	if n, err := sessions.Sweep(t.Context()); err != nil || n != 1 {
		t.Errorf("Sweep = %d, %v; want the expired session", n, err)
	}
}

// TestLoadQuietWhenTheContextEnds checks a load whose request has gone
// logs nothing: one ended before it began returns its context's error,
// and one ended between the read and the touch serves the session.
func TestLoadQuietWhenTheContextEnds(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	addUsers(t, s, 4)
	start := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	clock := newFakeClock(start)
	sessions, logs := newLoggedSessions(t, s, clock.now)
	c := renew(t, sessions, 4)
	tok := token(t, c.Value)
	clock.set(start.Add(time.Minute))

	ended, end := context.WithCancel(t.Context())
	end()
	if _, ok, err := sessions.Load(ended, tok); !errors.Is(err, context.Canceled) || ok {
		t.Errorf("Load with an ended context = %t, %v; want context.Canceled", ok, err)
	}

	cut, cancel := context.WithCancel(t.Context())
	defer cancel()
	cutOff := func() {
		clock.onRead.Store(nil)
		cancel()
	}
	clock.onRead.Store(&cutOff)
	sess, ok, err := sessions.Load(cut, tok)
	if user, _ := sess.User(); err != nil || !ok || user != 4 {
		t.Errorf("Load cut off before its touch = user %d, %t, %v; want user 4's session", user, ok, err)
	}
	if got := logs.String(); got != "" {
		t.Errorf("logged for a request that had gone:\n%s", got)
	}
	if r := mustRow(t, s, c.Value, "after the cut-off touch"); r.lastSeen != ms(start) {
		t.Errorf("row last seen at %+d ms, want unchanged", r.lastSeen-ms(start))
	}
}

// TestSweepCommitsEachBatch has the database refuse to delete the 501st
// session to expire: the first 500 were deleted and committed in a
// transaction of their own, so they stay deleted when the second fails,
// and no transaction deleted more.
func TestSweepCommitsEachBatch(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	s, _ := newStore(t)
	addUsers(t, s, 3, 999)
	ctx := t.Context()
	now := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	sessions := newSessions(t, s, func() time.Time { return now }, httpsBase)
	const many, refused = 1203, 500
	if err := s.InTx(ctx, func(q *storedb.Queries) error {
		for i := range many {
			// Added latest first, so that the order they were added in is
			// not the order they expire in.
			rank := many - 1 - i
			user := auth.UserID(3)
			if rank == refused {
				user = 999
			}
			if _, err := insertRawSession(ctx, q, user, ms(now)-1e9, ms(now)-many+int64(rank)); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	exec(t, s, `CREATE TRIGGER refuse_one BEFORE DELETE ON sessions WHEN old.user_id = 999 BEGIN SELECT RAISE(ABORT, 'delete refused'); END`)

	n, err := sessions.Sweep(ctx)
	if err == nil || n != refused {
		t.Errorf("Sweep = %d, %v; want %d and the refusal", n, err, refused)
	}
	if left := countSessions(t, s); left != many-refused {
		t.Errorf("%d sessions left, want %d: the batches before the refusal stay committed", left, many-refused)
	}
	var first int64
	if err := s.DB().QueryRowContext(ctx, `SELECT min(expires_at) FROM sessions`).Scan(&first); err != nil {
		t.Fatal(err)
	}
	if want := ms(now) - many + refused; first != want {
		t.Errorf("the first left expires at %d, want %d: the sweep deletes those that expired first", first, want)
	}

	exec(t, s, `DROP TRIGGER refuse_one`)
	if n, err := sessions.Sweep(ctx); err != nil || n != many-refused {
		t.Errorf("Sweep = %d, %v; want the other %d", n, err, many-refused)
	}
}

// TestLoadFailsOnAClosedStore checks a database error is returned as one,
// never taken for "no session".
func TestLoadFailsOnAClosedStore(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	addUsers(t, s, 1)
	sessions := newSessions(t, s, time.Now, httpsBase)
	c := renew(t, sessions, 1)
	sess := loaded(t, sessions, c.Value, "before the store closes")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := sessions.Load(t.Context(), token(t, c.Value)); err == nil || ok {
		t.Errorf("Load on a closed store = %t, %v; want an error", ok, err)
	} else if strings.Contains(err.Error(), c.Value) {
		t.Errorf("Load's error holds the cookie value: %v", err)
	}
	// The zero Token, and the zero Session, are refused before the
	// database.
	if _, ok, err := sessions.Load(t.Context(), auth.Token{}); err != nil || ok {
		t.Errorf("Load(zero Token) on a closed store = %t, %v; want false, nil", ok, err)
	}
	if _, err := sessions.Destroy(t.Context(), app.Session{}); err != nil {
		t.Errorf("Destroy(zero Session) on a closed store: %v", err)
	}
	if _, err := sessions.Renew(t.Context(), 1, auth.MethodPasskey, firefoxOnMac); err == nil {
		t.Error("Renew on a closed store: no error")
	}
	if _, err := sessions.Rotate(t.Context(), sess, auth.MethodPasskey, app.StepUpKept); err == nil ||
		errors.Is(err, app.ErrSessionGone) {
		t.Errorf("Rotate on a closed store = %v; want an error that is not ErrSessionGone", err)
	}
	if _, err := sessions.Destroy(t.Context(), sess); err == nil {
		t.Error("Destroy on a closed store: no error")
	}
	if _, err := sessions.List(t.Context(), 1); err == nil {
		t.Error("List on a closed store: no error")
	}
	if _, err := sessions.Sweep(t.Context()); err == nil {
		t.Error("Sweep on a closed store: no error")
	}
}

// TestSessionsReadNoSettings checks a session is loaded and started from
// its own row and its account's alone: no setting says what a session may
// do, so a database whose row of the site's settings is gone loads and
// starts sessions as ever. Settings.Get is what refuses that database.
func TestSessionsReadNoSettings(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	uma := w.create(t, "uma", account.RoleUser, app.OriginCLI)
	c := renew(t, w.sessions, uma.ID)
	exec(t, w.store, `DELETE FROM site_settings`)
	if sess := loaded(t, w.sessions, c.Value, "with no settings row"); sess.Scope() != account.ScopeFull {
		t.Errorf("Scope() = %d with no settings row, want full", sess.Scope())
	}
	if _, err := w.sessions.Renew(t.Context(), uma.ID, auth.MethodPasskey, firefoxOnMac); err != nil {
		t.Errorf("Renew with no settings row: %v", err)
	}
	if n := userSessions(t, w.store, uma.ID); n != 2 {
		t.Errorf("%d sessions, want 2", n)
	}
}
