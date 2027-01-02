// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package relaytest is an SMTP relay for tests: go-smtp's server, run in
// the test's process on 127.0.0.1, with TLS from a certificate authority
// made for the test. It signs in one user, answers each recipient and
// each message as the test scripts it, and records every message it
// accepts as it came, every mechanism a client signed in with, and every
// byte clients sent it, as they came on the wire.
package relaytest

import (
	"bytes"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"
)

// Security is how a Server secures its connections.
type Security int

// The ways a Server secures its connections. The zero Security is
// unspecified, and Start refuses it.
const (
	// Implicit is TLS from the first byte (RFC 8314).
	Implicit Security = iota + 1
	// StartTLS starts in plain text and offers STARTTLS (RFC 3207).
	StartTLS
	// Plain is plain text, with no TLS offered.
	Plain
)

// Reply is an answer a Server gives in place of accepting: a code, an
// enhanced status code (RFC 3463), or the zero one for none, and a text.
type Reply struct {
	Code     int
	Enhanced [3]int
	Text     string
}

// Config is how a Server behaves.
type Config struct {
	// Security is how the server secures its connections.
	Security Security
	// Cert is the server's certificate, which Implicit and StartTLS need.
	Cert tls.Certificate
	// MaxTLS is the newest TLS version the server takes, such as
	// tls.VersionTLS11 for a server of old versions only; 0 for Go's
	// newest. A MaxTLS below TLS 1.2 also lets the server take TLS 1.0.
	MaxTLS uint16
	// SMTPUTF8 says whether the server offers SMTPUTF8 (RFC 6531).
	SMTPUTF8 bool
	// Mechanisms are the AUTH mechanisms the server offers, in order; nil
	// for PLAIN and LOGIN. It signs in with PLAIN and LOGIN alone.
	Mechanisms []string
	// Username and Secret are the name and the password of the one user
	// the server signs in.
	Username, Secret string
	// InsecureAuth offers AUTH before TLS. By default it is offered, and
	// taken, only over TLS.
	InsecureAuth bool
	// DropOnAuth closes the connection as soon as a client sends AUTH,
	// before any answer, as a relay that goes away mid sign-in would.
	DropOnAuth bool
	// Rcpt answers RCPT TO for the recipients it names, by the address
	// as the client sent it; every other recipient is accepted.
	Rcpt map[string]Reply
	// Data answers the end of a message's DATA for the recipients it
	// names; a message to none of them is accepted.
	Data map[string]Reply
}

// Message is a message a Server accepted.
type Message struct {
	// From and To are the envelope's sender and recipients, as the
	// client sent them.
	From string
	To   []string
	// SMTPUTF8 says whether MAIL FROM carried the SMTPUTF8 parameter.
	SMTPUTF8 bool
	// TLS says whether the message came over TLS.
	TLS bool
	// Raw is the message as it came, after DATA.
	Raw []byte
}

// Server is a running relay. Host and Port are where it listens.
type Server struct {
	Host string
	Port int

	t    testing.TB
	cfg  Config
	smtp *smtp.Server
	// listener is the raw listener, which close shuts too: the serve loop
	// may not have registered it with smtp when close runs.
	listener net.Listener
	serving  sync.WaitGroup
	conns    sync.WaitGroup
	mu       sync.Mutex
	messages []Message
	mails    int
	auths    []string
	received bytes.Buffer
}

// maxMessage bounds a message the server takes: far more than a test sends.
const maxMessage = 16 << 20

// ioTimeout bounds each read and write of the server, so that a client
// that stops answering cannot hold a test past it.
const ioTimeout = 30 * time.Second

// Start starts a Server that serves as c says until the test ends. It
// fails the test when c's Security is unspecified, when Implicit or
// StartTLS has no certificate, or when it cannot listen.
func Start(t testing.TB, c Config) *Server {
	t.Helper()
	if c.Security < Implicit || c.Security > Plain {
		t.Fatalf("relaytest.Start was given the security %d, want Implicit, StartTLS or Plain", c.Security)
	}
	if c.Mechanisms == nil {
		c.Mechanisms = []string{sasl.Plain, sasl.Login}
	}
	c.Mechanisms = slices.Clone(c.Mechanisms)
	s := &Server{t: t, cfg: c}
	s.smtp = smtp.NewServer(backend{s})
	s.smtp.Domain = "relaytest"
	s.smtp.MaxMessageBytes = maxMessage
	s.smtp.ReadTimeout, s.smtp.WriteTimeout = ioTimeout, ioTimeout
	s.smtp.AllowInsecureAuth = c.InsecureAuth
	s.smtp.EnableSMTPUTF8 = c.SMTPUTF8
	s.smtp.ErrorLog = discard{}
	var tlsConfig *tls.Config
	if c.Security != Plain {
		if len(c.Cert.Certificate) == 0 {
			t.Fatalf("relaytest.Start was given no certificate, which security %d needs", c.Security)
		}
		tlsConfig = &tls.Config{Certificates: []tls.Certificate{c.Cert}, MinVersion: tls.VersionTLS12, MaxVersion: c.MaxTLS}
		if c.MaxTLS != 0 && c.MaxTLS < tls.VersionTLS12 {
			//nolint:gosec // G402: a server of old TLS versions only, which the tests need to see the relay refuse
			tlsConfig.MinVersion = tls.VersionTLS10
		}
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("relaytest: listen: %v", err)
	}
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("relaytest: %v is not a TCP address", ln.Addr())
	}
	s.Host, s.Port = "127.0.0.1", addr.Port
	s.listener = ln
	var served net.Listener = &recording{Listener: ln, s: s}
	switch c.Security {
	case Implicit:
		served = tls.NewListener(served, tlsConfig)
	case StartTLS:
		s.smtp.TLSConfig = tlsConfig
	case Plain:
	}
	s.serving.Go(func() {
		if err := s.smtp.Serve(served); err != nil {
			t.Errorf("relaytest: the server stopped: %v", err)
		}
	})
	t.Cleanup(s.close)
	return s
}

// close stops the server, closes its listener and every connection, and
// waits for its goroutines to end.
func (s *Server) close() {
	if err := s.smtp.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		s.t.Errorf("relaytest: close the server: %v", err)
	}
	// The serve loop may not have registered its listener when smtp.Close
	// ran, which then closed none, and Serve would wait in Accept for ever.
	if err := s.listener.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		s.t.Errorf("relaytest: close the listener: %v", err)
	}
	s.serving.Wait()
	s.conns.Wait()
}

// Messages returns every message the server accepted, in order.
func (s *Server) Messages() []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Message, len(s.messages))
	for i, m := range s.messages {
		m.To = slices.Clone(m.To)
		m.Raw = slices.Clone(m.Raw)
		out[i] = m
	}
	return out
}

// Mails returns how many MAIL FROM commands the server took: the
// transactions clients started.
func (s *Server) Mails() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mails
}

// Auths returns the mechanism of every AUTH the server took, in order,
// whether or not it signed the client in.
func (s *Server) Auths() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.auths)
}

// Received returns every byte clients sent the server, as they came on
// the wire: in plain text before TLS, and encrypted after.
func (s *Server) Received() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.received.Bytes())
}

// recording is a listener whose connections record what they read.
type recording struct {
	net.Listener
	s *Server
}

func (l *recording) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	l.s.conns.Add(1)
	return &recorded{Conn: c, s: l.s}, nil
}

// recorded is a connection that records what it reads in its server.
type recorded struct {
	net.Conn
	s    *Server
	once sync.Once
}

func (c *recorded) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.s.mu.Lock()
	c.s.received.Write(p[:n])
	c.s.mu.Unlock()
	return n, err
}

func (c *recorded) Close() error {
	err := c.Conn.Close()
	c.once.Do(c.s.conns.Done)
	return err
}

// backend makes a session for each client.
type backend struct {
	s *Server
}

//nolint:ireturn // go-smtp's Backend interface returns its Session interface
func (b backend) NewSession(c *smtp.Conn) (smtp.Session, error) {
	return &session{s: b.s, conn: c}, nil
}

// session is one client's conversation, which go-smtp starts again after
// STARTTLS.
type session struct {
	s    *Server
	conn *smtp.Conn
	from string
	utf8 bool
	to   []string
}

func (x *session) AuthMechanisms() []string {
	return slices.Clone(x.s.cfg.Mechanisms)
}

//nolint:ireturn // go-smtp's AuthSession interface returns go-sasl's Server interface
func (x *session) Auth(mech string) (sasl.Server, error) {
	x.s.mu.Lock()
	x.s.auths = append(x.s.auths, mech)
	x.s.mu.Unlock()
	if x.s.cfg.DropOnAuth {
		if err := x.conn.Conn().Close(); err != nil {
			return nil, err
		}
		return nil, net.ErrClosed
	}
	check := func(username, password string) error {
		if username != x.s.cfg.Username || password != x.s.cfg.Secret {
			return &smtp.SMTPError{Code: 535, EnhancedCode: smtp.EnhancedCode{5, 7, 8}, Message: "Authentication credentials invalid"}
		}
		return nil
	}
	switch strings.ToUpper(mech) {
	case sasl.Plain:
		return sasl.NewPlainServer(func(identity, username, password string) error {
			if identity != "" && identity != username {
				return &smtp.SMTPError{Code: 535, EnhancedCode: smtp.EnhancedCode{5, 7, 8}, Message: "Identity not taken"}
			}
			return check(username, password)
		}), nil
	case sasl.Login:
		return &loginServer{check: check}, nil
	}
	return nil, &smtp.SMTPError{Code: 504, EnhancedCode: smtp.EnhancedCode{5, 5, 4}, Message: "Mechanism not taken"}
}

func (x *session) Mail(from string, opts *smtp.MailOptions) error {
	x.s.mu.Lock()
	x.s.mails++
	x.s.mu.Unlock()
	x.from, x.utf8 = from, opts != nil && opts.UTF8
	return nil
}

func (x *session) Rcpt(to string, _ *smtp.RcptOptions) error {
	if r, ok := x.s.cfg.Rcpt[to]; ok {
		return r.err()
	}
	x.to = append(x.to, to)
	return nil
}

func (x *session) Data(r io.Reader) error {
	raw, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	for _, to := range x.to {
		if reply, ok := x.s.cfg.Data[to]; ok {
			return reply.err()
		}
	}
	_, isTLS := x.conn.TLSConnectionState()
	x.s.mu.Lock()
	x.s.messages = append(x.s.messages, Message{From: x.from, To: slices.Clone(x.to), SMTPUTF8: x.utf8, TLS: isTLS, Raw: raw})
	x.s.mu.Unlock()
	return nil
}

func (x *session) Reset() {
	x.from, x.utf8, x.to = "", false, nil
}

func (x *session) Logout() error {
	return nil
}

// err returns r as the error go-smtp answers with.
func (r Reply) err() error {
	code := smtp.EnhancedCode(r.Enhanced)
	if r.Enhanced == [3]int{} {
		code = smtp.NoEnhancedCode
	}
	return &smtp.SMTPError{Code: r.Code, EnhancedCode: code, Message: r.Text}
}

// loginServer is the server's side of the LOGIN mechanism, which go-sasl
// has no server for: it asks for the username, then the password.
type loginServer struct {
	check    func(username, password string) error
	step     int
	username string
}

func (l *loginServer) Next(response []byte) (challenge []byte, done bool, err error) {
	switch l.step {
	case 0:
		l.step++
		if len(response) == 0 {
			return []byte("Username:"), false, nil
		}
		l.username = string(response)
		l.step++
		return []byte("Password:"), false, nil
	case 1:
		l.username = string(response)
		l.step++
		return []byte("Password:"), false, nil
	default:
		return nil, true, l.check(l.username, string(response))
	}
}

// discard is a go-smtp logger that drops what it is given.
type discard struct{}

func (discard) Printf(string, ...any) {}
func (discard) Println(...any)        {}
