// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package httpsig_test

import (
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/activitypub/httpsig"
)

// signers are the functions that sign, by name, each with the digest field
// it sets.
var signers = map[string]struct {
	sign   func(*http.Request, []byte, httpsig.Key, time.Time) error
	digest string
}{
	"SignCavage":  {httpsig.SignCavage, "Digest"},
	"SignRFC9421": {httpsig.SignRFC9421, "Content-Digest"},
}

// TestSigningReplacesWhatAnEarlierOneSet: a request signed again, now
// without a body, carries the new signature alone, and no digest of the
// body it had.
func TestSigningReplacesWhatAnEarlierOneSet(t *testing.T) {
	for earlier, first := range signers {
		for name, second := range signers {
			r, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://b.example/inbox", nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := first.sign(r, []byte("{}"), signingKey(t), clock); err != nil {
				t.Fatalf("%s: %v", earlier, err)
			}
			r.Method = http.MethodGet
			if err := second.sign(r, nil, signingKey(t), clock); err != nil {
				t.Fatalf("%s after %s: %v", name, earlier, err)
			}
			if err := verify(t, received(r), nil, clock, hour); err != nil {
				t.Errorf("%s after %s: Verify = %v", name, earlier, err)
			}
			if got := r.Header.Get(second.digest); got != "" {
				t.Errorf("%s after %s, without a body: %s = %q, want none", name, earlier, second.digest, got)
			}
		}
	}
}

// TestFailedSigningLeavesNoSignature: a request that cannot be signed, as
// it names no host or the key is none, keeps no earlier signature.
func TestFailedSigningLeavesNoSignature(t *testing.T) {
	for name, s := range signers {
		for what, c := range map[string]struct {
			host string
			key  httpsig.Key
		}{
			"no host": {"", signingKey(t)},
			"no key":  {"b.example", httpsig.Key{}},
		} {
			r := &http.Request{
				Method: http.MethodGet, URL: &url.URL{Scheme: "https", Host: c.host, Path: "/inbox"},
				Header: http.Header{"Signature": {"old"}, "Signature-Input": {"old"}},
			}
			if err := s.sign(r, nil, c.key, clock); err == nil {
				t.Errorf("%s with %s = nil, want an error", name, what)
			}
			if r.Header.Get("Signature") != "" || r.Header.Get("Signature-Input") != "" {
				t.Errorf("%s with %s left a signature", name, what)
			}
		}
	}
}
