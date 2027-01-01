// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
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
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/logtest"
	"github.com/pisati-platform/pisati/internal/store"
)

// The bases the tests serve from: https, and plain http on localhost.
const (
	httpsBase = "https://blog.example"
	localBase = "http://localhost:8080"
)

// newStore returns a store at Pisati's schema, a copy of the package's
// template, in a new state directory of its own, and that directory. The
// store is closed when the test ends.
func newStore(t testing.TB) (*store.Store, string) {
	t.Helper()
	return templateDB.Store(t)
}

// inBubble runs f in a synctest bubble, with a store at Pisati's schema.
// The store is opened outside the bubble, so that the goroutine
// database/sql starts for it is the test's, not the bubble's.
func inBubble(t *testing.T, f func(t *testing.T, s *store.Store)) {
	t.Helper()
	s, _ := newStore(t)
	synctest.Test(t, func(t *testing.T) {
		f(t, s)
	})
}

// baseURL returns s as a config.BaseURL, failing the test if it is not one.
func baseURL(t testing.TB, s string) config.BaseURL {
	t.Helper()
	b, err := config.ParseBaseURL(s)
	if err != nil {
		t.Fatalf("ParseBaseURL(%q): %v", s, err)
	}
	return b
}

// testWays is how the tests' site lets an account sign in: with a
// password, and with the OIDC provider at testIssuer.
func testWays(t testing.TB) app.SignInWays {
	t.Helper()
	return app.SignInWays{Provider: testProvider(t).Issuer}
}

// newSessions returns Sessions on s that read the clock with clock and
// draw IDs from crypto/rand, served from base, for a site that lets an
// account sign in as testWays says, logging nowhere.
func newSessions(t testing.TB, s *store.Store, clock func() time.Time, base string) *app.Sessions {
	t.Helper()
	sessions, err := app.NewSessions(s, clock, rand.Reader, baseURL(t, base), testWays(t), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("NewSessions: %v", err)
	}
	return sessions
}

// newLoggedSessions returns Sessions as newSessions does, at httpsBase,
// logging its warnings to the buffer it returns: the records of each
// session's life, at info level, are left out.
func newLoggedSessions(t testing.TB, s *store.Store, clock func() time.Time) (*app.Sessions, *logBuffer) {
	t.Helper()
	return newSessionsLogging(t, s, clock, httpsBase, slog.LevelWarn, testWays(t))
}

// newSessionsLogging returns Sessions as newSessions does, for a site
// that lets an account sign in as ways says, logging the records at level
// and above to the buffer it returns.
func newSessionsLogging(t testing.TB, s *store.Store, clock func() time.Time, base string, level slog.Level,
	ways app.SignInWays,
) (*app.Sessions, *logBuffer) {
	t.Helper()
	logs := &logBuffer{}
	log := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: level}))
	sessions, err := app.NewSessions(s, clock, rand.Reader, baseURL(t, base), ways, log)
	if err != nil {
		t.Fatalf("NewSessions: %v", err)
	}
	return sessions, logs
}

// logBuffer holds what a JSON slog handler writes to it, and is safe for
// concurrent use. When onWrite is set, each record written is given to it
// first, as it is written.
type logBuffer struct {
	mu      sync.Mutex
	buf     bytes.Buffer
	onWrite atomic.Pointer[func(record string)]
}

func (b *logBuffer) Write(p []byte) (int, error) {
	if f := b.onWrite.Load(); f != nil {
		(*f)(string(p))
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// String returns every line logged so far.
func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// adminChangeMsg is the message of the operator's record of each entry
// of the panel's history.
const adminChangeMsg = "admin change"

// butHistory returns every line logged so far but the records of the
// panel's history, which every account the command line makes adds.
func (b *logBuffer) butHistory() string {
	var kept strings.Builder
	for line := range strings.Lines(b.String()) {
		if !strings.Contains(line, `"msg":"`+adminChangeMsg+`"`) {
			kept.WriteString(line)
		}
	}
	return kept.String()
}

// wantLogged fails the test unless the log holds exactly n records with
// the message msg, each at level, and nothing that names value.
func wantLogged(t *testing.T, logs *logBuffer, msg, level string, n int, value string) {
	t.Helper()
	got := logs.String()
	if c := strings.Count(got, `"msg":"`+msg+`"`); c != n {
		t.Errorf("logged %q %d times, want %d:\n%s", msg, c, n, got)
	}
	if lines := strings.Count(got, "\n"); lines != n {
		t.Errorf("logged %d records, want %d:\n%s", lines, n, got)
	}
	if n > 0 && strings.Count(got, `"level":"`+level+`"`) != n {
		t.Errorf("want each record at %s:\n%s", level, got)
	}
	if value != "" && strings.Contains(got, value) {
		t.Errorf("the log holds the cookie value:\n%s", got)
	}
}

// addUsers stores an active user account, made with the CLI, with each of
// ids as its ID, so that sessions of it may be stored: a session is of an
// account, by its foreign key. Its username is user-<id>.
func addUsers(t testing.TB, s *store.Store, ids ...auth.UserID) {
	t.Helper()
	for _, id := range ids {
		var b [16]byte
		if _, err := rand.Read(b[:]); err != nil {
			t.Fatal(err)
		}
		public, err := account.NewPublicID(b)
		if err != nil {
			t.Fatal(err)
		}
		handle := sha256.Sum256(b[:])
		if _, err := s.DB().ExecContext(t.Context(), `
			INSERT INTO users (id, public_id, username, role, state, origin, webauthn_handle, created_at)
			VALUES (?, ?, ?, 'user', 'active', 'cli', ?, 1)`, id, public.String(), fmt.Sprintf("user-%d", id), handle[:]); err != nil {
			t.Fatalf("store the account %d: %v", id, err)
		}
	}
}

// firefoxOnMac is the agent the tests' sessions sign in from, unless
// they say otherwise.
var firefoxOnMac = auth.Agent{Browser: auth.BrowserFirefox, System: auth.SystemMacOS}

// renew starts a session for user, signed in with a passkey from
// firefoxOnMac, failing the test on an error, and returns its cookie.
func renew(t testing.TB, sessions *app.Sessions, user auth.UserID) http.Cookie {
	t.Helper()
	return renewWith(t, sessions, user, auth.MethodPasskey, firefoxOnMac)
}

// renewWith starts a session for user, signed in with m from agent,
// failing the test on an error, and returns its cookie.
func renewWith(t testing.TB, sessions *app.Sessions, user auth.UserID, m auth.Method, agent auth.Agent) http.Cookie {
	t.Helper()
	c, err := sessions.Renew(t.Context(), user, m, agent)
	if err != nil {
		t.Fatalf("Renew(%d, %s): %v", user, m, err)
	}
	return c
}

// token returns the Token a cookie value spells, failing the test if it
// spells none.
func token(t testing.TB, value string) auth.Token {
	t.Helper()
	tok, ok := auth.ParseToken(value)
	if !ok {
		t.Fatalf("ParseToken refused a cookie value of %d characters", len(value))
	}
	return tok
}

// loaded returns the session the cookie value names, failing the test on
// an error or when there is no live one.
func loaded(t *testing.T, sessions *app.Sessions, value, when string) app.Session {
	t.Helper()
	sess, ok, err := sessions.Load(t.Context(), token(t, value))
	if err != nil || !ok {
		t.Fatalf("%s: Load = %t, %v; want the session", when, ok, err)
	}
	return sess
}

// load loads the session of the cookie value, failing the test on an
// error, and returns its user, or false when there is no live session.
func load(t *testing.T, sessions *app.Sessions, value string) (auth.UserID, bool) {
	t.Helper()
	sess, ok, err := sessions.Load(t.Context(), token(t, value))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !ok {
		if user, signedIn := sess.User(); signedIn {
			t.Errorf("Load found no session, but its Session has the user %d", user)
		}
		return 0, false
	}
	user, signedIn := sess.User()
	if !signedIn {
		t.Errorf("Load found a session without a user")
	}
	return user, true
}

// wantUser fails the test unless the cookie value loads a live session
// of user.
func wantUser(t *testing.T, sessions *app.Sessions, value string, user auth.UserID, when string) {
	t.Helper()
	got, ok := load(t, sessions, value)
	if !ok {
		t.Errorf("%s: no live session, want one of user %d", when, user)
		return
	}
	if got != user {
		t.Errorf("%s: session of user %d, want %d", when, got, user)
	}
}

// wantNoSession fails the test if the cookie value loads a session.
func wantNoSession(t *testing.T, sessions *app.Sessions, value, when string) {
	t.Helper()
	if user, ok := load(t, sessions, value); ok {
		t.Errorf("%s: a live session of user %d, want none", when, user)
	}
}

// idOf returns the 32-byte ID a session cookie value spells, failing the
// test unless it is 43 characters of unpadded base64url.
func idOf(t testing.TB, value string) []byte {
	t.Helper()
	if len(value) != 43 {
		t.Fatalf("cookie value of %d characters, want 43", len(value))
	}
	id, err := base64.RawURLEncoding.Strict().DecodeString(value)
	if err != nil || len(id) != 32 {
		t.Fatalf("cookie value is not 32 bytes of unpadded base64url (%d bytes, %v)", len(id), err)
	}
	return id
}

// hashOf returns the SHA-256 of the ID the cookie value spells: what the
// sessions table keys it by.
func hashOf(t testing.TB, value string) []byte {
	t.Helper()
	sum := sha256.Sum256(idOf(t, value))
	return sum[:]
}

// sessionRow is one row of the sessions table.
type sessionRow struct {
	id                                int64
	publicID                          string
	user                              int64
	method, roleSeen, browser, system string
	signedIn                          int64
	stepUp                            sql.NullInt64
	created, lastSeen, expiresAt      int64
}

// rowOf returns the row of the session the cookie value names, or false
// when there is none.
func rowOf(t *testing.T, s *store.Store, value string) (sessionRow, bool) {
	t.Helper()
	var r sessionRow
	err := s.DB().QueryRowContext(t.Context(), `
		SELECT id, public_id, user_id, method, role_seen, agent_browser, agent_system, signed_in_at, step_up_at,
			created_at, last_seen_at, expires_at
		FROM sessions WHERE id_hash = ?`, hashOf(t, value)).Scan(&r.id, &r.publicID, &r.user, &r.method, &r.roleSeen,
		&r.browser, &r.system, &r.signedIn, &r.stepUp, &r.created, &r.lastSeen, &r.expiresAt)
	switch {
	case err == nil:
		return r, true
	case errors.Is(err, sql.ErrNoRows):
		return sessionRow{}, false
	}
	t.Fatalf("read the session row: %v", err)
	return sessionRow{}, false
}

// mustRow returns the row of the session the cookie value names, failing
// the test when there is none.
func mustRow(t *testing.T, s *store.Store, value, when string) sessionRow {
	t.Helper()
	r, ok := rowOf(t, s, value)
	if !ok {
		t.Fatalf("%s: no row for the session", when)
	}
	return r
}

// countSessions returns how many rows the sessions table holds.
func countSessions(t *testing.T, s *store.Store) int {
	t.Helper()
	var n int
	if err := s.DB().QueryRowContext(t.Context(), `SELECT count(*) FROM sessions`).Scan(&n); err != nil {
		t.Fatalf("count the sessions: %v", err)
	}
	return n
}

// exec runs a statement on s, failing the test on an error.
func exec(t *testing.T, s *store.Store, query string, args ...any) {
	t.Helper()
	if _, err := s.DB().ExecContext(t.Context(), query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

// ms returns t in Unix milliseconds, as the sessions table holds times.
func ms(t time.Time) int64 {
	return t.UnixMilli()
}

// fakeClock is a clock a test sets, safe for concurrent use. When onRead
// is set, each reading of the clock calls it first.
type fakeClock struct {
	millis atomic.Int64
	onRead atomic.Pointer[func()]
}

func newFakeClock(at time.Time) *fakeClock {
	c := &fakeClock{}
	c.set(at)
	return c
}

func (c *fakeClock) now() time.Time {
	if f := c.onRead.Load(); f != nil {
		(*f)()
	}
	return time.UnixMilli(c.millis.Load())
}

func (c *fakeClock) set(at time.Time) { c.millis.Store(at.UnixMilli()) }

// failingRand is a random source that cannot be read.
type failingRand struct{}

func (failingRand) Read([]byte) (int, error) {
	return 0, errors.New("no randomness to be had")
}

// shortRand is a random source that runs dry after n bytes.
type shortRand struct {
	n int
}

func (r *shortRand) Read(p []byte) (int, error) {
	if r.n == 0 {
		return 0, io.EOF
	}
	k := min(len(p), r.n)
	for i := range k {
		p[i] = 0x5a
	}
	r.n -= k
	return k, nil
}

// newKeyring returns the keyring of s, opened with a main key of its own
// with every field Pisati seals given, and that main key.
func newKeyring(t testing.TB, s *store.Store) (*crypto.Keyring, crypto.MainKey) {
	t.Helper()
	m := newMainKey(t)
	k, err := crypto.OpenKeyring(t.Context(), s, m, app.SealedFields()...)
	if err != nil {
		t.Fatalf("OpenKeyring: %v", err)
	}
	return k, m
}

// newMainKey returns a main key of its own, loaded from a key file mode
// 0400, as the operator gives one.
func newMainKey(t testing.TB) crypto.MainKey {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "main.key")
	if err := os.WriteFile(path, append(base64.StdEncoding.AppendEncode(nil, key), '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	m, err := crypto.LoadMainKey(t.Context(), config.FromFile{Path: path}, nil, nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("LoadMainKey: %v", err)
	}
	return m
}

// newCredentials returns the Credentials of s and k, served from
// https://blog.example.org, reading the time from clock and drawing keys
// and codes from crypto/rand.
func newCredentials(t testing.TB, s *store.Store, k *crypto.Keyring, clock func() time.Time) *app.Credentials {
	t.Helper()
	c, err := app.NewCredentials(s, k, baseURL(t, "https://blog.example.org"), clock, rand.Reader)
	if err != nil {
		t.Fatalf("NewCredentials: %v", err)
	}
	return c
}

// newLogKey returns a key of its own to chain a security log under.
func newLogKey(t testing.TB) auth.LogKey {
	t.Helper()
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	k, err := auth.NewLogKey(b)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// newSecurityLog returns the security log kept in s, chained under key,
// reading the time from clock, drawing from crypto/rand, and logging its
// warnings to the buffer it returns, of a site whose provider is called
// Example ID.
func newSecurityLog(t testing.TB, s *store.Store, key auth.LogKey, clock func() time.Time) (*app.SecurityLog, *logBuffer) {
	t.Helper()
	return newSecurityLogMail(t, s, key, clock, app.MailQueue{})
}

// newSecurityLogMail returns the security log newSecurityLog does, which
// queues the mail its notices send through mail.
func newSecurityLogMail(t testing.TB, s *store.Store, key auth.LogKey, clock func() time.Time, mail app.MailQueue,
) (*app.SecurityLog, *logBuffer) {
	t.Helper()
	logs := &logBuffer{}
	log, err := app.NewSecurityLog(app.SecurityLogDeps{
		Store: s, Key: key, Clock: clock, Rand: rand.Reader, Provider: "Example ID",
		Logger: slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelWarn})), Mail: mail,
	})
	if err != nil {
		t.Fatalf("NewSecurityLog: %v", err)
	}
	return log, logs
}

// newFlows returns the Flows of s and k, served from base, reading the
// time from clock and drawing tokens from crypto/rand.
func newFlows(t testing.TB, s *store.Store, k *crypto.Keyring, clock func() time.Time, base string) *app.Flows {
	t.Helper()
	log, _ := newSecurityLog(t, s, newLogKey(t), clock)
	return newFlowsLog(t, s, k, log, clock, base)
}

// newFlowsLog returns the Flows newFlows does, raising their notices
// through log.
func newFlowsLog(t testing.TB, s *store.Store, k *crypto.Keyring, log *app.SecurityLog, clock func() time.Time,
	base string,
) *app.Flows {
	t.Helper()
	f, err := app.NewFlows(s, k, log, baseURL(t, base), clock, rand.Reader)
	if err != nil {
		t.Fatalf("NewFlows: %v", err)
	}
	return f
}

// fileBytes returns what the database in the state directory dir holds
// on disk: its file and its write-ahead log, which holds what is not yet
// checkpointed into the file.
func fileBytes(t testing.TB, dir string) []byte {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := root.Close(); err != nil {
			t.Error(err)
		}
	}()
	var all []byte
	for _, name := range []string{"pisati.db", "pisati.db-wal"} {
		b, err := root.ReadFile(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, b...)
	}
	if len(all) == 0 {
		t.Fatalf("no database file in %s", dir)
	}
	return all
}

// wantNowhere fails the test if the database on disk in dir holds any of
// secrets, as bytes.
func wantNowhere(t testing.TB, dir, what string, secrets ...[]byte) {
	t.Helper()
	disk := fileBytes(t, dir)
	for i, secret := range secrets {
		if len(secret) == 0 {
			t.Fatalf("%s: secret number %d is empty, which proves nothing", what, i+1)
		}
		if bytes.Contains(disk, secret) {
			t.Errorf("%s: the database file holds secret number %d of %d in the clear", what, i+1, len(secrets))
		}
	}
}

// gateWait is how long a goroutine waits at a gate for the others, and
// together for every goroutine to finish: long past what any of them
// takes, short of go test's timeout.
const gateWait = 20 * time.Second

// gate holds n goroutines until all n have reached it, then lets them go
// on together; any that reach it after that pass at once. One that waits
// gateWait without the others fails the test, saying how many came, and
// opens the gate, so that no test hangs on it.
type gate struct {
	t    testing.TB
	n    int64
	came atomic.Int64
	open chan struct{}
	once sync.Once
}

func newGate(t testing.TB, n int) *gate {
	return &gate{t: t, n: int64(n), open: make(chan struct{})}
}

// wait holds the caller at the gate, as gate says.
func (g *gate) wait() {
	if g.came.Add(1) >= g.n {
		g.release()
	}
	timer := time.NewTimer(gateWait)
	defer timer.Stop()
	select {
	case <-g.open:
	case <-timer.C:
		g.t.Errorf("%d of %d goroutines reached the gate within %s", g.came.Load(), g.n, gateWait)
		g.release()
	}
}

func (g *gate) release() { g.once.Do(func() { close(g.open) }) }

// together runs f in n goroutines, started at one gate, and waits for
// them all, failing the test if they take longer than gateWait.
func together(t testing.TB, n int, f func()) {
	t.Helper()
	start := newGate(t, n)
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			start.wait()
			f()
		})
	}
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * gateWait):
		t.Fatalf("%d goroutines did not finish within %s", n, 2*gateWait)
	}
}

// wantNoName fails the test when log, the operator's log, names name, as
// logtest.NameIn looks for it: by whole values, so that no public ID
// names it by chance.
func wantNoName(t *testing.T, log, name string) {
	t.Helper()
	if v, found, err := logtest.NameIn(log, name); err != nil || found {
		t.Errorf("the log names %s, in %q (%v):\n%s", name, v, err, log)
	}
}
