// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package store_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ncruces/go-sqlite3"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// stateDir returns dir as a state directory, failing the test unless it is
// an absolute, clean path.
func stateDir(t testing.TB, dir string) config.StateDir {
	t.Helper()
	d, err := config.ParseStateDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// dbPath returns where a test's database lives: pisati.db in a new
// state directory of its own.
func dbPath(t *testing.T) string {
	t.Helper()
	return store.DatabasePath(stateDir(t, t.TempDir()))
}

// lockOn takes the lock on the state directory dir until the test ends.
func lockOn(t *testing.T, dir string) store.Lock {
	t.Helper()
	l, err := store.AcquireLock(t.Context(), stateDir(t, dir))
	if err != nil {
		t.Fatalf("AcquireLock(%s): %v", dir, err)
	}
	t.Cleanup(func() {
		if err := l.Release(); err != nil {
			t.Error(err)
		}
	})
	return l
}

// migrate migrates s, the database at path, under the lock on path's
// directory, which it takes for the call alone.
func migrate(t *testing.T, s *store.Store, path string) (from, to store.SchemaVersion, err error) {
	t.Helper()
	l, err := store.AcquireLock(t.Context(), stateDir(t, filepath.Dir(path)))
	if err != nil {
		t.Fatalf("AcquireLock(%s): %v", filepath.Dir(path), err)
	}
	from, to, err = s.Migrate(t.Context(), l)
	if rerr := l.Release(); rerr != nil {
		t.Fatal(rerr)
	}
	return from, to, err
}

// openStore opens the database at path, failing the test if it cannot,
// and closes it when the test ends.
func openStore(t *testing.T, path string, opts ...store.Option) *store.Store {
	t.Helper()
	s, err := store.Open(t.Context(), path, opts...)
	if err != nil {
		t.Fatalf("Open(%s): %v", path, err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Errorf("Close(%s): %v", path, err)
		}
	})
	return s
}

// migratedStore opens the database at path and brings it to Pisati's
// schema. Where there is no database at path yet, it writes a copy of the
// package's template there, as the tests that are not of Migrate need
// only a database at the schema; where there is one, Migrate brings it
// up.
func migratedStore(t *testing.T, path string) *store.Store {
	t.Helper()
	switch _, err := os.Lstat(path); {
	case errors.Is(err, fs.ErrNotExist):
		return templateDB.Open(t, path)
	case err != nil:
		t.Fatal(err)
	}
	return freshlyMigratedStore(t, path)
}

// freshlyMigratedStore opens the database at path and has Migrate bring
// it to Pisati's schema, so that what Migrate wrote is still in the log.
func freshlyMigratedStore(t *testing.T, path string) *store.Store {
	t.Helper()
	s := openStore(t, path)
	if _, _, err := migrate(t, s, path); err != nil {
		t.Fatalf("Migrate(%s): %v", path, err)
	}
	return s
}

// sessionID is a test's stand-in for the SHA-256 of a session ID.
func sessionID(name string) []byte {
	sum := sha256.Sum256([]byte(name))
	return sum[:]
}

// sessionOwner is the ID of the account the tests' sessions belong to,
// which addSessionOwner stores.
const sessionOwner = 7

// addSessionOwner stores the account the tests' sessions belong to, once:
// a session is of an account, by its foreign key.
func addSessionOwner(t *testing.T, s *store.Store) {
	t.Helper()
	if _, err := s.DB().ExecContext(t.Context(), `
		INSERT OR IGNORE INTO users (id, public_id, username, role, state, origin, webauthn_handle, created_at)
		VALUES (?, 'public-owner', 'owner', 'user', 'active', 'cli', x'07', 1)`, sessionOwner); err != nil {
		t.Fatalf("store the sessions' account: %v", err)
	}
}

// newSession is a session row of sessionOwner for the ID name, last seen
// at lastSeen.
func newSession(name string, lastSeen int64) storedb.InsertSessionParams {
	return storedb.InsertSessionParams{
		PublicID:     "public-" + name,
		IDHash:       sessionID(name),
		UserID:       sessionOwner,
		Method:       "passkey",
		RoleSeen:     "user",
		AgentBrowser: "firefox",
		AgentSystem:  "linux",
		SignedInAt:   1_700_000_000_000,
		CreatedAt:    1_700_000_000_000,
		LastSeenAt:   lastSeen,
		ExpiresAt:    1_800_000_000_000,
	}
}

// insertSession commits the session name, last seen at lastSeen, with
// the account it belongs to.
func insertSession(t *testing.T, s *store.Store, name string, lastSeen int64) {
	t.Helper()
	addSessionOwner(t, s)
	if err := s.Queries().InsertSession(t.Context(), newSession(name, lastSeen)); err != nil {
		t.Fatalf("InsertSession(%s): %v", name, err)
	}
}

// hasSession reports whether s holds the session name.
func hasSession(t *testing.T, s *store.Store, name string) bool {
	t.Helper()
	_, err := s.Queries().GetSession(t.Context(), storedb.GetSessionParams{IDHash: sessionID(name)})
	switch {
	case err == nil:
		return true
	case errors.Is(err, sql.ErrNoRows):
		return false
	}
	t.Fatalf("GetSession(%s): %v", name, err)
	return false
}

// listDir returns the names in the directory dir, sorted.
func listDir(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// readFile returns what the file at path holds, read through a directory
// FS as gosec prefers.
func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := fs.ReadFile(os.DirFS(filepath.Dir(path)), filepath.Base(path))
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return data
}

// checksum returns the SHA-256 of the file at path.
func checksum(t *testing.T, path string) [sha256.Size]byte {
	t.Helper()
	return sha256.Sum256(readFile(t, path))
}

func TestPath(t *testing.T) {
	t.Parallel()
	path := dbPath(t)
	if got := openStore(t, path).Path(); got != path {
		t.Errorf("Path = %q, want the path Open was given, %q", got, path)
	}
	var zero *store.Store
	if got := zero.Path(); got != "" {
		t.Errorf("a nil Store's Path = %q, want none", got)
	}
	if got := (&store.Store{}).Path(); got != "" {
		t.Errorf("the zero Store's Path = %q, want none", got)
	}
}

// The pool keeps idle every connection it opens. River's poll loops hold
// several connections at once; with database/sql's default of two idle,
// the rest closed as soon as they were given back, and each one opened in
// their place parsed the whole schema again.
func TestOpenKeepsItsConnections(t *testing.T) {
	t.Parallel()
	s := openStore(t, dbPath(t))
	ctx := t.Context()
	const conns = 6
	held := make([]*sql.Conn, 0, conns)
	for i := range conns {
		conn, err := s.DB().Conn(ctx)
		if err != nil {
			t.Fatalf("connection %d: %v", i, err)
		}
		held = append(held, conn)
	}
	for i, conn := range held {
		if err := conn.Close(); err != nil {
			t.Fatalf("close connection %d: %v", i, err)
		}
	}
	if st := s.DB().Stats(); st.Idle != conns || st.MaxIdleClosed != 0 {
		t.Errorf("after %d connections held at once and given back, %d are idle and %d were closed, want %d and 0",
			conns, st.Idle, st.MaxIdleClosed, conns)
	}
}

// A burst's connections close once they have been idle a minute: the pool
// keeps none of them for good, with its instance of SQLite and its cache.
func TestOpenLetsIdleConnectionsGo(t *testing.T) {
	const idleFor = time.Minute
	t.Parallel()
	path := dbPath(t)
	synctest.Test(t, func(t *testing.T) {
		s := openStore(t, path)
		ctx := t.Context()
		const conns = 6
		held := make([]*sql.Conn, 0, conns)
		for i := range conns {
			conn, err := s.DB().Conn(ctx)
			if err != nil {
				t.Fatalf("connection %d: %v", i, err)
			}
			held = append(held, conn)
		}
		for i, conn := range held {
			if err := conn.Close(); err != nil {
				t.Fatalf("close connection %d: %v", i, err)
			}
		}
		time.Sleep(idleFor - time.Second)
		synctest.Wait()
		if idle := s.DB().Stats().Idle; idle != conns {
			t.Errorf("%d connections idle a second before the idle time ends, want %d", idle, conns)
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if st := s.DB().Stats(); st.Idle != 0 || st.MaxIdleTimeClosed != conns {
			t.Errorf("a second after the idle time ended, %d connections are idle and %d were closed as idle too long; "+
				"want 0 and %d", st.Idle, st.MaxIdleTimeClosed, conns)
		}
	})
}

func TestOpenSetsPragmas(t *testing.T) {
	t.Parallel()
	s := openStore(t, dbPath(t))
	ctx := t.Context()

	// Held at once, so that the pool opens a connection for each: every
	// one of them must have the settings, not only the first.
	const conns = 3
	for i := range conns {
		conn, err := s.DB().Conn(ctx)
		if err != nil {
			t.Fatalf("connection %d: %v", i, err)
		}
		t.Cleanup(func() {
			if err := conn.Close(); err != nil {
				t.Errorf("close connection %d: %v", i, err)
			}
		})
		for _, c := range []struct{ query, want string }{
			{"PRAGMA journal_mode", "wal"},
			{"PRAGMA foreign_keys", "1"},
			{"PRAGMA busy_timeout", "5000"},
			{"PRAGMA synchronous", "1"}, // NORMAL
			{"PRAGMA secure_delete", "1"},
		} {
			var got string
			if err := conn.QueryRowContext(ctx, c.query).Scan(&got); err != nil {
				t.Fatalf("connection %d: %s: %v", i, c.query, err)
			}
			if got != c.want {
				t.Errorf("connection %d: %s = %s, want %s", i, c.query, got, c.want)
			}
		}
	}
}

// within is the time the tests give Check, as /healthz does.
const within = 2 * time.Second

// overwrite writes b over every byte of the file at path from the offset
// from on, in place: the file keeps its size, and stays the file the
// store has open.
func overwrite(t *testing.T, path string, from int, b byte) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Through its directory, as gosec prefers a file opened by a path.
	dir, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	f, err := dir.OpenFile(filepath.Base(path), os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(errors.Join(err, dir.Close()))
	}
	_, err = f.WriteAt(bytes.Repeat([]byte{b}, int(info.Size())-from), int64(from))
	if err := errors.Join(err, f.Close(), dir.Close()); err != nil {
		t.Fatal(err)
	}
}

func TestCheckReadsTheFiles(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	t.Run("a database just migrated", func(t *testing.T) {
		t.Parallel()
		if err := migratedStore(t, dbPath(t)).Check(t.Context(), within); err != nil {
			t.Errorf("Check: %v", err)
		}
	})
	t.Run("a context ended, or no time left", func(t *testing.T) {
		t.Parallel()
		s := migratedStore(t, dbPath(t))
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := s.Check(ctx, within); !errors.Is(err, context.Canceled) {
			t.Errorf("Check with its context ended = %v, want context.Canceled", err)
		}
		err := s.Check(t.Context(), time.Nanosecond)
		if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "within 1ns") {
			t.Errorf("Check given 1 ns = %v, want context.DeadlineExceeded, naming the 1ns", err)
		}
		if err := s.Check(t.Context(), 0); err == nil {
			t.Error("Check given no time succeeded, want an error")
		}
	})

	// The connections hold the file open, and have read its pages already:
	// each change below, from outside SQLite, shows only to a check of the
	// files themselves.
	for _, tc := range []struct {
		name, want string
		damage     func(t *testing.T, path string)
	}{
		{"its pages and its log overwritten, its header kept", "file is not a database", func(t *testing.T, path string) {
			overwrite(t, path, 100, 'x')
			overwrite(t, path+"-wal", 0, 'x')
		}},
		{"zeroed, its log left as it is", "does not start as a SQLite database does", func(t *testing.T, path string) {
			overwrite(t, path, 0, 0)
		}},
		{"cut short", "shorter than the 100 bytes", func(t *testing.T, path string) {
			if err := os.Truncate(path, 50); err != nil {
				t.Fatal(err)
			}
		}},
		{"removed", "Pisati cannot find its database file", func(t *testing.T, path string) {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		}},
		{"a directory in its place", "is not a regular file any more: a directory", func(t *testing.T, path string) {
			if err := errors.Join(os.Remove(path), os.Mkdir(path, 0o700)); err != nil {
				t.Fatal(err)
			}
		}},
		{"a symbolic link in its place", "is not a regular file any more: a symbolic link", func(t *testing.T, path string) {
			if err := errors.Join(os.Rename(path, path+".moved"), os.Symlink(path+".moved", path)); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := dbPath(t)
			// Migrated here, not copied: the damage is to a database
			// whose pages are still in its log, as Migrate leaves them.
			s := freshlyMigratedStore(t, path)
			tc.damage(t, path)
			err := s.Check(t.Context(), within)
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), path) {
				t.Errorf("Check of a database file %s = %v, want an error naming %s and holding %q", tc.name, err, path, tc.want)
			}
		})
	}

	t.Run("its directory moved", func(t *testing.T) {
		t.Parallel()
		parent := t.TempDir()
		dir := filepath.Join(parent, "state")
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		path := store.DatabasePath(stateDir(t, dir))
		s := migratedStore(t, path)
		moved := filepath.Join(parent, "moved")
		if err := os.Rename(dir, moved); err != nil {
			t.Fatal(err)
		}
		// Put back before the store closes, which removes its log by path.
		t.Cleanup(func() {
			if err := errors.Join(os.RemoveAll(dir), os.Rename(moved, dir)); err != nil {
				t.Error(err)
			}
		})
		if err := s.Check(t.Context(), within); err == nil || !strings.Contains(err.Error(), "the directory "+dir+", which holds the database, is gone") {
			t.Errorf("Check with its directory moved away = %v, want an error saying %s is gone", err, dir)
		}
		// Another directory in its place, holding a database of the name.
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		migratedStore(t, path)
		if err := s.Check(t.Context(), within); err == nil || !strings.Contains(err.Error(), "is not the directory that held the database") {
			t.Errorf("Check with another directory in its place = %v, want an error saying so", err)
		}
	})

	var zero store.Store
	if err := zero.Check(t.Context(), within); err == nil {
		t.Error("Check of the zero Store succeeded, want an error")
	}
}

// TestOpenNeverMakesTheDatabaseAgain: a database removed while its store
// is open stays removed. A connection the pool opens after the removal
// fails, rather than make a new, empty database at the path, which Check
// would find in good order.
func TestOpenNeverMakesTheDatabaseAgain(t *testing.T) {
	t.Parallel()
	path := dbPath(t)
	s := migratedStore(t, path)
	ctx := t.Context()
	// Every connection the pool has is let go, so that the next query
	// opens a new one.
	s.DB().SetMaxIdleConns(0)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	var n int64
	err := s.DB().QueryRowContext(ctx, `SELECT count(*) FROM sqlite_schema`).Scan(&n)
	if !errors.Is(err, sqlite3.CANTOPEN) {
		t.Errorf("a query on a new connection, with the database removed: %v, having read %d schema entries; want "+
			"SQLite's CANTOPEN", err, n)
	}
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the database's path after a new connection: %v; want it absent still", err)
	}
	err = s.Check(ctx, time.Minute)
	if err == nil || !strings.Contains(err.Error(), "Pisati cannot find its database file "+path) {
		t.Errorf("Check with the database removed: %v; want that Pisati cannot find its database file", err)
	}
}

// TestOpenMakesTheLogBesideTheDatabase: the pool's connections, which may
// not create the database, still make its write-ahead log and the log's
// index when neither is there, as when the database was closed cleanly.
func TestOpenMakesTheLogBesideTheDatabase(t *testing.T) {
	t.Parallel()
	path := dbPath(t)
	if err := migratedStore(t, path).Close(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{path + "-wal", path + "-shm"} {
		if _, err := os.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s once the store closed: %v; want it absent", name, err)
		}
	}
	s := openStore(t, path)
	if _, err := s.DB().ExecContext(t.Context(), `CREATE TABLE written (x)`); err != nil {
		t.Fatalf("a write with no log beside the database: %v", err)
	}
	for _, name := range []string{path + "-wal", path + "-shm"} {
		if _, err := os.Lstat(name); err != nil {
			t.Errorf("%s after a write: %v; want it made", name, err)
		}
	}
}

// TestOpenExistingMakesNoDatabase: with Existing, Open opens only a
// database that is there. At a path that holds none it creates nothing,
// not even with its first connection, and says there is none.
func TestOpenExistingMakesNoDatabase(t *testing.T) {
	t.Parallel()
	path := dbPath(t)
	s, err := store.Open(t.Context(), path, store.Existing())
	if err == nil {
		t.Cleanup(func() {
			if err := s.Close(); err != nil {
				t.Error(err)
			}
		})
	}
	if !errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), path) {
		t.Errorf("Open(%s, Existing()) with no database there: %v; want an error that names the path, and wraps "+
			"fs.ErrNotExist", path, err)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 0 {
		t.Errorf("the directory holds %v (%v) after the open, want nothing", entries, err)
	}
	// A database that is there opens as without Existing.
	there := dbPath(t)
	if err := migratedStore(t, there).Close(); err != nil {
		t.Fatal(err)
	}
	if err := openStore(t, there, store.Existing()).CheckSchema(t.Context()); err != nil {
		t.Errorf("CheckSchema of a database opened with Existing: %v", err)
	}
}

func TestOpenNamesUnopenablePath(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for name, path := range map[string]string{
		"a directory that does not exist": filepath.Join(dir, "missing", "pisati.db"),
		"a directory, not a file":         dir,
		"a relative path":                 "pisati.db",
	} {
		t.Run(name, func(t *testing.T) {
			s, err := store.Open(t.Context(), path)
			if err == nil {
				t.Cleanup(func() {
					if err := s.Close(); err != nil {
						t.Error(err)
					}
				})
				t.Fatalf("Open(%s) succeeded, want an error", path)
			}
			if !strings.Contains(err.Error(), path) {
				t.Errorf("Open(%s): %v; want the error to name the path", path, err)
			}
		})
	}
}

func TestInTxRollsBackOnError(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, dbPath(t))
	addSessionOwner(t, s)

	t.Run("an error", func(t *testing.T) {
		ctx := t.Context()
		errStop := errors.New("stop")
		err := s.InTx(ctx, func(q *storedb.Queries) error {
			if err := q.InsertSession(ctx, newSession("refused", 1)); err != nil {
				return err
			}
			return errStop
		})
		if !errors.Is(err, errStop) {
			t.Fatalf("InTx: %v, want the error fn returned", err)
		}
		if hasSession(t, s, "refused") {
			t.Error("the session fn inserted before its error was committed")
		}
	})

	t.Run("a panic", func(t *testing.T) {
		ctx := t.Context()
		func() {
			defer func() {
				if recover() == nil {
					t.Error("InTx did not let fn's panic through")
				}
			}()
			err := s.InTx(ctx, func(q *storedb.Queries) error {
				if err := q.InsertSession(ctx, newSession("panicked", 1)); err != nil {
					return err
				}
				panic("fn panics")
			})
			t.Errorf("InTx returned %v; want fn's panic to go through", err)
		}()
		if hasSession(t, s, "panicked") {
			t.Error("the session fn inserted before it panicked was committed")
		}
		// Were the write lock still held, this would wait out the busy
		// timeout and fail.
		if err := s.InTx(ctx, func(q *storedb.Queries) error {
			return q.InsertSession(ctx, newSession("after", 1))
		}); err != nil {
			t.Fatalf("InTx after a panic: %v", err)
		}
	})

	t.Run("no error", func(t *testing.T) {
		ctx := t.Context()
		if err := s.InTx(ctx, func(q *storedb.Queries) error {
			return q.InsertSession(ctx, newSession("kept", 1))
		}); err != nil {
			t.Fatalf("InTx: %v", err)
		}
		if !hasSession(t, s, "kept") {
			t.Error("the session fn inserted was not committed")
		}
	})
}

func TestInSQLTx(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, dbPath(t))
	addSessionOwner(t, s)
	// One session through the transaction itself, as a library given the
	// *sql.Tx writes, and one through the generated queries.
	both := func(name string) func(*sql.Tx, *storedb.Queries) error {
		return func(tx *sql.Tx, q *storedb.Queries) error {
			p := newSession(name+" by SQL", 1)
			if _, err := tx.ExecContext(t.Context(), `INSERT INTO sessions (public_id, id_hash, user_id, method, role_seen,
				agent_browser, agent_system, signed_in_at, created_at, last_seen_at, expires_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, p.PublicID, p.IDHash, p.UserID, p.Method, p.RoleSeen, p.AgentBrowser,
				p.AgentSystem, p.SignedInAt, p.CreatedAt, p.LastSeenAt, p.ExpiresAt); err != nil {
				return err
			}
			if err := q.InsertSession(t.Context(), newSession(name+" by queries", 1)); err != nil {
				return err
			}
			// The queries run in the transaction: it sees what they wrote.
			var n int
			if err := tx.QueryRowContext(t.Context(), `SELECT count(*) FROM sessions WHERE id_hash IN (?, ?)`,
				sessionID(name+" by SQL"), sessionID(name+" by queries")).Scan(&n); err != nil {
				return err
			}
			if n != 2 {
				return fmt.Errorf("the transaction sees %d of its two sessions", n)
			}
			return nil
		}
	}

	errStop := errors.New("stop")
	err := s.InSQLTx(t.Context(), func(tx *sql.Tx, q *storedb.Queries) error {
		if err := both("undone")(tx, q); err != nil {
			return err
		}
		return errStop
	})
	if !errors.Is(err, errStop) {
		t.Fatalf("InSQLTx: %v, want the error fn returned", err)
	}
	for _, name := range []string{"undone by SQL", "undone by queries"} {
		if hasSession(t, s, name) {
			t.Errorf("the session %q was kept, though fn failed", name)
		}
	}

	if err := s.InSQLTx(t.Context(), both("kept")); err != nil {
		t.Fatalf("InSQLTx: %v", err)
	}
	for _, name := range []string{"kept by SQL", "kept by queries"} {
		if !hasSession(t, s, name) {
			t.Errorf("the session %q was not committed", name)
		}
	}

	var zero *store.Store
	if err := zero.InSQLTx(t.Context(), both("never")); err == nil {
		t.Error("InSQLTx of the nil Store returned no error")
	}
}

// TestInTxConcurrentReadThenWrite runs transactions that each read a row
// and then write it, from many goroutines at once. They run on real
// goroutines, not in a synctest bubble: what is under test is SQLite's
// file locking, which waits in system calls a bubble cannot see.
func TestInTxConcurrentReadThenWrite(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, dbPath(t))
	ctx := t.Context()
	insertSession(t, s, "shared", 0)
	id := sessionID("shared")

	const goroutines, rounds = 16, 10
	errs := make(chan error, goroutines*rounds)
	var wg sync.WaitGroup
	for range goroutines {
		wg.Go(func() {
			for range rounds {
				errs <- s.InTx(ctx, func(q *storedb.Queries) error {
					got, err := q.GetSession(ctx, storedb.GetSessionParams{IDHash: id})
					if err != nil {
						return err
					}
					n, err := q.TouchSession(ctx, storedb.TouchSessionParams{
						LastSeenAt:  got.LastSeenAt + 1,
						ExpiresAt:   got.ExpiresAt,
						IDHash:      id,
						TouchBefore: got.LastSeenAt,
					})
					if err == nil && n != 1 {
						err = errors.New("the touch's condition on what the transaction read did not hold")
					}
					return err
				})
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Error(err)
		}
	}

	got, err := s.Queries().GetSession(ctx, storedb.GetSessionParams{IDHash: id})
	if err != nil {
		t.Fatal(err)
	}
	// Each transaction read the value the one before it wrote: none
	// overwrote another's update.
	if want := int64(goroutines * rounds); got.LastSeenAt != want {
		t.Errorf("after %d increments, last_seen_at = %d", want, got.LastSeenAt)
	}
}

// TestQueuedWriteLetsAFakeClockMove: a write that queues behind another
// does not stop the clock of a synctest bubble, although the Store was
// opened outside it. The one in front may be asleep on that clock, in
// SQLite's busy handler, and neither would ever go on.
func TestQueuedWriteLetsAFakeClockMove(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, dbPath(t))
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		// As the job queue does, this takes SQLite's lock without queueing.
		tx, err := s.DB().BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		const writes = 2
		errs := make(chan error, writes)
		for range writes {
			go func() { errs <- s.InTx(ctx, func(*storedb.Queries) error { return nil }) }()
		}
		synctest.Wait()
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
		for range writes {
			if err := <-errs; err != nil {
				t.Error(err)
			}
		}
	})
}

// TestTouchSessionOnlyWhenDue checks a touch writes only a session last
// seen at touch_before or earlier: one decided on a row that another
// touch has moved on since writes nothing, so last_seen_at never goes
// back.
func TestTouchSessionOnlyWhenDue(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, dbPath(t))
	ctx := t.Context()
	insertSession(t, s, "touched", 90_000)
	id := sessionID("touched")

	for _, tc := range []struct {
		name                       string
		touchBefore, lastSeen      int64
		wantRows                   int64
		wantLastSeen, wantExpiring int64
	}{
		{
			name:        "stale: last seen after touch_before",
			touchBefore: 89_999, lastSeen: 61_000,
			wantRows: 0, wantLastSeen: 90_000, wantExpiring: 1_800_000_000_000,
		},
		{
			name:        "due: last seen at touch_before",
			touchBefore: 90_000, lastSeen: 150_000,
			wantRows: 1, wantLastSeen: 150_000, wantExpiring: 150_001,
		},
		{
			name:        "due: last seen before touch_before",
			touchBefore: 200_000, lastSeen: 260_000,
			wantRows: 1, wantLastSeen: 260_000, wantExpiring: 260_001,
		},
	} {
		n, err := s.Queries().TouchSession(ctx, storedb.TouchSessionParams{
			LastSeenAt:  tc.lastSeen,
			ExpiresAt:   tc.lastSeen + 1,
			IDHash:      id,
			TouchBefore: tc.touchBefore,
		})
		if err != nil {
			t.Fatalf("%s: TouchSession: %v", tc.name, err)
		}
		got, err := s.Queries().GetSession(ctx, storedb.GetSessionParams{IDHash: id})
		if err != nil {
			t.Fatal(err)
		}
		if n != tc.wantRows || got.LastSeenAt != tc.wantLastSeen || got.ExpiresAt != tc.wantExpiring {
			t.Errorf("%s: touched %d rows, last seen at %d, expiring %d; want %d, %d and %d",
				tc.name, n, got.LastSeenAt, got.ExpiresAt, tc.wantRows, tc.wantLastSeen, tc.wantExpiring)
		}
	}
}

// TestAcquireLockKeepsThePathError: a state directory that cannot be
// opened is reported in Pisati's words, and the operating system's error
// stays in the chain, *fs.PathError and all, as callers may look for it.
func TestAcquireLockKeepsThePathError(t *testing.T) {
	t.Parallel()

	missing := filepath.Join(t.TempDir(), "missing")
	_, err := store.AcquireLock(t.Context(), stateDir(t, missing))
	if err == nil {
		t.Fatal("AcquireLock of a directory that does not exist succeeded")
	}
	if pe, ok := errors.AsType[*fs.PathError](err); !ok || !errors.Is(pe, fs.ErrNotExist) {
		t.Errorf("errors.AsType[*fs.PathError](%q) = %v, %v; want the error that opening the directory gave", err, pe, ok)
	}
	if !strings.Contains(err.Error(), "Pisati cannot lock the state directory "+missing) {
		t.Errorf("error %q does not name the state directory", err)
	}
}

// TestLockWaitCutShortIsTheStop: a wait for a lock that another
// connection holds, which its context ends, returns that context's error,
// not SQLite's "database is locked": the caller was stopped, and nothing
// failed. It runs in real time: the wait is in SQLite's file locking,
// which a synctest bubble cannot see.
func TestLockWaitCutShortIsTheStop(t *testing.T) {
	testtier.Slow(t)
	// cutShort runs call with a context it ends 200 ms on, while another
	// connection to the database at path, which runs stmts first, holds
	// a lock that call must wait for, and fails the test unless call
	// returns that context's error within a second of it ending.
	cutShort := func(t *testing.T, path, what string, stmts []string, call func(ctx context.Context) error) {
		t.Helper()
		other := openStore(t, path)
		conn, err := other.DB().Conn(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := conn.Close(); err != nil {
				t.Error(err)
			}
		}()
		for _, stmt := range stmts {
			if _, err := conn.ExecContext(t.Context(), stmt); err != nil {
				t.Fatalf("%s: %v", stmt, err)
			}
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- call(ctx) }()
		time.Sleep(200 * time.Millisecond)
		cancel()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Errorf("%s, cut short by its context: %v, want context.Canceled", what, err)
			}
		case <-time.After(time.Second):
			t.Fatalf("%s did not return within a second of its context ending", what)
		}
	}

	t.Run("InTx, for the write lock", func(t *testing.T) {
		path := dbPath(t)
		s := migratedStore(t, path)
		cutShort(t, path, "InTx", []string{"BEGIN IMMEDIATE"}, func(ctx context.Context) error {
			return s.InTx(ctx, func(*storedb.Queries) error { return nil })
		})
	})
	t.Run("Open, for a database another holds whole", func(t *testing.T) {
		path := dbPath(t)
		if err := migratedStore(t, path).Close(); err != nil {
			t.Fatal(err)
		}
		// In WAL mode, a connection in exclusive locking mode keeps every
		// other from the database once its first exclusive transaction
		// has run, which needs no other connection open.
		cutShort(t, path, "Open", []string{"PRAGMA locking_mode = EXCLUSIVE", "BEGIN EXCLUSIVE", "COMMIT"},
			func(ctx context.Context) error {
				opened, err := store.Open(ctx, path)
				if err == nil {
					return errors.Join(errors.New("Open succeeded"), opened.Close())
				}
				return err
			})
	})
}
