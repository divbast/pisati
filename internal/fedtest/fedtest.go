// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package fedtest is a fake fediverse for tests: servers that answer as
// Mastodon and GoToSocial do, with accounts that serve their actors and
// WebFinger, keep an inbox that records each request it is sent and checks
// its signature, and sign what they send. Each account can be told to
// misbehave, one switch at a time, so that a test sees what Pisati does
// with a server that lies or fails.
//
// One TLS server answers for every host of a Fediverse. It listens on no
// socket: Options gives an outbound.Options whose Lookup gives each host
// an address in 11.42.0.0/24, a public range the guard passes, whose
// Connect hands the server one end of an in-memory connection, and whose
// RootCAs trusts the server's certificate. So no port is opened, nothing
// leaves the process, and a test may make a Fediverse inside a synctest
// bubble, where a goroutine blocked on a connection waits durably.
package fedtest

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/activitypub/httpsig"
	"github.com/pisati-platform/pisati/internal/outbound"
)

// window is how far a signature's date may be from the fediverse's clock,
// either way.
const window = time.Hour

// maxBody is the most of a request's body the fediverse reads.
const maxBody = 1 << 20

// Fediverse is a set of fake servers, each a host, answered by one TLS
// server. Make one with New. Its methods are safe for concurrent use.
type Fediverse struct {
	t        testing.TB
	hosts    map[string]netip.Addr
	served   map[netip.Addr]bool
	pool     *x509.CertPool
	listener *pipeListener
	server   *http.Server
	client   *http.Client
	serving  sync.WaitGroup
	handlers sync.WaitGroup
	now      func() time.Time
	// keySource gives the accounts their keys.
	keySource *Keys

	mu       sync.Mutex
	closing  bool
	accounts map[string]*Account // by host, then "/", then user
	keys     map[string]*rsa.PublicKey
	requests []Request
	// heldKeys are the accounts' keys, which go back to keySource once
	// the Fediverse has closed.
	heldKeys []*rsa.PrivateKey
	// held is how many recorded requests are being answered now, and
	// most the most there ever were.
	held int
	most int
}

// Request is a request the fediverse received: its method, its URL as
// https://host/path?query, its body, and its signature: the scheme and the
// key ID it names (zero and "" when it has none that parses), and whether
// it verified with a key the fediverse knows, inside an hour of its clock.
type Request struct {
	Method   string
	URL      string
	Body     []byte
	Scheme   httpsig.Scheme
	KeyID    string
	Verified bool
}

// New returns a fediverse of the servers hosts, each a DNS name, served
// until the test ends, whose accounts each have a key made for them. It
// fails the test when hosts is empty, holds a name twice, holds more than
// 254, or holds a name with a port.
func New(t testing.TB, hosts ...string) *Fediverse {
	t.Helper()
	return newFediverse(t, &Keys{}, hosts)
}

// newFediverse is New, with its accounts' keys from keys.
func newFediverse(t testing.TB, keys *Keys, hosts []string) *Fediverse {
	t.Helper()
	if len(hosts) == 0 || len(hosts) > 254 {
		t.Fatalf("fedtest.New was given %d hosts, want 1 to 254", len(hosts))
	}
	f := &Fediverse{
		t: t, hosts: map[string]netip.Addr{}, served: map[netip.Addr]bool{},
		accounts: map[string]*Account{}, keys: map[string]*rsa.PublicKey{}, keySource: keys,
		// A test fake: the test's clock, which a synctest bubble fakes.
		now: time.Now, //nolint:forbidigo // a fake server for tests reads the clock the test runs on
	}
	for i, h := range hosts {
		h = strings.ToLower(h)
		if h == "" || strings.ContainsAny(h, ":/[]") {
			t.Fatalf("fedtest.New was given the host %q, want a DNS name", h)
		}
		if _, ok := f.hosts[h]; ok {
			t.Fatalf("fedtest.New was given the host %q twice", h)
		}
		a := netip.AddrFrom4([4]byte{11, 42, 0, byte(i + 1)})
		f.hosts[h] = a
		f.served[a] = true
	}
	cert, pool, err := certificate(hosts)
	if err != nil {
		t.Fatalf("fedtest: make the servers' certificate: %v", err)
	}
	f.pool = pool
	f.listener = newPipeListener()
	f.server = &http.Server{
		Handler:           http.HandlerFunc(f.serveHTTP),
		ReadHeaderTimeout: 10 * time.Second,
		ErrorLog:          slog.NewLogLogger(slog.DiscardHandler, slog.LevelError),
	}
	tlsListener := tls.NewListener(f.listener, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
	f.serving.Go(func() {
		if err := f.server.Serve(tlsListener); !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("fedtest: the server stopped: %v", err)
		}
	})
	f.client = &http.Client{
		Transport: &http.Transport{
			DialContext:     f.dialAny,
			TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
		},
		Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	t.Cleanup(f.close)
	return f
}

// close stops the server, waits for its handlers to return, and closes the
// accounts' idle connections.
func (f *Fediverse) close() {
	f.mu.Lock()
	f.closing = true
	f.mu.Unlock()
	// Close closes every connection, which cancels the context of each
	// handler still running, a slow one's among them.
	if err := f.server.Close(); err != nil {
		f.t.Errorf("fedtest: close the server: %v", err)
	}
	f.handlers.Wait()
	f.serving.Wait()
	f.client.CloseIdleConnections()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.keySource.give(f.heldKeys)
	f.heldKeys = nil
}

// certificate returns a certificate for hosts, signed by a new authority,
// and a pool that trusts the authority. Both are valid from 1990 to 2200,
// so that a synctest bubble's clock, which starts in 2000, is inside.
func certificate(hosts []string) (tls.Certificate, *x509.CertPool, error) {
	from, to := time.Date(1990, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2200, 1, 1, 0, 0, 0, 0, time.UTC)
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	ca := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "fedtest authority"},
		NotBefore: from, NotAfter: to, IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	leaf := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "fedtest"}, DNSNames: slices.Clone(hosts),
		NotBefore: from, NotAfter: to, KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leaf, caCert, &leafKey.PublicKey, caKey)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	pool := x509.NewCertPool()
	pool.AddCert(caCert)
	return tls.Certificate{Certificate: [][]byte{leafDER, caDER}, PrivateKey: leafKey}, pool, nil
}

// Options returns o with its Lookup, Connect and RootCAs set to reach the
// fediverse: Lookup gives each host its address, and no other name one;
// Connect reaches the server at port 443 of those addresses, and refuses
// every other address; RootCAs trusts the server's certificate. Its other
// fields are o's.
func (f *Fediverse) Options(o outbound.Options) outbound.Options {
	o.Lookup = f.lookup
	o.Connect = f.connect
	o.RootCAs = f.pool
	return o
}

// lookup returns host's address in the fediverse.
func (f *Fediverse) lookup(_ context.Context, host string) ([]netip.Addr, error) {
	a, ok := f.hosts[strings.ToLower(strings.TrimSuffix(host, "."))]
	if !ok {
		return nil, &net.DNSError{Err: "no such host in the fake fediverse", Name: host, IsNotFound: true}
	}
	return []netip.Addr{a}, nil
}

// connect connects to the server, when to is a host's address at port 443.
func (f *Fediverse) connect(ctx context.Context, _ string, to netip.AddrPort) (net.Conn, error) {
	if !f.served[to.Addr()] || to.Port() != 443 {
		return nil, fmt.Errorf("fedtest: nothing in the fake fediverse answers at %v", to)
	}
	return f.listener.connect(ctx)
}

// dialAny connects the accounts' own client: to the server for a host of
// the fediverse, and over the network for any other, such as a test's
// server on loopback.
func (f *Fediverse) dialAny(ctx context.Context, network, address string) (net.Conn, error) {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	if _, ok := f.hosts[strings.ToLower(host)]; ok {
		return f.listener.connect(ctx)
	}
	var d net.Dialer
	return d.DialContext(ctx, network, address)
}

// Know tells the fediverse the public key at keyID, so that requests
// signed with it verify: a key of a server outside the fediverse, such as
// Pisati's. The fediverse knows its accounts' keys already.
func (f *Fediverse) Know(keyID string, key *rsa.PublicKey) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.keys[keyID] = key
}

// keyAt returns the key at keyID: one the test told of, or an account's.
func (f *Fediverse) keyAt(keyID string) *rsa.PublicKey {
	f.mu.Lock()
	k, ok := f.keys[keyID]
	accounts := make([]*Account, 0, len(f.accounts))
	for _, a := range f.accounts {
		accounts = append(accounts, a)
	}
	f.mu.Unlock()
	if ok {
		return k
	}
	for _, a := range accounts {
		if a.KeyID() == keyID {
			return a.PublicKey()
		}
	}
	return nil
}

// Requests returns every request the fediverse received, in order.
func (f *Fediverse) Requests() []Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return cloneRequests(f.requests)
}

// MostAtOnce returns the most requests the fediverse was answering at
// once: each counts from when it is recorded until its answer begins, so
// before its client can read any of it.
func (f *Fediverse) MostAtOnce() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.most
}

// cloneRequests returns a copy of rs, bodies and all.
func cloneRequests(rs []Request) []Request {
	out := slices.Clone(rs)
	for i := range out {
		out[i].Body = bytes.Clone(out[i].Body)
	}
	return out
}

// serveHTTP records the request, then answers it as the host's server.
func (f *Fediverse) serveHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	if f.closing {
		f.mu.Unlock()
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	f.handlers.Add(1)
	f.mu.Unlock()
	defer f.handlers.Done()

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}
	host := strings.ToLower(r.Host)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	rec := f.check(r, host, body)
	f.mu.Lock()
	f.requests = append(f.requests, rec)
	f.held++
	f.most = max(f.most, f.held)
	f.mu.Unlock()
	aw := &answering{ResponseWriter: w, end: func() {
		f.mu.Lock()
		f.held--
		f.mu.Unlock()
	}}
	defer aw.ended()
	w = aw

	switch {
	case r.URL.Path == "/.well-known/webfinger" && r.Method == http.MethodGet:
		f.webfinger(w, r, host)
	case r.URL.Path == "/inbox" && r.Method == http.MethodPost:
		answerInbox(w, rec, 0)
	case strings.HasPrefix(r.URL.Path, "/users/"):
		user, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/users/"), "/")
		a, ok := f.account(host, user)
		if !ok {
			http.NotFound(w, r)
			return
		}
		a.serve(w, r, rest, rec)
	default:
		http.NotFound(w, r)
	}
}

// answering is the ResponseWriter of a recorded request: end runs once,
// when the answer begins or the handler returns, whichever is first.
type answering struct {
	http.ResponseWriter
	end  func()
	once sync.Once
}

func (a *answering) ended() { a.once.Do(a.end) }

func (a *answering) WriteHeader(code int) {
	a.ended()
	a.ResponseWriter.WriteHeader(code)
}

func (a *answering) Write(b []byte) (int, error) {
	a.ended()
	return a.ResponseWriter.Write(b)
}

// Unwrap returns the ResponseWriter a wraps, for http.ResponseController.
func (a *answering) Unwrap() http.ResponseWriter { return a.ResponseWriter }

// check reads r's signature and verifies it, and returns r as a Request.
func (f *Fediverse) check(r *http.Request, host string, body []byte) Request {
	target := &url.URL{Scheme: "https", Host: host, Path: r.URL.Path, RawPath: r.URL.RawPath, RawQuery: r.URL.RawQuery}
	rec := Request{Method: r.Method, URL: target.String(), Body: body}
	hr := httpsig.Request{Method: r.Method, Target: target, Header: r.Header}
	sig, err := httpsig.Parse(hr)
	if err != nil {
		return rec
	}
	rec.Scheme, rec.KeyID = sig.Scheme(), sig.KeyID()
	if key := f.keyAt(sig.KeyID()); key != nil {
		rec.Verified = sig.Verify(hr, body, key, f.now(), httpsig.Window{Past: window, Future: window}) == nil
	}
	return rec
}

// answerInbox answers a POST to an inbox: 401 when its signature did not
// verify, else status, or 202 when status is 0.
func answerInbox(w http.ResponseWriter, rec Request, status int) {
	switch {
	case !rec.Verified:
		w.WriteHeader(http.StatusUnauthorized)
	case status != 0:
		w.WriteHeader(status)
	default:
		w.WriteHeader(http.StatusAccepted)
	}
}

// account returns the account user of host.
func (f *Fediverse) account(host, user string) (*Account, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a, ok := f.accounts[host+"/"+user]
	return a, ok
}

// pipeListener is a net.Listener whose connections are in-memory pipes,
// made by connect.
type pipeListener struct {
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newPipeListener() *pipeListener {
	return &pipeListener{conns: make(chan net.Conn), closed: make(chan struct{})}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *pipeListener) Addr() net.Addr { return pipeAddr{} }

// connect returns the client's end of a new connection, once the server
// has accepted the other.
func (l *pipeListener) connect(ctx context.Context) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	client, server := memPipe()
	select {
	case l.conns <- server:
		return client, nil
	case <-l.closed:
		return nil, net.ErrClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// pipeAddr is the address of a pipeListener, and of each end of its
// connections.
type pipeAddr struct{}

func (pipeAddr) Network() string { return "pipe" }
func (pipeAddr) String() string  { return "fedtest" }

// pipeDepth is how many writes one direction of a memConn holds unread.
// net.Pipe holds none, so two TLS ends that close at once would each wait
// for the other to read its close_notify.
const pipeDepth = 1024

// stream is one direction of a memConn: the writes not read yet, and a
// channel closed when either end closes.
type stream struct {
	data   chan []byte
	closed chan struct{}
	once   sync.Once
}

func newStream() *stream {
	return &stream{data: make(chan []byte, pipeDepth), closed: make(chan struct{})}
}

func (s *stream) close() { s.once.Do(func() { close(s.closed) }) }

// memConn is one end of an in-memory connection whose writes are held
// until read, up to pipeDepth of them. It waits only on channels, so that
// a goroutine reading or writing it inside a synctest bubble waits
// durably. It keeps no deadline: a fetch is bounded by its context, which
// closes the connection.
type memConn struct {
	in, out *stream
	pending []byte
}

// memPipe returns the two ends of a new in-memory connection.
func memPipe() (net.Conn, net.Conn) {
	ab, ba := newStream(), newStream()
	return &memConn{in: ba, out: ab}, &memConn{in: ab, out: ba}
}

func (c *memConn) Read(p []byte) (int, error) {
	if len(c.pending) == 0 {
		select {
		case b := <-c.in.data:
			c.pending = b
		case <-c.in.closed:
			// What was written before the close is still read.
			select {
			case b := <-c.in.data:
				c.pending = b
			default:
				return 0, io.EOF
			}
		}
	}
	n := copy(p, c.pending)
	c.pending = c.pending[n:]
	return n, nil
}

func (c *memConn) Write(p []byte) (int, error) {
	select {
	case <-c.out.closed:
		return 0, io.ErrClosedPipe
	default:
	}
	select {
	case c.out.data <- bytes.Clone(p):
		return len(p), nil
	case <-c.out.closed:
		return 0, io.ErrClosedPipe
	}
}

// Close closes both directions: the other end reads what was written,
// then EOF, and its writes fail.
func (c *memConn) Close() error {
	c.in.close()
	c.out.close()
	return nil
}

func (*memConn) LocalAddr() net.Addr              { return pipeAddr{} }
func (*memConn) RemoteAddr() net.Addr             { return pipeAddr{} }
func (*memConn) SetDeadline(time.Time) error      { return nil }
func (*memConn) SetReadDeadline(time.Time) error  { return nil }
func (*memConn) SetWriteDeadline(time.Time) error { return nil }
