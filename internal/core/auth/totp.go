// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package auth

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// TOTP as authenticator apps take it (RFC 6238): HMAC-SHA-1, codes of 6
// digits and steps of 30 seconds. A code is taken for the step now is in
// and for the one before it, so that a code read just before its step
// ends still passes, and never for a later step.
const (
	codeDigits  = 6
	stepSeconds = 30
)

// ErrCodeForm is what a user typed for a TOTP code that is not 6 digits.
// ParseCode returns it as it is, unwrapped, so its message is fixed and
// never holds what was typed.
var ErrCodeForm = errors.New("the code is not 6 digits")

// TOTPKey is a TOTP secret of 160 bits, which RFC 4226 recommends.
// NewTOTPKey makes one from random bytes and ParseTOTPKey reads one back
// once the caller has opened its sealed copy. Raw gives the bytes, to
// seal, and Base32 the text an authenticator app takes; OTPAuthURI puts
// it in a QR code's URI.
//
// fmt (every verb), slog and encoding/json show a TOTPKey as [redacted].
// The key never shows, also when a TOTPKey sits in another value's
// unexported field: fmt prints only a func's address there, and
// encoding/json skips the field. The zero TOTPKey is no key: CheckTOTP
// accepts no code for it. TOTPKeys do not compare with ==.
type TOTPKey struct {
	// A function rather than the bytes, for the reason Password holds one.
	secret func() [20]byte
}

// NewTOTPKey returns the TOTPKey of b, 20 bytes the caller draws from
// crypto/rand, or an error wrapping ErrInvalid when every byte of b is
// zero, which is what a buffer never filled holds.
func NewTOTPKey(b [20]byte) (TOTPKey, error) {
	if b == ([20]byte{}) {
		return TOTPKey{}, refuseZero("NewTOTPKey", "a TOTP key", len(b))
	}
	return TOTPKey{secret: func() [20]byte { return b }}, nil
}

// ParseTOTPKey returns the TOTPKey whose bytes are raw, as Raw gave them,
// or an error wrapping ErrInvalid unless raw is exactly 20 bytes, not all
// zero. It keeps a copy, so a later change to raw does not change the key.
// Its errors never show raw.
func ParseTOTPKey(raw []byte) (TOTPKey, error) {
	var b [20]byte
	if len(raw) != len(b) {
		return TOTPKey{}, refuse("the stored TOTP key is %s long, but a TOTP key is %s", count(uint64(len(raw)), "byte",
			"bytes"), count(uint64(len(b)), "byte", "bytes"))
	}
	copy(b[:], raw)
	if b == ([20]byte{}) {
		return TOTPKey{}, refuse("the stored TOTP key's 20 bytes are all zero")
	}
	return TOTPKey{secret: func() [20]byte { return b }}, nil
}

// Raw returns a copy of k's 20 bytes, to seal before they are stored; nil
// for the zero TOTPKey.
func (k TOTPKey) Raw() []byte {
	if k.secret == nil {
		return nil
	}
	b := k.secret()
	return b[:]
}

// Base32 returns k as an authenticator app takes it typed in: 32
// characters of RFC 4648 base32, unpadded; "" for the zero TOTPKey.
func (k TOTPKey) Base32() string {
	if k.secret == nil {
		return ""
	}
	b := k.secret()
	return unpaddedBase32().EncodeToString(b[:])
}

// Format prints the TOTPKey as [redacted], whatever the verb and flags.
func (TOTPKey) Format(f fmt.State, _ rune) {
	io.WriteString(f, redacted) //nolint:errcheck // fmt.State writes into fmt's own buffer, which cannot fail, and Format has no error to return
}

// MarshalText returns [redacted], so encoding/json and slog's handlers,
// which use it, never show the key.
func (TOTPKey) MarshalText() ([]byte, error) {
	return []byte(redacted), nil
}

// Step is a TOTP time step: a count of 30-second steps since the Unix
// epoch, which is the counter HOTP takes for it.
type Step int64

// StepOf returns the step t is in: its Unix time in seconds, divided by
// 30 and rounded down, so that a step before 1970 also starts at a
// multiple of 30 seconds.
func StepOf(t time.Time) Step {
	s := t.Unix()
	step := s / stepSeconds
	if s%stepSeconds < 0 {
		step--
	}
	return Step(step)
}

// Code is a TOTP or HOTP code: 6 ASCII digits. ParseCode reads one a user
// typed, and HOTP gives one. fmt (every verb), slog and encoding/json show
// a Code as [redacted]. The code never shows, also when a Code sits in
// another value's unexported field: fmt prints only a func's address
// there, and encoding/json skips the field. The zero Code is no code:
// CheckTOTP accepts it for no key. Codes do not compare with ==.
type Code struct {
	// A function rather than the digits, for the reason Password holds
	// one.
	secret func() [codeDigits]byte
}

// newCode returns the Code of digits, which must be ASCII digits.
func newCode(digits [codeDigits]byte) Code {
	return Code{secret: func() [codeDigits]byte { return digits }}
}

// ParseCode reads s, a code as a user typed it, or returns ErrCodeForm
// unless s is 6 ASCII digits once its spaces are dropped. It drops spaces
// alone, wherever they are, as an app may show a code as 123 456.
func ParseCode(s string) (Code, error) {
	var digits [codeDigits]byte
	n := 0
	for i := range len(s) {
		c := s[i]
		if c == ' ' {
			continue
		}
		// Refused at the first character that is not a digit, or is a
		// 7th; spaces are skipped wherever they are, so s is read to its
		// end when it holds no such character.
		if c < '0' || c > '9' || n == len(digits) {
			return Code{}, ErrCodeForm
		}
		digits[n] = c
		n++
	}
	if n != len(digits) {
		return Code{}, ErrCodeForm
	}
	return newCode(digits), nil
}

// Reveal returns c's 6 digits; "" for the zero Code.
func (c Code) Reveal() string {
	if c.secret == nil {
		return ""
	}
	digits := c.secret()
	return string(digits[:])
}

// Format prints the Code as [redacted], whatever the verb and flags.
func (Code) Format(f fmt.State, _ rune) {
	io.WriteString(f, redacted) //nolint:errcheck // fmt.State writes into fmt's own buffer, which cannot fail, and Format has no error to return
}

// MarshalText returns [redacted], so encoding/json and slog's handlers,
// which use it, never show the code.
func (Code) MarshalText() ([]byte, error) {
	return []byte(redacted), nil
}

// HOTP returns k's code for counter (RFC 4226): HMAC-SHA-1 of the counter
// in 8 bytes, big-endian, dynamically truncated to 31 bits (section 5.3),
// as 6 digits. The zero TOTPKey gives the zero Code.
func HOTP(k TOTPKey, counter uint64) Code {
	if k.secret == nil {
		return Code{}
	}
	return newCode(hotp(k.secret(), counter))
}

// hotp returns HOTP's digits for key and counter.
func hotp(key [20]byte, counter uint64) [codeDigits]byte {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], counter)
	mac := hmac.New(sha1.New, key[:])
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fff_ffff
	var digits [codeDigits]byte
	for i := len(digits) - 1; i >= 0; i-- {
		digits[i] = "0123456789"[value%10]
		value /= 10
	}
	return digits
}

// Drift is how far a code's step was from the step it was checked in:
// DriftNone when it was the code of that step, and DriftBehind when it
// was the code of the step before, as when the code was typed just after
// it changed, or the authenticator's clock is slow. A record of it, and
// nothing more: it never moves which steps CheckTOTP takes.
type Drift int8

// The drifts CheckTOTP finds.
const (
	DriftBehind Drift = -1
	DriftNone   Drift = 0
)

// CheckTOTP reports whether c is k's code for the step now is in, or for
// the step before it, never a later step, and is for a step after last,
// the step of the code last accepted for k. It returns that step, which
// the caller stores as k's new last, so that no code is accepted twice,
// and the code's Drift. A key never used has last 0, before every step a
// working clock gives.
//
// When c is the code of both steps, it returns the later, now's, so that c
// is refused at each of them afterwards. It compares each code in constant
// time, and works out both steps' codes whichever matches. It returns 0,
// DriftNone and false when neither step matches, and for the zero TOTPKey
// or the zero Code.
func CheckTOTP(k TOTPKey, c Code, now time.Time, last Step) (Step, Drift, bool) {
	if k.secret == nil || c.secret == nil {
		return 0, DriftNone, false
	}
	key, typed := k.secret(), c.secret()
	var found Step
	drift := DriftNone
	matched := false
	current := StepOf(now)
	for _, d := range []Drift{DriftBehind, DriftNone} {
		step := current + Step(d)
		// A step before 1970 has no counter.
		if step <= last || step < 0 {
			continue
		}
		want := hotp(key, uint64(step))
		if subtle.ConstantTimeCompare(want[:], typed[:]) == 1 {
			found, drift, matched = step, d, true
		}
	}
	return found, drift, matched
}

// OTPAuthURI returns the otpauth URI an authenticator app reads from a QR
// code, as in
//
//	otpauth://totp/blog.example.org:alice?secret=…&issuer=blog.example.org&algorithm=SHA1&digits=6&period=30
//
// with issuer, the site's host without a port, and account, the user's
// name, percent-encoded but for RFC 3986's unreserved characters; "" for
// the zero TOTPKey. It holds the key, so it is a secret as the key is.
func OTPAuthURI(k TOTPKey, issuer, account string) string {
	if k.secret == nil {
		return ""
	}
	var uri strings.Builder
	uri.WriteString("otpauth://totp/")
	percentEncode(&uri, issuer)
	uri.WriteByte(':')
	percentEncode(&uri, account)
	uri.WriteString("?secret=" + k.Base32() + "&issuer=")
	percentEncode(&uri, issuer)
	uri.WriteString("&algorithm=SHA1&digits=" + strconv.Itoa(codeDigits) + "&period=" + strconv.Itoa(stepSeconds))
	return uri.String()
}

// percentEncode writes s to b with every byte but RFC 3986's unreserved
// characters (letters, digits, -, ., _ and ~) written as %XX, so that the
// label and the issuer read the same in every app. The core does no I/O,
// so it does not import net/url.
func percentEncode(b *strings.Builder, s string) {
	const hexDigits = "0123456789ABCDEF"
	for i := range len(s) {
		c := s[i]
		switch {
		case 'A' <= c && c <= 'Z', 'a' <= c && c <= 'z', '0' <= c && c <= '9', c == '-', c == '.', c == '_', c == '~':
			b.WriteByte(c)
		default:
			b.WriteByte('%')
			b.WriteByte(hexDigits[c>>4])
			b.WriteByte(hexDigits[c&0x0f])
		}
	}
}
