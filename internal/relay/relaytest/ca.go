// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package relaytest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"net/netip"
	"testing"
	"time"
)

// CA is a certificate authority made for one test, and a certificate it
// signed for a server.
type CA struct {
	// Pool trusts the authority alone: give it as a client's roots.
	Pool *x509.CertPool
	// Cert is the server's certificate, its chain and its key.
	Cert tls.Certificate
}

// validity returns the certificates' validity, from 1990 to 2200, so that
// a synctest bubble's clock, which starts in 2000, is inside it.
func validity() (from, until time.Time) {
	return time.Date(1990, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2200, 1, 1, 0, 0, 0, 0, time.UTC)
}

// NewCA returns a new authority, and a certificate it signed for host: an
// IP address, such as 127.0.0.1, or a DNS name. It fails the test when a
// key or a certificate cannot be made.
func NewCA(t testing.TB, host string) CA {
	t.Helper()
	caKey := newKey(t)
	validFrom, validUntil := validity()
	ca := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "relaytest authority"},
		NotBefore: validFrom, NotAfter: validUntil, IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("relaytest: make the authority's certificate: %v", err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatalf("relaytest: read the authority's certificate: %v", err)
	}
	leafKey := newKey(t)
	leafDER, err := x509.CreateCertificate(rand.Reader, leaf(host, 2), caCert, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("relaytest: make the server's certificate: %v", err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(caCert)
	return CA{Pool: pool, Cert: tls.Certificate{Certificate: [][]byte{leafDER, caDER}, PrivateKey: leafKey}}
}

// SelfSigned returns a certificate for host that is signed by its own key,
// so that no pool but one holding it trusts it.
func SelfSigned(t testing.TB, host string) tls.Certificate {
	t.Helper()
	key := newKey(t)
	tmpl := leaf(host, 3)
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("relaytest: make a self-signed certificate: %v", err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// leaf returns the template of a server's certificate for host.
func leaf(host string, serial int64) *x509.Certificate {
	validFrom, validUntil := validity()
	c := &x509.Certificate{
		SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: host},
		NotBefore: validFrom, NotAfter: validUntil, KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		c.IPAddresses = []net.IP{ip.AsSlice()}
	} else {
		c.DNSNames = []string{host}
	}
	return c
}

// newKey returns a new P-256 key, failing the test when it cannot.
func newKey(t testing.TB) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("relaytest: make a key: %v", err)
	}
	return key
}
