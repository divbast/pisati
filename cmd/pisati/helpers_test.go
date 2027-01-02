// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// The tests drive Pisati only through run, as its command line does: with
// arguments, an environment, the clock, a random source and two streams.

// stream collects what a command writes to one of its streams. It is safe
// for concurrent use, as serve's goroutines all log to one.
type stream struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *stream) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

// String returns everything written so far.
func (s *stream) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

// records returns the JSON log records written so far, failing the test
// on a line that is not one.
func (s *stream) records(t *testing.T) []map[string]any {
	t.Helper()
	var all []map[string]any
	for line := range strings.Lines(s.String()) {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("a log line is not a JSON record: %q: %v", line, err)
		}
		all = append(all, rec)
	}
	return all
}

// logged returns the records with the message msg.
func (s *stream) logged(t *testing.T, msg string) []map[string]any {
	t.Helper()
	var found []map[string]any
	for _, rec := range s.records(t) {
		if rec["msg"] == msg {
			found = append(found, rec)
		}
	}
	return found
}

// result is what one run of a command left: its exit code and streams.
type result struct {
	code           int
	stdout, stderr string
}

// line returns the result's stderr as its one line, failing the test
// unless it is exactly one line.
func (r result) line(t *testing.T) string {
	t.Helper()
	line, ok := strings.CutSuffix(r.stderr, "\n")
	if !ok || strings.Contains(line, "\n") {
		t.Fatalf("stderr is not one line: %q", r.stderr)
	}
	return line
}

// holdsAll reports whether line, one line of stderr, starts with one of
// the prefixes a line has, "pisati: ", "config: " or "healthz: ", ends
// with a full stop, and holds each of parts.
func holdsAll(line string, parts []string) bool {
	prefixed := strings.HasPrefix(line, "pisati: ") || strings.HasPrefix(line, "config: ") ||
		strings.HasPrefix(line, "healthz: ")
	if !prefixed || !strings.HasSuffix(line, ".") {
		return false
	}
	for _, p := range parts {
		if !strings.Contains(line, p) {
			return false
		}
	}
	return true
}

// lines returns the result's stderr as its lines, failing the test unless
// it ends with a newline.
func (r result) lines(t *testing.T) []string {
	t.Helper()
	text, ok := strings.CutSuffix(r.stderr, "\n")
	if !ok {
		t.Fatalf("stderr does not end its last line: %q", r.stderr)
	}
	return strings.Split(text, "\n")
}

// site is one installation of Pisati: its environment, with its own state
// and configuration directories, and the free loopback ports its two
// listeners take.
type site struct {
	configureServe   func(*Host)
	state            string
	public, internal int
	env              map[string]string
	// clock is the clock its commands read: time.Now when nil.
	clock func() time.Time
}

// newSite returns a site as newEmptySite does, whose state directory holds
// a database that pisati migrate has brought to Pisati's schema and
// nothing has used since: a copy of templateDB's. Migrating an empty
// database is most of what a command takes under the race detector; the
// tests whose property is that migration, or the database's absence,
// start from newEmptySite.
func newSite(t *testing.T) *site {
	t.Helper()
	s := newEmptySite(t)
	templateDB.Write(t, filepath.Join(s.state, "pisati.db"))
	return s
}

// newEmptySite returns a site whose environment sets what every command
// needs: the base URL, both listeners on loopback, the state directory,
// empty, and an empty configuration directory, so that no test reads
// /etc/pisati.
func newEmptySite(t *testing.T) *site {
	t.Helper()
	ports := freePorts(t, 2)
	s := &site{state: t.TempDir(), public: ports[0], internal: ports[1]}
	s.env = map[string]string{
		"CONFIGURATION_DIRECTORY":       t.TempDir(),
		"PISATI_SERVER_BASE_URL":        fmt.Sprintf("http://localhost:%d", s.public),
		"PISATI_SERVER_LISTEN":          fmt.Sprintf("127.0.0.1:%d", s.public),
		"PISATI_SERVER_INTERNAL_LISTEN": fmt.Sprintf("127.0.0.1:%d", s.internal),
		"PISATI_STORAGE_STATE_DIR":      s.state,
	}
	return s
}

// The ports freePorts draws from: below those Linux and macOS give to a
// listener on port 0 and to each outgoing connection, by default, so that
// no other process is given one between freePorts and serve.
const firstPort, endPort = 20000, 32768

// freePorts returns n loopback ports, each a different one, that were
// free a moment ago. The configuration takes no port 0, so a test picks
// its own, at random, so that two runs at once seldom try the same. Every
// listener stays open until all n ports are read, so none is drawn twice.
func freePorts(t *testing.T, n int) []int {
	t.Helper()
	var lc net.ListenConfig
	held := make([]net.Listener, 0, n)
	defer func() {
		for _, ln := range held {
			if err := ln.Close(); err != nil {
				t.Error(err)
			}
		}
	}()
	ports := make([]int, 0, n)
	for tries := 0; len(ports) < n; tries++ {
		nth, err := rand.Int(rand.Reader, big.NewInt(endPort-firstPort))
		if err != nil {
			t.Fatal(err)
		}
		port := firstPort + int(nth.Int64())
		ln, err := lc.Listen(t.Context(), "tcp", fmt.Sprintf("127.0.0.1:%d", port))
		switch {
		case err == nil:
			held = append(held, ln)
			ports = append(ports, port)
		case !errors.Is(err, syscall.EADDRINUSE) || tries == 100:
			t.Fatal(err)
		}
	}
	return ports
}

func TestFreePorts(t *testing.T) {
	for range 500 {
		ports := freePorts(t, 3)
		if len(ports) != 3 {
			t.Fatalf("freePorts(3) gave %d ports, want 3", len(ports))
		}
		seen := map[int]bool{}
		for _, port := range ports {
			if port < firstPort || port >= endPort || seen[port] {
				t.Fatalf("freePorts(3) = %v, want three different ports from %d up to %d", ports, firstPort, endPort)
			}
			seen[port] = true
		}
	}
}

// portOf returns the TCP port ln listens on.
func portOf(t *testing.T, ln net.Listener) int {
	t.Helper()
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("%v is not a TCP address", ln.Addr())
	}
	return addr.Port
}

// host returns the Host a command of s runs with, and its two streams.
func (s *site) host(args ...string) (Host, *stream, *stream) {
	env := maps.Clone(s.env)
	stdout, stderr := &stream{}, &stream{}
	clock := s.clock
	if clock == nil {
		clock = time.Now
	}
	return Host{
		Args: args,
		Lookup: func(name string) (string, bool) {
			v, ok := env[name]
			return v, ok
		},
		EnvNames: slices.Sorted(maps.Keys(env)),
		Clock:    clock,
		Rand:     rand.Reader,
		Stdout:   stdout,
		Stderr:   stderr,
	}, stdout, stderr
}

// runWithin bounds a command a test runs to its end: a serve that should
// have refused to start is stopped then, and the test fails on its exit
// code rather than hang.
const runWithin = 30 * time.Second

// run runs a command of s to its end, or for runWithin at most.
func (s *site) run(t *testing.T, args ...string) result {
	t.Helper()
	h, stdout, stderr := s.host(args...)
	ctx, cancel := context.WithTimeout(t.Context(), runWithin)
	defer cancel()
	code := run(ctx, h)
	return result{code: code, stdout: stdout.String(), stderr: stderr.String()}
}

// halting starts a command of s with its own Host.Halt, and returns a
// function that halts it, as a second SIGTERM or SIGINT does, and one that
// waits for the command's result. The halt closes Host.Halt first, so the
// command sees the halt whatever the scheduler does: its goroutine, parked
// in untilHalt's select while the work waits, is woken by the close alone
// and takes that case. Only then does the halt cancel the command's
// context, which stops the work the command left behind, as the process's
// exit does after a real second signal. Without it, that work would run
// on after the test, a whole migration among it.
func (s *site) halting(t *testing.T, args ...string) (halt func(), wait func() result) {
	t.Helper()
	h, stdout, stderr := s.host(args...)
	halted := make(chan struct{})
	h.Halt = halted
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan int, 1)
	go func() { done <- run(ctx, h) }()
	halt = func() {
		close(halted)
		cancel()
	}
	return halt, func() result {
		select {
		case code := <-done:
			return result{code: code, stdout: stdout.String(), stderr: stderr.String()}
		case <-time.After(20 * time.Second):
			t.Fatal("the command did not return within 20 s")
			return result{}
		}
	}
}

// settle waits, for at most 5 s, until no goroutine is left but the
// test's own, failing the test if one still runs then. net/http keeps a
// connection's goroutine 500 ms after its handler returns with the
// request's body unread, as a cut-off request's always is: longer than
// goleak's own retries at the end of the package wait. It changes nothing
// goleak checks; it only waits for that goroutine to end.
//
// A goroutine whose trace has frames elided, as one deep in goja's
// parser is, is still running, but goleak cannot read its trace, and
// panics: settle waits for it as for any other, and fails the test the
// same way if it still runs at the deadline.
func settle(t *testing.T) {
	t.Helper()
	var err error
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if err = findLeaks(); err == nil {
			return
		}
	}
	t.Fatalf("goroutines still running 5 s after the test's work: %v", err)
}

// errElided is a goroutine whose trace has frames elided: the runtime
// elides frames of a stack deeper than it prints, and goleak, unable to
// read such a trace, panics.
var errElided = errors.New("a goroutine still runs, too deep in calls for goleak to read its trace")

// findLeaks returns goleak's error for the goroutines running now, nil
// for none, or errElided, with goleak's words, when goleak could not read
// one's trace. A
// goroutine's stack may grow between any check and goleak's own read, so
// goleak's panic itself is what is caught.
func findLeaks() (err error) {
	defer func() {
		if r := recover(); r != nil {
			if !strings.Contains(fmt.Sprint(r), "frames elided") {
				panic(r)
			}
			err = fmt.Errorf("%w: %v", errElided, r)
		}
	}()
	return goleak.Find(ignoreProxy)
}

// mustRun runs a command of s, failing the test unless it exits 0.
func (s *site) mustRun(t *testing.T, args ...string) result {
	t.Helper()
	r := s.run(t, args...)
	if r.code != 0 {
		t.Fatalf("pisati %s exited %d:\n%s", strings.Join(args, " "), r.code, r.stderr)
	}
	return r
}

// mainKeyGenerated is the warning Pisati writes once, as it makes the
// main key on the data volume.
const mainKeyGenerated = "main key generated on the data volume"

// migrate migrates the database of s, then runs an account command as the
// first one after pisati migrate alone: it makes the main key on the data
// volume, under the state directory's lock, as it needs the key the
// security log is chained under, and warns of it once. So a test's next
// commands start where they would beside a pisati serve that has run.
func (s *site) migrate(t *testing.T) {
	t.Helper()
	s.mustRun(t, "migrate")
	r := s.mustRun(t, "user", "list")
	if logged := s.recordsOf(t, r); len(logged) != 1 || logged[0]["msg"] != mainKeyGenerated {
		t.Fatalf("the first account command after pisati migrate logged %v, want the one warning %q", logged,
			mainKeyGenerated)
	}
}

// servedOnce makes the pepper of the site s, migrated, as pisati serve's
// first start makes it, under the main key on the data volume, so that
// the commands that need serve to have run once work.
func (s *site) servedOnce(t *testing.T) {
	t.Helper()
	withKeyring(t, s, filepath.Join(s.state, "keys", "main.key"), func(db *store.Store, k *crypto.Keyring) {
		if _, err := app.LoadPepper(t.Context(), db, k, rand.Reader); err != nil {
			t.Fatalf("LoadPepper: %v", err)
		}
	})
}

// recordsOf returns the JSON log records r's stderr holds.
func (s *site) recordsOf(t *testing.T, r result) []map[string]any {
	t.Helper()
	var stderr stream
	if _, err := stderr.Write([]byte(r.stderr)); err != nil {
		t.Fatal(err)
	}
	return stderr.records(t)
}

// serving is a pisati serve that a test started.
type serving struct {
	t      *testing.T
	cancel context.CancelFunc
	// halted is closed by halt, as main closes Host.Halt on a second
	// SIGTERM or SIGINT.
	halted chan struct{}
	// done is closed once run has returned code.
	done           chan struct{}
	code           int
	stdout, stderr *stream
}

// stopClock has the serve of s read one time for as long as it runs, so
// that no limiter refills while a test spends it.
func (s *site) stopClock() {
	now := time.Now()
	s.configureServe = func(h *Host) { h.Clock = func() time.Time { return now } }
}

// serve starts pisati serve for s, and returns once its internal listener
// answers /healthz with 200, within 30 s: a CI runner under the race
// detector, with other packages' tests beside it, has taken over 10 s
// for a start that takes 2 s here. It fails the test if serve exits
// first. The test's end stops it, if the test has not.
func (s *site) serve(t *testing.T) *serving {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	h, stdout, stderr := s.host("serve")
	if s.configureServe != nil {
		s.configureServe(&h)
	}
	v := &serving{t: t, cancel: cancel, halted: make(chan struct{}), done: make(chan struct{}), stdout: stdout, stderr: stderr}
	h.Halt = v.halted
	go func() {
		defer close(v.done)
		v.code = run(ctx, h)
	}()
	t.Cleanup(func() { v.stop() })

	healthz := fmt.Sprintf("http://127.0.0.1:%d/healthz", s.internal)
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		select {
		case <-v.done:
			t.Fatalf("pisati serve exited %d before it served:\n%s", v.code, stderr.String())
		default:
		}
		if status, _, err := tryGet(t, healthz); err == nil && status == http.StatusOK {
			return v
		}
	}
	t.Fatalf("pisati serve did not answer %s within 30 s:\n%s", healthz, stderr.String())
	return nil
}

// serveStarting starts pisati serve for s, as serve does, but returns at
// once, without waiting for it to answer: for a test that holds serve in
// its start.
func (s *site) serveStarting(t *testing.T) *serving {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	h, stdout, stderr := s.host("serve")
	v := &serving{t: t, cancel: cancel, halted: make(chan struct{}), done: make(chan struct{}), stdout: stdout, stderr: stderr}
	h.Halt = v.halted
	go func() {
		defer close(v.done)
		v.code = run(ctx, h)
	}()
	t.Cleanup(func() { v.stop() })
	return v
}

// stop cancels serve's context, as SIGTERM does, and returns its exit
// code. Calling it again returns the same.
func (v *serving) stop() int {
	v.cancel()
	return v.wait()
}

// halt closes Host.Halt, as a second SIGTERM or SIGINT does.
func (v *serving) halt() {
	close(v.halted)
}

// wait waits for serve to return, and returns its exit code.
func (v *serving) wait() int {
	select {
	case <-v.done:
		return v.code
	case <-time.After(20 * time.Second):
		v.t.Errorf("pisati serve did not stop within 20 s")
		return -1
	}
}

// holdPorts listens on both of s's ports itself until the test ends, so
// that a serve which opened a listener before it refused to start would
// fail on the port instead, with another message.
func holdPorts(t *testing.T, s *site) {
	t.Helper()
	var lc net.ListenConfig
	for _, port := range []int{s.public, s.internal} {
		ln, err := lc.Listen(t.Context(), "tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := ln.Close(); err != nil {
				t.Error(err)
			}
		})
	}
}

// client is the client the tests send their requests with. It keeps no
// connection open between requests, which goleak would see. A request
// that sends Expect: 100-continue waits for the server's answer before
// its body, for as long as the client waits for any answer.
var client = &http.Client{
	Transport: &http.Transport{DisableKeepAlives: true, ExpectContinueTimeout: 5 * time.Second},
	Timeout:   5 * time.Second,
}

// tryGet sends GET url, and returns the status and body, or an error when
// there was no answer.
func tryGet(t *testing.T, url string) (int, string, error) {
	t.Helper()
	return send(t, http.MethodGet, url)
}

// send sends a request of method to url, and returns the status and body,
// or an error when there was no answer.
func send(t *testing.T, method, url string) (int, string, error) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, url, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, "", err
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err := errors.Join(err, resp.Body.Close()); err != nil {
		return 0, "", err
	}
	return resp.StatusCode, string(body), nil
}

// get sends a request of method to url, failing the test when there was
// no answer, and returns the status and body.
func get(t *testing.T, method, url string) (int, string) {
	t.Helper()
	status, body, err := send(t, method, url)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	return status, body
}

// stateDir returns dir as a state directory, failing the test unless it is
// an absolute, clean path.
func stateDir(t *testing.T, dir string) config.StateDir {
	t.Helper()
	d, err := config.ParseStateDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// withStore opens the database in the state directory state, beside any
// Pisati that has it open, runs f on it, and closes it again, so that a
// Pisati that stops after is the last to close it.
func withStore(t *testing.T, state string, f func(db *store.Store)) {
	t.Helper()
	db, err := store.Open(t.Context(), store.DatabasePath(stateDir(t, state)))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()
	f(db)
}

// overwrite writes b over every byte of the file at path from the offset
// from on, in place: the file keeps its size, and stays the file a
// readFile returns the file at path, read through its directory, as
// overwrite opens it.
func readFile(t *testing.T, path string) []byte {
	t.Helper()
	dir, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	b, err := dir.ReadFile(filepath.Base(path))
	if err := errors.Join(err, dir.Close()); err != nil {
		t.Fatal(err)
	}
	return b
}

// putBack writes b over the file at path from its start, as overwrite
// writes, to put back what readFile read before.
func putBack(t *testing.T, path string, b []byte) {
	t.Helper()
	dir, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	f, err := dir.OpenFile(filepath.Base(path), os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(errors.Join(err, dir.Close()))
	}
	_, err = f.WriteAt(b, 0)
	if err := errors.Join(err, f.Close(), dir.Close()); err != nil {
		t.Fatal(err)
	}
}

// running Pisati has open.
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

// count returns the one integer query returns from db.
func count(t *testing.T, db *store.Store, query string, args ...any) int {
	t.Helper()
	var n int
	if err := db.DB().QueryRowContext(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

// within polls cond every 20 ms until it holds, failing the test with what
// if it does not within 10 s.
func within(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("%s: not within 10 s", what)
}

// writeKeyFile writes a new main key, 32 bytes from crypto/rand in
// standard base64, to a file named name in dir, mode 0600, and returns its
// path. Every key is made as the test runs, so none is in the source.
func writeKeyFile(t *testing.T, dir, name string) string {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(base64.StdEncoding.EncodeToString(key)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// withUmask sets the process's umask to 022, the usual one, until the
// test ends.
func withUmask(t *testing.T) {
	t.Helper()
	old := syscall.Umask(0o022)
	t.Cleanup(func() { syscall.Umask(old) })
}

// mustOwnerOnly fails the test unless every file and directory under the
// state directory state, but the directory itself, is for its owner
// alone, and the files Pisati keeps there are all present.
func mustOwnerOnly(t *testing.T, state string, want ...string) {
	t.Helper()
	seen := map[string]bool{}
	if err := filepath.WalkDir(state, func(path string, d os.DirEntry, err error) error {
		if err != nil || path == state {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(state, path)
		if err != nil {
			return err
		}
		seen[rel] = true
		if perm := info.Mode().Perm(); perm&0o077 != 0 {
			t.Errorf("%s has mode %04o, want no access for its group or others", rel, perm)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, name := range want {
		if !seen[name] {
			t.Errorf("%s is not in the state directory, which holds %v", name, slices.Sorted(maps.Keys(seen)))
		}
	}
}

// holdWriteLock takes the database's write lock at state, in a
// transaction of its own, and keeps it until the function it returns is
// called, which waits for the transaction to end. A Pisati command that
// writes waits for it, up to SQLite's busy timeout.
func holdWriteLock(t *testing.T, state string) (release func()) {
	t.Helper()
	db, err := store.Open(t.Context(), store.DatabasePath(stateDir(t, state)))
	if err != nil {
		t.Fatal(err)
	}
	held, unhold, ended := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		ended <- db.InTx(context.WithoutCancel(t.Context()), func(*storedb.Queries) error {
			close(held)
			<-unhold
			return nil
		})
	}()
	<-held
	release = sync.OnceFunc(func() {
		close(unhold)
		if err := errors.Join(<-ended, db.Close()); err != nil {
			t.Error(err)
		}
	})
	// Released at the test's end too, should the test stop before it
	// releases it itself.
	t.Cleanup(release)
	return release
}

// holdReadLock holds a lock on the database at state, in a connection of
// its own, that keeps every other connection from reading it, until the
// test calls release or ends. Opening the database waits for it, for up
// to the store's busy timeout.
func holdReadLock(t *testing.T, state string) (release func()) {
	t.Helper()
	db, err := store.Open(t.Context(), store.DatabasePath(stateDir(t, state)))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.WithoutCancel(t.Context())
	conn, err := db.DB().Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// In WAL mode, a connection in exclusive locking mode holds the
	// database's locks from its first exclusive transaction until it
	// closes.
	for _, stmt := range []string{"PRAGMA locking_mode = EXCLUSIVE", "BEGIN EXCLUSIVE", "COMMIT"} {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	release = sync.OnceFunc(func() {
		if err := errors.Join(conn.Close(), db.Close()); err != nil {
			t.Error(err)
		}
	})
	t.Cleanup(release)
	return release
}

// expiredSession stores a session in the database at state that expired a
// minute ago, and returns its ID's hash.
func expiredSession(t *testing.T, state string) []byte {
	t.Helper()
	return storeSession(t, state, time.Now().Add(-time.Hour), time.Now().Add(-time.Minute))
}

// storeSession stores a session in the database at state, made and last
// seen at seen and expiring at expires, of the account with the ID 1,
// which it stores first when there is none, and returns its ID's hash.
func storeSession(t *testing.T, state string, seen, expires time.Time) []byte {
	t.Helper()
	id := make([]byte, 32)
	if _, err := rand.Read(id); err != nil {
		t.Fatal(err)
	}
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	public, err := account.NewPublicID(b)
	if err != nil {
		t.Fatal(err)
	}
	withStore(t, state, func(db *store.Store) {
		if _, err := db.DB().ExecContext(t.Context(), `
			INSERT OR IGNORE INTO users (id, public_id, username, role, state, origin, webauthn_handle, created_at)
			VALUES (1, ?, 'sessions-owner', 'user', 'active', 'cli', ?, 1)`, public.String(), id); err != nil {
			t.Fatal(err)
		}
		if err := db.Queries().InsertSession(t.Context(), storedb.InsertSessionParams{
			PublicID: public.String(), IDHash: id, UserID: 1, Method: "passkey", RoleSeen: "user",
			AgentBrowser: "firefox", AgentSystem: "linux", SignedInAt: seen.UnixMilli(), CreatedAt: seen.UnixMilli(),
			LastSeenAt: seen.UnixMilli(), ExpiresAt: expires.UnixMilli(),
		}); err != nil {
			t.Fatal(err)
		}
	})
	return id
}

// makeAccount makes the account name, with role r and in state st, in the
// database of the site s, as pisati user create will, its security log
// chained under the database's own key, as the commands load it, and
// returns it.
func makeAccount(t *testing.T, s *site, name string, r account.Role, st account.State) account.Account {
	t.Helper()
	var made account.Account
	withStore(t, s.state, func(db *store.Store) {
		h, _, _ := s.host()
		cfg, creds, err := loadConfig(t.Context(), h)
		if err != nil {
			t.Fatal(err)
		}
		state, err := useCases(t.Context(), h, db, cfg, creds, queuesNone)
		if err != nil {
			t.Fatal(err)
		}
		u, err := account.ParseUsername(name)
		if err != nil {
			t.Fatal(err)
		}
		made, err = state.accounts.Create(t.Context(), app.ActorOperatorCLI, app.NewAccount{Username: u, Role: r, State: st, Origin: app.OriginCLI})
		if err != nil {
			t.Fatalf("Create(%s): %v", name, err)
		}
	})
	return made
}

// query returns the one integer query returns from the database of the
// state directory state.
func query(t *testing.T, state, q string, args ...any) int {
	t.Helper()
	var n int
	withStore(t, state, func(db *store.Store) { n = count(t, db, q, args...) })
	return n
}

// execIn runs q on the database of the state directory state.
func execIn(t *testing.T, state, q string, args ...any) {
	t.Helper()
	withStore(t, state, func(db *store.Store) {
		if _, err := db.DB().ExecContext(t.Context(), q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	})
}
