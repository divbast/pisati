// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// authorityClock is the instant the tests make the authority at.
var authorityClock = func() time.Time { return time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC) }

// mint runs browserseed's ca command for host, with dir, and fails the
// test when it does not succeed.
func mint(t *testing.T, dir, host string) {
	t.Helper()
	if err := run(t.Context(), []string{"ca", dir, host}, strings.NewReader(""), io.Discard, authorityClock); err != nil {
		t.Fatalf("run ca %s: %v", host, err)
	}
}

// read returns the file name of dir.
func read(t *testing.T, dir, name string) []byte {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := root.Close(); err != nil {
			t.Error(err)
		}
	}()
	data, err := root.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// parsed returns the certificates in the PEM file name of dir.
func parsed(t *testing.T, dir, name string) []*x509.Certificate {
	t.Helper()
	data := read(t, dir, name)
	var certs []*x509.Certificate
	for block, rest := pem.Decode(data); block != nil; block, rest = pem.Decode(rest) {
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		certs = append(certs, c)
	}
	return certs
}

// TestCaMakesACertificateThatChainsToItsAuthority: the certificate is for the
// host it was asked for, an address or a name, chains to the authority
// alone, and holds the key the key file does; all of it good at the time
// the run was given, and for no more than a day after it.
func TestCaMakesACertificateThatChainsToItsAuthority(t *testing.T) {
	for _, host := range []string{"127.0.0.1", "localhost"} {
		t.Run(host, func(t *testing.T) {
			dir := t.TempDir()
			mint(t, dir, host)
			roots := x509.NewCertPool()
			authority := parsed(t, dir, "ca.pem")
			if len(authority) != 1 || !authority[0].IsCA {
				t.Fatalf("ca.pem holds %d certificates, want one authority", len(authority))
			}
			roots.AddCert(authority[0])
			chain := parsed(t, dir, "cert.pem")
			if len(chain) == 0 {
				t.Fatal("cert.pem holds no certificate")
			}
			now := authorityClock()
			if _, err := chain[0].Verify(x509.VerifyOptions{
				Roots: roots, CurrentTime: now, DNSName: host, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
			}); err != nil {
				t.Errorf("the certificate does not verify for %s at the run's time: %v", host, err)
			}
			if _, err := chain[0].Verify(x509.VerifyOptions{
				Roots: roots, CurrentTime: now.Add(48 * time.Hour), DNSName: host,
			}); err == nil {
				t.Error("the certificate still verifies two days after the run")
			}
			if _, err := tls.LoadX509KeyPair(filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")); err != nil {
				t.Errorf("the key does not belong to the certificate: %v", err)
			}
		})
	}
}

// TestCaMakesAnAuthorityOfItsOwnEachTime: two runs share nothing, and
// each file is readable by its owner alone.
func TestCaMakesAnAuthorityOfItsOwnEachTime(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	mint(t, first, "127.0.0.1")
	mint(t, second, "127.0.0.1")
	for _, name := range []string{"ca.pem", "cert.pem", "key.pem"} {
		if bytes.Equal(read(t, first, name), read(t, second, name)) {
			t.Errorf("%s is the same in two runs", name)
		}
		info, err := os.Stat(filepath.Join(first, name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s has mode %v, want one only its owner reads", name, info.Mode().Perm())
		}
	}
}

// TestCaRefuses: no directory that is not a full path, no host that is
// neither an address nor a name, nothing beyond the two arguments, and no
// overwriting of what an earlier run left.
func TestCaRefuses(t *testing.T) {
	made := t.TempDir()
	mint(t, made, "127.0.0.1")
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"no host", []string{"ca", t.TempDir()}},
		{"three arguments", []string{"ca", t.TempDir(), "127.0.0.1", "more"}},
		{"a directory that is not a full path", []string{"ca", "certs", "127.0.0.1"}},
		{"a directory that is not there", []string{"ca", filepath.Join(t.TempDir(), "none"), "127.0.0.1"}},
		{"an empty host", []string{"ca", t.TempDir(), ""}},
		{"a host with a port", []string{"ca", t.TempDir(), "127.0.0.1:1025"}},
		{"files from an earlier run", []string{"ca", made, "127.0.0.1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			if err := run(t.Context(), tc.args, strings.NewReader(""), &out, authorityClock); err == nil || out.Len() != 0 {
				t.Errorf("run = %v, writing %q; want an error and nothing written", err, out.String())
			}
		})
	}
}
