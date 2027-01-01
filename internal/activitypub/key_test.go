// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package activitypub_test

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"math/big"
	"testing"

	"github.com/pisati-platform/pisati/internal/activitypub"
)

// rsaPEM is the PEM of an RSA public key of exactly bits bits. Its modulus
// is not a product of two primes: the key is only read, never used, so
// the test need not spend seconds making a real 8,192-bit key.
func rsaPEM(t *testing.T, bits int, blockType string) string {
	t.Helper()
	n := new(big.Int).Lsh(big.NewInt(1), uint(bits-1))
	n.Add(n, big.NewInt(1))
	k := &rsa.PublicKey{N: n, E: 65537}
	var der []byte
	switch blockType {
	case "PUBLIC KEY":
		var err error
		if der, err = x509.MarshalPKIXPublicKey(k); err != nil {
			t.Fatal(err)
		}
	default:
		der = x509.MarshalPKCS1PublicKey(k)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: blockType, Bytes: der}))
}

func TestPublicKeyBits(t *testing.T) {
	for _, c := range []struct {
		bits  int
		block string
		ok    bool
	}{
		{1024, "PUBLIC KEY", false},
		{2047, "PUBLIC KEY", false},
		{2048, "PUBLIC KEY", true},
		{3072, "PUBLIC KEY", true},
		{4096, "PUBLIC KEY", true},
		{4097, "PUBLIC KEY", false},
		{8192, "PUBLIC KEY", false},
		{2048, "RSA PUBLIC KEY", true},
		{1024, "RSA PUBLIC KEY", false},
	} {
		k := activitypub.PublicKey{PEM: rsaPEM(t, c.bits, c.block)}
		got, err := k.RSA(2048, 4096)
		if c.ok {
			if err != nil {
				t.Errorf("%d bits, %s: %v", c.bits, c.block, err)
			} else if got.N.BitLen() != c.bits {
				t.Errorf("%d bits, %s: key of %d bits", c.bits, c.block, got.N.BitLen())
			}
			continue
		}
		if !errors.Is(err, activitypub.ErrKey) || got != nil {
			t.Errorf("%d bits, %s: %v, %v; want ErrKey", c.bits, c.block, got, err)
		}
	}

	edPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	edDER, err := x509.MarshalPKIXPublicKey(edPub)
	if err != nil {
		t.Fatal(err)
	}
	x, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	xDER, err := x509.MarshalPKIXPublicKey(x.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	good := rsaPEM(t, 2048, "PUBLIC KEY")
	for name, p := range map[string]string{
		"empty":            "",
		"not PEM":          "MIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKCAQEA",
		"Ed25519":          string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: edDER})),
		"X25519":           string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: xDER})),
		"a private block":  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: edDER})),
		"a certificate":    string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: edDER})),
		"bad DER":          string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: []byte{0x30, 0x01}})),
		"two blocks":       good + good,
		"text after":       good + "x",
		"headers in block": string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Headers: map[string]string{"Proc-Type": "4,ENCRYPTED"}, Bytes: edDER})),
	} {
		got, err := activitypub.PublicKey{PEM: p}.RSA(2048, 4096)
		if !errors.Is(err, activitypub.ErrKey) || got != nil {
			t.Errorf("%s: %v, %v; want ErrKey", name, got, err)
		}
	}
	if _, err := (activitypub.PublicKey{PEM: good + "\n\n"}).RSA(2048, 4096); err != nil {
		t.Errorf("trailing newlines: %v", err)
	}
	if _, err := (activitypub.PublicKey{PEM: good}).RSA(4096, 2048); !errors.Is(err, activitypub.ErrKey) {
		t.Errorf("a minimum above the maximum: %v, want ErrKey", err)
	}
}
