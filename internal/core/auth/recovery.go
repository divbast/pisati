// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package auth

import (
	"crypto/sha256"
	"encoding/base32"
	"errors"
	"fmt"
	"io"
	"strings"
)

// RecoveryCodesPerSet is how many recovery codes a set holds.
const RecoveryCodesPerSet = 10

// A recovery code's form: 15 bytes are 24 characters of base32, with no
// bits to spare, shown in four groups of six.
const (
	recoveryChars = 24
	recoveryGroup = 6
)

// ErrRecoveryCodeForm is what a user typed for a recovery code that does
// not read as one. ParseRecoveryCode returns it as it is, unwrapped, so
// its message is fixed and never holds what was typed.
var ErrRecoveryCodeForm = errors.New("the recovery code is not one Pisati could have given: those are 24 of the " +
	"letters A to Z and the digits 2 to 7, in either case, where 0, 1 and 8 count as O, I and B, and spaces and " +
	"hyphens do not count")

// unpaddedBase32 returns RFC 4648 base32 without padding, as a recovery
// code and a TOTP key are written: their 15 and 20 bytes need none.
func unpaddedBase32() *base32.Encoding {
	return base32.StdEncoding.WithPadding(base32.NoPadding)
}

// RecoveryCode is a single-use code of 120 bits that stands in for a
// second factor. NewRecoveryCode makes one from random bytes and
// ParseRecoveryCode reads one a user typed. Reveal gives its display form,
// XXXXXX-XXXXXX-XXXXXX-XXXXXX in RFC 4648 base32, to show once, and Digest
// what to store in its place.
//
// fmt (every verb), slog and encoding/json show a RecoveryCode as
// [redacted]. The code never shows, also when a RecoveryCode sits in
// another value's unexported field: fmt prints only a func's address
// there, and encoding/json skips the field. The zero RecoveryCode is no
// code: its Reveal is "" and its Digest the zero Digest, which matches
// nothing. RecoveryCodes do not compare with ==.
type RecoveryCode struct {
	// A function rather than the bytes, for the reason Password holds one.
	secret func() [15]byte
}

// NewRecoveryCode returns the RecoveryCode of b, 15 bytes the caller draws
// from crypto/rand, or an error wrapping ErrInvalid when every byte of b
// is zero, which is what a buffer never filled holds.
func NewRecoveryCode(b [15]byte) (RecoveryCode, error) {
	if b == ([15]byte{}) {
		return RecoveryCode{}, refuseZero("NewRecoveryCode", "a recovery code", len(b))
	}
	return RecoveryCode{secret: func() [15]byte { return b }}, nil
}

// ParseRecoveryCode reads s, a recovery code as a user typed it, or
// returns ErrRecoveryCodeForm. It reads s leniently, as a person may copy
// it: spaces and hyphens anywhere are dropped, letters may be in either
// case, and 0, 1 and 8, which base32 does not use, are read as O, I and B.
// What is left must be 24 characters of RFC 4648 base32, and not the
// spelling of 15 zero bytes, which NewRecoveryCode never makes.
func ParseRecoveryCode(s string) (RecoveryCode, error) {
	var typed [recoveryChars]byte
	n := 0
	for i := range len(s) {
		c := s[i]
		switch {
		case c == ' ' || c == '-':
			continue
		case 'a' <= c && c <= 'z':
			c -= 'a' - 'A'
		case c == '0':
			c = 'O'
		case c == '1':
			c = 'I'
		case c == '8':
			c = 'B'
		}
		// Refused at the first character past the 24th that counts;
		// spaces and hyphens are skipped wherever they are, so s is read
		// to its end when it holds no such character.
		if n == len(typed) {
			return RecoveryCode{}, ErrRecoveryCodeForm
		}
		typed[n] = c
		n++
	}
	if n != len(typed) {
		return RecoveryCode{}, ErrRecoveryCodeForm
	}
	// The decoder refuses every character outside base32 but newlines,
	// which it skips, so a newline leaves fewer than 15 bytes.
	var b [15]byte
	if m, err := unpaddedBase32().Decode(b[:], typed[:]); err != nil || m != len(b) {
		return RecoveryCode{}, ErrRecoveryCodeForm
	}
	c, err := NewRecoveryCode(b)
	if err != nil {
		return RecoveryCode{}, ErrRecoveryCodeForm
	}
	return c, nil
}

// Reveal returns c in its display form, 24 characters of RFC 4648 base32
// in four groups of six joined by hyphens, as in ABCDEF-GHIJKL-MNOPQR-STUVWX,
// to show the user once; "" for the zero RecoveryCode. ParseRecoveryCode
// reads it back.
func (c RecoveryCode) Reveal() string {
	if c.secret == nil {
		return ""
	}
	b := c.secret()
	s := unpaddedBase32().EncodeToString(b[:])
	var shown strings.Builder
	for i := 0; i < len(s); i += recoveryGroup {
		if i > 0 {
			shown.WriteByte('-')
		}
		shown.WriteString(s[i : i+recoveryGroup])
	}
	return shown.String()
}

// Digest returns the SHA-256 of c's 15 bytes, to store in its place; the
// zero Digest for the zero RecoveryCode.
func (c RecoveryCode) Digest() Digest {
	if c.secret == nil {
		return Digest{}
	}
	b := c.secret()
	return sha256.Sum256(b[:])
}

// Format prints the RecoveryCode as [redacted], whatever the verb and
// flags.
func (RecoveryCode) Format(f fmt.State, _ rune) {
	io.WriteString(f, redacted) //nolint:errcheck // fmt.State writes into fmt's own buffer, which cannot fail, and Format has no error to return
}

// MarshalText returns [redacted], so encoding/json and slog's handlers,
// which use it, never show the code.
func (RecoveryCode) MarshalText() ([]byte, error) {
	return []byte(redacted), nil
}
