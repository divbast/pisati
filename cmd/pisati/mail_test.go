// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"bytes"
	"encoding/pem"
	"errors"
	"fmt"
	"mime/quotedprintable"
	netmail "net/mail"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/divbast/pisati/internal/config"
	"github.com/divbast/pisati/internal/relay"
	"github.com/divbast/pisati/internal/relay/relaytest"
)

// mailTestUser is the account the test relays sign pisati mail test in.
const mailTestUser = "pisati"

// withRelay gives s an smtp section that reaches srv as security, with
// the password file holding smtpPasswordSeed and, when ca is not the zero
// CA, a CA file of ca's authority.
func withRelay(t *testing.T, s *site, srv *relaytest.Server, security string, ca relaytest.CA) {
	t.Helper()
	s.env["PISATI_SMTP_HOST"] = srv.Host
	s.env["PISATI_SMTP_PORT"] = strconv.Itoa(srv.Port)
	s.env["PISATI_SMTP_SECURITY"] = security
	s.env["PISATI_SMTP_USERNAME"] = mailTestUser
	s.env["PISATI_SMTP_SENDER"] = "noreply@blog.example"
	s.env["PISATI_SMTP_PASSWORD_FILE"] = writeSMTPPassword(t, smtpPasswordSeed+"\n", 0o400)
	if len(ca.Cert.Certificate) > 1 {
		path := filepath.Join(t.TempDir(), "relay-ca.pem")
		writeMode(t, path, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Cert.Certificate[1]})), 0o444)
		s.env["PISATI_SMTP_CA_FILE"] = path
	}
}

// startMailRelay starts a relay that signs in mailTestUser with
// smtpPasswordSeed, with c's other settings.
func startMailRelay(t *testing.T, c relaytest.Config) *relaytest.Server {
	t.Helper()
	c.Username = mailTestUser
	if c.Secret == "" {
		c.Secret = smtpPasswordSeed
	}
	return relaytest.Start(t, c)
}

// TestMailTestSteps: pisati mail test prints each step it passes, one a
// line, in the approved words, and sends the approved message; when a
// step fails it prints why, in the approved words, and exits 1. Neither
// stream ever holds the password.
func TestMailTestSteps(t *testing.T) {
	ca := relaytest.NewCA(t, "127.0.0.1")
	noSMTPUTF8 := "the relay does not offer SMTPUTF8: addresses whose part before the @ is not ASCII will not get mail"
	steps := func(srv *relaytest.Server) []string {
		return []string{
			fmt.Sprintf("connected to %s:%d", srv.Host, srv.Port),
			"TLS 1.3 verified for " + srv.Host,
			"signed in as " + mailTestUser,
		}
	}
	check := func(t *testing.T, r result) {
		t.Helper()
		if n := strings.Count(r.stdout+r.stderr, smtpPasswordSeed); n != 0 {
			t.Errorf("the output holds the password %d times", n)
		}
	}

	t.Run("sent", func(t *testing.T) {
		for _, c := range []struct {
			name     string
			server   relaytest.Config
			security string
			to       string
			utf8     string
		}{
			{"implicit TLS", relaytest.Config{Security: relaytest.Implicit, Cert: ca.Cert}, "tls", "reader@example.org", noSMTPUTF8},
			{
				"STARTTLS, SMTPUTF8",
				relaytest.Config{Security: relaytest.StartTLS, Cert: ca.Cert, SMTPUTF8: true},
				"starttls",
				"jöran@example.org", "the relay offers SMTPUTF8",
			},
		} {
			t.Run(c.name, func(t *testing.T) {
				srv := startMailRelay(t, c.server)
				s := newSite(t)
				withRelay(t, s, srv, c.security, ca)
				r := s.run(t, "mail", "test", c.to)
				check(t, r)
				want := strings.Join(append(steps(srv), c.utf8, "the relay accepted the message for "+c.to), "\n") + "\n"
				if r.code != 0 || r.stdout != want || r.stderr != "" {
					t.Fatalf("mail test = %d\nstdout %q\nstderr %q\nwant 0 and stdout %q", r.code, r.stdout, r.stderr, want)
				}
				msgs := srv.Messages()
				if len(msgs) != 1 || len(msgs[0].To) != 1 || msgs[0].To[0] != c.to || msgs[0].From != "noreply@blog.example" {
					t.Fatalf("the relay accepted %d messages, want one from noreply@blog.example to %s", len(msgs), c.to)
				}
				m, err := netmail.ReadMessage(bytes.NewReader(msgs[0].Raw))
				if err != nil {
					t.Fatal(err)
				}
				if got := m.Header.Get("Subject"); got != "Pisati test message" {
					t.Errorf("Subject = %q, want Pisati test message", got)
				}
				if cte := m.Header.Get("Content-Transfer-Encoding"); cte != "quoted-printable" {
					t.Fatalf("Content-Transfer-Encoding = %q, want quoted-printable", cte)
				}
				body := new(bytes.Buffer)
				if _, err := body.ReadFrom(quotedprintable.NewReader(m.Body)); err != nil {
					t.Fatal(err)
				}
				// The text is format=flowed, soft-broken at spaces: compare its words.
				text := body.String()
				wantText := "This message was sent by pisati mail test, to check that localhost can send mail through its relay. You can delete it."
				if strings.Join(strings.Fields(text), " ") != wantText {
					t.Errorf("the message reads %q, want %q", text, wantText)
				}
			})
		}
	})

	t.Run("failed", func(t *testing.T) {
		refused := relaytest.Reply{Code: 550, Enhanced: [3]int{5, 1, 1}, Text: "No such user here"}
		bare := relaytest.Reply{Code: 554, Text: "Refused for policy reasons"}
		for _, c := range []struct {
			name     string
			server   relaytest.Config
			security string
			ca       bool
			down     bool
			to       string
			stdout   func(*relaytest.Server) []string
			stderr   func(*relaytest.Server) string
		}{
			{
				name: "nothing listens", server: relaytest.Config{Security: relaytest.Implicit, Cert: ca.Cert}, security: "tls",
				ca: true, down: true, to: "reader@example.org",
				stdout: func(*relaytest.Server) []string { return nil },
				stderr: func(srv *relaytest.Server) string {
					return fmt.Sprintf("pisati: could not connect to %s:%d: connection refused.", srv.Host, srv.Port)
				},
			},
			{
				name: "certificate not accepted", server: relaytest.Config{Security: relaytest.Implicit, Cert: ca.Cert}, security: "tls",
				to:     "reader@example.org",
				stdout: func(srv *relaytest.Server) []string { return steps(srv)[:1] },
				stderr: func(*relaytest.Server) string {
					return "pisati: the relay's certificate was not accepted: x509: certificate signed by unknown authority. " +
						"If your relay uses a private CA, set smtp.ca_file."
				},
			},
			{
				name: "no STARTTLS", server: relaytest.Config{Security: relaytest.Plain}, security: "starttls", ca: true,
				to:     "reader@example.org",
				stdout: func(srv *relaytest.Server) []string { return steps(srv)[:1] },
				stderr: func(srv *relaytest.Server) string {
					return fmt.Sprintf("pisati: the relay does not offer STARTTLS, which Pisati requires on port %d. "+
						"Use smtp.security = \"tls\" if it takes implicit TLS.", srv.Port)
				},
			},
			{
				name: "wrong password", server: relaytest.Config{Security: relaytest.Implicit, Cert: ca.Cert, Secret: "another"},
				security: "tls", ca: true, to: "reader@example.org",
				stdout: func(srv *relaytest.Server) []string { return steps(srv)[:2] },
				stderr: func(*relaytest.Server) string { return "pisati: the relay refused the username or password (535)." },
			},
			{
				name:     "neither PLAIN nor LOGIN",
				server:   relaytest.Config{Security: relaytest.Implicit, Cert: ca.Cert, Mechanisms: []string{"CRAM-MD5"}},
				security: "tls", ca: true, to: "reader@example.org",
				stdout: func(srv *relaytest.Server) []string { return steps(srv)[:2] },
				stderr: func(*relaytest.Server) string {
					return "pisati: the relay offers neither PLAIN nor LOGIN, the only ways Pisati signs in, so it did not sign in."
				},
			},
			{
				name:     "connection lost while signing in",
				server:   relaytest.Config{Security: relaytest.Implicit, Cert: ca.Cert, DropOnAuth: true},
				security: "tls", ca: true, to: "reader@example.org",
				stdout: func(srv *relaytest.Server) []string { return steps(srv)[:2] },
				stderr: func(srv *relaytest.Server) string {
					return fmt.Sprintf("pisati: could not connect to %s:%d: EOF.", srv.Host, srv.Port)
				},
			},
			{
				name: "message refused", security: "tls", ca: true, to: "reader@example.org",
				server: relaytest.Config{
					Security: relaytest.Implicit, Cert: ca.Cert,
					Rcpt: map[string]relaytest.Reply{"reader@example.org": refused},
				},
				stdout: func(srv *relaytest.Server) []string { return append(steps(srv), noSMTPUTF8) },
				stderr: func(*relaytest.Server) string {
					return "pisati: the relay refused the message (550 5.1.1): No such user here"
				},
			},
			{
				name: "message refused without an enhanced code", security: "tls", ca: true, to: "reader@example.org",
				server: relaytest.Config{
					Security: relaytest.Implicit, Cert: ca.Cert,
					Data: map[string]relaytest.Reply{"reader@example.org": bare},
				},
				stdout: func(srv *relaytest.Server) []string { return append(steps(srv), noSMTPUTF8) },
				stderr: func(*relaytest.Server) string {
					return "pisati: the relay refused the message (554): Refused for policy reasons"
				},
			},
			{
				name: "address the relay cannot take", security: "tls", ca: true, to: "jöran@example.org",
				server: relaytest.Config{Security: relaytest.Implicit, Cert: ca.Cert},
				stdout: func(srv *relaytest.Server) []string { return append(steps(srv), noSMTPUTF8) },
				stderr: func(*relaytest.Server) string { return "" },
			},
		} {
			t.Run(c.name, func(t *testing.T) {
				srv := startMailRelay(t, c.server)
				s := newSite(t)
				withRelay(t, s, srv, c.security, map[bool]relaytest.CA{true: ca}[c.ca])
				if c.down {
					// A port nothing listens on, which the lines then name.
					port := freePorts(t, 1)[0]
					s.env["PISATI_SMTP_PORT"] = strconv.Itoa(port)
					srv.Port = port
				}
				r := s.run(t, "mail", "test", c.to)
				check(t, r)
				want := ""
				if lines := c.stdout(srv); len(lines) > 0 {
					want = strings.Join(lines, "\n") + "\n"
				}
				wantErr := c.stderr(srv)
				if wantErr != "" {
					wantErr += "\n"
				}
				if r.code != 1 || r.stdout != want || r.stderr != wantErr {
					t.Errorf("mail test = %d\nstdout %q\nstderr %q\nwant 1, stdout %q and stderr %q", r.code, r.stdout, r.stderr, want, wantErr)
				}
				if srv.Mails() != 0 && c.name != "message refused" && c.name != "message refused without an enhanced code" {
					t.Errorf("the relay saw %d transactions, want none", srv.Mails())
				}
				if len(srv.Messages()) != 0 {
					t.Errorf("the relay accepted %d messages, want none", len(srv.Messages()))
				}
			})
		}
	})

	t.Run("refused before connecting", func(t *testing.T) {
		for _, c := range []struct {
			name   string
			relay  bool
			to     string
			stderr string
		}{
			{"mail off", false, "reader@example.org", "pisati: nothing was sent: mail is off. Set the smtp section first."},
			{"not an address", true, "Reader <reader@example.org>", "pisati: nothing was sent: the address given is not one Pisati " +
				"can send to, because it has a display name, a comment or angle brackets. Give one address alone, such as " +
				"name@example.org."},
		} {
			t.Run(c.name, func(t *testing.T) {
				s := newSite(t)
				if c.relay {
					srv := startMailRelay(t, relaytest.Config{Security: relaytest.Implicit, Cert: ca.Cert})
					withRelay(t, s, srv, "tls", ca)
				}
				r := s.run(t, "mail", "test", c.to)
				check(t, r)
				if r.code != 1 || r.stdout != "" || r.stderr != c.stderr+"\n" {
					t.Errorf("mail test = %d\nstdout %q\nstderr %q\nwant 1 and stderr %q", r.code, r.stdout, r.stderr, c.stderr)
				}
			})
		}
	})
}

// TestCheckFailureNeitherLineOnlyForNoMechanism: the line that says the
// relay offers neither PLAIN nor LOGIN is printed for ErrNoMechanism
// alone, never for another failure of the sign-in.
func TestCheckFailureNeitherLineOnlyForNoMechanism(t *testing.T) {
	t.Parallel()

	const neither = "the relay offers neither PLAIN nor LOGIN, the only ways Pisati signs in, so it did not sign in"
	other := errors.New("some other failure")
	for name, c := range map[string]struct {
		err  error
		want bool
	}{
		"no mechanism":         {&relay.Failure{Kind: relay.ErrAuth, Cause: relay.ErrNoMechanism}, true},
		"another auth failure": {&relay.Failure{Kind: relay.ErrAuth, Cause: other}, false},
	} {
		got := checkFailure(c.err, config.SMTP{Port: 465})
		if (got != nil && got.Error() == neither) != c.want {
			t.Errorf("%s: checkFailure = %v; the neither line printed: want %v", name, got, c.want)
		}
	}
}
