// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package passkeytest is a software authenticator for tests: it makes
// passkeys and signs assertions with them as a browser's platform
// authenticator does, so that the tests of Pisati's passkey ceremonies
// run on real WebAuthn responses. It signs with ECDSA on P-256 and
// SHA-256 (ES256) from the standard library, and writes the little CBOR
// a response holds itself, so that it needs no module but the standard
// library. It asks for no attestation, as Pisati asks for none, and
// verifies nothing it is given: it answers what it is asked, as a test
// sets it up to.
package passkeytest

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
)

// The flags of authenticator data, as WebAuthn Level 3 §6.1 numbers them.
// idSize is how many bytes a credential ID it makes has.
const idSize = 32

const (
	flagUserPresent  = 0x01
	flagUserVerified = 0x04
	flagAttested     = 0x40
)

// Answer is how the authenticator answers one ceremony. The zero Answer
// is a user who is present and verified, as a passkey's ceremony asks.
type Answer struct {
	// Unverified leaves the user-verified flag clear, as an authenticator
	// that could not verify its user does.
	Unverified bool
	// Origin is the origin the response's client data names, in place of
	// the authenticator's own, as a page of another site would send.
	Origin string
	// NoUserHandle leaves an assertion's user handle out, as an
	// authenticator asked for a credential it was not asked to keep
	// discoverable may.
	NoUserHandle bool
}

// Passkey is one credential the authenticator holds: its ID, the user
// handle it was made for, and its key.
type Passkey struct {
	ID     []byte
	Handle []byte
	key    *ecdsa.PrivateKey
}

// Authenticator makes passkeys for one relying party, and answers its
// ceremonies with them, as the browser that runs them on a page of
// origin does. Its methods are safe for concurrent use.
type Authenticator struct {
	origin string
	rnd    io.Reader
	mu     sync.Mutex
	keys   []Passkey
}

// New returns an authenticator that holds no passkey, whose ceremonies
// run on a page of origin, as in https://blog.example, drawing its
// credential IDs from rnd.
func New(origin string, rnd io.Reader) *Authenticator {
	return &Authenticator{origin: origin, rnd: rnd}
}

// Passkeys returns the passkeys the authenticator holds, in the order it
// made them.
func (a *Authenticator) Passkeys() []Passkey {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.keys)
}

// creationOptions is what Create reads of PublicKeyCredentialCreationOptionsJSON.
type creationOptions struct {
	Challenge string `json:"challenge"`
	RP        struct {
		ID string `json:"id"`
	} `json:"rp"`
	User struct {
		ID string `json:"id"`
	} `json:"user"`
}

// requestOptions is what Get reads of PublicKeyCredentialRequestOptionsJSON.
type requestOptions struct {
	Challenge        string `json:"challenge"`
	RPID             string `json:"rpId"`
	AllowCredentials []struct {
		ID string `json:"id"`
	} `json:"allowCredentials"`
}

// Create makes a new passkey for the user and relying party options
// names, options being PublicKeyCredentialCreationOptionsJSON, as a
// server sends it for PublicKeyCredential.parseCreationOptionsFromJSON,
// and returns the credential's toJSON(), as a browser's script posts it,
// with attestation none.
func (a *Authenticator) Create(options []byte, ans Answer) ([]byte, error) {
	var o creationOptions
	if err := json.Unmarshal(options, &o); err != nil {
		return nil, fmt.Errorf("passkeytest: the creation options are not JSON of their form: %w", err)
	}
	handle, err := base64.RawURLEncoding.DecodeString(o.User.ID)
	if err != nil {
		return nil, fmt.Errorf("passkeytest: the user's ID is not base64url: %w", err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), a.rnd)
	if err != nil {
		return nil, err
	}
	id := make([]byte, idSize)
	if _, err := io.ReadFull(a.rnd, id); err != nil {
		return nil, err
	}
	cose, err := coseKey(&key.PublicKey)
	if err != nil {
		return nil, err
	}
	var data bytes.Buffer
	data.Write(rpIDHash(o.RP.ID))
	data.WriteByte(flags(ans) | flagAttested)
	data.Write([]byte{0, 0, 0, 0})
	data.Write(make([]byte, 16))
	data.Write(binary.BigEndian.AppendUint16(nil, idSize))
	data.Write(id)
	data.Write(cose)
	var att cbor
	att.mapOf(3)
	att.text("fmt")
	att.text("none")
	att.text("attStmt")
	att.mapOf(0)
	att.text("authData")
	att.bytes(data.Bytes())
	client, err := a.clientData("webauthn.create", o.Challenge, ans)
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	a.keys = append(a.keys, Passkey{ID: id, Handle: handle, key: key})
	a.mu.Unlock()
	return json.Marshal(map[string]any{
		"id":    b64(id),
		"rawId": b64(id),
		"type":  "public-key",
		"response": map[string]any{
			"clientDataJSON":    b64(client),
			"attestationObject": b64(att.b),
			"transports":        []string{"internal"},
		},
		"clientExtensionResults":  map[string]any{},
		"authenticatorAttachment": "platform",
	})
}

// Get signs an assertion for the request options names, options being
// PublicKeyCredentialRequestOptionsJSON, as a server sends it for
// PublicKeyCredential.parseRequestOptionsFromJSON, with the passkey
// whose ID is id, and returns the credential's toJSON(), as a browser's
// script posts it. With no id it signs with the passkey the options
// allow that it made last, or, for options that allow any, the one it
// made last. It returns an error when it holds no such passkey.
func (a *Authenticator) Get(options []byte, id []byte, ans Answer) ([]byte, error) {
	var o requestOptions
	if err := json.Unmarshal(options, &o); err != nil {
		return nil, fmt.Errorf("passkeytest: the request options are not JSON of their form: %w", err)
	}
	p, err := a.choose(o, id)
	if err != nil {
		return nil, err
	}
	var data bytes.Buffer
	data.Write(rpIDHash(o.RPID))
	data.WriteByte(flags(ans))
	data.Write([]byte{0, 0, 0, 0})
	client, err := a.clientData("webauthn.get", o.Challenge, ans)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(client)
	signed := sha256.Sum256(append(slices.Clone(data.Bytes()), digest[:]...))
	sig, err := ecdsa.SignASN1(a.rnd, p.key, signed[:])
	if err != nil {
		return nil, err
	}
	response := map[string]any{
		"clientDataJSON":    b64(client),
		"authenticatorData": b64(data.Bytes()),
		"signature":         b64(sig),
	}
	if !ans.NoUserHandle {
		response["userHandle"] = b64(p.Handle)
	}
	return json.Marshal(map[string]any{
		"id":                      b64(p.ID),
		"rawId":                   b64(p.ID),
		"type":                    "public-key",
		"response":                response,
		"clientExtensionResults":  map[string]any{},
		"authenticatorAttachment": "platform",
	})
}

// choose returns the passkey Get signs with, as it describes.
func (a *Authenticator) choose(o requestOptions, id []byte) (Passkey, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	allowed := func(p Passkey) bool {
		if len(o.AllowCredentials) == 0 {
			return true
		}
		for _, c := range o.AllowCredentials {
			if got, err := base64.RawURLEncoding.DecodeString(c.ID); err == nil && bytes.Equal(got, p.ID) {
				return true
			}
		}
		return false
	}
	for _, p := range slices.Backward(a.keys) {
		if id != nil && !bytes.Equal(p.ID, id) {
			continue
		}
		if id != nil || allowed(p) {
			return p, nil
		}
	}
	return Passkey{}, errors.New("passkeytest: the authenticator holds no passkey the options allow")
}

// clientData returns the client data of a ceremony of kind for
// challenge, as the browser writes it.
func (a *Authenticator) clientData(kind, challenge string, ans Answer) ([]byte, error) {
	origin := a.origin
	if ans.Origin != "" {
		origin = ans.Origin
	}
	return json.Marshal(map[string]any{"type": kind, "challenge": challenge, "origin": origin, "crossOrigin": false})
}

// flags returns the flags of authenticator data ans answers with, but
// for the attested credential data's.
func flags(ans Answer) byte {
	if ans.Unverified {
		return flagUserPresent
	}
	return flagUserPresent | flagUserVerified
}

// rpIDHash returns the SHA-256 of the relying party's ID, which
// authenticator data starts with.
func rpIDHash(id string) []byte {
	sum := sha256.Sum256([]byte(id))
	return sum[:]
}

// b64 returns b in base64url without padding, as WebAuthn's JSON spells
// bytes.
func b64(b []byte) string {
	return base64.RawURLEncoding.EncodeToString(b)
}

// coseKey returns k as a COSE_Key, as WebAuthn's credential public key is
// written: an EC2 key on P-256 for ES256.
func coseKey(k *ecdsa.PublicKey) ([]byte, error) {
	point, err := k.Bytes()
	if err != nil {
		return nil, err
	}
	// The uncompressed form: 0x04, then X and Y, 32 bytes each.
	if len(point) != 65 {
		return nil, fmt.Errorf("passkeytest: a P-256 point is %d bytes, not 65", len(point))
	}
	var c cbor
	c.mapOf(5)
	c.integer(1) // kty
	c.integer(2) // EC2
	c.integer(3) // alg
	c.integer(-7)
	c.integer(-1) // crv
	c.integer(1)  // P-256
	c.integer(-2) // x
	c.bytes(point[1:33])
	c.integer(-3) // y
	c.bytes(point[33:])
	return c.b, nil
}

// cbor writes the CBOR (RFC 8949) a WebAuthn response holds: integers,
// byte and text strings, and maps of them, each with the shortest head.
type cbor struct {
	b []byte
}

// head writes the head of an item of major type major with argument n.
func (c *cbor) head(major byte, n uint64) {
	m := major << 5
	switch {
	case n < 24:
		c.b = append(c.b, m|byte(n))
	case n <= 0xff:
		c.b = append(c.b, m|24, byte(n))
	case n <= 0xffff:
		c.b = binary.BigEndian.AppendUint16(append(c.b, m|25), uint16(n))
	case n <= 0xffffffff:
		c.b = binary.BigEndian.AppendUint32(append(c.b, m|26), uint32(n))
	default:
		c.b = binary.BigEndian.AppendUint64(append(c.b, m|27), n)
	}
}

// integer writes n.
func (c *cbor) integer(n int64) {
	// CBOR writes a negative n as -1 - n, which is never below 0.
	if m := -1 - n; n < 0 && m >= 0 {
		c.head(1, uint64(m))
		return
	}
	if n >= 0 {
		c.head(0, uint64(n))
	}
}

// bytes writes b as a byte string.
func (c *cbor) bytes(b []byte) {
	c.head(2, uint64(len(b)))
	c.b = append(c.b, b...)
}

// text writes s as a text string.
func (c *cbor) text(s string) {
	c.head(3, uint64(len(s)))
	c.b = append(c.b, s...)
}

// mapOf writes the head of a map of n pairs, which the next 2n items are.
func (c *cbor) mapOf(n uint64) {
	c.head(5, n)
}
