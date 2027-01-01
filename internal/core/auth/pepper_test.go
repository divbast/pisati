// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package auth_test

import (
	"bytes"
	"errors"
	"fmt"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/auth"
)

// katPepperSeed is the known answers' pepper: text, so that a leak of it
// is easy to see. otherPepperSeed is another.
const (
	katPepperSeed   = "pisati-kat-pepper,32-bytes-long!"
	otherPepperSeed = "pisati-another-pepper-of-32-byte"
)

// newPepper returns the Pepper of version v whose key is seed.
func newPepper(t testing.TB, v auth.PepperVersion, seed string) auth.Pepper {
	t.Helper()
	p, err := auth.NewPepper(v, [32]byte([]byte(seed)))
	if err != nil {
		t.Fatalf("NewPepper: %v", err)
	}
	return p
}

// katPepper returns the known answers' pepper, at version 1.
func katPepper(t testing.TB) auth.Pepper {
	t.Helper()
	return newPepper(t, 1, katPepperSeed)
}

func TestPepper(t *testing.T) {
	p := newPepper(t, 7, katPepperSeed)
	if p.Version() != 7 {
		t.Errorf("Version() = %d, want 7", p.Version())
	}
	raw := p.Raw()
	if string(raw) != katPepperSeed {
		t.Fatalf("Raw() = %q, want %q", raw, katPepperSeed)
	}
	raw[0] ^= 0xff
	if string(p.Raw()) != katPepperSeed {
		t.Errorf("changing what Raw returned changed the pepper to %q", p.Raw())
	}

	in := []byte(katPepperSeed)
	parsed, err := auth.ParsePepper(3, in)
	if err != nil {
		t.Fatalf("ParsePepper: %v", err)
	}
	in[0] ^= 0xff
	if string(parsed.Raw()) != katPepperSeed || parsed.Version() != 3 {
		t.Errorf("ParsePepper(3, …) = version %d, %q after the caller changed its slice; want 3 and the bytes it was given",
			parsed.Version(), parsed.Raw())
	}

	if _, err := auth.NewPepper(0, [32]byte([]byte(katPepperSeed))); !errors.Is(err, auth.ErrInvalid) {
		t.Errorf("NewPepper(version 0) = %v, want ErrInvalid", err)
	}
	if _, err := auth.NewPepper(1, [32]byte{}); !errors.Is(err, auth.ErrInvalid) {
		t.Errorf("NewPepper(32 zero bytes) = %v, want ErrInvalid", err)
	}
	for _, c := range []struct {
		name string
		v    auth.PepperVersion
		raw  []byte
	}{
		{"nil", 1, nil},
		{"no bytes", 1, []byte{}},
		{"31 bytes", 1, []byte(katPepperSeed)[:31]},
		{"33 bytes", 1, []byte(katPepperSeed + "!")},
		{"32 bytes that are all zero", 1, make([]byte, 32)},
		{"version 0", 0, []byte(katPepperSeed)},
	} {
		got, err := auth.ParsePepper(c.v, c.raw)
		if !errors.Is(err, auth.ErrInvalid) || got.Raw() != nil || got.Version() != 0 {
			t.Errorf("%s: ParsePepper = %d, %x, %v; want the zero Pepper and ErrInvalid", c.name, got.Version(), got.Raw(), err)
		}
	}

	var zero auth.Pepper
	if zero.Raw() != nil || zero.Version() != 0 {
		t.Errorf("the zero Pepper has Raw %x and version %d; want nil and 0", zero.Raw(), zero.Version())
	}
}

// TestPepperedHashes: a hash is made, and checked, under its pepper alone.
func TestPepperedHashes(t *testing.T) {
	kat := password(t, katPhrase)
	salt := auth.Salt([]byte(katSalt))
	pepper := katPepper(t)
	other := newPepper(t, 1, otherPepperSeed)
	h := hashPassword(t, kat, pepper, salt, small)

	if again := hashPassword(t, kat, other, salt, small); again.PHC() == h.PHC() {
		t.Errorf("the same password, salt and params under two peppers hash alike: %s", again.PHC())
	}
	for _, c := range []struct {
		name   string
		pepper auth.Pepper
		want   auth.Verdict
	}{
		{"its pepper", pepper, auth.Match{NeedsRehash: true}},
		{"another pepper of its version", other, auth.Mismatch{}},
		{"its pepper's key, under another version", newPepper(t, 2, katPepperSeed), auth.Mismatch{}},
		{"the zero Pepper", auth.Pepper{}, auth.Mismatch{}},
	} {
		if got := auth.Verify(kat, c.pepper, h); got != c.want {
			t.Errorf("Verify under %s = %s, want %s", c.name, verdict(got), verdict(c.want))
		}
	}

	// The version a hash is made under is the one it names, and the one
	// that checks it.
	v2 := newPepper(t, 2, otherPepperSeed)
	h2 := hashPassword(t, kat, v2, salt, small)
	if got := h2.String(); got != "$argon2id$v=19$m=64,t=1,p=1,pepper=2$[redacted]" {
		t.Errorf("a hash under version 2 shows as %q, want it to name pepper=2", got)
	}
	if got := auth.Verify(kat, v2, parseHash(t, h2.PHC())); got != (auth.Match{NeedsRehash: true}) {
		t.Errorf("Verify of the version 2 hash, read back, under its pepper = %s, want a Match", verdict(got))
	}
	if got := auth.Verify(kat, other, h2); got != (auth.Mismatch{}) {
		t.Errorf("Verify of the version 2 hash under the same key at version 1 = %s, want Mismatch", verdict(got))
	}
}

// FuzzParsePepper checks ParsePepper against its rule: a version above 0
// and 32 bytes, not all zero; that a pepper it takes gives back its bytes
// and version; and that every refusal wraps ErrInvalid and is the zero
// Pepper.
func FuzzParsePepper(f *testing.F) {
	f.Add(uint32(1), []byte(katPepperSeed))
	f.Add(uint32(0), []byte(katPepperSeed))
	f.Add(uint32(1), make([]byte, 32))
	f.Add(uint32(4294967295), []byte(otherPepperSeed+"!"))
	f.Add(uint32(2), []byte{})
	f.Fuzz(func(t *testing.T, v uint32, raw []byte) {
		p, err := auth.ParsePepper(auth.PepperVersion(v), raw)
		if v > 0 && len(raw) == 32 && !bytes.Equal(raw, make([]byte, 32)) {
			if err != nil || p.Version() != auth.PepperVersion(v) || !bytes.Equal(p.Raw(), raw) {
				t.Fatalf("ParsePepper(%d, %x) = %d, %x, %v; want it taken whole", v, raw, p.Version(), p.Raw(), err)
			}
			if got := fmt.Sprintf("%v", p); got != "[redacted]" {
				t.Fatalf("a parsed pepper prints as %q", got)
			}
			return
		}
		if !errors.Is(err, auth.ErrInvalid) || p.Version() != 0 || p.Raw() != nil {
			t.Fatalf("ParsePepper(%d, %x) = %d, %x, %v; want the zero Pepper and ErrInvalid", v, raw, p.Version(), p.Raw(), err)
		}
	})
}
