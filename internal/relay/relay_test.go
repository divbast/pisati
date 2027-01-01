// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package relay_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"slices"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/relay"
	"github.com/pisati-platform/pisati/internal/relay/relaytest"
)

// TestRelayTLSPolicy: a message goes only over TLS 1.2 or newer, to a
// relay whose certificate chains to the roots given and names the host,
// and the password crosses only such a connection, with PLAIN or LOGIN
// alone. A relay without STARTTLS on starttls, a certificate no root
// vouches for, one for another name, and TLS 1.1 each stop the send
// before any AUTH, and the server never sees an AUTH, or the password,
// before TLS.
func TestRelayTLSPolicy(t *testing.T) {
	ca := relaytest.NewCA(t, "127.0.0.1")
	other := relaytest.NewCA(t, "relay.example")
	for _, c := range []struct {
		name     string
		server   relaytest.Config
		security config.Security
		roots    relaytest.CA
		want     error  // nil: the message is sent
		auth     string // the mechanism the client signs in with, or "" for none
	}{
		{
			name: "implicit TLS", server: relaytest.Config{Security: relaytest.Implicit, Cert: ca.Cert},
			security: config.SecurityTLS, roots: ca, auth: "PLAIN",
		},
		{
			name: "STARTTLS", server: relaytest.Config{Security: relaytest.StartTLS, Cert: ca.Cert},
			security: config.SecurityStartTLS, roots: ca, auth: "PLAIN",
		},
		{
			name: "STARTTLS not offered", server: relaytest.Config{Security: relaytest.Plain},
			security: config.SecurityStartTLS, roots: ca, want: relay.ErrNoStartTLS,
		},
		{
			name: "AUTH offered before TLS", server: relaytest.Config{Security: relaytest.Plain, InsecureAuth: true},
			security: config.SecurityStartTLS, roots: ca, want: relay.ErrNoStartTLS,
		},
		{
			name: "plain text on the implicit TLS port", server: relaytest.Config{Security: relaytest.Plain, InsecureAuth: true},
			security: config.SecurityTLS, roots: ca, want: relay.ErrTLS,
		},
		{
			name: "self-signed, implicit", server: relaytest.Config{Security: relaytest.Implicit, Cert: relaytest.SelfSigned(t, "127.0.0.1")},
			security: config.SecurityTLS, roots: ca, want: relay.ErrTLS,
		},
		{
			name: "self-signed, STARTTLS", server: relaytest.Config{Security: relaytest.StartTLS, Cert: relaytest.SelfSigned(t, "127.0.0.1")},
			security: config.SecurityStartTLS, roots: ca, want: relay.ErrTLS,
		},
		{
			name: "another authority, system roots", server: relaytest.Config{Security: relaytest.Implicit, Cert: ca.Cert},
			security: config.SecurityTLS, roots: relaytest.CA{}, want: relay.ErrTLS,
		},
		{
			name: "certificate for another name, implicit", server: relaytest.Config{Security: relaytest.Implicit, Cert: other.Cert},
			security: config.SecurityTLS, roots: other, want: relay.ErrTLS,
		},
		{
			name: "certificate for another name, STARTTLS", server: relaytest.Config{Security: relaytest.StartTLS, Cert: other.Cert},
			security: config.SecurityStartTLS, roots: other, want: relay.ErrTLS,
		},
		{
			name: "TLS 1.1 only, implicit", server: relaytest.Config{Security: relaytest.Implicit, Cert: ca.Cert, MaxTLS: tls.VersionTLS11},
			security: config.SecurityTLS, roots: ca, want: relay.ErrTLS,
		},
		{
			name: "TLS 1.1 only, STARTTLS", server: relaytest.Config{Security: relaytest.StartTLS, Cert: ca.Cert, MaxTLS: tls.VersionTLS11},
			security: config.SecurityStartTLS, roots: ca, want: relay.ErrTLS,
		},
		{
			name: "CRAM-MD5 before PLAIN", server: relaytest.Config{Security: relaytest.Implicit, Cert: ca.Cert, Mechanisms: []string{"CRAM-MD5", "PLAIN"}},
			security: config.SecurityTLS, roots: ca, auth: "PLAIN",
		},
		{
			name: "LOGIN alone", server: relaytest.Config{Security: relaytest.StartTLS, Cert: ca.Cert, Mechanisms: []string{"LOGIN"}},
			security: config.SecurityStartTLS, roots: ca, auth: "LOGIN",
		},
		{
			name: "neither PLAIN nor LOGIN", server: relaytest.Config{Security: relaytest.Implicit, Cert: ca.Cert, Mechanisms: []string{"CRAM-MD5", "XOAUTH2"}},
			security: config.SecurityTLS, roots: ca, want: relay.ErrAuth,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := startRelay(t, c.server)
			r := newRelay(t, options(t, s, c.security, c.roots))
			to := address(t, "reader@example.org")
			err := send(t, r, message(t, "Notes", to, ""))
			switch {
			case c.want == nil && err != nil:
				t.Fatalf("send: %v, want the message sent", err)
			case c.want != nil && !errors.Is(err, c.want):
				t.Fatalf("send: %v, want %v", err, c.want)
			}
			msgs := s.Messages()
			if c.want == nil && (len(msgs) != 1 || !msgs[0].TLS) {
				t.Errorf("the relay accepted %d messages (TLS %v), want one over TLS", len(msgs), len(msgs) == 1 && msgs[0].TLS)
			}
			if c.want != nil && (len(msgs) != 0 || s.Mails() != 0) {
				t.Errorf("the relay saw %d transactions, want none", s.Mails())
			}
			var wantAuths []string
			if c.auth != "" {
				wantAuths = []string{c.auth}
			}
			if got := s.Auths(); !slices.Equal(got, wantAuths) {
				t.Errorf("the client signed in with %q, want %q", got, wantAuths)
			}
			received := s.Received()
			if bytes.Contains(received, []byte("AUTH")) {
				t.Error("the relay saw AUTH outside TLS")
			}
			if passwordSeen(received) {
				t.Error("the relay saw the password outside TLS")
			}
		})
	}
}

// TestRelayRefusesWrongPassword: a relay that refuses the username or
// password gives ErrAuth, with the relay's refusal as its cause.
func TestRelayRefusesWrongPassword(t *testing.T) {
	ca := relaytest.NewCA(t, "127.0.0.1")
	s := relaytest.Start(t, relaytest.Config{Security: relaytest.Implicit, Cert: ca.Cert, Username: testUsername, Secret: "another"})
	r := newRelay(t, options(t, s, config.SecurityTLS, ca))
	_, err := r.Open(t.Context())
	refusal, ok := errors.AsType[*relay.RefusalError](err)
	if !errors.Is(err, relay.ErrAuth) || !ok || refusal.Reply.Code != 535 || refusal.Reply.Enhanced != "5.7.8" ||
		refusal.Stage != mail.StageConnect {
		t.Fatalf("Open: %v, want ErrAuth with the relay's 535 5.7.8 at connect", err)
	}
}

// TestSignInFailures: a sign-in that fails says why. The relay's answer
// is ErrAuth with its RefusalError; a relay that offers neither PLAIN nor
// LOGIN is ErrAuth with ErrNoMechanism; a connection lost in the middle
// of the sign-in is ErrConnect, never ErrAuth.
func TestSignInFailures(t *testing.T) {
	ca := relaytest.NewCA(t, "127.0.0.1")
	for name, c := range map[string]struct {
		server  relaytest.Config
		check   func(error) bool
		wantMsg string
	}{
		"answered 535": {
			server: relaytest.Config{Secret: "another"},
			check: func(err error) bool {
				refusal, ok := errors.AsType[*relay.RefusalError](err)
				return errors.Is(err, relay.ErrAuth) && ok && refusal.Reply.Code == 535 &&
					!errors.Is(err, relay.ErrNoMechanism) && !errors.Is(err, relay.ErrConnect)
			},
			wantMsg: "ErrAuth with the relay's 535",
		},
		"neither PLAIN nor LOGIN": {
			server: relaytest.Config{Mechanisms: []string{"CRAM-MD5"}},
			check: func(err error) bool {
				_, isRefusal := errors.AsType[*relay.RefusalError](err)
				return errors.Is(err, relay.ErrAuth) && errors.Is(err, relay.ErrNoMechanism) && !isRefusal &&
					!errors.Is(err, relay.ErrConnect)
			},
			wantMsg: "ErrAuth with ErrNoMechanism",
		},
		"connection lost after AUTH": {
			server: relaytest.Config{DropOnAuth: true},
			check: func(err error) bool {
				return errors.Is(err, relay.ErrConnect) && !errors.Is(err, relay.ErrAuth) &&
					!errors.Is(err, relay.ErrNoMechanism)
			},
			wantMsg: "ErrConnect, not ErrAuth",
		},
	} {
		t.Run(name, func(t *testing.T) {
			c.server.Security, c.server.Cert = relaytest.Implicit, ca.Cert
			s := startRelay(t, c.server)
			r := newRelay(t, options(t, s, config.SecurityTLS, ca))
			conn, err := r.Open(t.Context())
			if err == nil {
				if closeErr := conn.Close(); closeErr != nil {
					t.Error(closeErr)
				}
			}
			if !c.check(err) {
				t.Fatalf("Open: %v, want %s", err, c.wantMsg)
			}
		})
	}
}

// send opens a connection with r, sends m and closes the connection.
func send(t *testing.T, r *relay.Relay, m relay.Message) error {
	t.Helper()
	c, err := r.Open(t.Context())
	if err != nil {
		return err
	}
	err = c.Send(t.Context(), m)
	if closeErr := c.Close(); closeErr != nil {
		t.Errorf("Close: %v", closeErr)
	}
	return err
}

// TestDialOnlyTheRelay: Open dials the relay's host and port, over TCP,
// and nothing else.
func TestDialOnlyTheRelay(t *testing.T) {
	ca := relaytest.NewCA(t, "127.0.0.1")
	s := startRelay(t, relaytest.Config{Security: relaytest.StartTLS, Cert: ca.Cert})
	o := options(t, s, config.SecurityStartTLS, ca)
	var (
		mu     sync.Mutex
		dialed []string
	)
	o.Dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		mu.Lock()
		dialed = append(dialed, network+" "+addr)
		mu.Unlock()
		var d net.Dialer
		return d.DialContext(ctx, network, addr)
	}
	r := newRelay(t, o)
	if err := send(t, r, message(t, "Notes", address(t, "reader@example.org"), "")); err != nil {
		t.Fatalf("send: %v", err)
	}
	want := []string{"tcp " + net.JoinHostPort(s.Host, strconv.Itoa(s.Port))}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(dialed, want) {
		t.Errorf("Open dialled %q, want %q", dialed, want)
	}
}

// TestRelayTimeouts: a relay that takes the connection and never greets,
// or never answers TLS, fails Open with ErrConnect or ErrTLS within
// ConnectTimeout and IOTimeout.
func TestRelayTimeouts(t *testing.T) {
	for _, c := range []struct {
		name     string
		security config.Security
		want     error
	}{
		{name: "no greeting", security: config.SecurityStartTLS, want: relay.ErrConnect},
		{name: "no TLS answer", security: config.SecurityTLS, want: relay.ErrTLS},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var held sync.WaitGroup
				o := relay.Options{
					Host: "relay.example", Port: 587, Security: c.security, Username: testUsername,
					Password: secret(t, testSeed), Helo: testHelo,
					ConnectTimeout: 10 * time.Second, IOTimeout: time.Minute,
					Dial: func(context.Context, string, string) (net.Conn, error) {
						client, server := net.Pipe()
						held.Go(func() {
							// Read all the client sends, and answer nothing.
							if _, err := io.Copy(io.Discard, server); err != nil {
								t.Errorf("read the client: %v", err)
							}
							if err := server.Close(); err != nil {
								t.Errorf("close the server's end: %v", err)
							}
						})
						return client, nil
					},
				}
				r := newRelay(t, o)
				start := time.Now()
				_, err := r.Open(t.Context())
				took := time.Since(start)
				if !errors.Is(err, c.want) {
					t.Errorf("Open: %v, want %v", err, c.want)
				}
				if took > o.ConnectTimeout+o.IOTimeout {
					t.Errorf("Open took %v, want at most %v", took, o.ConnectTimeout+o.IOTimeout)
				}
				held.Wait()
			})
		})
	}
}

// TestNewRefusesOptions: New refuses options it cannot reach a relay with.
func TestNewRefusesOptions(t *testing.T) {
	good := relay.Options{
		Host: "relay.example", Port: 465, Security: config.SecurityTLS, Username: testUsername,
		Password: secret(t, testSeed), Helo: testHelo,
	}
	if _, err := relay.New(good); err != nil {
		t.Fatalf("New(good): %v", err)
	}
	for name, change := range map[string]func(*relay.Options){
		"no host":         func(o *relay.Options) { o.Host = "" },
		"host with port":  func(o *relay.Options) { o.Host = "[::1]" },
		"host with space": func(o *relay.Options) { o.Host = "relay example" },
		"port 0":          func(o *relay.Options) { o.Port = 0 },
		"port 65536":      func(o *relay.Options) { o.Port = 65536 },
		"security":        func(o *relay.Options) { o.Security = 9 },
		"no username":     func(o *relay.Options) { o.Username = "" },
		"no password": func(o *relay.Options) {
			*o = relay.Options{Host: o.Host, Port: o.Port, Security: o.Security, Username: o.Username, Helo: o.Helo}
		},
		"no helo":  func(o *relay.Options) { o.Helo = "" },
		"negative": func(o *relay.Options) { o.IOTimeout = -time.Second },
	} {
		o := good
		change(&o)
		if _, err := relay.New(o); err == nil {
			t.Errorf("New with %s: nil error, want a refusal", name)
		}
	}
}
