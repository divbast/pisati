// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"time"

	"github.com/pisati-platform/pisati/internal/config"
)

// The files the ca command writes, each in the directory it is given.
const (
	// authorityFile holds the authority's certificate: what a client
	// trusts, as smtp.ca_file names it.
	authorityFile = "ca.pem"
	// certificateFile holds the server's certificate and then the
	// authority's.
	certificateFile = "cert.pem"
	// keyFile holds the server's private key.
	keyFile = "key.pem"
)

// authorityBefore and authorityAfter bound a certificate's validity
// around the instant of its making: a clock a little behind is still
// inside it, and a run is over long before it ends.
const (
	authorityBefore = time.Hour
	authorityAfter  = 24 * time.Hour
)

// authorityCommand is browserseed ca: args are the directory the files go
// to, a full path that exists, and the host the server's certificate is
// for.
func authorityCommand(args []string, clock func() time.Time) error {
	if len(args) != 2 {
		return fmt.Errorf("give the directory and the host, and nothing else: %d arguments were given", len(args))
	}
	return mintAuthority(args[0], args[1], clock)
}

// mintAuthority makes a new authority and a certificate it signs for
// host, a name or an address with no port, good from an hour before
// clock's time to a day after it, and writes the authority's certificate,
// the server's certificate with the authority's after it, and the
// server's key, as PEM, to ca.pem, cert.pem and key.pem in dir, each
// readable by its owner alone. It never overwrites a file: one that
// exists is an error.
func mintAuthority(dir, host string, clock func() time.Time) error {
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("the directory %q is not a full path", dir)
	}
	named, err := config.ParseSMTPHost(host)
	if err != nil {
		return fmt.Errorf("the host: %w", err)
	}
	name, ok := named.Get()
	if !ok {
		return errors.New("give the host the certificate is for")
	}
	files, err := authorityFor(name, clock())
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	for _, f := range []struct {
		name string
		data []byte
	}{{authorityFile, files.authority}, {certificateFile, files.certificate}, {keyFile, files.key}} {
		if err = writeNew(root, f.name, f.data); err != nil {
			break
		}
	}
	return errors.Join(err, root.Close())
}

// authorityFiles is what mintAuthority writes, as PEM.
type authorityFiles struct {
	authority, certificate, key []byte
}

// authorityFor makes the authority and the certificate for host, valid
// around now.
func authorityFor(host string, now time.Time) (authorityFiles, error) {
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return authorityFiles{}, err
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "browser suite authority"},
		NotBefore: now.Add(-authorityBefore), NotAfter: now.Add(authorityAfter),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, template, template, &caKey.PublicKey, caKey)
	if err != nil {
		return authorityFiles{}, fmt.Errorf("make the authority's certificate: %w", err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		return authorityFiles{}, fmt.Errorf("read the authority's certificate: %w", err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return authorityFiles{}, err
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, serverTemplate(host, now), caCert, &key.PublicKey, caKey)
	if err != nil {
		return authorityFiles{}, fmt.Errorf("make the server's certificate: %w", err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return authorityFiles{}, err
	}
	return authorityFiles{
		authority:   pemOf("CERTIFICATE", caDER),
		certificate: append(pemOf("CERTIFICATE", leafDER), pemOf("CERTIFICATE", caDER)...),
		key:         pemOf("PRIVATE KEY", keyDER),
	}, nil
}

// serverTemplate is the template of a server's certificate for host, an
// address or a name, good around now.
func serverTemplate(host string, now time.Time) *x509.Certificate {
	c := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: host},
		NotBefore: now.Add(-authorityBefore), NotAfter: now.Add(authorityAfter),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		c.IPAddresses = []net.IP{ip.AsSlice()}
	} else {
		c.DNSNames = []string{host}
	}
	return c
}

// pemOf returns der as a PEM block of kind.
func pemOf(kind string, der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der})
}

// writeNew writes data to a new file name in root, readable by its owner
// alone, and fails when name exists.
func writeNew(root *os.Root, name string, data []byte) (err error) {
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Close())
}
