// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"context"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/testtier"
	"github.com/pisati-platform/pisati/internal/tokenizer"
)

func TestServeAndShutdown(t *testing.T) {
	testtier.Slow(t)
	// A umask that would leave the database readable by everyone: serve
	// must make every file it creates its own user's alone all the same.
	withUmask(t)

	// A collector that counts the traces serve sends it, which serve
	// holds in a batch until it flushes them as it stops.
	var exports atomic.Int32
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v1/traces" {
			exports.Add(1)
		}
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			t.Errorf("read the export: %v", err)
		}
	}))
	t.Cleanup(collector.Close)

	s := newEmptySite(t)
	s.env["PISATI_TELEMETRY_OTLP_ENDPOINT"] = collector.URL
	s.mustRun(t, "migrate")
	session := expiredSession(t, s.state)

	// The commands before set the umask too: set it back, so that what
	// serve creates is under the umask it was started with.
	withUmask(t)
	v := s.serve(t)
	public := fmt.Sprintf("http://127.0.0.1:%d", s.public)
	internal := fmt.Sprintf("http://127.0.0.1:%d", s.internal)
	for _, tc := range []struct {
		method, url string
		status      int
		body        string
		anyBody     bool
	}{
		{http.MethodGet, internal + "/healthz", http.StatusOK, "ok", false},
		{http.MethodHead, internal + "/healthz", http.StatusOK, "", false},
		{http.MethodGet, internal + "/metrics", http.StatusOK, "", true},
		{http.MethodGet, internal + "/", http.StatusNotFound, "", false},
		{http.MethodGet, internal + "/login", http.StatusNotFound, "", false},
		{http.MethodPost, internal + "/healthz", http.StatusNotFound, "", false},
		{http.MethodGet, internal + "/debug/pprof/", http.StatusNotFound, "", false},
		{http.MethodGet, public + "/healthz", http.StatusNotFound, "", true},
		// A site with no owner and no setup token is not set up: its pages
		// say so, from the public listener.
		{http.MethodGet, public + "/login", http.StatusServiceUnavailable, "", true},
	} {
		status, body := get(t, tc.method, tc.url)
		if status != tc.status || (!tc.anyBody && body != tc.body) {
			t.Errorf("%s %s = %d %q, want %d %q", tc.method, tc.url, status, body, tc.status, tc.body)
		}
	}

	// The sweep at start deletes the session that had expired.
	within(t, "the expired session is deleted", func() bool {
		n := 0
		withStore(t, s.state, func(db *store.Store) {
			n = count(t, db, `SELECT count(*) FROM sessions WHERE id_hash = ?`, session)
		})
		return n == 0
	})
	mustOwnerOnly(t, s.state, "pisati.db", "pisati.db-wal", "pisati.db-shm", "pisati.lock", "keys", filepath.Join("keys", "main.key"))
	if n := len(v.stdout.logged(t, "serving started")); n != 1 {
		t.Errorf("serve logged %d records that it started serving, want 1:\n%s", n, v.stdout.String())
	}

	stopping := time.Now()
	if code := v.stop(); code != 0 {
		t.Errorf("serve exited %d once stopped, want 0:\n%s", code, v.stderr.String())
	}
	if took := time.Since(stopping); took >= 9*time.Second {
		t.Errorf("serve took %v to stop, want under 9 s", took)
	}
	if v.stderr.String() != "" {
		t.Errorf("serve wrote to stderr: %q", v.stderr.String())
	}
	records := v.stdout.records(t)
	if last := records[len(records)-1]["msg"]; last != "stopped" {
		t.Errorf("serve's last record is %q, want %q", last, "stopped")
	}
	// The stop waits for the posts being drawn for readers, after the
	// listeners have closed.
	var msgs []any
	for _, r := range records {
		msgs = append(msgs, r["msg"])
	}
	stoppingAt, drawnAt := slices.Index(msgs, any("stopping")), slices.Index(msgs, any(readersDrawn))
	if drawnAt < 0 || drawnAt < stoppingAt || slices.Index(msgs[drawnAt+1:], any(readersDrawn)) >= 0 {
		t.Errorf("serve logged %q at %d, after \"stopping\" at %d; want it once, after it: %q", readersDrawn, drawnAt,
			stoppingAt, msgs)
	}

	// Once serve has returned, the store is closed, which removes the
	// write-ahead log, the lock is free, and the traces are sent.
	if _, err := os.Lstat(filepath.Join(s.state, "pisati.db-wal")); !os.IsNotExist(err) {
		t.Errorf("pisati.db-wal is still there once serve stopped (%v): the store was not closed", err)
	}
	lock, err := store.AcquireLock(t.Context(), stateDir(t, s.state))
	if err != nil {
		t.Errorf("the state directory's lock is still held once serve stopped: %v", err)
	}
	if err := lock.Release(); err != nil {
		t.Error(err)
	}
	if exports.Load() == 0 {
		t.Error("serve sent no traces to the collector before it stopped")
	}
	mustOwnerOnly(t, s.state, "pisati.db", "pisati.lock", filepath.Join("keys", "main.key"))
}

// TestServeMakesTheDatabase: on a state directory nothing has used yet,
// serve creates the database and migrates it before it serves, and every
// file it makes is its own user's alone, under a umask that would leave
// them readable by everyone.
func TestServeMakesTheDatabase(t *testing.T) {
	testtier.Slow(t)
	withUmask(t)
	s := newEmptySite(t)
	v := s.serve(t)
	mustOwnerOnly(t, s.state, "pisati.db", "pisati.db-wal", "pisati.db-shm", "pisati.lock", "keys", filepath.Join("keys", "main.key"))
	if code := v.stop(); code != 0 {
		t.Fatalf("serve exited %d:\n%s", code, v.stderr.String())
	}
	mustOwnerOnly(t, s.state, "pisati.db", "pisati.lock", filepath.Join("keys", "main.key"))
	if r := s.run(t, "migrate"); r.code != 0 || r.stdout != "schema 11 -> 11\n" {
		t.Errorf("pisati migrate after serve's first start = %d, %q, %q; want 0 and %q", r.code, r.stdout, r.stderr,
			"schema 11 -> 11\n")
	}
}

// stalledRequest opens a connection to s's public listener and sends a
// request whose body never comes in full, so that its handler keeps
// reading it. It returns the connection, which the test closes before it
// settles.
func stalledRequest(t *testing.T, s *site) net.Conn {
	t.Helper()
	var d net.Dialer
	conn, err := d.DialContext(t.Context(), "tcp", fmt.Sprintf("127.0.0.1:%d", s.public))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprintf(conn, "POST /_/theme HTTP/1.1\r\nHost: localhost:%d\r\n"+
		"Content-Type: application/x-www-form-urlencoded\r\nContent-Length: 100\r\n\r\ntheme=", s.public); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	return conn
}

// closeAndSettle closes conn, then waits for every goroutine of the run to
// end (settle).
func closeAndSettle(t *testing.T, conn net.Conn) {
	t.Helper()
	if err := conn.Close(); err != nil {
		t.Error(err)
	}
	settle(t)
}

// haltRecord is the one record a halt logs.
const haltRecord = "stop cut short: a second SIGTERM or SIGINT signal arrived, so Pisati stops at once, " +
	"without waiting for the work it was doing to finish"

// mustHaveHalted fails the test unless serve, run as v, ended as a halt
// ends it: exit 1, took after the halt, which is at once; the halt's one
// record, last, after "stopping" when a first signal had begun the stop,
// and with no "stopping" when none had; nothing on stderr; and the state
// directory's lock free.
func mustHaveHalted(t *testing.T, s *site, v *serving, code int, took time.Duration, stoppedFirst bool) {
	t.Helper()
	if code != 1 {
		t.Errorf("serve stopped by a second signal exited %d, want 1", code)
	}
	if took >= time.Second {
		t.Errorf("serve took %v to stop after the second signal, want it at once", took)
	}
	if v.stderr.String() != "" {
		t.Errorf("serve wrote to stderr: %q; the log holds why it stopped", v.stderr.String())
	}
	var msgs []string
	for _, rec := range v.stdout.records(t) {
		msgs = append(msgs, fmt.Sprint(rec["msg"]))
	}
	stopping := slices.Index(msgs, "stopping")
	if n := len(msgs); n == 0 || msgs[n-1] != haltRecord {
		t.Errorf("serve logged %q; want the halt's record last", msgs)
	}
	switch {
	case stoppedFirst && (stopping < 0 || stopping > len(msgs)-2):
		t.Errorf("serve logged %q; want \"stopping\", from the first signal, before the halt's record", msgs)
	case !stoppedFirst && stopping >= 0:
		t.Errorf("serve logged %q; want no \"stopping\": the halt logs only its own record", msgs)
	}
	if cut := v.stdout.logged(t, haltRecord); len(cut) != 1 || cut[0]["level"] != "ERROR" {
		t.Errorf("serve logged %v, want one error record of the halt", cut)
	}
	lock, err := store.AcquireLock(t.Context(), stateDir(t, s.state))
	if err != nil {
		t.Errorf("the state directory's lock is still held once serve stopped: %v", err)
	}
	if err := lock.Release(); err != nil {
		t.Error(err)
	}
}

// mustLogNothingAfterHalt fails the test unless the halt's record is still
// serve's last, once everything serve left running has ended: the log
// takes no record after the halt's.
func mustLogNothingAfterHalt(t *testing.T, v *serving) {
	t.Helper()
	records := v.stdout.records(t)
	if last := records[len(records)-1]["msg"]; last != haltRecord {
		t.Errorf("serve logged %q after the halt's record; want nothing after it", last)
	}
}

func TestServeDrainsWithinDeadline(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	v := s.serve(t)

	// A request whose body never comes in full keeps its handler reading
	// past the stop deadline.
	conn := stalledRequest(t, s)
	stopping := time.Now()
	code := v.stop()
	took := time.Since(stopping)
	if code != 0 {
		t.Errorf("serve exited %d when the deadline cut a request off, want 0:\n%s", code, v.stderr.String())
	}
	if took < drain || took >= drain+time.Second {
		t.Errorf("serve took %v to stop with a request running, want at least the drain, %v, and under %v", took, drain, drain+time.Second)
	}
	if cut := v.stdout.logged(t, "connections still open at the stop deadline were closed"); len(cut) != 1 ||
		cut[0]["listener"] != "server.listen (PISATI_SERVER_LISTEN)" || cut[0]["waited"] != "8s" {
		t.Errorf("serve logged %v, want one record of the public listener's connections closed after 8 s", cut)
	}
	closeAndSettle(t, conn)
}

func TestServeStoppedDuringStart(t *testing.T) {
	testtier.Slow(t)
	s := newEmptySite(t)
	h, stdout, stderr := s.host("serve")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if code := run(ctx, h); code != 0 {
		t.Errorf("serve stopped before it started exited %d, want 0:\n%s", code, stderr.String())
	}
	if stdout.String() != "" || stderr.String() != "" {
		t.Errorf("serve stopped before it started wrote %q and %q, want nothing", stdout.String(), stderr.String())
	}
	entries, err := os.ReadDir(s.state)
	if err != nil || len(entries) != 0 {
		t.Errorf("the state directory holds %v (%v), want nothing", entries, err)
	}
}

// The state directory's refusals, as serve's one line names them.
const (
	stateDirAdvice = "storage.state_dir (PISATI_STORAGE_STATE_DIR)"
)

func TestServeRefusesUnwritableState(t *testing.T) {
	testtier.Slow(t)
	t.Run("missing", func(t *testing.T) {
		s := newEmptySite(t)
		missing := filepath.Join(t.TempDir(), "absent")
		s.env["PISATI_STORAGE_STATE_DIR"] = missing
		holdPorts(t, s)
		r := s.run(t, "serve")
		want := "pisati: the state directory " + missing + " does not exist. Create it, and give the user that runs Pisati " +
			"permission to write to it. Or set " + stateDirAdvice + " to another directory."
		if r.code != 1 || r.line(t) != want {
			t.Errorf("serve = %d, %q; want 1, %q", r.code, r.stderr, want)
		}
		if _, err := os.Lstat(missing); !os.IsNotExist(err) {
			t.Errorf("serve made the missing state directory: %v", err)
		}
		mustNotHaveStarted(t, r)
	})
	t.Run("not a directory", func(t *testing.T) {
		s := newEmptySite(t)
		file := filepath.Join(t.TempDir(), "state")
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		s.env["PISATI_STORAGE_STATE_DIR"] = file
		holdPorts(t, s)
		r := s.run(t, "serve")
		want := "pisati: the state directory " + file + " is not a directory. Set " + stateDirAdvice + " to a directory."
		if r.code != 1 || r.line(t) != want {
			t.Errorf("serve = %d, %q; want 1, %q", r.code, r.stderr, want)
		}
		mustNotHaveStarted(t, r)
	})
	t.Run("not writable", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root writes to any directory, whatever its mode")
		}
		s := newEmptySite(t)
		// No write and no search: either refuses the test file.
		if err := os.Chmod(s.state, 0o400); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.Chmod(s.state, 0o600); err != nil {
				t.Error(err)
			}
		})
		holdPorts(t, s)
		r := s.run(t, "serve")
		want := "pisati: Pisati cannot write to the state directory " + s.state + ", because the user that runs Pisati " +
			"does not have permission to. Give that user permission to write to " + s.state + ", or set " + stateDirAdvice +
			" to a directory it can write to."
		if r.code != 1 || r.line(t) != want {
			t.Errorf("serve = %d, %q; want 1, %q", r.code, r.stderr, want)
		}
		if entries, err := os.ReadDir(s.state); err != nil || len(entries) != 0 {
			t.Errorf("the state directory holds %v (%v), want nothing", entries, err)
		}
		mustNotHaveStarted(t, r)
	})
}

// mustNotHaveStarted fails the test unless serve, which ended with r,
// logged no start. A test that calls it held both ports during the serve
// (holdPorts), so a listener opened before the refusal would have made
// the refusal one about a port.
func mustNotHaveStarted(t *testing.T, r result) {
	t.Helper()
	if strings.Contains(r.stdout, "serving started") {
		t.Errorf("serve started serving before it refused:\n%s", r.stdout)
	}
}

func TestServeRefusesDatabaseWithoutKey(t *testing.T) {
	testtier.Slow(t)
	keys := t.TempDir()
	// Every line says which key the database needs, and that a backup does
	// not hold it.
	advice := []string{
		"needs the main key that its data keys are encrypted with", "pisati keys rewrap",
		"A backup made by pisati backup does not hold it.",
	}
	for _, tc := range []struct {
		name string
		// key, when set, gives the old site's main key and the new
		// site's its own, each from where it puts it in env.
		key func(t *testing.T, s *site, name string)
		// before has the new site make its own key before the restore.
		before bool
		// want gives what the line must hold, besides advice.
		want func(s *site) []string
	}{
		{
			name: "a key generated on this start",
			want: func(s *site) []string {
				path := filepath.Join(s.state, "keys", "main.key")
				return []string{
					"pisati: there was no main key in " + path + ", so Pisati created one on this start.",
					"That new key cannot decrypt the data keys in this database.", "Replace the file " + path + " with that key",
					"set keys.main_key_file or PISATI_KEYS_MAIN_KEY_FILE to the file that holds it",
					"put it in the credential pisati-main-key",
				}
			},
		},
		{
			name:   "a key generated before",
			before: true,
			want: func(s *site) []string {
				path := filepath.Join(s.state, "keys", "main.key")
				return []string{
					"pisati: the main key in " + path + " cannot decrypt the data keys in this database.",
					"Replace the file " + path + " with that key",
					"set keys.main_key_file or PISATI_KEYS_MAIN_KEY_FILE to the file that holds it",
					"put it in the credential pisati-main-key",
				}
			},
		},
		{
			name: "a key file",
			key: func(t *testing.T, s *site, name string) {
				s.env["PISATI_KEYS_MAIN_KEY_FILE"] = writeKeyFile(t, keys, name)
			},
			want: func(s *site) []string {
				path := s.env["PISATI_KEYS_MAIN_KEY_FILE"]
				return []string{
					"pisati: the main key in " + path + " cannot decrypt the data keys in this database.",
					"keys.main_key_file or PISATI_KEYS_MAIN_KEY_FILE names that file.", "Replace the file " + path + " with that key",
					"set keys.main_key_file or PISATI_KEYS_MAIN_KEY_FILE to the file that holds it",
				}
			},
		},
		{
			name: "a credential",
			key: func(t *testing.T, s *site, _ string) {
				creds := t.TempDir()
				writeKeyFile(t, creds, "pisati-main-key")
				s.env["CREDENTIALS_DIRECTORY"] = creds
			},
			want: func(*site) []string {
				return []string{
					"pisati: the main key in the credential pisati-main-key cannot decrypt the data keys in this database.",
					"Put that key in the credential pisati-main-key",
					"set keys.main_key_file or PISATI_KEYS_MAIN_KEY_FILE to the file that holds it",
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The old site makes its first data key under its main key,
			// and is backed up.
			old := newSite(t)
			if tc.key != nil {
				tc.key(t, old, "old.key")
			}
			if code := old.serve(t).stop(); code != 0 {
				t.Fatalf("the old site's serve exited %d", code)
			}
			backup := filepath.Join(t.TempDir(), "copy.db")
			old.mustRun(t, "backup", backup)

			// The new site restores the database alone, under a main key
			// of its own.
			s := newSite(t)
			if tc.key != nil {
				tc.key(t, s, "new.key")
			}
			if tc.before {
				if code := s.serve(t).stop(); code != 0 {
					t.Fatalf("the new site's first serve exited %d", code)
				}
			}
			s.mustRun(t, "restore", backup)
			holdPorts(t, s)
			r := s.run(t, "serve")
			if want := append(tc.want(s), advice...); r.code != 1 || !holdsAll(r.line(t), want) {
				t.Errorf("serve = %d, %q; want 1, and one line holding each of %q", r.code, r.stderr, want)
			}
			mustNotHaveStarted(t, r)
		})
	}
}

func TestServeReportsEveryPortRefused(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	holdPorts(t, s)
	r := s.run(t, "serve")
	want := []string{
		fmt.Sprintf("pisati: Pisati cannot listen on 127.0.0.1:%d, the address that server.listen (PISATI_SERVER_LISTEN) "+
			"sets, because another process already uses it. Stop that process, or set server.listen (PISATI_SERVER_LISTEN) "+
			"to another address.", s.public),
		fmt.Sprintf("pisati: Pisati cannot listen on 127.0.0.1:%d, the address that server.internal_listen "+
			"(PISATI_SERVER_INTERNAL_LISTEN) sets, because another process already uses it. Stop that process, or set "+
			"server.internal_listen (PISATI_SERVER_INTERNAL_LISTEN) to another address.", s.internal),
	}
	if got := r.lines(t); r.code != 1 || !slices.Equal(got, want) {
		t.Errorf("serve with both ports taken = %d, %q; want 1 and one line for each port:\n%s", r.code, got, strings.Join(want, "\n"))
	}
	mustNotHaveStarted(t, r)
}

func TestSecondSignalCutsStopShort(t *testing.T) {
	testtier.Slow(t)
	t.Run("during the drain", func(t *testing.T) {
		s := newSite(t)
		v := s.serve(t)
		// A request whose body never comes in full would keep the stop
		// waiting for the whole deadline.
		conn := stalledRequest(t, s)
		v.cancel()
		time.Sleep(200 * time.Millisecond)
		halting := time.Now()
		v.halt()
		code := v.wait()
		mustHaveHalted(t, s, v, code, time.Since(halting), true)
		closeAndSettle(t, conn)
		mustLogNothingAfterHalt(t, v)
	})

	t.Run("during the telemetry flush", func(t *testing.T) {
		// A collector that holds every export until the test lets it go,
		// so that the stop waits in the flush for the whole deadline.
		hold := make(chan struct{})
		collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, err := io.Copy(io.Discard, r.Body); err != nil {
				t.Errorf("read the export: %v", err)
			}
			<-hold
		}))
		s := newSite(t)
		s.env["PISATI_TELEMETRY_OTLP_ENDPOINT"] = collector.URL
		v := s.serve(t)
		get(t, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/login", s.public)) // a span to send
		v.cancel()
		time.Sleep(500 * time.Millisecond)
		halting := time.Now()
		v.halt()
		code := v.wait()
		mustHaveHalted(t, s, v, code, time.Since(halting), true)
		close(hold)
		collector.Close()
		settle(t)
		mustLogNothingAfterHalt(t, v)
	})

	t.Run("during the start", func(t *testing.T) {
		s := newSite(t)
		s.mustRun(t, "migrate")
		release := holdWriteLock(t, s.state)
		v := s.serveStarting(t)
		time.Sleep(500 * time.Millisecond) // serve waits for the write lock, in its start
		halting := time.Now()
		v.halt()
		code := v.wait()
		mustHaveHalted(t, s, v, code, time.Since(halting), false)
		if strings.Contains(v.stdout.String(), "serving started") {
			t.Errorf("serve started serving before the halt:\n%s", v.stdout.String())
		}
		release()
		settle(t)
		mustLogNothingAfterHalt(t, v)
	})
}

func TestServeWithPprof(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.env["PISATI_TELEMETRY_PPROF"] = "on"
	v := s.serve(t)
	public := fmt.Sprintf("http://127.0.0.1:%d", s.public)
	internal := fmt.Sprintf("http://127.0.0.1:%d", s.internal)
	for _, tc := range []struct {
		method, url string
		status      int
	}{
		{http.MethodGet, internal + "/debug/pprof/", http.StatusOK},
		{http.MethodGet, internal + "/debug/pprof/cmdline", http.StatusOK},
		{http.MethodPost, internal + "/debug/pprof/symbol", http.StatusOK},
		{http.MethodGet, internal + "/healthz", http.StatusOK},
		{http.MethodGet, public + "/debug/pprof/", http.StatusNotFound},
	} {
		if status, _ := get(t, tc.method, tc.url); status != tc.status {
			t.Errorf("%s %s = %d, want %d", tc.method, tc.url, status, tc.status)
		}
	}
	// The catch-all still answers everything else, with nothing.
	if status, body := get(t, http.MethodGet, internal+"/nothing"); status != http.StatusNotFound || body != "" {
		t.Errorf("GET /nothing on the internal listener = %d %q, want an empty 404", status, body)
	}
	if code := v.stop(); code != 0 {
		t.Errorf("serve exited %d", code)
	}
}

func TestServeRefusesSameAddress(t *testing.T) {
	testtier.Slow(t)
	const both = "server.listen (PISATI_SERVER_LISTEN) is %s and server.internal_listen (PISATI_SERVER_INTERNAL_LISTEN) " +
		"is %s, both on port %d. "
	for _, tc := range []struct {
		name, public, internal string
		// why is what the line says after the settings, with %[1]d for
		// the port: which address stands for every address.
		why string
	}{
		{"the same address", "127.0.0.1:%d", "127.0.0.1:%d", ""},
		{"every address and one of them", ":%d", "127.0.0.1:%d", ":%[1]d stands for every address of this machine."},
		{"one address and every address", "127.0.0.1:%d", "[::]:%d", "[::]:%[1]d stands for every address of this machine."},
		{
			"every IPv4 address and every address", "0.0.0.0:%d", "[::]:%d",
			"0.0.0.0:%[1]d stands for every IPv4 address of this machine, and [::]:%[1]d for every address of this machine.",
		},
		// They share no address: the rule refuses them all the same.
		{"every IPv4 address and an IPv6 one", "0.0.0.0:%d", "[::1]:%d", "0.0.0.0:%[1]d stands for every IPv4 address of this machine."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newEmptySite(t)
			public, internal := fmt.Sprintf(tc.public, s.public), fmt.Sprintf(tc.internal, s.public)
			s.env["PISATI_SERVER_LISTEN"] = public
			s.env["PISATI_SERVER_INTERNAL_LISTEN"] = internal
			holdPorts(t, s)
			r := s.run(t, "serve")
			want := []string{fmt.Sprintf("pisati: server.listen (PISATI_SERVER_LISTEN) and server.internal_listen "+
				"(PISATI_SERVER_INTERNAL_LISTEN) are both %s. Pisati needs a different address for each. Set one of them "+
				"to another port.", public)}
			if tc.why != "" {
				want = []string{
					"pisati: " + fmt.Sprintf(both, public, internal, s.public) + fmt.Sprintf(tc.why, s.public),
					"Pisati needs them on different ports", "Set one of them to another port.",
				}
			}
			if r.code != 1 || !holdsAll(r.line(t), want) {
				t.Errorf("serve = %d, %q; want 1, and one line holding each of %q", r.code, r.stderr, want)
			}
			if entries, err := os.ReadDir(s.state); err != nil || len(entries) != 0 {
				t.Errorf("the state directory holds %v (%v), want nothing: serve refuses before anything else", entries, err)
			}
			mustNotHaveStarted(t, r)
		})
	}
}

func TestServeNamesItsOwnListener(t *testing.T) {
	testtier.Slow(t)
	// Two names that Pisati does not compare, as it looks no name up:
	// localhost listens on 127.0.0.1 here, so the second listener finds
	// the address in use by the first, whichever binds first.
	s := newSite(t)
	s.env["PISATI_SERVER_LISTEN"] = fmt.Sprintf("localhost:%d", s.public)
	s.env["PISATI_SERVER_INTERNAL_LISTEN"] = fmt.Sprintf("127.0.0.1:%d", s.public)
	r := s.run(t, "serve")
	// What the line holds when addr, which setting gives, is the one that
	// finds itself in use.
	parts := func(addr, setting, other, otherSetting string) []string {
		return []string{
			"pisati: Pisati cannot listen on " + addr + ", the address that " + setting + " sets",
			otherSetting + " is " + other + ", on the same port, and Pisati's own listener there may be what uses it.",
			"Set one of the two settings to another port.", "set " + setting + " to another address.",
		}
	}
	public, internal := s.env["PISATI_SERVER_LISTEN"], s.env["PISATI_SERVER_INTERNAL_LISTEN"]
	const publicSetting = "server.listen (PISATI_SERVER_LISTEN)"
	const internalSetting = "server.internal_listen (PISATI_SERVER_INTERNAL_LISTEN)"
	wants := [][]string{
		parts(internal, internalSetting, public, publicSetting),
		parts(public, publicSetting, internal, internalSetting),
	}
	lines := r.lines(t)
	if r.code != 1 || len(lines) != 1 || !slices.ContainsFunc(wants, func(w []string) bool { return holdsAll(lines[0], w) }) {
		t.Errorf("serve = %d, %q; want 1, and one line holding each part of one of %q", r.code, r.stderr, wants)
	}
	mustNotHaveStarted(t, r)
}

func TestHealthzReadsTheDatabase(t *testing.T) {
	testtier.Slow(t)
	// Empty, so that the files overwritten are the ones serve's own
	// migration left: which reason SQLite gives depends on their layout,
	// and a copy of the template's database is laid out otherwise.
	s := newEmptySite(t)
	v := s.serve(t)
	healthz := fmt.Sprintf("http://127.0.0.1:%d/healthz", s.internal)

	// Every byte of the database's pages, past its header, and of its
	// write-ahead log overwritten in place, as a fault of the disk would
	// leave them: the files are still there, and still open, but hold no
	// database past their first 100 bytes.
	db, wal := filepath.Join(s.state, "pisati.db"), filepath.Join(s.state, "pisati.db-wal")
	keptDB, keptWAL := readFile(t, db), readFile(t, wal)
	overwrite(t, db, 100, 'x')
	overwrite(t, wal, 0, 'x')
	if status, body := get(t, http.MethodGet, healthz); status != http.StatusServiceUnavailable || body != "unavailable" {
		t.Errorf("GET /healthz on a database overwritten = %d %q, want 503 %q", status, body, "unavailable")
	}
	const failed = "health check: the database did not answer"
	if found := v.stdout.logged(t, failed); len(found) != 1 || found[0]["level"] != "ERROR" ||
		!strings.Contains(fmt.Sprint(found[0]["error"]), "file is not a database") {
		t.Errorf("serve logged %v, want one error record of the check, naming SQLite's reason", found)
	}
	// As in TestHealthzSeesTheDatabaseZeroed, the files are put back, so
	// that River's retries of an outcome succeed and serve stops cleanly.
	putBack(t, db, keptDB)
	putBack(t, wal, keptWAL)
	within(t, "the health check answers again", func() bool {
		status, _ := get(t, http.MethodGet, healthz)
		return status == http.StatusOK
	})
}

func TestServeWarnsWithoutTrustedProxies(t *testing.T) {
	testtier.Slow(t)
	const warning = "no trusted proxy is set"
	for _, tc := range []struct {
		name    string
		env     map[string]string
		warning bool
	}{
		{"an https base URL, no trusted proxy", map[string]string{"PISATI_SERVER_BASE_URL": "https://blog.example.org"}, true},
		{"an https base URL and its proxy", map[string]string{
			"PISATI_SERVER_BASE_URL": "https://blog.example.org", "PISATI_SERVER_TRUSTED_PROXIES": "192.0.2.0/24",
		}, false},
		{"an http base URL on localhost", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSite(t)
			maps.Copy(s.env, tc.env)
			v := s.serve(t)
			found := v.stdout.logged(t, warning)
			switch {
			case !tc.warning && len(found) != 0:
				t.Errorf("serve warned %v, want no warning", found)
			case tc.warning && (len(found) != 1 || found[0]["level"] != "WARN" ||
				found[0]["setting"] != "server.trusted_proxies (PISATI_SERVER_TRUSTED_PROXIES)" ||
				!strings.Contains(fmt.Sprint(found[0]["effect"]), "Every visitor then shares the rate limit")):
				t.Errorf("serve logged %v, want one warning naming the setting and what follows without it", found)
			}
			if code := v.stop(); code != 0 {
				t.Errorf("serve exited %d", code)
			}
		})
	}
}

func TestInternalListenerLogsProbesAtDebug(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	v := s.serve(t)
	internal := fmt.Sprintf("http://127.0.0.1:%d", s.internal)
	for _, path := range []string{"/healthz", "/metrics", "/nothing"} {
		get(t, http.MethodGet, internal+path)
	}
	if code := v.stop(); code != 0 {
		t.Errorf("serve exited %d", code)
	}
	// The log is at info, as by default: the health probe's and the
	// scraper's requests, at debug, are not in it, and the rest are.
	var paths []string
	for _, rec := range v.stdout.logged(t, "request answered") {
		paths = append(paths, fmt.Sprint(rec["path"]))
	}
	if !slices.Equal(paths, []string{"/nothing"}) {
		t.Errorf("serve logged requests for %q, want only /nothing: /healthz and /metrics at debug", paths)
	}
}

func TestHealthzSeesTheDatabaseGone(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	v := s.serve(t)
	healthz := fmt.Sprintf("http://127.0.0.1:%d/healthz", s.internal)

	// Removed under a running serve, the database still reads through the
	// file serve holds open, but a start would not find it.
	db := filepath.Join(s.state, "pisati.db")
	if err := os.Remove(db); err != nil {
		t.Fatal(err)
	}
	if status, body := get(t, http.MethodGet, healthz); status != http.StatusServiceUnavailable || body != "unavailable" {
		t.Errorf("GET /healthz with the database removed = %d %q, want 503 %q", status, body, "unavailable")
	}
	const failed = "health check: the database did not answer"
	if found := v.stdout.logged(t, failed); len(found) != 1 || found[0]["level"] != "ERROR" ||
		!strings.Contains(fmt.Sprint(found[0]["error"]), "Pisati cannot find its database file "+db) {
		t.Errorf("serve logged %v, want one error record of the check, naming the database file", found)
	}
}

func TestHealthzSeesTheDatabaseZeroed(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	v := s.serve(t)
	healthz := fmt.Sprintf("http://127.0.0.1:%d/healthz", s.internal)

	// A write puts the database's first page in its write-ahead log,
	// where SQLite reads it from: zeroed then, the file itself still reads
	// through SQLite as if nothing had happened.
	liveSession(t, s.state)
	db := filepath.Join(s.state, "pisati.db")
	kept := readFile(t, db)
	overwrite(t, db, 0, 0)
	if status, body := get(t, http.MethodGet, healthz); status != http.StatusServiceUnavailable || body != "unavailable" {
		t.Errorf("GET /healthz with the database zeroed = %d %q, want 503 %q", status, body, "unavailable")
	}
	const failed = "health check: the database did not answer"
	if found := v.stdout.logged(t, failed); len(found) != 1 || found[0]["level"] != "ERROR" ||
		!strings.Contains(fmt.Sprint(found[0]["error"]), "the database file "+db+" does not start as a SQLite database does") {
		t.Errorf("serve logged %v, want one error record of the check, naming the database file", found)
	}
	// The jobs serve ran at start may be recording their outcome as the
	// file is zeroed: River retries a write that fails for seconds, past
	// serve's stop, and its goroutines would outlive the test. The file
	// is put back, so that a retry succeeds and serve stops cleanly.
	putBack(t, db, kept)
	within(t, "the health check answers again", func() bool {
		status, _ := get(t, http.MethodGet, healthz)
		return status == http.StatusOK
	})
}

func TestServeRunsTheAccountSweeps(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	// A first start makes the data keys, which the flows below need: a
	// database that holds a flow and no keys is refused.
	if code := s.serve(t).stop(); code != 0 {
		t.Fatalf("serve exited %d", code)
	}
	kept := makeAccount(t, s, "kept", account.RoleUser, account.StateActive)
	long := time.Now().Add(-91 * 24 * time.Hour).UnixMilli()
	// An account someone made for themselves an hour ago and never set up,
	// and an event older than the security log keeps.
	var b [16]byte
	b[0] = 1
	abandoned, err := account.NewPublicID(b)
	if err != nil {
		t.Fatal(err)
	}
	execIn(t, s.state, `INSERT INTO users (public_id, username, role, state, origin, webauthn_handle, created_at)
		VALUES (?, 'abandoned', 'user', 'active', 'signup', x'01', ?)`, abandoned.String(), time.Now().Add(-time.Hour).UnixMilli())
	// The account's making, moved back past the retention: the oldest
	// event of its chain, which the sweep takes first.
	execIn(t, s.state, `UPDATE security_events SET at = ? WHERE user_id = ? AND seq = 1`, long, kept.ID)
	// A flow that expired a minute ago, and one that lives an hour more.
	execIn(t, s.state, `INSERT INTO flows (id_hash, kind, payload, first_factor, agent_browser, agent_system, created_at,
		expires_at) VALUES (x'01', 'second-step', x'00', 'password', 'other', 'other', ?, ?),
		(x'02', 'second-step', x'00', 'password', 'other', 'other', ?, ?)`,
		time.Now().Add(-6*time.Minute).UnixMilli(), time.Now().Add(-time.Minute).UnixMilli(),
		time.Now().UnixMilli(), time.Now().Add(time.Hour).UnixMilli())
	// Failed sign-ins the throttle forgot a day after the last, and some it
	// still counts; a browser's row that expired a minute ago, and one
	// that lives a day more.
	execIn(t, s.state, `INSERT INTO name_failures (name_hash, failures, last_failed_at) VALUES (x'01', 7, ?), (x'02', 7, ?)`,
		time.Now().Add(-25*time.Hour).UnixMilli(), time.Now().Add(-time.Hour).UnixMilli())
	execIn(t, s.state, `INSERT INTO device_cookies (token_hash, user_id, created_at, expires_at) VALUES
		(x'01', ?, ?, ?), (x'02', ?, ?, ?)`, kept.ID, long, time.Now().Add(-time.Minute).UnixMilli(),
		kept.ID, long, time.Now().Add(24*time.Hour).UnixMilli())
	// An ended session's ID whose cookie's life ended a minute ago, and one
	// whose cookie lives an hour more.
	execIn(t, s.state, `INSERT INTO ended_sessions (id_hash, ends_at) VALUES (x'01', ?), (x'02', ?)`,
		time.Now().Add(-time.Minute).UnixMilli(), time.Now().Add(time.Hour).UnixMilli())
	// A one-time link that expired a minute ago, and one that works an hour
	// more.
	other := makeAccount(t, s, "other", account.RoleUser, account.StateActive)
	execIn(t, s.state, `INSERT INTO one_time_links (token_hash, user_id, purpose, created_at, expires_at) VALUES
		(x'01', ?, 'enrol', ?, ?), (x'02', ?, 'enrol', ?, ?)`, kept.ID, long, time.Now().Add(-time.Minute).UnixMilli(),
		other.ID, long, time.Now().Add(time.Hour).UnixMilli())

	// An invite that ran out of time 31 days ago, past the 30 an ended one
	// is kept, and one that ran out a day ago.
	execIn(t, s.state, `INSERT INTO invites (public_id, token_hash, made_by, max_uses, expires_at, created_at) VALUES
		('ended-long-ago', x'01', 'operator', 1, ?, ?), ('ended-lately', x'02', 'operator', 1, ?, ?)`,
		time.Now().Add(-31*24*time.Hour).UnixMilli(), long, time.Now().Add(-24*time.Hour).UnixMilli(), long)

	// A notice that expired a minute ago, and one that shows a day more.
	execIn(t, s.state, `INSERT INTO notices (public_id, user_id, kind, created_at, expires_at) VALUES
		('expired-notice', ?1, 'recovery', ?2, ?3), ('live-notice', ?1, 'recovery', ?2, ?4)`, kept.ID, long,
		time.Now().Add(-time.Minute).UnixMilli(), time.Now().Add(24*time.Hour).UnixMilli())

	// Two drafts in a blog of kept's: one whose share link expired a minute
	// ago, and one whose link works a day more.
	execIn(t, s.state, `INSERT INTO blogs (public_id, user_id, name, title, visibility, renderer_version, renderer_fingerprint,
		rendered_role, render_stamp, created_at) VALUES (?, ?, 'kept', 'kept', 'unlisted', ?, '', 'user', '', 1)`, publicID(t, 1), kept.ID,
		render.CurrentVersion)
	execIn(t, s.state, `INSERT INTO posts (public_id, blog_id, kind, state, slug, lang, dir, created_at, updated_at)
		SELECT column1, (SELECT id FROM blogs WHERE name = 'kept'), 'post', 'draft', '', 'en', 'auto', 1, 1
		FROM (VALUES (?), (?))`, publicID(t, 2), publicID(t, 3))
	execIn(t, s.state, `INSERT INTO share_links (post_id, token_hash, created_at, expires_at) VALUES
		((SELECT id FROM posts WHERE public_id = ?), zeroblob(32), ?, ?),
		((SELECT id FROM posts WHERE public_id = ?), randomblob(32), ?, ?)`,
		publicID(t, 2), long, time.Now().Add(-time.Minute).UnixMilli(),
		publicID(t, 3), long, time.Now().Add(24*time.Hour).UnixMilli())

	v := s.serve(t)
	within(t, "the expired notice is deleted", func() bool {
		return query(t, s.state, `SELECT count(*) FROM notices WHERE public_id = 'expired-notice'`) == 0
	})
	if n := query(t, s.state, `SELECT count(*) FROM notices WHERE public_id = 'live-notice'`); n != 1 {
		t.Error("the sweep deleted a notice that shows a day more")
	}
	within(t, "the invite ended 31 days ago is deleted", func() bool {
		return query(t, s.state, `SELECT count(*) FROM invites WHERE public_id = 'ended-long-ago'`) == 0
	})
	if n := query(t, s.state, `SELECT count(*) FROM invites WHERE public_id = 'ended-lately'`); n != 1 {
		t.Error("the sweep deleted an invite that ended a day ago")
	}
	within(t, "the account never set up is deleted", func() bool {
		return query(t, s.state, `SELECT count(*) FROM users WHERE username = 'abandoned'`) == 0
	})
	within(t, "the event past the retention is deleted", func() bool {
		return query(t, s.state, `SELECT count(*) FROM security_events WHERE at = ?`, long) == 0
	})
	within(t, "the expired flow is deleted", func() bool {
		return query(t, s.state, `SELECT count(*) FROM flows WHERE id_hash = x'01'`) == 0
	})
	within(t, "the forgotten failures are deleted", func() bool {
		return query(t, s.state, `SELECT count(*) FROM name_failures WHERE name_hash = x'01'`) == 0
	})
	within(t, "the expired device cookie is deleted", func() bool {
		return query(t, s.state, `SELECT count(*) FROM device_cookies WHERE token_hash = x'01'`) == 0
	})
	within(t, "the ended session's ID past its cookie's life is deleted", func() bool {
		return query(t, s.state, `SELECT count(*) FROM ended_sessions WHERE id_hash = x'01'`) == 0
	})
	within(t, "the expired one-time link is deleted", func() bool {
		return query(t, s.state, `SELECT count(*) FROM one_time_links WHERE token_hash = x'01'`) == 0
	})
	within(t, "the expired share link is deleted", func() bool {
		return query(t, s.state, `SELECT count(*) FROM share_links WHERE token_hash = zeroblob(32)`) == 0
	})
	if n := query(t, s.state, `SELECT count(*) FROM share_links`); n != 1 {
		t.Error("the sweep deleted a share link that still works")
	}
	if n := query(t, s.state, `SELECT count(*) FROM one_time_links WHERE token_hash = x'02'`); n != 1 {
		t.Error("the sweep deleted a one-time link that still works")
	}
	if n := query(t, s.state, `SELECT count(*) FROM ended_sessions WHERE id_hash = x'02'`); n != 1 {
		t.Error("the sweep deleted an ended session's ID whose cookie still lives")
	}
	if n := query(t, s.state, `SELECT count(*) FROM name_failures WHERE name_hash = x'02'`); n != 1 {
		t.Error("the sweep deleted failures the throttle still counts")
	}
	if n := query(t, s.state, `SELECT count(*) FROM device_cookies WHERE token_hash = x'02'`); n != 1 {
		t.Error("the sweep deleted a device cookie that has not expired")
	}
	if n := query(t, s.state, `SELECT count(*) FROM users WHERE username = 'kept'`); n != 1 {
		t.Error("the sweep deleted an account the operator made")
	}
	if n := query(t, s.state, `SELECT count(*) FROM flows WHERE id_hash = x'02'`); n != 1 {
		t.Error("the sweep deleted a flow that has not expired")
	}
	if code := v.stop(); code != 0 {
		t.Errorf("serve exited %d:\n%s", code, v.stderr.String())
	}
	if found := v.stdout.logged(t, "sweep did not finish"); len(found) != 0 {
		t.Errorf("serve logged sweeps that did not finish: %v", found)
	}
}

// TestServeLogsTheSettings: serve logs the site's settings once, as they
// are when it starts.
func TestServeLogsTheSettings(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.mustRun(t, "migrate")
	s.mustRun(t, "settings", "set", "invites", "everyone")
	v := s.serve(t)
	found := v.stdout.logged(t, "the site's settings at start")
	if len(found) != 1 || found[0]["level"] != "INFO" || found[0]["signup-mode"] != "closed" ||
		found[0]["invites"] != "everyone" {
		t.Errorf("serve logged %v, want one record of signup-mode closed and invites everyone", found)
	}
	if code := v.stop(); code != 0 {
		t.Errorf("serve exited %d", code)
	}
}

// TestAccountLimitersApart: serve gives the form that makes an invite a
// limiter of its own, beside the sign-up's, so that an address that makes
// invites and one that signs up are counted apart.
func TestAccountLimitersApart(t *testing.T) {
	l, err := accountLimiters(time.Now)
	if err != nil {
		t.Fatal(err)
	}
	if l.Invites == nil || l.Invites == l.NewAccount || l.Invites == l.Setup || l.Invites == l.SignIn {
		t.Errorf("the invites form's limiter is %p, the others %p, %p, %p; want one of its own", l.Invites, l.NewAccount,
			l.Setup, l.SignIn)
	}
}

// TestServeRefusesSingleModeWithTwoAccounts: in single mode, serve
// refuses to start on a database that holds two accounts, saying how
// many accounts and blogs it holds, and what to do.
func TestServeRefusesSingleModeWithTwoAccounts(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.migrate(t)
	s.mustRun(t, "user", "create", "oscar", "--role", "owner")
	s.mustRun(t, "user", "create", "alice")
	s.env["PISATI_SITE_MODE"] = "single"
	holdPorts(t, s)
	r := s.run(t, "serve")
	mustNotHaveStarted(t, r)
	want := "pisati: site.mode is single, but the database holds 2 accounts and 0 blogs. Single mode serves one " +
		"account's one blog. Set site.mode to multi, or delete the others, then start Pisati again."
	if r.code != 1 || !slices.Contains(r.lines(t), want) {
		t.Errorf("serve in single mode with two accounts: exit %d, stderr %q; want 1 and %q", r.code, r.stderr, want)
	}
}

// TestServeKeepsTheSearchIndexesCurrent: a first start on a fresh
// database, whose search indexes record no version, rebuilds the words
// index before it serves, recording the tokenizer's version, and leaves
// the job that indexes every post's text queued, or done.
func TestServeKeepsTheSearchIndexesCurrent(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	if code := s.serve(t).stop(); code != 0 {
		t.Fatalf("serve exited %d", code)
	}
	withStore(t, s.state, func(db *store.Store) {
		var words, texts, jobs int64
		if err := db.DB().QueryRowContext(t.Context(), `SELECT tokenizer_version, text_version,
			(SELECT count(*) FROM river_job WHERE kind = 'reindex') FROM search_state`).Scan(&words, &texts,
			&jobs); err != nil {
			t.Fatal(err)
		}
		if words != tokenizer.Fingerprint() {
			t.Errorf("the words index records the tokenizer %d, want %d", words, tokenizer.Fingerprint())
		}
		if texts != render.TextVersion && jobs == 0 {
			t.Errorf("the texts record the version %d, and no reindex job is queued", texts)
		}
	})
}
