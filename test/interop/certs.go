// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package interop

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"time"
)

// Hosts returns the names the lab's servers have, each answered by the
// proxy with a certificate of its own.
func Hosts() []string { return []string{PisatiHost, MastodonHost, GoToSocialHost, CaptureHost} }

// The names of the lab's servers, as every other server in the lab and the
// driver reach them: Pisati, the two targets, and capture, the account that
// records the signed requests it is sent.
const (
	PisatiHost     = "pisati.interop.test"
	MastodonHost   = "mastodon.interop.test"
	GoToSocialHost = "gotosocial.interop.test"
	CaptureHost    = "capture.interop.test"
)

// certLife is how long the lab's authority and certificates last: far
// longer than a run, and short enough that none outlives its day by much.
const certLife = 24 * time.Hour

// authority is a throw-away certificate authority, made for one run.
type authority struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  []byte
}

// newAuthority makes a certificate authority that is valid from now on,
// for certLife.
func newAuthority(now time.Time) (*authority, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("making the authority's key: %w", err)
	}
	serial, err := newSerial()
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "Pisati interop lab"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(certLife),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, fmt.Errorf("making the authority's certificate: %w", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, fmt.Errorf("reading the authority's certificate: %w", err)
	}
	return &authority{cert: cert, key: key, pem: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})}, nil
}

// issue makes a certificate for host, which the authority signs, and
// returns it and its key, both PEM.
func (a *authority) issue(host string, now time.Time) (certPEM, keyPEM []byte, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("making the key of %s: %w", host, err)
	}
	serial, err := newSerial()
	if err != nil {
		return nil, nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: host},
		DNSNames:     []string{host},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(certLife),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, a.cert, &key.PublicKey, a.key)
	if err != nil {
		return nil, nil, fmt.Errorf("making the certificate of %s: %w", host, err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, fmt.Errorf("writing the key of %s: %w", host, err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), nil
}

// newSerial returns a random certificate serial number of 127 bits.
func newSerial() (*big.Int, error) {
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return nil, fmt.Errorf("making a serial number: %w", err)
	}
	return serial, nil
}

// writeCerts writes the authority's certificate to trust/ca.pem, which
// every server reads, and each host's certificate and key to caddy/, which
// the proxy alone reads, under dir. The directories and the public files
// are open to every user, as the containers run as users of their own; the
// keys are the owner's, and the proxy runs as root.
func writeCerts(dir string, a *authority, now time.Time) error {
	trust, caddy := filepath.Join(dir, "trust"), filepath.Join(dir, "caddy")
	for _, d := range []string{trust, caddy} {
		if err := os.MkdirAll(d, 0o755); err != nil { //nolint:gosec // G301: the containers read it as other users
			return fmt.Errorf("making %s: %w", d, err)
		}
		if err := os.Chmod(d, 0o755); err != nil { //nolint:gosec // G302: the same
			return fmt.Errorf("opening %s to the containers: %w", d, err)
		}
	}
	if err := os.WriteFile(filepath.Join(trust, "ca.pem"), a.pem, 0o644); err != nil { //nolint:gosec // G306: a certificate, read by the containers
		return fmt.Errorf("writing the authority's certificate: %w", err)
	}
	for _, host := range Hosts() {
		name := host[:len(host)-len(".interop.test")]
		certPEM, keyPEM, err := a.issue(host, now)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(caddy, name+".pem"), certPEM, 0o644); err != nil { //nolint:gosec // G306: the same
			return fmt.Errorf("writing the certificate of %s: %w", host, err)
		}
		if err := os.WriteFile(filepath.Join(caddy, name+"-key.pem"), keyPEM, 0o600); err != nil {
			return fmt.Errorf("writing the key of %s: %w", host, err)
		}
	}
	return nil
}
