// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package account

import "encoding/base32"

// publicIDChars is how long a PublicID is spelt: 16 bytes in unpadded
// base32.
const publicIDChars = 26

// publicIDEncoding returns how a PublicID is spelt: RFC 4648 base32 in
// lower case, without padding. It decodes no upper case. It leaves the
// two unused bits of the last character unchecked, so ParsePublicID
// checks them by spelling the bytes again.
func publicIDEncoding() *base32.Encoding {
	return base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)
}

// PublicID names an account, a session, a passkey, an invite or a notice
// in a URL or a page, in place of its database ID, so that no one can
// count them or guess one. It is 128 random bits, spelt as 26 lower-case
// characters of unpadded base32. NewPublicID makes one from random bytes
// and ParsePublicID reads one back. The zero PublicID is none: its String
// is "". PublicIDs compare with ==.
type PublicID struct {
	b [16]byte
}

// NewPublicID returns the PublicID of b, 16 bytes the caller draws from
// crypto/rand, or an error wrapping ErrInvalid when every byte of b is
// zero, which is what a buffer never filled holds.
func NewPublicID(b [16]byte) (PublicID, error) {
	if b == ([16]byte{}) {
		return PublicID{}, refuse("account.NewPublicID was given 16 bytes that are all zero, but a public ID is 16 " +
			"bytes from crypto/rand, which is a bug in Pisati")
	}
	return PublicID{b: b}, nil
}

// ParsePublicID returns the PublicID that s spells, or false unless s is
// exactly 26 characters of lower-case, unpadded base32 whose last leaves
// the two unused bits clear: the one spelling of 16 bytes, which is what
// String gives. It also returns false for the spelling of 16 zero bytes,
// which NewPublicID never makes. False means "not one of ours": a URL
// may hold anything.
func ParsePublicID(s string) (PublicID, bool) {
	var b [16]byte
	if len(s) != publicIDChars {
		return PublicID{}, false
	}
	if _, err := publicIDEncoding().Decode(b[:], []byte(s)); err != nil {
		return PublicID{}, false
	}
	id, err := NewPublicID(b)
	// Spelling the bytes again refuses a set unused bit, and the newlines
	// that the decoder skips.
	if err != nil || id.String() != s {
		return PublicID{}, false
	}
	return id, true
}

// String returns id's spelling, 26 lower-case characters of unpadded
// base32; "" for the zero PublicID.
func (id PublicID) String() string {
	if id == (PublicID{}) {
		return ""
	}
	return publicIDEncoding().EncodeToString(id.b[:])
}

// Bytes returns the 16 bytes id was made from; 16 zero bytes for the
// zero PublicID, which NewPublicID refuses.
func (id PublicID) Bytes() [16]byte {
	return id.b
}
