// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package httpsig_test

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/activitypub/httpsig"
)

// clock is the fixed time the tests sign and verify at.
var clock = time.Date(2026, time.December, 8, 12, 0, 0, 0, time.UTC)

// hour is the window of the Proposed values: a date from an hour before
// the clock to an hour after it.
var hour = httpsig.Window{Past: time.Hour, Future: time.Hour}

// testKeys makes two keys once for the package's tests: the second is a
// stranger's, which no signature in the tests is made with.
var testKeys = sync.OnceValues(func() ([2]*rsa.PrivateKey, error) {
	var ks [2]*rsa.PrivateKey
	for i := range ks {
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			return ks, err
		}
		ks[i] = k
	}
	return ks, nil
})

func keys(t testing.TB) [2]*rsa.PrivateKey {
	t.Helper()
	ks, err := testKeys()
	if err != nil {
		t.Fatal(err)
	}
	return ks
}

func signingKey(t testing.TB) httpsig.Key {
	t.Helper()
	return httpsig.Key{ID: "https://a.example/users/alice#main-key", Private: keys(t)[0]}
}

// newSigned returns a request to target, signed at clock with signingKey,
// and its body.
func newSigned(t *testing.T, method, target string, body []byte) (*http.Request, []byte) {
	t.Helper()
	r, err := http.NewRequestWithContext(t.Context(), method, target, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if err := httpsig.SignCavage(r, body, signingKey(t), clock); err != nil {
		t.Fatalf("SignCavage: %v", err)
	}
	return r, body
}

// received is what a server hands Parse and Verify for r.
func received(r *http.Request) httpsig.Request {
	return httpsig.Request{Method: r.Method, Target: r.URL, Header: r.Header}
}

// verify parses r's signature and checks it with the public half of
// signingKey at now.
func verify(t testing.TB, r httpsig.Request, body []byte, now time.Time, w httpsig.Window) error {
	t.Helper()
	s, err := httpsig.Parse(r)
	if err != nil {
		return err
	}
	return s.Verify(r, body, &signingKey(t).Private.PublicKey, now, w)
}
