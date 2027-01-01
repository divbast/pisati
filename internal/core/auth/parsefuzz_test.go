// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package auth_test

import (
	"bytes"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/auth"
)

// FuzzParseTOTPKey: a key is taken from exactly 20 bytes, not all zero,
// and gives them back as they were; anything else is refused, with no
// key.
func FuzzParseTOTPKey(f *testing.F) {
	for _, s := range [][]byte{bytes.Repeat([]byte{7}, 20), make([]byte, 20), {1}, bytes.Repeat([]byte{7}, 21), nil} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		k, err := auth.ParseTOTPKey(raw)
		if err != nil {
			if k.Raw() != nil {
				t.Fatalf("ParseTOTPKey(%x) refused it with %v, but gave a key", raw, err)
			}
			return
		}
		if len(raw) != 20 || bytes.Equal(raw, make([]byte, 20)) || !bytes.Equal(k.Raw(), raw) {
			t.Fatalf("ParseTOTPKey(%x) took a key that breaks a rule, or gives back %x", raw, k.Raw())
		}
	})
}

// FuzzParseLogKey: a key is taken from exactly 32 bytes, not all zero,
// and gives them back as they were; anything else is refused, with no
// key.
func FuzzParseLogKey(f *testing.F) {
	for _, s := range [][]byte{bytes.Repeat([]byte{7}, 32), make([]byte, 32), {1}, bytes.Repeat([]byte{7}, 33), nil} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		k, err := auth.ParseLogKey(raw)
		if err != nil {
			if k.Raw() != nil {
				t.Fatalf("ParseLogKey(%x) refused it with %v, but gave a key", raw, err)
			}
			return
		}
		if len(raw) != 32 || bytes.Equal(raw, make([]byte, 32)) || !bytes.Equal(k.Raw(), raw) {
			t.Fatalf("ParseLogKey(%x) took a key that breaks a rule, or gives back %x", raw, k.Raw())
		}
	})
}

// FuzzParseLogMAC: a MAC is read from exactly 32 bytes, which it holds as
// they were; any other length is none.
func FuzzParseLogMAC(f *testing.F) {
	for _, s := range [][]byte{bytes.Repeat([]byte{7}, 32), {1}, bytes.Repeat([]byte{7}, 33), nil} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		m, ok := auth.ParseLogMAC(b)
		switch {
		case ok != (len(b) == 32):
			t.Fatalf("ParseLogMAC of %d bytes = %t", len(b), ok)
		case ok && !bytes.Equal(m[:], b):
			t.Fatalf("ParseLogMAC(%x) = %x", b, m)
		case !ok && m != (auth.LogMAC{}):
			t.Fatalf("ParseLogMAC(%x) refused it, but gave %x", b, m)
		}
	})
}

// FuzzChainCheckFinds: a chain of n entries and its head, every one
// signed, holds; with any one entry changed, removed, or moved past the
// next, ChainCheck finds it broken.
func FuzzChainCheckFinds(f *testing.F) {
	for _, s := range []struct{ n, at, how uint8 }{{1, 0, 0}, {5, 2, 1}, {5, 4, 2}, {9, 0, 1}, {9, 8, 0}} {
		f.Add(s.n, s.at, s.how)
	}
	f.Fuzz(func(t *testing.T, n, at, how uint8) {
		n = n%16 + 1
		at %= n
		how %= 3
		key, err := auth.NewLogKey([32]byte(bytes.Repeat([]byte{0x5a}, 32)))
		if err != nil {
			t.Fatal(err)
		}
		type link struct {
			e auth.LogEntry
			m auth.LogMAC
		}
		chain := make([]link, 0, n)
		var prev auth.LogMAC
		for i := range n {
			e := auth.LogEntry{User: 7, Seq: auth.LogSeq(i) + 1, Prev: prev, At: int64(i) * 1000}
			m, err := key.Sign(e)
			if err != nil {
				t.Fatal(err)
			}
			chain = append(chain, link{e, m})
			prev = m
		}
		head := auth.LogHead{User: 7, Seq: auth.LogSeq(n), Last: prev}
		hm, err := key.Sign(head)
		if err != nil {
			t.Fatal(err)
		}
		check := func(links []link) bool {
			c := auth.NewChainCheck(key, head, hm)
			for _, l := range links {
				c.Next(l.e, l.m)
			}
			_, broken := c.End()
			return broken
		}
		if check(chain) {
			t.Fatalf("a chain of %d entries, each signed, does not hold", n)
		}
		changed := append([]link(nil), chain...)
		switch how {
		case 0:
			changed[at].e.At++
		case 1:
			changed = append(changed[:at], changed[at+1:]...)
		case 2:
			if at+1 == n {
				// The last moved past nothing: move it before the one ahead
				// of it instead, when there is one.
				if n == 1 {
					changed[0].e.At++
					break
				}
				at--
			}
			changed[at], changed[at+1] = changed[at+1], changed[at]
		}
		if !check(changed) {
			t.Fatalf("a chain of %d entries, with entry %d changed in way %d, holds", n, at+1, how)
		}
	})
}
