// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"net"
	"strconv"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/relay/relaytest"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// TestServeLogsRelay: pisati serve says once as it starts that mail goes
// through the relay, naming its host, port and security and never the
// password; with no smtp section, that mail is off.
func TestServeLogsRelay(t *testing.T) {
	testtier.Slow(t)
	t.Run("on", func(t *testing.T) {
		s := newSite(t)
		ca := relaytest.NewCA(t, "127.0.0.1")
		srv := startMailRelay(t, relaytest.Config{Security: relaytest.Implicit, Cert: ca.Cert})
		withRelay(t, s, srv, "tls", ca)
		v := s.serve(t)
		v.stop()
		recs := v.stdout.logged(t, mailOnLine)
		if len(recs) != 1 {
			t.Fatalf("logged %q %d times, want once:\n%s", mailOnLine, len(recs), v.stdout.String())
		}
		r := recs[0]
		if r["host"] != srv.Host || r["port"] != float64(srv.Port) || r["security"] != "tls" {
			t.Errorf("logged %v, want host %s, port %d and security tls", r, srv.Host, srv.Port)
		}
		if n := len(v.stdout.logged(t, mailOffLine)); n != 0 {
			t.Errorf("logged %q %d times with mail on, want never", mailOffLine, n)
		}
		if strings.Contains(v.stdout.String(), smtpPasswordSeed) {
			t.Error("the log holds the relay's password")
		}
	})
	t.Run("off", func(t *testing.T) {
		s := newSite(t)
		v := s.serve(t)
		v.stop()
		if n := len(v.stdout.logged(t, mailOffLine)); n != 1 {
			t.Errorf("logged %q %d times, want once:\n%s", mailOffLine, n, v.stdout.String())
		}
		if n := len(v.stdout.logged(t, mailOnLine)); n != 0 {
			t.Errorf("logged %q %d times with mail off, want never", mailOnLine, n)
		}
	})
}

// TestHealthzIgnoresRelay: a relay that cannot be reached stops neither
// pisati serve's start nor /healthz, which serve waits on.
func TestHealthzIgnoresRelay(t *testing.T) {
	testtier.Slow(t)
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr, ok := l.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("a TCP listener is at %T", l.Addr())
	}
	port := addr.Port
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	s := newSite(t)
	s.env["PISATI_SMTP_HOST"] = "127.0.0.1"
	s.env["PISATI_SMTP_PORT"] = strconv.Itoa(port)
	s.env["PISATI_SMTP_SECURITY"] = "tls"
	s.env["PISATI_SMTP_USERNAME"] = mailTestUser
	s.env["PISATI_SMTP_SENDER"] = "noreply@blog.example"
	s.env["PISATI_SMTP_PASSWORD_FILE"] = writeSMTPPassword(t, smtpPasswordSeed+"\n", 0o400)
	v := s.serve(t)
	v.stop()
	if n := len(v.stdout.logged(t, mailOnLine)); n != 1 {
		t.Errorf("logged %q %d times, want once:\n%s", mailOnLine, n, v.stdout.String())
	}
}
