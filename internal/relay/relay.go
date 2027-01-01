// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package relay sends mail through the operator's SMTP relay, and through
// nothing else. A Relay dials the relay's host and port alone, with its
// own dialer; secures the connection with TLS, from the first byte or
// after a STARTTLS that it requires, and checks the relay's certificate;
// signs in with PLAIN or LOGIN only once TLS is up; and reads every answer
// the relay gives into a RefusalError or one of this package's errors, so that
// a caller decides what a failure means without reading SMTP itself.
//
// go-mail writes the messages and speaks SMTP underneath.
package relay

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	gomail "github.com/wneessen/go-mail"
	"github.com/wneessen/go-mail/smtp"

	"github.com/pisati-platform/pisati/internal/config"
)

// The defaults of Options' durations.
const (
	// DefaultConnectTimeout bounds the dial of the relay's host and port:
	// a relay answers at once.
	DefaultConnectTimeout = 10 * time.Second
	// DefaultIOTimeout bounds each command and its answer, as go-mail's
	// timeout does: a relay may be slow at the end of DATA.
	DefaultIOTimeout = 60 * time.Second
	// DefaultMessageTimeout bounds one message, from its MAIL FROM to the
	// relay's answer at the end of its DATA.
	DefaultMessageTimeout = 2 * time.Minute
)

// Options is how a Relay reaches the relay and signs in to it.
type Options struct {
	// Host is the relay's host name or IP address, with no port. TLS
	// checks the relay's certificate against it.
	Host string
	// Port is the relay's port, 1 to 65535.
	Port int
	// Security is how the connection is secured: implicit TLS, or a
	// STARTTLS that the relay must offer.
	Security config.Security
	// Username and Password sign in to the relay.
	Username string
	Password config.Secret
	// Roots are the certificates the relay's certificate may chain to;
	// nil for the system's.
	Roots *x509.CertPool
	// Helo is the name the relay is greeted with: the site's host name.
	Helo string
	// ConnectTimeout, IOTimeout and MessageTimeout bound the dial, each
	// command and its answer, and one message; zero for
	// DefaultConnectTimeout, DefaultIOTimeout and DefaultMessageTimeout.
	ConnectTimeout, IOTimeout, MessageTimeout time.Duration
	// Dial opens a TCP connection, as net.Dialer.DialContext does. Nil
	// for a net.Dialer with ConnectTimeout. A Relay calls it only for Host
	// and Port, and refuses any other address.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
}

// Relay sends mail through one relay. It is safe for concurrent use: each
// Open makes a connection of its own.
type Relay struct {
	o    Options
	addr string
	dial func(ctx context.Context, network, addr string) (net.Conn, error)
}

// New returns a Relay for o, with o's zero durations set to their
// defaults. It returns an error when o has no host, a host with a space,
// a control character or a port; a port outside 1 to 65535; a security
// that config does not name; no username, or one with a control
// character; no password; no Helo, or one with a space or a control
// character; or a negative duration.
func New(o Options) (*Relay, error) {
	if err := checkOptions(o); err != nil {
		return nil, err
	}
	o.ConnectTimeout = orDefault(o.ConnectTimeout, DefaultConnectTimeout)
	o.IOTimeout = orDefault(o.IOTimeout, DefaultIOTimeout)
	o.MessageTimeout = orDefault(o.MessageTimeout, DefaultMessageTimeout)
	r := &Relay{o: o, addr: net.JoinHostPort(o.Host, strconv.Itoa(o.Port)), dial: o.Dial}
	if r.dial == nil {
		r.dial = (&net.Dialer{Timeout: o.ConnectTimeout}).DialContext
	}
	return r, nil
}

// checkOptions returns the error New returns for o when it has no valid
// host, port, security, username, Helo or password, or a negative
// duration.
func checkOptions(o Options) error {
	switch {
	case o.Host == "" || strings.ContainsFunc(o.Host, badHostRune):
		return errors.New("relay: the relay's host is empty, or holds a space, a control character or a port")
	case o.Port < 1 || o.Port > 65535:
		return fmt.Errorf("relay: the relay's port is %d, want 1 to 65535", o.Port)
	case o.Security != config.SecurityTLS && o.Security != config.SecurityStartTLS:
		return fmt.Errorf("relay: the security %v is neither tls nor starttls", o.Security)
	case o.Username == "" || strings.ContainsFunc(o.Username, unicode.IsControl):
		return errors.New("relay: the username is empty, or holds a control character")
	case o.Helo == "" || strings.ContainsFunc(o.Helo, badHostRune):
		return errors.New("relay: the name the relay is greeted with is empty, or holds a space, a control character or a port")
	case o.ConnectTimeout < 0 || o.IOTimeout < 0 || o.MessageTimeout < 0:
		return errors.New("relay: a timeout is negative")
	}
	pw := o.Password.Reveal()
	empty := len(pw) == 0
	clear(pw)
	if empty {
		return errors.New("relay: the password is empty")
	}
	return nil
}

// badHostRune reports whether r has no place in a host name or an IP
// address written with no port: a space, a control character or a colon
// outside an IPv6 address is caught by the dial's address check instead.
func badHostRune(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsControl(r) || r == '/' || r == '[' || r == ']'
}

// orDefault returns d when v is zero, and v otherwise.
func orDefault(v, d time.Duration) time.Duration {
	if v == 0 {
		return d
	}
	return v
}

// Conn is one open, secured and signed-in connection to the relay. It
// sends one message at a time, and is not safe for concurrent use.
type Conn struct {
	r      *Relay
	client *gomail.Client
	smtp   *smtp.Client
	wire   *wire
}

// Open dials the relay, secures the connection and signs in. The
// connection is TLS from its first byte for config.SecurityTLS, and for
// config.SecurityStartTLS only after a STARTTLS the relay must offer; TLS
// is 1.2 or newer, and the relay's certificate must chain to Options'
// Roots and name Options' Host. Only then does Open sign in, with PLAIN
// when the relay offers it, or else LOGIN; it never sends the password
// over a connection without TLS, and uses no other mechanism.
//
// It returns a *FailureError wrapping ErrConnect when the relay cannot be
// reached or stops answering, the sign-in included, ErrTLS when TLS fails
// or the certificate is refused, ErrNoStartTLS when STARTTLS is required
// and not offered, and ErrAuth when signing in fails, with the relay's
// *RefusalError as its cause when the relay refused it, and ErrNoMechanism
// when it offers neither PLAIN nor LOGIN; and a *RefusalError at
// mail.StageConnect when the relay refuses the connection, its greeting or
// STARTTLS. When ctx ends, Open stops at once, with an error that wraps
// ctx's.
func (r *Relay) Open(ctx context.Context) (*Conn, error) {
	c, _, err := r.open(ctx)
	return c, err
}

// opening is what one Open has got to: what its dial, its TLS handshake
// and its sign-in record, read back to tell what went wrong. Its fields
// are written and read on Open's goroutine alone, but for wire, which is
// safe for concurrent use.
type opening struct {
	r         *Relay
	wire      *wire
	tls       *tls.Config
	connected bool
	version   uint16
	signingIn bool
}

// open is Open, also returning how far it got.
func (r *Relay) open(ctx context.Context) (*Conn, *opening, error) {
	op := &opening{r: r, wire: &wire{encrypted: r.o.Security == config.SecurityTLS}}
	op.tls = &tls.Config{
		RootCAs: r.o.Roots, ServerName: r.o.Host, MinVersion: tls.VersionTLS12,
		// Called once the certificate is verified: the connection's TLS is
		// then up, at this version.
		VerifyConnection: func(cs tls.ConnectionState) error {
			op.version = cs.Version
			return nil
		},
	}
	opts := []gomail.Option{
		gomail.WithPort(r.o.Port),
		gomail.WithTimeout(r.o.IOTimeout),
		gomail.WithHELO(r.o.Helo),
		gomail.WithTLSConfig(op.tls),
		gomail.WithDialContextFunc(op.dial),
		gomail.WithSMTPAuthCustom(&auth{op: op}),
	}
	if r.o.Security == config.SecurityTLS {
		// With a dial function of its own, go-mail does not start TLS
		// itself: op.dial does. WithSSL tells it not to try STARTTLS.
		opts = append(opts, gomail.WithSSL())
	} else {
		opts = append(opts, gomail.WithTLSPolicy(gomail.TLSMandatory))
	}
	client, err := gomail.NewClient(r.o.Host, opts...)
	if err != nil {
		return nil, op, fmt.Errorf("relay: set up the SMTP client, which is a bug in Pisati: %w", err)
	}
	// The dial honours ctx itself; past it, ctx's end cuts every read and
	// write short.
	stop := context.AfterFunc(ctx, op.wire.abort)
	defer stop()
	sc, err := client.DialToSMTPClientWithContext(ctx)
	if err != nil {
		return nil, op, stopped(ctx, op.classify(err))
	}
	return &Conn{r: r, client: client, smtp: sc, wire: op.wire}, op, nil
}

// dial is go-mail's dial function: it dials the relay alone, within
// ConnectTimeout, and for config.SecurityTLS does the TLS handshake too.
func (op *opening) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	if network != "tcp" || addr != op.r.addr {
		return nil, &FailureError{Kind: ErrConnect, Cause: fmt.Errorf("relay: refused to dial %s %s, which is not the relay", network, addr)}
	}
	dialCtx, cancel := context.WithTimeout(ctx, op.r.o.ConnectTimeout)
	defer cancel()
	c, err := op.r.dial(dialCtx, "tcp", op.r.addr)
	if err != nil {
		return nil, &FailureError{Kind: ErrConnect, Cause: err}
	}
	op.wire.attach(c)
	op.connected = true
	if op.r.o.Security != config.SecurityTLS {
		return op.wire, nil
	}
	tc := tls.Client(op.wire, op.tls)
	if err := tc.HandshakeContext(ctx); err != nil {
		closeErr := op.wire.Close()
		return nil, &FailureError{Kind: ErrTLS, Cause: errors.Join(err, closeErr)}
	}
	return tc, nil
}

// classify returns the error of an Open that failed with err, as Open's
// doc lists them.
func (op *opening) classify(err error) error {
	if errors.Is(err, ErrConnect) || errors.Is(err, ErrTLS) {
		return err
	}
	refusal, isReply := refusalOf(err, stageConnect)
	// A lost connection is ErrConnect whatever step it ended, the sign-in
	// among them: only the relay's own answer, or a sign-in Pisati
	// refused to start, is ErrAuth.
	switch {
	case op.signingIn && isReply:
		return &FailureError{Kind: ErrAuth, Cause: refusal}
	case op.wire.sentStartTLS() && op.version == 0 && !isReply:
		// STARTTLS was answered, and its handshake failed.
		return &FailureError{Kind: ErrTLS, Cause: err}
	case isReply:
		return refusal
	case ioError(err):
		return &FailureError{Kind: ErrConnect, Cause: err}
	case op.signingIn:
		return &FailureError{Kind: ErrAuth, Cause: err}
	case op.r.o.Security == config.SecurityStartTLS && op.connected && !op.wire.sentStartTLS():
		// The relay greeted, and answered EHLO without STARTTLS: go-mail
		// sends STARTTLS after every other EHLO, as TLSMandatory requires.
		return &FailureError{Kind: ErrNoStartTLS, Cause: err}
	}
	return &FailureError{Kind: ErrConnect, Cause: err}
}

// SMTPUTF8 reports whether the relay offers SMTPUTF8 (RFC 6531), which a
// message to an address whose local part is not ASCII needs.
func (c *Conn) SMTPUTF8() bool {
	ok, _ := c.smtp.Extension("SMTPUTF8")
	return ok
}

// Close says QUIT to the relay and closes the connection, within
// IOTimeout. It closes the connection even when QUIT fails, and then
// returns why.
func (c *Conn) Close() error {
	if err := c.smtp.UpdateDeadline(c.r.o.IOTimeout); err != nil {
		return errors.Join(fmt.Errorf("relay: close the connection: %w", err), c.wire.Close())
	}
	if err := c.client.CloseWithSMTPClient(c.smtp); err != nil {
		return fmt.Errorf("relay: close the connection: %w", err)
	}
	return nil
}

// auth signs in with PLAIN when the relay offers it, or else LOGIN, and
// never before TLS: go-mail's own discovery would pick CRAM-MD5, NTLM or
// SCRAM first, and it is an smtp.Auth of its own so that it can.
type auth struct {
	op    *opening
	inner smtp.Auth
}

// errAuthBeforeTLS is auth refusing to sign in on a connection without
// TLS; ErrNoMechanism is its other refusal.
var errAuthBeforeTLS = errors.New("relay: the connection has no TLS, so the password was not sent")

func (a *auth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	a.op.signingIn = true
	if !server.TLS {
		return "", nil, errAuthBeforeTLS
	}
	o := a.op.r.o
	pw := o.Password.Reveal()
	password := string(pw)
	clear(pw)
	switch {
	case offers(server.Auth, "PLAIN"):
		a.inner = smtp.PlainAuth("", o.Username, password, o.Host, false)
	case offers(server.Auth, "LOGIN"):
		a.inner = smtp.LoginAuth(o.Username, password, o.Host, false)
	default:
		return "", nil, ErrNoMechanism
	}
	return a.inner.Start(server)
}

func (a *auth) Next(fromServer []byte, more bool) ([]byte, error) {
	if a.inner == nil {
		return nil, ErrNoMechanism
	}
	return a.inner.Next(fromServer, more)
}

// offers reports whether mechs holds mech, in any case.
func offers(mechs []string, mech string) bool {
	for _, m := range mechs {
		if strings.EqualFold(m, mech) {
			return true
		}
	}
	return false
}

// wire is the TCP connection to the relay, beneath TLS. It owns its
// deadlines: once aborted, by a context's end, every read and write fails
// at once, and no later deadline undoes that. Before TLS it notes whether
// STARTTLS was sent. It is safe for concurrent use.
type wire struct {
	mu        sync.Mutex
	conn      net.Conn
	aborted   bool
	encrypted bool
	startTLS  bool
}

// longAgo is a deadline already past, which cuts every read and write
// short.
func longAgo() time.Time { return time.Unix(1, 0) }

// attach makes c the connection, cut short at once when w is aborted.
func (w *wire) attach(c net.Conn) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.conn = c
	if w.aborted {
		//nolint:errcheck // a connection that cannot take a deadline fails its next read, which reports it
		c.SetDeadline(longAgo())
	}
}

// abort cuts every read and write short, now and from now on.
func (w *wire) abort() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.aborted = true
	if w.conn != nil {
		//nolint:errcheck // a connection that cannot take a deadline fails its next read, which reports it
		w.conn.SetDeadline(longAgo())
	}
}

// sentStartTLS reports whether STARTTLS was sent.
func (w *wire) sentStartTLS() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.startTLS
}

func (w *wire) Read(p []byte) (int, error) { return w.conn.Read(p) }

func (w *wire) Write(p []byte) (int, error) {
	w.mu.Lock()
	if !w.encrypted && bytes.HasPrefix(bytes.ToUpper(p), []byte("STARTTLS")) {
		w.startTLS, w.encrypted = true, true
	}
	w.mu.Unlock()
	return w.conn.Write(p)
}

func (w *wire) Close() error                       { return w.conn.Close() }
func (w *wire) LocalAddr() net.Addr                { return w.conn.LocalAddr() }
func (w *wire) RemoteAddr() net.Addr               { return w.conn.RemoteAddr() }
func (w *wire) SetDeadline(t time.Time) error      { return w.deadline(t, w.conn.SetDeadline) }
func (w *wire) SetReadDeadline(t time.Time) error  { return w.deadline(t, w.conn.SetReadDeadline) }
func (w *wire) SetWriteDeadline(t time.Time) error { return w.deadline(t, w.conn.SetWriteDeadline) }

// deadline sets t with set, unless w is aborted.
func (w *wire) deadline(t time.Time, set func(time.Time) error) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.aborted {
		return nil
	}
	return set(t)
}

// stopped returns err, wrapping ctx's error too once ctx has ended, so that
// a caller sees a stop for what it is.
func stopped(ctx context.Context, err error) error {
	if ctx.Err() == nil || errors.Is(err, ctx.Err()) {
		return err
	}
	return fmt.Errorf("%w: %w", ctx.Err(), err)
}
