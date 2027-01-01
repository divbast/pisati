// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package account_test

import (
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/account"
)

// publicIDShape is a PublicID's spelling: 26 characters of RFC 4648
// base32, in lower case, unpadded.
var publicIDShape = regexp.MustCompile(`^[a-z2-7]{26}$`)

// counting is the bytes 0 to 15, whose spelling, from Python's
// base64.b32encode in lower case without its padding, is countingSpelt.
var counting = [16]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}

const countingSpelt = "aaaqeayeaudaocajbifqydiob4"

func TestPublicID(t *testing.T) {
	id, err := account.NewPublicID(counting)
	if err != nil {
		t.Fatalf("NewPublicID(0 to 15) = %v", err)
	}
	if got := id.String(); got != countingSpelt {
		t.Errorf("NewPublicID(0 to 15).String() = %q, want %q", got, countingSpelt)
	}
	var ones [16]byte
	for i := range ones {
		ones[i] = 0xff
	}
	for _, b := range [][16]byte{counting, ones, {15: 1}, {0: 0x80}} {
		id, err := account.NewPublicID(b)
		if err != nil {
			t.Fatalf("NewPublicID(%x) = %v", b, err)
		}
		s := id.String()
		if !publicIDShape.MatchString(s) {
			t.Errorf("NewPublicID(%x).String() = %q, which is not 26 lower-case base32 characters", b, s)
		}
		if back, ok := account.ParsePublicID(s); !ok || back != id {
			t.Errorf("ParsePublicID(%q) = %v, %t; want the PublicID it spells", s, back, ok)
		}
	}
	for _, s := range []string{
		"",
		countingSpelt[:25],
		countingSpelt + "a",
		// Longer spellings in the alphabet, which would decode to more than
		// 16 bytes.
		countingSpelt + "aa",
		countingSpelt + countingSpelt,
		strings.Repeat("b", 32),
		strings.ToUpper(countingSpelt),
		"aaaqeayeaudaocajbifqydioB4",
		countingSpelt[:25] + "=",
		countingSpelt + "======",
		// The last character carries 3 bits of the 128, and 2 that must be
		// clear: 4 is 11100, and 5, 6 and 7 set one or both of the 2.
		"aaaqeayeaudaocajbifqydiob5",
		"aaaqeayeaudaocajbifqydiob6",
		"aaaqeayeaudaocajbifqydiob7",
		// Digits that base32 does not use.
		"aaaqeayeaudaocajbifqydiob0",
		"aaaqeayeaudaocajbifqydiob1",
		"aaaqeayeaudaocajbifqydiob8",
		// The decoder skips newlines, so these decode to fewer bytes.
		"\n" + countingSpelt[:25],
		"\n\n" + countingSpelt[:24],
		countingSpelt[:13] + "\r" + countingSpelt[14:],
		// The spelling of 16 zero bytes, which NewPublicID never makes.
		strings.Repeat("a", 26),
	} {
		if got, ok := account.ParsePublicID(s); ok || got != (account.PublicID{}) {
			t.Errorf("ParsePublicID(%q) = %v, %t; want none and false", s, got, ok)
		}
	}
	var none account.PublicID
	if got := none.String(); got != "" {
		t.Errorf("the zero PublicID's String() = %q, want \"\": it is none", got)
	}
}

// TestPublicIDBytes: a PublicID gives back the 16 bytes it was made
// from, and the zero PublicID 16 zero bytes, which NewPublicID refuses.
func TestPublicIDBytes(t *testing.T) {
	id, err := account.NewPublicID(counting)
	if err != nil {
		t.Fatal(err)
	}
	if got := id.Bytes(); got != counting {
		t.Errorf("Bytes() = %x, want %x", got, counting)
	}
	if got := (account.PublicID{}).Bytes(); got != ([16]byte{}) {
		t.Errorf("the zero PublicID's Bytes() = %x, want 16 zero bytes", got)
	}
}

func TestNewPublicIDRefusesZeroBytes(t *testing.T) {
	id, err := account.NewPublicID([16]byte{})
	if !errors.Is(err, account.ErrInvalid) || id != (account.PublicID{}) {
		t.Errorf("NewPublicID(16 zero bytes) = %v, %v; want none and ErrInvalid", id, err)
	}
}

// FuzzParsePublicID checks that a spelling ParsePublicID accepts is the
// String of what it returns, so each PublicID has one spelling, and that
// every PublicID NewPublicID makes is spelt as one and parses back.
func FuzzParsePublicID(f *testing.F) {
	f.Add(countingSpelt, counting[:])
	f.Add("aaaqeayeaudaocajbifqydiob5", make([]byte, 16))
	f.Add(strings.ToUpper(countingSpelt), []byte{0xff})
	f.Fuzz(func(t *testing.T, s string, raw []byte) {
		if id, ok := account.ParsePublicID(s); ok {
			if id == (account.PublicID{}) || id.String() != s {
				t.Fatalf("ParsePublicID(%q) = %q, true; want a PublicID spelt %q", s, id, s)
			}
		} else if id != (account.PublicID{}) {
			t.Fatalf("ParsePublicID(%q) = %v, false; want none with false", s, id)
		}
		if len(raw) < 16 {
			return
		}
		b := [16]byte(raw[:16])
		id, err := account.NewPublicID(b)
		if b == ([16]byte{}) {
			if !errors.Is(err, account.ErrInvalid) {
				t.Fatalf("NewPublicID(16 zero bytes) = %v, %v; want ErrInvalid", id, err)
			}
			return
		}
		if err != nil {
			t.Fatalf("NewPublicID(%x) = %v", b, err)
		}
		spelt := id.String()
		if !publicIDShape.MatchString(spelt) {
			t.Fatalf("NewPublicID(%x).String() = %q", b, spelt)
		}
		if back, ok := account.ParsePublicID(spelt); !ok || back != id {
			t.Fatalf("ParsePublicID(%q) = %v, %t; want the PublicID of %x", spelt, back, ok, b)
		}
	})
}
