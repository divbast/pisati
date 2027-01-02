// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"log/slog"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// smtpPasswordSeed is the relay password the tests write: text, with a
// letter outside English, so that a leak of it is easy to see.
const smtpPasswordSeed = "cmd-relay-passw\u00f6rd-for-the-tests"

// writeSMTPPassword writes text to a file smtp-password in a new
// directory, mode mode, and returns its path.
func writeSMTPPassword(t *testing.T, text string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "smtp-password")
	writeMode(t, path, text, mode)
	return path
}

// TestLoadSMTPPassword reads the relay's password from each source it may
// come from, and refuses each file it cannot use, never showing what the
// file holds.
func TestLoadSMTPPassword(t *testing.T) {
	logs := &stream{}
	log := slog.New(slog.NewJSONHandler(logs, nil))

	got, err := loadSMTPPassword(t.Context(), config.NoSecret{}, nil, log)
	if err != nil || got.Reveal() != nil {
		t.Errorf("with mail off: %v; want the zero Secret", err)
	}
	for name, text := range map[string]string{
		"bare": smtpPasswordSeed, "LF": smtpPasswordSeed + "\n", "CR LF": smtpPasswordSeed + "\r\n",
	} {
		got, err := loadSMTPPassword(t.Context(), config.FromFile{Path: writeSMTPPassword(t, text, 0o400)}, nil, log)
		if err != nil || string(got.Reveal()) != smtpPasswordSeed {
			t.Errorf("%s: %v; want the password without its line break", name, err)
		}
	}
	if len(logs.String()) != 0 {
		t.Errorf("a file only its owner reads was warned of: %s", logs.String())
	}

	creds := t.TempDir()
	writeMode(t, filepath.Join(creds, "pisati-smtp-password"), smtpPasswordSeed+"\n", 0o444)
	got, err = loadSMTPPassword(t.Context(), config.FromCredential{Name: "pisati-smtp-password"}, os.DirFS(creds), log)
	if err != nil || string(got.Reveal()) != smtpPasswordSeed {
		t.Errorf("from the credential: %v; want the password", err)
	}
	if !strings.Contains(logs.String(), `"msg":"mail relay password file readable by others"`) ||
		!strings.Contains(logs.String(), `"credential":"pisati-smtp-password"`) {
		t.Errorf("a credential others can read was not warned of: %s", logs.String())
	}
	if _, err := loadSMTPPassword(t.Context(), config.FromCredential{Name: "pisati-smtp-password"}, nil, log); err == nil {
		t.Error("a credential with no credentials directory was read")
	}
	if _, err := loadSMTPPassword(t.Context(), config.Generated{}, nil, log); err == nil {
		t.Error("a generated password was taken")
	}

	const named = "the password file %s, which smtp.password_file (PISATI_SMTP_PASSWORD_FILE) names"
	for name, tc := range map[string]struct {
		path func(t *testing.T) string
		want string
	}{
		"too long": {
			path: func(t *testing.T) string {
				return writeSMTPPassword(t, smtpPasswordSeed+strings.Repeat("s", 1025-len(smtpPasswordSeed)), 0o400)
			},
			want: "because it holds more than 1,024 bytes, which is far more than a password needs. Check that it is the " +
				"right file. Pisati does not show what it holds",
		},
		"empty": {
			path: func(t *testing.T) string { return writeSMTPPassword(t, "\n", 0o400) },
			want: "because it is empty. Put the mail relay's password in it",
		},
		"two lines": {
			path: func(t *testing.T) string { return writeSMTPPassword(t, smtpPasswordSeed+"\nmore\n", 0o400) },
			want: "because it holds a character that a password never holds, such as a tab or a second line, or text " +
				"that is not UTF-8. Put the password alone in it, on one line. Pisati does not show what it holds",
		},
		"not UTF-8": {
			path: func(t *testing.T) string { return writeSMTPPassword(t, smtpPasswordSeed+"\xff", 0o400) },
			want: "or text that is not UTF-8",
		},
		"a directory": {
			path: func(t *testing.T) string { return t.TempDir() },
			want: "because it is not a regular file. Give the path of the regular file that holds the password",
		},
		"others may change it": {
			path: func(t *testing.T) string { return writeSMTPPassword(t, smtpPasswordSeed, 0o620) },
			want: "because its mode, 0620, lets users other than its owner change it.",
		},
		"missing": {
			path: func(t *testing.T) string { return filepath.Join(t.TempDir(), "none") },
			want: "because there is no such file. Check that it names the file that holds the mail relay's password",
		},
	} {
		path := tc.path(t)
		_, err := loadSMTPPassword(t.Context(), config.FromFile{Path: path}, nil, log)
		if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "the password file "+path) ||
			strings.Contains(err.Error(), smtpPasswordSeed) {
			t.Errorf("%s: %v; want an error saying %q, of "+named, name, err, tc.want, path)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := loadSMTPPassword(ctx, config.FromFile{Path: writeSMTPPassword(t, smtpPasswordSeed, 0o400)}, nil, log); !errors.Is(err,
		context.Canceled) {
		t.Errorf("a stopped read: %v, want context.Canceled", err)
	}
	if strings.Contains(logs.String(), smtpPasswordSeed) {
		t.Error("the log holds the password")
	}
}

// certificatePEM returns a self-signed CA certificate in PEM form.
func certificatePEM(t *testing.T) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "relay test CA"},
		NotBefore: time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC), NotAfter: time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func TestLoadRelayRoots(t *testing.T) {
	ca := certificatePEM(t)
	write := func(t *testing.T, data []byte) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "relay-ca.pem")
		writeMode(t, path, string(data), 0o444)
		return path
	}

	if pool, err := loadRelayRoots(t.Context(), ""); err != nil || pool == nil {
		t.Errorf("with no file: %v, %v; want the system's roots", pool, err)
	}
	pool, err := loadRelayRoots(t.Context(), write(t, ca))
	if err != nil || pool == nil {
		t.Fatalf("a file with a certificate: %v", err)
	}
	block, _ := pem.Decode(ca)
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cert.Verify(x509.VerifyOptions{Roots: pool, CurrentTime: time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)}); err != nil {
		t.Errorf("the file's certificate is not among the roots: %v", err)
	}

	for name, tc := range map[string]struct {
		data []byte
		want string
	}{
		"no certificate": {
			[]byte("this is not a certificate\n"),
			"because it holds no certificate in PEM form. Put the certificates the mail relay's certificate chains to in it",
		},
		"empty": {nil, "because it holds no certificate in PEM form"},
		"1 MiB and a byte": {
			append(append([]byte{}, ca...), []byte(strings.Repeat("#", 1<<20+1-len(ca)))...),
			"because it holds more than 1,048,576 bytes, which is far more than a set of certificates needs",
		},
	} {
		path := write(t, tc.data)
		_, err := loadRelayRoots(t.Context(), path)
		if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "the CA file "+path+
			", which smtp.ca_file (PISATI_SMTP_CA_FILE) names") {
			t.Errorf("%s: %v; want an error saying %q", name, err, tc.want)
		}
	}
	// A file of exactly 1 MiB is read.
	full := append(append([]byte{}, ca...), []byte(strings.Repeat("#", 1<<20-len(ca)))...)
	if _, err := loadRelayRoots(t.Context(), write(t, full)); err != nil {
		t.Errorf("a file of 1 MiB: %v", err)
	}
	if _, err := loadRelayRoots(t.Context(), filepath.Join(t.TempDir(), "none")); err == nil ||
		!strings.Contains(err.Error(), "there is no such file. Check that it names the file of PEM certificates") {
		t.Errorf("a missing file: %v", err)
	}
}

// TestNoSystemCertificates: Go returns an empty set and no error for a
// system that has no certificates, as with SSL_CERT_FILE naming a file that
// does not exist, and Pisati says so.
func TestNoSystemCertificates(t *testing.T) {
	err := checkSystemRoots(x509.NewCertPool(), nil)
	if err == nil || !strings.Contains(err.Error(), "none was found. Check that the file SSL_CERT_FILE names") {
		t.Errorf("with no certificate: %v, want it refused", err)
	}
}

// TestServeReportsEveryRelayFile: a setup token file, a password file and a
// CA file that serve cannot use are all refused at one start, before the
// state directory is touched, and none shows what it holds.
func TestServeReportsEveryRelayFile(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.env["PISATI_SETUP_TOKEN_FILE"] = writeSetupToken(t, "\n", 0o400)
	s.env["PISATI_SMTP_HOST"] = "smtp.example.org"
	s.env["PISATI_SMTP_USERNAME"] = "pisati"
	s.env["PISATI_SMTP_SENDER"] = "noreply@example.org"
	s.env["PISATI_SMTP_PASSWORD_FILE"] = writeSMTPPassword(t, smtpPasswordSeed+"\nmore\n", 0o400)
	s.env["PISATI_SMTP_CA_FILE"] = writeMode2(t, "not a certificate")
	holdPorts(t, s)
	r := s.run(t, "serve")
	for _, want := range []string{"the setup token", "the password file", "the CA file"} {
		if !strings.Contains(r.stderr, want) {
			t.Errorf("serve's refusal does not tell of %s:\n%s", want, r.stderr)
		}
	}
	if strings.Contains(r.stdout+r.stderr, smtpPasswordSeed) {
		t.Error("serve's output holds the password")
	}
	if r.code != 1 {
		t.Errorf("serve = %d, want 1", r.code)
	}
}

// writeMode2 writes text to a file in a new directory, mode 0444, and
// returns its path.
func writeMode2(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "relay-ca.pem")
	writeMode(t, path, text, 0o444)
	return path
}
