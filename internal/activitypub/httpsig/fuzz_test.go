// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package httpsig_test

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/divbast/pisati/internal/activitypub/httpsig"
)

// FuzzParseCavage checks that Parse never panics on a Signature field, and
// that a signature it reads names the key ID the field gives.
func FuzzParseCavage(f *testing.F) {
	f.Add("https://a.example/users/alice#main-key", `,algorithm="rsa-sha256",headers="(request-target) host date digest",signature="AAAA"`)
	f.Add("https://a.example/key", `,algorithm="hs2019",created=1756126694,expires="1756130294",headers="(request-target) (created) date",signature="AA=="`)
	f.Add("k", `, headers="date" ,signature="AA=="`)
	f.Add("", `,signature="AA=="`)
	f.Add("a,b", `,keyId="c",signature=""`)
	f.Add("x", `,created=99999999999999999999,signature="AA=="`)
	target := &url.URL{Scheme: "https", Host: "b.example", Path: "/inbox"}
	f.Fuzz(func(t *testing.T, keyID, rest string) {
		field := `keyId="` + keyID + `"` + rest
		s, err := httpsig.Parse(httpsig.Request{Method: http.MethodPost, Target: target, Header: http.Header{"Signature": {field}}})
		if err != nil {
			if !wrapsSentinel(err) {
				t.Errorf("Parse = %v, which wraps none of the package's errors", err)
			}
			return
		}
		if s.Scheme() != httpsig.Cavage {
			t.Errorf("Scheme = %v, want Cavage", s.Scheme())
		}
		// A quote in keyID ends the value early, so the field then names a
		// shorter key ID than keyID.
		if !strings.Contains(keyID, `"`) && s.KeyID() != keyID {
			t.Errorf("KeyID = %q, want %q (field %q)", s.KeyID(), keyID, field)
		}
		err = s.Verify(httpsig.Request{Method: http.MethodPost, Target: target, Header: http.Header{"Signature": {field}}}, nil, nil, clock, hour)
		if !wrapsSentinel(err) {
			t.Errorf("Verify = %v, which wraps none of the package's errors", err)
		}
	})
}

// FuzzDigests checks that the digest checks never panic, and that each
// accepts the field its writer makes for any body.
func FuzzDigests(f *testing.F) {
	f.Add([]byte(rfc9530Body), "sha-256=:"+rfc9530SHA256+":")
	f.Add([]byte{}, "SHA-256="+rfc9530SHA256+", MD5=x")
	f.Add([]byte("x"), "sha-256=:AA==:;a=1, sha-512=(1 2)")
	f.Fuzz(func(t *testing.T, body []byte, field string) {
		if err := httpsig.CheckContentDigest(field, body); err != nil && !errors.Is(err, httpsig.ErrDigest) {
			t.Errorf("CheckContentDigest = %v, want nil or ErrDigest", err)
		}
		if err := httpsig.CheckLegacyDigest(field, body); err != nil && !errors.Is(err, httpsig.ErrDigest) {
			t.Errorf("CheckLegacyDigest = %v, want nil or ErrDigest", err)
		}
		if err := httpsig.CheckContentDigest(httpsig.ContentDigest(body), body); err != nil {
			t.Errorf("CheckContentDigest(ContentDigest(b), b) = %v", err)
		}
		if err := httpsig.CheckLegacyDigest(httpsig.LegacyDigest(body), body); err != nil {
			t.Errorf("CheckLegacyDigest(LegacyDigest(b), b) = %v", err)
		}
	})
}

// wrapsSentinel reports whether err wraps one of the package's errors; a
// refusal always does. Verify with no key never returns nil.
func wrapsSentinel(err error) bool {
	for _, s := range sentinels {
		if errors.Is(err, s) {
			return true
		}
	}
	return false
}
