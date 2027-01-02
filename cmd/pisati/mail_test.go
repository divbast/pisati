// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"mime/quotedprintable"
	netmail "net/mail"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/mailkit"
	"github.com/pisati-platform/pisati/internal/relay"
	"github.com/pisati-platform/pisati/internal/relay/relaytest"
	"github.com/pisati-platform/pisati/internal/testtier"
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

// wantTestMessage checks srv accepted one message, pisati mail test's,
// from noreply@blog.example to to, as the approved words have it.
func wantTestMessage(t *testing.T, srv *relaytest.Server, to string) {
	t.Helper()
	msgs := srv.Messages()
	if len(msgs) != 1 || len(msgs[0].To) != 1 || msgs[0].To[0] != to || msgs[0].From != "noreply@blog.example" {
		t.Fatalf("the relay accepted %d messages, want one from noreply@blog.example to %s", len(msgs), to)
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
				wantTestMessage(t, srv, c.to)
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
		"no mechanism":         {&relay.FailureError{Kind: relay.ErrAuth, Cause: relay.ErrNoMechanism}, true},
		"another auth failure": {&relay.FailureError{Kind: relay.ErrAuth, Cause: other}, false},
	} {
		got := checkFailure(c.err, config.SMTP{Port: 465})
		if (got != nil && got.Error() == neither) != c.want {
			t.Errorf("%s: checkFailure = %v; the neither line printed: want %v", name, got, c.want)
		}
	}
}

// TestCheckFailureNamesTheCause: a temporary answer at the sign-in is not
// told as a wrong password, and a TLS that could not start not as a
// certificate refused.
func TestCheckFailureNamesTheCause(t *testing.T) {
	t.Parallel()

	busy := &relay.RefusalError{Reply: mailkit.ParseReply(454, "4.7.0 Temporary authentication failure"), Stage: mail.StageConnect}
	bad := &relay.RefusalError{Reply: mailkit.ParseReply(535, "5.7.8 Bad credentials"), Stage: mail.StageConnect}
	for name, c := range map[string]struct {
		kind, cause error
		want        string
	}{
		"busy": {relay.ErrAuth, busy, "the relay could not sign Pisati in now (454). The relay says this is temporary, so the " +
			"username and password may be right. Try again later"},
		"wrong password": {relay.ErrAuth, bad, "the relay refused the username or password (535)"},
		"old TLS": {
			relay.ErrTLS, errors.New("remote error: tls: protocol version not supported"),
			"Pisati and the relay could not start TLS: remote error: tls: protocol version not supported. Pisati needs " +
				`TLS 1.2 or newer. Check also that smtp.port and smtp.security match: port 465 needs "tls", and port 587 ` +
				`needs "starttls"`,
		},
		"certificate": {
			relay.ErrTLS, &tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{}},
			"the relay's certificate was not accepted: x509: certificate signed by unknown authority. If your relay uses a " +
				"private CA, set smtp.ca_file",
		},
	} {
		got := checkFailure(&relay.FailureError{Kind: c.kind, Cause: c.cause}, config.SMTP{Port: 465})
		if got == nil || got.Error() != c.want {
			t.Errorf("%s: checkFailure = %q, want %q", name, got, c.want)
		}
	}
}

// withMailOn gives s an smtp section whose relay is never reached: the
// commands that queue mail only write the database.
func withMailOn(t *testing.T, s *site) {
	t.Helper()
	s.env["PISATI_SMTP_HOST"] = "relay.example"
	s.env["PISATI_SMTP_USERNAME"] = mailTestUser
	s.env["PISATI_SMTP_SENDER"] = "noreply@blog.example"
	s.env["PISATI_SMTP_PASSWORD_FILE"] = writeSMTPPassword(t, smtpPasswordSeed+"\n", 0o400)
}

// runIn runs a command of s with stdin as its standard input.
func (s *site) runIn(t *testing.T, stdin string, args ...string) result {
	t.Helper()
	h, stdout, stderr := s.host(args...)
	h.Stdin = strings.NewReader(stdin)
	ctx, cancel := context.WithTimeout(t.Context(), runWithin)
	defer cancel()
	code := run(ctx, h)
	return result{code: code, stdout: stdout.String(), stderr: stderr.String()}
}

// confirmed gives the account name a confirmed address, which the
// commands that queue mail count and never open.
func confirmed(t *testing.T, s *site, name string) {
	t.Helper()
	execIn(t, s.state, `INSERT INTO account_addresses (user_id, address, lookup, confirmed_at)
		SELECT id, x'00', randomblob(32), 1 FROM users WHERE username = ?`, name)
}

// mailUsersSite returns a migrated site with mail on and serve started once,
// with the accounts ana, bob and cy, active with an address; dis, disabled,
// with one; and bare, active with none.
func mailUsersSite(t *testing.T) *site {
	t.Helper()
	s := newSite(t)
	withMailOn(t, s)
	s.mustRun(t, "migrate")
	for _, c := range []struct {
		name string
		st   account.State
		addr bool
	}{
		{"ana", account.StateActive, true},
		{"bob", account.StateActive, true},
		{"cy", account.StateActive, true},
		{"dis", account.StateDisabled, true},
		{"bare", account.StateActive, false},
	} {
		makeAccount(t, s, c.name, account.RoleUser, c.st)
		if c.addr {
			confirmed(t, s, c.name)
		}
	}
	s.servedOnce(t)
	return s
}

// TestMailUsersCmd: pisati mail users queues the message, reading its
// text from standard input or a file, and says in the approved words how
// many accounts will get it; to one account, it says the same of one; it
// logs that it queued it, never its subject or text. Each refusal is one
// line and queues nothing: mail off, serve not started once, an account
// that cannot get it, a subject or text out of bounds.
func TestMailUsersCmd(t *testing.T) {
	testtier.Slow(t)
	const text = "The site will be down on Sunday.\n"
	done := func(n int) string {
		return strconv.Itoa(n) + " account(s) with a confirmed address will get the message. It goes out in the " +
			"background while pisati serve runs.\n"
	}
	queued := func(s *site) int {
		return query(t, s.state, `SELECT count(*) FROM mailings WHERE kind = 'admin'`) +
			query(t, s.state, `SELECT count(*) FROM admin_messages`)
	}

	t.Run("mail off", func(t *testing.T) {
		s := newSite(t)
		s.mustRun(t, "migrate")
		wantRefused(t, s.runIn(t, text, "mail", "users", "--subject", "Maintenance"),
			"pisati: nothing was sent: mail is off. Set the smtp section first.")
	})
	t.Run("serve first", func(t *testing.T) {
		s := newSite(t)
		withMailOn(t, s)
		s.mustRun(t, "migrate")
		before := stateFiles(t, s.state)
		wantRefused(t, s.runIn(t, text, "mail", "users", "--subject", "Maintenance"), serveFirst)
		wantUnchanged(t, s.state, before)
	})
	t.Run("everyone, from standard input", func(t *testing.T) {
		s := mailUsersSite(t)
		r := s.runIn(t, text, "mail", "users", "--subject", "Maintenance")
		wantSaidLogging(t, r, done(3), logged{
			level: "INFO", msg: "an admin message was queued",
			fields: map[string]string{"by": "operator-cli", "recipients": "3"},
		})
		if strings.Contains(r.stderr, "Maintenance") || strings.Contains(r.stderr, "Sunday") {
			t.Errorf("the log holds the subject or the text:\n%s", r.stderr)
		}
		if n := query(t, s.state, `SELECT count(*) FROM admin_messages WHERE subject = 'Maintenance' AND CAST(body AS TEXT) = ?`, text); n != 1 {
			t.Errorf("%d admin messages hold the subject and text, want 1", n)
		}
		if n := query(t, s.state, `SELECT count(*) FROM mailings WHERE kind = 'admin' AND state = 'waiting'`); n != 1 {
			t.Errorf("%d admin mailings wait, want 1", n)
		}
		if n := query(t, s.state, `SELECT count(*) FROM river_job WHERE kind = 'mailing'`); n != 1 {
			t.Errorf("%d mailing jobs are queued, want 1", n)
		}
	})
	t.Run("one account, from a file", func(t *testing.T) {
		s := mailUsersSite(t)
		path := filepath.Join(t.TempDir(), "message.txt")
		writeMode(t, path, text, 0o600)
		r := s.run(t, "mail", "users", "--subject", "Maintenance", "--to", "bob", "--file", path)
		wantSaidLogging(t, r, done(1), logged{
			level: "INFO", msg: "an admin message was queued",
			fields: map[string]string{"by": "operator-cli", "recipients": "1"},
		})
		if n := query(t, s.state, `SELECT count(*) FROM river_job WHERE kind = 'mailing' AND instr(CAST(args AS TEXT), 'account') > 0`); n != 1 {
			t.Errorf("%d mailing jobs name the account, want 1", n)
		}
	})
	t.Run("an account that cannot get it", func(t *testing.T) {
		s := mailUsersSite(t)
		for _, name := range []string{"dis", "bare", "zed"} {
			wantRefused(t, s.runIn(t, text, "mail", "users", "--subject", "Maintenance", "--to", name),
				"pisati: nothing was sent: "+name+" has no confirmed email address, or is not active.")
		}
		if n := queued(s); n != 0 {
			t.Errorf("%d rows were stored, want none", n)
		}
	})
	t.Run("out of bounds", func(t *testing.T) {
		s := mailUsersSite(t)
		subject := "pisati: nothing was sent: the subject must be 1 to 200 characters, and not only spaces."
		body := "pisati: nothing was sent: the text must be UTF-8, at most 64 KiB, and not only spaces."
		wantRefused(t, s.runIn(t, text, "mail", "users", "--subject", ""), subject)
		wantRefused(t, s.runIn(t, text, "mail", "users", "--subject", strings.Repeat("x", 201)), subject)
		wantRefused(t, s.runIn(t, "", "mail", "users", "--subject", "S"), body)
		wantRefused(t, s.runIn(t, "  \n", "mail", "users", "--subject", "S"), body)
		wantRefused(t, s.runIn(t, strings.Repeat("a", 64<<10+1), "mail", "users", "--subject", "S"), body)
		wantRefused(t, s.runIn(t, "bad \xff text", "mail", "users", "--subject", "S"), body)
		r := s.runIn(t, text, "mail", "users", "--subject", "S", "--file", filepath.Join(t.TempDir(), "none.txt"))
		if r.code != 1 || r.stdout != "" || !strings.HasPrefix(r.stderr, "pisati: nothing was sent: Pisati cannot read the file ") ||
			!strings.HasSuffix(r.stderr, ".\n") {
			t.Errorf("a missing file: exit %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
		}
		if n := queued(s); n != 0 {
			t.Errorf("%d rows were stored, want none", n)
		}
	})
	t.Run("no account qualifies", func(t *testing.T) {
		s := mailUsersSite(t)
		execIn(t, s.state, `DELETE FROM account_addresses`)
		wantRefused(t, s.runIn(t, text, "mail", "users", "--subject", "S"),
			"pisati: nothing was sent: no active account has a confirmed email address.")
		if n := queued(s); n != 0 {
			t.Errorf("%d rows were stored, want none", n)
		}
	})
	t.Run("the limits", func(t *testing.T) {
		s := mailUsersSite(t)
		r := s.runIn(t, strings.Repeat("a", 64<<10), "mail", "users", "--subject", strings.Repeat("x", 200))
		if r.code != 0 || r.stdout != done(3) {
			t.Errorf("at the limits: exit %d, stdout %q, stderr %q; want 0", r.code, r.stdout, r.stderr)
		}
	})
	t.Run("no subject", func(t *testing.T) {
		s := mailUsersSite(t)
		if r := s.runIn(t, text, "mail", "users"); r.code != exitUsage || r.stdout != "" {
			t.Errorf("exit %d, stdout %q; want %d, nothing", r.code, r.stdout, exitUsage)
		}
	})
	t.Run("help", func(t *testing.T) {
		s := newSite(t)
		r := s.run(t, "mail", "users", "--help")
		if r.code != 0 || !strings.Contains(r.stdout, "marketing") {
			t.Errorf("help: exit %d, stdout %q; want 0 and the word marketing", r.code, r.stdout)
		}
	})
}
