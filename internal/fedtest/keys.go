// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package fedtest

import (
	"crypto/rand"
	"crypto/rsa"
	"slices"
	"sync"
	"testing"
)

// keyBits is the size of each account's RSA key, as Mastodon's.
const keyBits = 2048

// Keys hands the accounts of the Fediverses its New makes their RSA keys,
// and takes them back as each Fediverse closes, for the accounts made
// after. Making a 2,048-bit key is a search for two primes, about a
// second under the race detector, and the tests of a package make
// hundreds of accounts. A test package keeps one Keys, in a variable of
// its own, for all its tests, as it keeps a storetest.Template.
//
// One open Fediverse holds a key at a time, so no two accounts open at
// once share one, whether of one test or of two that run side by side;
// a key is never changed once made. Its zero value is empty and ready to
// use, and its methods are safe for concurrent use. A Keys must not be
// copied once used.
type Keys struct {
	mu   sync.Mutex
	free []*rsa.PrivateKey
}

// New returns a fediverse as the package's New does, whose accounts take
// their keys from k.
func (k *Keys) New(t testing.TB, hosts ...string) *Fediverse {
	t.Helper()
	return newFediverse(t, k, hosts)
}

// take returns a key no open Fediverse holds: one given back, or, when
// there is none, a new one.
func (k *Keys) take() (*rsa.PrivateKey, error) {
	k.mu.Lock()
	if n := len(k.free); n > 0 {
		key := k.free[n-1]
		k.free = k.free[:n-1]
		k.mu.Unlock()
		return key, nil
	}
	k.mu.Unlock()
	return rsa.GenerateKey(rand.Reader, keyBits)
}

// give takes back keys, which a Fediverse that has closed held.
func (k *Keys) give(keys []*rsa.PrivateKey) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.free = append(k.free, slices.Clip(keys)...)
}
