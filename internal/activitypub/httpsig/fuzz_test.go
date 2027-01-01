// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package httpsig_test

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/dunglas/httpsfv"

	"github.com/pisati-platform/pisati/internal/activitypub/httpsig"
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

// FuzzParseRFC9421 checks that Parse never panics on a Signature-Input
// and a Signature field, and that a signature it reads covers the
// components its Signature-Input names, in their order.
func FuzzParseRFC9421(f *testing.F) {
	f.Add(`sig1=("@method" "@target-uri");created=1703066400;keyid="https://remote.domain/users/bob#main-key"`, "sig1=:AQIDBA==:")
	f.Add(`sig1=("@method" "@target-uri" "content-digest");created=1790777794;keyid="k";alg="rsa-v1_5-sha256"`, "sig1=:AQIDBA==:")
	f.Add(`sig-b21=();created=1618884473;keyid="test-key-rsa-pss";nonce="b3k2pp5k7z-50gnwp.yemd"`, "sig-b21=:AA==:")
	f.Add(`sig1=("date" "@method" "@path" "@query" "@authority" "@scheme" "@request-target" "content-type");created=1;expires=2;keyid="k";tag="t"`, "sig1=:AA==:")
	f.Add(`sig1=("@authority" "content-digest" "@query-param";name="Pet");created=1;keyid="k"`, "sig1=:AA==:")
	f.Add(`sig1=("content-type";sf);created=1;keyid="k", sig2=();created=1;keyid="k"`, "sig1=:AA==:, sig2=:AA==:")
	f.Add(`sig1=("@method";req;bs;tr;key="a");created=-1;keyid=k`, `sig1="AA=="`)
	f.Add("((", "((")
	f.Add(`sig1=("@method");created=1;keyid=%"\u00e9"`, "sig1=:AA==:;p=@1659578233")
	target := &url.URL{Scheme: "https", Host: "b.example", Path: "/inbox", RawQuery: "a=1"}
	f.Fuzz(func(t *testing.T, input, signature string) {
		h := http.Header{"Signature-Input": {input}, "Signature": {signature}, "Content-Type": {"text/plain"}}
		r := httpsig.Request{Method: http.MethodPost, Target: target, Header: h}
		s, err := httpsig.Parse(r)
		if err != nil {
			if !wrapsSentinel(err) {
				t.Errorf("Parse = %v, which wraps none of the package's errors", err)
			}
			return
		}
		if s.Scheme() != httpsig.RFC9421 {
			t.Errorf("Scheme = %v, want RFC9421", s.Scheme())
		}
		d, err := httpsfv.UnmarshalDictionary([]string{input})
		if err != nil || len(d.Names()) != 1 {
			t.Fatalf("Parse read %q, which is not a dictionary of one member (%v)", input, err)
		}
		m, _ := d.Get(d.Names()[0])
		list, ok := m.(httpsfv.InnerList)
		if !ok {
			t.Fatalf("Parse read %q, whose member is not an inner list", input)
		}
		named := make([]string, 0, len(list.Items))
		for _, item := range list.Items {
			name, ok := item.Value.(string)
			if !ok {
				t.Fatalf("Parse read %q, which names a component that is not a string", input)
			}
			named = append(named, name)
		}
		if got := httpsig.Covered(s); !slices.Equal(got, named) {
			t.Errorf("Covered = %q, want %q (input %q)", got, named, input)
		}
		if _, err := httpsig.SignatureBase(r, s); err != nil && !wrapsSentinel(err) {
			t.Errorf("SignatureBase = %v, which wraps none of the package's errors", err)
		}
		if err := s.Verify(r, nil, nil, clock, hour); !wrapsSentinel(err) {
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
