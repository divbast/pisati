// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/gopher"
	"github.com/pisati-platform/pisati/internal/gopher/gopherserver"
	"github.com/pisati-platform/pisati/internal/gopher/gophertest"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// gopherContact is the contact every Gopher test site gives.
const gopherContact = "ops@example.org"

// newGopherSite returns a site as newSite does, with Gopher on at a port
// of its own, the third of three drawn together, so that no two of its
// listeners are given one port: readers are told to connect to that port
// at 127.0.0.1. It returns the site and the Gopher port.
func newGopherSite(t *testing.T) (*site, int) {
	t.Helper()
	ports := freePorts(t, 3)
	s := newSite(t)
	s.public, s.internal = ports[0], ports[1]
	s.env["PISATI_SERVER_BASE_URL"] = fmt.Sprintf("http://localhost:%d", s.public)
	s.env["PISATI_SERVER_LISTEN"] = fmt.Sprintf("127.0.0.1:%d", s.public)
	s.env["PISATI_SERVER_INTERNAL_LISTEN"] = fmt.Sprintf("127.0.0.1:%d", s.internal)
	s.env["PISATI_GOPHER_LISTEN"] = fmt.Sprintf("127.0.0.1:%d", ports[2])
	s.env["PISATI_GOPHER_HOST"] = "127.0.0.1"
	s.env["PISATI_GOPHER_PORT"] = strconv.Itoa(ports[2])
	s.env["PISATI_GOPHER_CONTACT"] = gopherContact
	return s, ports[2]
}

// gopherPosts adds what indexedPost adds to s, with the post's slug,
// which a post is looked up by.
func gopherPosts(t *testing.T, s *site) {
	t.Helper()
	indexedPost(t, s)
	slugs(t, s)
}

// slugs gives every post of s without a slug row its slug, as current.
func slugs(t *testing.T, s *site) {
	t.Helper()
	execIn(t, s.state, `INSERT INTO post_slugs (blog_id, slug, post_id, current, made_at)
		SELECT blog_id, slug, id, 1, 1 FROM posts WHERE id NOT IN (SELECT post_id FROM post_slugs)`)
}

// gopherAddr returns where s's Gopher listener is, at port.
func gopherAddr(port int) string {
	return fmt.Sprintf("127.0.0.1:%d", port)
}

// ask sends line to the Gopher server at port, and returns the whole
// answer, failing the test when there is none within 10 s.
func ask(t *testing.T, port int, line string) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	b, err := gophertest.Ask(ctx, gopherAddr(port), line)
	if err != nil {
		t.Fatalf("ask %q: %v", line, err)
	}
	return b
}

// scrapeMetrics returns what the internal listener of s serves at
// /metrics.
func scrapeMetrics(t *testing.T, s *site) string {
	t.Helper()
	status, body := get(t, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/metrics", s.internal))
	if status != http.StatusOK {
		t.Fatalf("GET /metrics = %d", status)
	}
	return body
}

// metric returns the value of the one series named name in text, the
// Prometheus text format, whose labels include labels, and whether
// there is one.
func metric(text, name string, labels ...string) (string, bool) {
	var found []string
	for line := range strings.Lines(text) {
		rest, ok := strings.CutPrefix(strings.TrimSuffix(line, "\n"), name)
		if !ok || (rest[0] != '{' && rest[0] != ' ') {
			continue
		}
		set, value, _ := strings.Cut(rest, " ")
		if !holdsLabels(set, labels) {
			continue
		}
		found = append(found, value)
	}
	if len(found) != 1 {
		return "", false
	}
	return found[0], true
}

// holdsLabels reports whether set, a series' labels in braces, holds
// each of labels, written as k="v".
func holdsLabels(set string, labels []string) bool {
	for _, l := range labels {
		if !strings.Contains(set, l) {
			return false
		}
	}
	return true
}

func TestNoGopherListenerByDefault(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	v := s.serve(t)
	if code := v.stop(); code != 0 {
		t.Fatalf("serve exited %d:\n%s", code, v.stderr.String())
	}
	if off := v.stdout.logged(t, "gopher is off: no gopher section is set"); len(off) != 1 || off[0]["level"] != "INFO" {
		t.Errorf("serve logged %v, want one record that Gopher is off", off)
	}
	if on := v.stdout.logged(t, "gopher is on"); len(on) != 0 {
		t.Errorf("serve logged %v, want no record that Gopher is on", on)
	}
	started := v.stdout.logged(t, "serving started")
	if len(started) != 1 {
		t.Fatalf("serve logged %v, want one record that it started serving", started)
	}
	if _, ok := started[0]["gopher"]; ok {
		t.Errorf("serve started serving %v, want no Gopher listener", started[0])
	}
}

func TestServesGopher(t *testing.T) {
	testtier.Slow(t)
	s, port := newGopherSite(t)
	gopherPosts(t, s)
	v := s.serve(t)

	on := v.stdout.logged(t, "gopher is on")
	if len(on) != 1 || on[0]["listen"] != gopherAddr(port) || on[0]["host"] != "127.0.0.1" || on[0]["port"] != float64(port) {
		t.Errorf("serve logged %v, want one record that Gopher is on, at %s, for 127.0.0.1 port %d", on, gopherAddr(port), port)
	}
	if started := v.stdout.logged(t, "serving started"); len(started) != 1 || started[0]["gopher"] != gopherAddr(port) {
		t.Errorf("serve logged %v, want one record that it started serving, naming the Gopher listener", started)
	}

	top, err := gophertest.ReadMenu(ask(t, port, ""))
	if err != nil {
		t.Fatalf("the top menu: %v", err)
	}
	if !slices.ContainsFunc(top, func(l gophertest.Line) bool { return l.Type == 'h' }) {
		t.Errorf("the top menu %v has no link to the website", top)
	}
	blogMenu, err := gophertest.ReadMenu(ask(t, port, "/pat/"))
	if err != nil {
		t.Fatalf("the blog's menu: %v", err)
	}
	if !slices.ContainsFunc(blogMenu, func(l gophertest.Line) bool { return l.Selector == "/pat/p" && l.Type == '0' }) {
		t.Errorf("the blog's menu %v lists no post p", blogMenu)
	}
	for _, l := range slices.Concat(top, blogMenu) {
		if l.Host != "127.0.0.1" || l.Port != port {
			t.Errorf("the menu line %v is not at 127.0.0.1 port %d", l, port)
		}
	}
	text, err := gophertest.ReadText(ask(t, port, "/pat/p"))
	if err != nil {
		t.Fatalf("the post: %v", err)
	}
	if !strings.Contains(text, "We watched the "+indexedWord+" run.") {
		t.Errorf("the post is %q, want its text", text)
	}
	plus, err := gophertest.ReadPlus(ask(t, port, "/pat/p\t+"))
	if err != nil || plus.Failed {
		t.Fatalf("the post over Gopher+: %v, %+v", err, plus)
	}
	if text, err := plus.Text(); err != nil || !strings.Contains(text, indexedWord) {
		t.Errorf("the post over Gopher+ is %q (%v), want its text", text, err)
	}
	hits, err := gophertest.ReadMenu(ask(t, port, "/pat/search\t"+indexedWord))
	if err != nil {
		t.Fatalf("the search: %v", err)
	}
	if !slices.ContainsFunc(hits, func(l gophertest.Line) bool { return l.Selector == "/pat/p" }) {
		t.Errorf("the search for %s found %v, want the post", indexedWord, hits)
	}
	if code := v.stop(); code != 0 {
		t.Errorf("serve exited %d:\n%s", code, v.stderr.String())
	}
}

func TestGopherAddressConflicts(t *testing.T) {
	testtier.Slow(t)
	const gopherSetting = "gopher.listen (PISATI_GOPHER_LISTEN)"
	for _, tc := range []struct {
		name, other, setting string
		// listen is gopher.listen, with %d for the other's port.
		listen string
		// want is what the line holds, with %[1]s for the other's address,
		// %[2]s for gopher.listen and %[3]d for the port.
		want []string
	}{
		{
			"the public listener's address", "PISATI_SERVER_LISTEN", "server.listen (PISATI_SERVER_LISTEN)", "127.0.0.1:%d",
			[]string{"pisati: server.listen (PISATI_SERVER_LISTEN) and " + gopherSetting + " are both %[1]s. Pisati needs " +
				"a different address for each. Set one of them to another port."},
		},
		{
			"the internal listener's address", "PISATI_SERVER_INTERNAL_LISTEN",
			"server.internal_listen (PISATI_SERVER_INTERNAL_LISTEN)", "127.0.0.1:%d",
			[]string{"pisati: server.internal_listen (PISATI_SERVER_INTERNAL_LISTEN) and " + gopherSetting + " are both " +
				"%[1]s. Pisati needs a different address for each. Set one of them to another port."},
		},
		{
			"every address, on the public listener's port", "PISATI_SERVER_LISTEN", "server.listen (PISATI_SERVER_LISTEN)", ":%d",
			[]string{
				"pisati: server.listen (PISATI_SERVER_LISTEN) is %[1]s and " + gopherSetting + " is %[2]s, both on port %[3]d.",
				"%[2]s stands for every address of this machine.", "Set one of them to another port.",
			},
		},
		{
			"every address, on the internal listener's port", "PISATI_SERVER_INTERNAL_LISTEN",
			"server.internal_listen (PISATI_SERVER_INTERNAL_LISTEN)", "[::]:%d",
			[]string{
				"pisati: server.internal_listen (PISATI_SERVER_INTERNAL_LISTEN) is %[1]s and " + gopherSetting + " is " +
					"%[2]s, both on port %[3]d.", "%[2]s stands for every address of this machine.",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newGopherSite(t)
			other := s.env[tc.other]
			_, p, err := net.SplitHostPort(other)
			if err != nil {
				t.Fatal(err)
			}
			port, err := strconv.Atoi(p)
			if err != nil {
				t.Fatal(err)
			}
			listen := fmt.Sprintf(tc.listen, port)
			s.env["PISATI_GOPHER_LISTEN"] = listen
			r := s.run(t, "serve")
			want := make([]string, 0, len(tc.want))
			for _, w := range tc.want {
				if strings.Contains(w, "%") {
					w = fmt.Sprintf(w, other, listen, port)
				}
				want = append(want, w)
			}
			if r.code != 1 || !holdsAll(r.line(t), want) {
				t.Errorf("serve = %d, %q; want 1, and one line holding each of %q", r.code, r.stderr, want)
			}
			mustNotHaveStarted(t, r)
		})
	}
}

func TestGopherPortInUse(t *testing.T) {
	testtier.Slow(t)
	s, port := newGopherSite(t)
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "tcp", gopherAddr(port))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := ln.Close(); err != nil {
			t.Error(err)
		}
	})
	r := s.run(t, "serve")
	want := fmt.Sprintf("pisati: Pisati cannot listen on 127.0.0.1:%d, the address that gopher.listen (PISATI_GOPHER_LISTEN) "+
		"sets, because another process already uses it. Stop that process, or set gopher.listen (PISATI_GOPHER_LISTEN) to "+
		"another address.", port)
	if got := r.lines(t); r.code != 1 || !slices.Equal(got, []string{want}) {
		t.Errorf("serve with the Gopher port taken = %d, %q; want 1 and %q", r.code, got, want)
	}
	if strings.Contains(r.stdout, "gopher is on") {
		t.Errorf("serve logged that Gopher is on, though it could not listen:\n%s", r.stdout)
	}
	mustNotHaveStarted(t, r)
}

// longPost adds the post long to pat's blog, which gopherPosts made: a
// text near the longest a post may be, 256 KiB.
func longPost(t *testing.T, s *site) {
	t.Helper()
	para := strings.Repeat("The tide came in over the flats and went out again. ", 40)
	body := strings.Repeat(para+"\n\n", 115)
	html := strings.Repeat("<p>"+para+"</p>\n", 115)
	execIn(t, s.state, `INSERT INTO posts (public_id, blog_id, kind, state, slug, lang, dir, first_public_at,
		writer_date, created_at, updated_at)
		VALUES (?, (SELECT id FROM blogs WHERE name = 'pat'), 'post', 'published', 'long', 'en', 'auto', 2000, 2000, 2, 2)`,
		publicID(t, 3))
	execIn(t, s.state, `INSERT INTO revisions (post_id, number, role, title, body, font, lang, dir, saved_at, html,
		summary, display_title, tags, needs_maths, needs_code, needs_styles, signature_hidden, maths_failed,
		renderer_version, renderer_fingerprint, rendered_role, render_stamp)
		VALUES ((SELECT id FROM posts WHERE slug = 'long'), 1, 'public', 'Tides', ?, 'serif', 'en', 'auto', 2, ?,
		'The tide came in.', 'Tides', '[]', 0, 0, 0, 0, 0, ?, '', 'user', '')`, body, html, render.CurrentVersion)
	slugs(t, s)
}

func TestStopsWithGopherReaderOpen(t *testing.T) {
	testtier.Slow(t)
	s, port := newGopherSite(t)
	gopherPosts(t, s)
	longPost(t, s)
	// The server sets each connection's deadlines from serve's clock: an
	// hour ahead while the reader connects, so that the reader is still
	// connected when the stop begins.
	var ahead atomic.Int64
	s.clock = func() time.Time { return time.Now().Add(time.Duration(ahead.Load())) }
	v := s.serve(t)

	// A reader that asks for the long post and reads nothing of it. The
	// system decides how much of the answer the sockets hold, so this
	// checks only that serve stops in time with the reader connected.
	// TestShutdownGopherAtDeadline checks that the stop deadline cuts an
	// exchange still under way.
	ahead.Store(int64(time.Hour))
	var d net.Dialer
	reader, err := d.DialContext(t.Context(), "tcp", gopherAddr(port))
	if err != nil {
		t.Fatal(err)
	}
	defer closeAndSettle(t, reader)
	if _, err := io.WriteString(reader, "/pat/long\r\n"); err != nil {
		t.Fatal(err)
	}
	within(t, "the reader is connected", func() bool {
		v, _ := metric(scrapeMetrics(t, s), "pisati_gopher_connections")
		return v == "1"
	})
	ahead.Store(0)

	stopping := time.Now()
	code := v.stop()
	took := time.Since(stopping)
	if code != 0 {
		t.Errorf("serve exited %d with a reader open, want 0:\n%s", code, v.stderr.String())
	}
	if took >= drain+time.Second {
		t.Errorf("serve took %v to stop with a reader open, want under %v", took, drain+time.Second)
	}
}

// errClose is a closeFailer's error.
var errClose = errors.New("close refused")

// closeFailer is a listener that closes, and reports that it did not.
type closeFailer struct{ net.Listener }

func (l closeFailer) Close() error { return errors.Join(l.Listener.Close(), errClose) }

// TestShutdownGopherAtDeadline: a stop whose deadline has passed cuts the
// exchange under way and warns of it, which is no failure; a listener that
// did not close is one still.
func TestShutdownGopherAtDeadline(t *testing.T) {
	t.Run("the listener closes", func(t *testing.T) {
		if err := stopGopherLate(t, func(ln net.Listener) net.Listener { return ln }); err != nil {
			t.Errorf("shutdownGopher = %v, want nil when the deadline cuts an exchange", err)
		}
	})
	t.Run("the listener does not close", func(t *testing.T) {
		err := stopGopherLate(t, func(ln net.Listener) net.Listener { return closeFailer{ln} })
		if !errors.Is(err, errClose) || errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("shutdownGopher = %v, want the listener's error alone", err)
		}
	})
}

// stopGopherLate serves on a listener wrap returns, and stops with an
// exchange under way and the deadline passed. It checks the warning, and
// returns what shutdownGopher does.
func stopGopherLate(t *testing.T, wrap func(net.Listener) net.Listener) error {
	t.Helper()
	serving := make(chan struct{})
	srv, err := gopherserver.New(gopherserver.Options{
		Handler: gopherFunc(func(ctx context.Context, _ gopher.Request) gopher.Answer {
			close(serving)
			<-ctx.Done()
			return gopher.Text{Body: "late\n"}
		}),
		Observer:        quietObserver{},
		Contact:         gopherContact,
		Messages:        gopherserver.Messages{Malformed: "malformed", Data: "data", Fault: "fault"},
		MaxConns:        1,
		MaxRequestBytes: 64,
		RequestTimeout:  time.Minute,
		ExchangeTimeout: time.Minute,
		Now:             time.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(wrap(ln)) }()
	var d net.Dialer
	conn, err := d.DialContext(t.Context(), "tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer closeAndSettle(t, conn)
	if _, err := io.WriteString(conn, "/a\r\n"); err != nil {
		t.Fatal(err)
	}
	<-serving

	// The deadline has passed: the exchange under way is cut at once.
	ctx, cancel := context.WithDeadline(t.Context(), time.Now())
	defer cancel()
	var logged strings.Builder
	stopped := shutdownGopher(ctx, srv, slog.New(slog.NewJSONHandler(&logged, nil)))
	if err := <-served; err != nil {
		t.Errorf("Serve = %v, want nil", err)
	}
	want := `"msg":"connections still open at the stop deadline were closed","listener":"gopher.listen (PISATI_GOPHER_LISTEN)","waited":"8s"`
	if !strings.Contains(logged.String(), want) {
		t.Errorf("shutdownGopher logged %q, want one record of the Gopher listener's connections closed after 8 s", logged.String())
	}
	return stopped
}

// gopherFunc is a gopherserver.Handler made of a function.
type gopherFunc func(ctx context.Context, r gopher.Request) gopher.Answer

func (f gopherFunc) ServeGopher(ctx context.Context, r gopher.Request) gopher.Answer {
	return f(ctx, r)
}

// quietObserver is a gopherserver.Observer that keeps nothing.
type quietObserver struct{}

func (quietObserver) Opened()                                     {}
func (quietObserver) Closed()                                     {}
func (quietObserver) Refused()                                    {}
func (quietObserver) Done(context.Context, gopherserver.Exchange) {}
func (quietObserver) AcceptFailed(error, time.Duration)           {}

// otlpCollector is a stand-in OTLP/HTTP collector: it keeps the body of
// every export serve sends it.
type otlpCollector struct {
	mu     sync.Mutex
	bodies [][]byte
}

func (c *otlpCollector) ServeHTTP(_ http.ResponseWriter, r *http.Request) {
	b, err := io.ReadAll(r.Body)
	if err != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.bodies = append(c.bodies, b)
}

// sent returns every export's body, joined, and how many there were.
func (c *otlpCollector) sent() (string, int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var all strings.Builder
	for _, b := range c.bodies {
		all.Write(b)
	}
	return all.String(), len(c.bodies)
}

func TestSearchWordsNeverRecorded(t *testing.T) {
	testtier.Slow(t)
	const marker = "quokkamarkerzx"
	collector := &otlpCollector{}
	srv := httptest.NewServer(collector)
	t.Cleanup(srv.Close)
	s, port := newGopherSite(t)
	s.env["PISATI_TELEMETRY_OTLP_ENDPOINT"] = srv.URL
	s.env["PISATI_LOG_LEVEL"] = "debug"
	gopherPosts(t, s)
	v := s.serve(t)

	lines := []string{
		"/pat/search\t" + marker,
		"/pat/search\t" + marker + "\t+",
		"/read/search\t" + marker + "\t$",
		// A NUL makes the request one the server cannot read.
		"/pat/search\t" + marker + "\x00",
	}
	for _, line := range lines {
		if !strings.Contains(line, marker) {
			t.Fatalf("the request %q holds no marker, so the test proves nothing", line)
		}
		if len(ask(t, port, line)) == 0 {
			t.Errorf("the request %q got no answer", line)
		}
	}
	// A page, so that the traces hold a request's span.
	get(t, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/", s.public))
	within(t, "every request is logged", func() bool {
		return len(v.stdout.logged(t, "gopher request answered")) == len(lines)
	})
	if n := strings.Count(scrapeMetrics(t, s), marker); n != 0 {
		t.Errorf("/metrics holds the search words %d times, want 0", n)
	}
	if code := v.stop(); code != 0 {
		t.Fatalf("serve exited %d:\n%s", code, v.stderr.String())
	}
	if n := strings.Count(v.stdout.String()+v.stderr.String(), marker); n != 0 {
		t.Errorf("the log holds the search words %d times, want 0", n)
	}
	traces, exports := collector.sent()
	if exports == 0 {
		t.Fatal("serve sent no traces, so the test proves nothing of them")
	}
	if n := strings.Count(traces, marker); n != 0 {
		t.Errorf("the traces hold the search words %d times, want 0", n)
	}
	if malformed := v.stdout.logged(t, "gopher request answered"); !slices.ContainsFunc(malformed, func(r map[string]any) bool {
		_, named := r["selector"]
		return r["outcome"] == "malformed" && !named
	}) {
		t.Errorf("serve logged %v, want the malformed request without a selector", malformed)
	}
}

func TestGopherMetrics(t *testing.T) {
	testtier.Slow(t)
	s, port := newGopherSite(t)
	gopherPosts(t, s)
	v := s.serve(t)
	ask(t, port, "")
	ask(t, port, "/pat/p")
	ask(t, port, "/pat/p\t+")
	ask(t, port, "/pat/p\x00")
	// Closed is told after each answer ends.
	within(t, "every connection is closed", func() bool {
		v, _ := metric(scrapeMetrics(t, s), "pisati_gopher_connections")
		return v == "0"
	})
	text := scrapeMetrics(t, s)
	for _, tc := range []struct {
		name   string
		labels []string
		want   string
	}{
		{"pisati_gopher_requests_total", []string{`kind="menu"`, `outcome="answered"`}, "1"},
		{"pisati_gopher_requests_total", []string{`kind="post"`, `outcome="answered"`}, "2"},
		{"pisati_gopher_requests_total", []string{`kind="none"`, `outcome="malformed"`}, "1"},
		{"pisati_gopher_request_duration_seconds_count", []string{`kind="post"`}, "2"},
	} {
		if got, ok := metric(text, tc.name, tc.labels...); !ok || got != tc.want {
			t.Errorf("%s%v = %q (%t), want %s", tc.name, tc.labels, got, ok, tc.want)
		}
	}
	if code := v.stop(); code != 0 {
		t.Errorf("serve exited %d", code)
	}
}

// The load the Gopher server is held at while the website is asked for
// its pages, and how long each page has: 5 s, which a CI runner under
// the race detector meets. The idle connections hold their slots until the
// test closes them, so that a page that waited for a slot still fails.
const (
	gopherSearchers = 2
	idleGopherConns = gopherMaxConns - gopherSearchers
	gopherAttempts  = 200
	webPages        = 50
	pageWithin      = 5 * time.Second
)

func TestWebsiteAnswersAtGopherCaps(t *testing.T) {
	testtier.Slow(t)
	s, port := newGopherSite(t)
	gopherPosts(t, s)
	// Pages come from addresses of their own, through a trusted proxy, so
	// that no page limiter of one address refuses them.
	s.env["PISATI_SERVER_TRUSTED_PROXIES"] = "127.0.0.1/32"
	s.env["PISATI_SETUP_TOKEN_FILE"] = writeSetupToken(t, setupText(setupSeed), 0o400)
	var ahead atomic.Int64
	s.clock = func() time.Time { return time.Now().Add(time.Duration(ahead.Load())) }
	v := s.serve(t)
	page := fmt.Sprintf("http://127.0.0.1:%d/pat/", s.public)
	if status, _ := get(t, http.MethodGet, page); status != http.StatusOK {
		t.Fatalf("GET %s = %d before any load, want 200", page, status)
	}

	// Connections that send nothing take every slot, and hold them until
	// the test closes them: the server sets their deadlines from serve's
	// clock, an hour ahead while they connect.
	var d net.Dialer
	idle := make([]net.Conn, 0, gopherMaxConns)
	closeIdle := func(n int) {
		for _, c := range idle[:n] {
			if err := c.Close(); err != nil {
				t.Error(err)
			}
		}
		idle = idle[n:]
	}
	defer func() { closeIdle(len(idle)) }()
	open := func(want int) {
		t.Helper()
		within(t, fmt.Sprintf("%d connections are open", want), func() bool {
			v, _ := metric(scrapeMetrics(t, s), "pisati_gopher_connections")
			return v == strconv.Itoa(want)
		})
	}
	ahead.Store(int64(time.Hour))
	for range gopherMaxConns {
		c, err := d.DialContext(t.Context(), "tcp", gopherAddr(port))
		if err != nil {
			t.Fatal(err)
		}
		idle = append(idle, c)
	}
	open(gopherMaxConns)
	ahead.Store(0)

	// One more is refused: closed at once, with nothing sent.
	over, err := d.DialContext(t.Context(), "tcp", gopherAddr(port))
	if err != nil {
		t.Fatal(err)
	}
	if err := over.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if b, err := io.ReadAll(over); err != nil || len(b) != 0 {
		t.Errorf("a connection over the cap read %q, %v; want it closed with nothing sent", b, err)
	}
	if err := over.Close(); err != nil {
		t.Error(err)
	}
	within(t, "the refusal is counted", func() bool {
		v, _ := metric(scrapeMetrics(t, s), "pisati_gopher_refusals_total", `cap="connections"`)
		return v == "1"
	})
	closeIdle(gopherSearchers)
	open(idleGopherConns)

	ctx, stopLoad := context.WithCancel(t.Context())
	var load sync.WaitGroup
	// Searchers that search again as soon as each search ends, in the slots
	// just freed. Two never pass the cap of searches at once: gopherview's
	// own tests check that cap.
	for range gopherSearchers {
		load.Go(func() {
			for ctx.Err() == nil {
				_, _ = gophertest.Ask(ctx, gopherAddr(port), "/pat/search\t"+indexedWord) //nolint:errcheck // the load's own answers prove nothing: a refusal is expected
			}
		})
	}
	for range gopherAttempts {
		load.Go(func() {
			_, _ = gophertest.Ask(ctx, gopherAddr(port), "/pat/search\t"+indexedWord) //nolint:errcheck // most are refused, as the cap should
		})
	}

	var pages sync.WaitGroup
	slow := make(chan string, webPages)
	for i := range webPages {
		pages.Go(func() {
			ctx, cancel := context.WithTimeout(t.Context(), pageWithin)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, page, http.NoBody)
			if err != nil {
				slow <- err.Error()
				return
			}
			req.Header.Set("X-Forwarded-For", fmt.Sprintf("192.0.2.%d", i+1))
			began := time.Now()
			resp, err := client.Do(req)
			if err != nil {
				slow <- err.Error()
				return
			}
			_, rerr := io.Copy(io.Discard, resp.Body)
			if err := resp.Body.Close(); err != nil || rerr != nil {
				slow <- fmt.Sprint(rerr, err)
				return
			}
			if resp.StatusCode != http.StatusOK || time.Since(began) >= pageWithin {
				slow <- fmt.Sprintf("%d after %v", resp.StatusCode, time.Since(began))
			}
		})
	}
	pages.Wait()
	close(slow)
	for why := range slow {
		t.Errorf("a page did not answer 200 within %v while Gopher was at its caps: %s", pageWithin, why)
	}
	stopLoad()
	load.Wait()

	// Closed first, so that the stop does not wait for them.
	closeIdle(len(idle))
	if code := v.stop(); code != 0 {
		t.Errorf("serve exited %d:\n%s", code, v.stderr.String())
	}
}
