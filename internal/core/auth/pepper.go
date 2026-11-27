// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
	"io"
)

// pepperBytes is how long a pepper is: 32 bytes, HMAC-SHA-256's own key
// length.
const pepperBytes = 32

// PepperVersion names a pepper in each hash made under it, so that a hash
// says which pepper it needs, and a change of pepper shows in the hashes
// made before it. Versions are above 0: the zero PepperVersion is none.
type PepperVersion uint32

// Pepper is the secret key every password is hashed under: HashPassword
// and Verify run argon2id over HMAC-SHA-256 of the password under the
// pepper, never over the password itself, as OWASP's Password Storage
// Cheat Sheet describes a pepper added before hashing. So whoever holds a
// copy of the hashes but not the pepper cannot check a single guess
// against them. A site has one pepper, of 32 random bytes, which the
// caller keeps apart from the hashes; Version names it in each hash.
//
// fmt (every verb), slog and encoding/json show a Pepper as [redacted].
// The key never shows, also when a Pepper sits in another value's
// unexported field: fmt prints only a func's address there, and
// encoding/json skips the field. The zero Pepper is no pepper:
// HashPassword refuses it, and Verify matches no password under it.
// Peppers do not compare with ==.
type Pepper struct {
	version PepperVersion
	// A function rather than the bytes, for the reason Password holds one.
	secret func() [pepperBytes]byte
}

// NewPepper returns the Pepper of version v whose key is b, 32 bytes the
// caller draws from crypto/rand, or an error wrapping ErrInvalid for the
// zero PepperVersion, or when every byte of b is zero, which is what a
// buffer never filled holds.
func NewPepper(v PepperVersion, b [pepperBytes]byte) (Pepper, error) {
	if v == 0 {
		return Pepper{}, refuse("auth.NewPepper was given the version 0, but a pepper's version is above 0, which is a " +
			"bug in Pisati")
	}
	if b == ([pepperBytes]byte{}) {
		return Pepper{}, refuseZero("NewPepper", "a pepper", len(b))
	}
	return Pepper{version: v, secret: func() [pepperBytes]byte { return b }}, nil
}

// ParsePepper returns the Pepper of version v whose key is raw, as Raw
// gave it, or an error wrapping ErrInvalid for the zero PepperVersion, or
// unless raw is exactly 32 bytes, not all zero. It keeps a copy, so a
// later change to raw does not change the pepper. Its errors never show
// raw.
func ParsePepper(v PepperVersion, raw []byte) (Pepper, error) {
	var b [pepperBytes]byte
	if len(raw) != len(b) {
		return Pepper{}, refuse("the stored pepper is %s long, but a pepper is %s", count(uint64(len(raw)), "byte",
			"bytes"), count(uint64(len(b)), "byte", "bytes"))
	}
	copy(b[:], raw)
	if b == ([pepperBytes]byte{}) {
		return Pepper{}, refuse("the stored pepper's 32 bytes are all zero")
	}
	return NewPepper(v, b)
}

// Version returns the pepper's version: 0 for the zero Pepper.
func (p Pepper) Version() PepperVersion {
	return p.version
}

// Raw returns a copy of the pepper's 32 bytes, to seal before they are
// stored; nil for the zero Pepper.
func (p Pepper) Raw() []byte {
	if p.secret == nil {
		return nil
	}
	b := p.secret()
	return b[:]
}

// Format prints the Pepper as [redacted], whatever the verb and flags.
func (Pepper) Format(f fmt.State, _ rune) {
	io.WriteString(f, redacted) //nolint:errcheck // fmt.State writes into fmt's own buffer, which cannot fail, and Format has no error to return
}

// MarshalText returns [redacted], so encoding/json and slog's handlers,
// which use it, never show the pepper.
func (Pepper) MarshalText() ([]byte, error) {
	return []byte(redacted), nil
}

// peppered returns HMAC-SHA-256 of p under the key of pepper, which must
// not be the zero Pepper: what argon2id hashes in p's place.
func peppered(p Password, pepper Pepper) []byte {
	key := pepper.secret()
	mac := hmac.New(sha256.New, key[:])
	mac.Write([]byte(p.value()))
	return mac.Sum(nil)
}
