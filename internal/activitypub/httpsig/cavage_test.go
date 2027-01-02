// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package httpsig_test

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/activitypub/httpsig"
)

// signParts builds a draft-cavage Signature field for r by hand, from the
// draft's own rules rather than the package's, over the covered parts
// named in headers, with created when it is not 0. Each extra is appended
// to the field as written.
func signParts(t *testing.T, k *rsa.PrivateKey, r httpsig.Request, keyID, algorithm string, headers []string, created int64, extra ...string) string {
	t.Helper()
	lines := make([]string, 0, len(headers))
	for _, h := range headers {
		var v string
		switch h {
		case "(request-target)":
			v = strings.ToLower(r.Method) + " " + r.Target.RequestURI()
		case "(created)":
			v = strconv.FormatInt(created, 10)
		case "host":
			v = r.Target.Host
		default:
			v = strings.Join(r.Header.Values(h), ", ")
		}
		lines = append(lines, h+": "+v)
	}
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	sig, err := rsa.SignPKCS1v15(nil, k, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	parts := []string{`keyId="` + keyID + `"`}
	if algorithm != "" {
		parts = append(parts, `algorithm="`+algorithm+`"`)
	}
	if created != 0 {
		parts = append(parts, "created="+strconv.FormatInt(created, 10))
	}
	parts = append(parts, `headers="`+strings.Join(headers, " ")+`"`, `signature="`+base64.StdEncoding.EncodeToString(sig)+`"`)
	return strings.Join(append(parts, extra...), ",")
}

// handSigned returns a POST of body to https://b.example/inbox carrying
// Host, Date and Digest as SignCavage sets them, with a Signature field
// signParts builds over headers.
func handSigned(t *testing.T, algorithm string, headers []string, created int64, extra ...string) (httpsig.Request, []byte) {
	t.Helper()
	body := []byte(`{"type":"Follow"}`)
	target, err := url.Parse("https://b.example/inbox")
	if err != nil {
		t.Fatal(err)
	}
	r := httpsig.Request{Method: http.MethodPost, Target: target, Header: http.Header{
		"Date":   {clock.Format(http.TimeFormat)},
		"Digest": {httpsig.LegacyDigest(body)},
	}}
	r.Header.Set("Signature", signParts(t, keys(t)[0], r, signingKey(t).ID, algorithm, headers, created, extra...))
	return r, body
}

var signatureField = regexp.MustCompile(`^keyId="([^"]+)",algorithm="rsa-sha256",headers="([^"]+)",signature="([A-Za-z0-9+/=]+)"$`)

func TestSignThenVerifyCavage(t *testing.T) {
	for _, c := range []struct {
		method, headers string
		body            []byte
	}{
		{http.MethodGet, "(request-target) host date", nil},
		{http.MethodPost, "(request-target) host date digest", []byte(`{"type":"Follow"}`)},
	} {
		r, body := newSigned(t, c.method, "https://b.example/users/bob/inbox", c.body)
		if r.Host != "b.example" {
			t.Errorf("%s: Host = %q, want b.example", c.method, r.Host)
		}
		if got, want := r.Header.Get("Date"), "Tue, 08 Dec 2026 12:00:00 GMT"; got != want {
			t.Errorf("%s: Date = %q, want %q", c.method, got, want)
		}
		wantDigest := ""
		if c.body != nil {
			wantDigest = httpsig.LegacyDigest(c.body)
		}
		if got := r.Header.Get("Digest"); got != wantDigest {
			t.Errorf("%s: Digest = %q, want %q", c.method, got, wantDigest)
		}
		m := signatureField.FindStringSubmatch(r.Header.Get("Signature"))
		if m == nil {
			t.Fatalf("%s: Signature = %q, not in the expected form", c.method, r.Header.Get("Signature"))
		}
		if m[1] != signingKey(t).ID || m[2] != c.headers {
			t.Errorf("%s: keyId %q, headers %q; want %q, %q", c.method, m[1], m[2], signingKey(t).ID, c.headers)
		}

		s, err := httpsig.Parse(received(r))
		if err != nil {
			t.Fatalf("%s: Parse: %v", c.method, err)
		}
		if s.KeyID() != signingKey(t).ID || s.Scheme() != httpsig.Cavage {
			t.Errorf("%s: KeyID %q, Scheme %v", c.method, s.KeyID(), s.Scheme())
		}
		for _, now := range []time.Time{clock, clock.Add(time.Hour), clock.Add(-time.Hour)} {
			if err := s.Verify(received(r), body, &signingKey(t).Private.PublicKey, now, hour); err != nil {
				t.Errorf("%s at %v: Verify: %v", c.method, now, err)
			}
		}
	}
}

func TestVerifyCavageRefusals(t *testing.T) {
	all := []string{"(request-target)", "host", "date", "digest"}
	post := func(t *testing.T) (httpsig.Request, []byte) {
		t.Helper()
		r, body := newSigned(t, http.MethodPost, "https://b.example/inbox", []byte(`{"type":"Follow"}`))
		return received(r), body
	}
	stranger := &keys(t)[1].PublicKey
	for _, c := range []struct {
		name string
		make func(t *testing.T) (httpsig.Request, []byte)
		now  time.Time
		key  *rsa.PublicKey
		want error
	}{
		{"unsigned", func(t *testing.T) (httpsig.Request, []byte) {
			r, body := post(t)
			r.Header.Del("Signature")
			return r, body
		}, clock, nil, httpsig.ErrUnsigned},
		{"a header list without date", func(t *testing.T) (httpsig.Request, []byte) {
			return handSigned(t, "rsa-sha256", []string{"(request-target)", "host", "digest"}, 0)
		}, clock, nil, httpsig.ErrCoverage},
		{"a header list without host", func(t *testing.T) (httpsig.Request, []byte) {
			return handSigned(t, "rsa-sha256", []string{"(request-target)", "date", "digest"}, 0)
		}, clock, nil, httpsig.ErrCoverage},
		{"a header list without the target", func(t *testing.T) (httpsig.Request, []byte) {
			return handSigned(t, "rsa-sha256", []string{"host", "date", "digest"}, 0)
		}, clock, nil, httpsig.ErrCoverage},
		{"a POST without digest in it", func(t *testing.T) (httpsig.Request, []byte) {
			return handSigned(t, "rsa-sha256", []string{"(request-target)", "host", "date"}, 0)
		}, clock, nil, httpsig.ErrCoverage},
		{"a POST with an empty body without digest in it", func(t *testing.T) (httpsig.Request, []byte) {
			r, _ := handSigned(t, "rsa-sha256", []string{"(request-target)", "host", "date"}, 0)
			return r, nil
		}, clock, nil, httpsig.ErrCoverage},
		{"no header list", func(t *testing.T) (httpsig.Request, []byte) {
			r, body := post(t)
			r.Header.Set("Signature", regexp.MustCompile(`,headers="[^"]*"`).ReplaceAllString(r.Header.Get("Signature"), ""))
			return r, body
		}, clock, nil, httpsig.ErrCoverage},
		{"a covered header the request lacks", func(t *testing.T) (httpsig.Request, []byte) {
			r, body := handSigned(t, "rsa-sha256", append([]string{"accept"}, all...), 0)
			return r, body
		}, clock, nil, httpsig.ErrCoverage},
		{"a Digest of another body", func(t *testing.T) (httpsig.Request, []byte) {
			r, _ := post(t)
			return r, []byte(`{"type":"Block"}`)
		}, clock, nil, httpsig.ErrDigest},
		{"digest covered, no Digest field", func(t *testing.T) (httpsig.Request, []byte) {
			r, body := handSigned(t, "rsa-sha256", all, 0)
			r.Header.Del("Digest")
			return r, body
		}, clock, nil, httpsig.ErrDigest},
		{"a date 61 minutes old", post, clock.Add(61 * time.Minute), nil, httpsig.ErrDate},
		{"a date 61 minutes ahead", post, clock.Add(-61 * time.Minute), nil, httpsig.ErrDate},
		{"no Date field", func(t *testing.T) (httpsig.Request, []byte) {
			r, body := post(t)
			r.Header.Del("Date")
			return r, body
		}, clock, nil, httpsig.ErrDate},
		{"a Date field that is not a date", func(t *testing.T) (httpsig.Request, []byte) {
			r, body := post(t)
			r.Header.Set("Date", "yesterday")
			return r, body
		}, clock, nil, httpsig.ErrDate},
		{"created 61 minutes old", func(t *testing.T) (httpsig.Request, []byte) {
			return handSigned(t, "hs2019", append([]string{"(created)"}, all...), clock.Add(-61*time.Minute).Unix())
		}, clock, nil, httpsig.ErrDate},
		{"created 61 minutes ahead", func(t *testing.T) (httpsig.Request, []byte) {
			return handSigned(t, "hs2019", append([]string{"(created)"}, all...), clock.Add(61*time.Minute).Unix())
		}, clock, nil, httpsig.ErrDate},
		{"(created) covered, created not given", func(t *testing.T) (httpsig.Request, []byte) {
			r, body := handSigned(t, "hs2019", append([]string{"(created)"}, all...), clock.Unix())
			r.Header.Set("Signature", regexp.MustCompile(`,created=\d+`).ReplaceAllString(r.Header.Get("Signature"), ""))
			return r, body
		}, clock, nil, httpsig.ErrMalformed},
		{"expired", func(t *testing.T) (httpsig.Request, []byte) {
			return handSigned(t, "hs2019", all, 0, "expires="+strconv.FormatInt(clock.Add(-time.Second).Unix(), 10))
		}, clock, nil, httpsig.ErrDate},
		{"expires now", func(t *testing.T) (httpsig.Request, []byte) {
			return handSigned(t, "hs2019", all, 0, "expires="+strconv.FormatInt(clock.Unix(), 10))
		}, clock, nil, httpsig.ErrDate},
		{`algorithm="ed25519"`, func(t *testing.T) (httpsig.Request, []byte) {
			return handSigned(t, "ed25519", all, 0)
		}, clock, nil, httpsig.ErrAlgorithm},
		{`algorithm="hmac-sha256"`, func(t *testing.T) (httpsig.Request, []byte) {
			return handSigned(t, "hmac-sha256", all, 0)
		}, clock, nil, httpsig.ErrAlgorithm},
		{"a signature made over another method", func(t *testing.T) (httpsig.Request, []byte) {
			r, body := post(t)
			r.Method = http.MethodPut
			return r, body
		}, clock, nil, httpsig.ErrSignature},
		{"a signature made for another host", func(t *testing.T) (httpsig.Request, []byte) {
			r, body := post(t)
			r.Target = &url.URL{Scheme: "https", Host: "c.example", Path: r.Target.Path}
			return r, body
		}, clock, nil, httpsig.ErrSignature},
		{"a signature by another key", post, clock, stranger, httpsig.ErrSignature},
		{"no key", post, clock, nil, httpsig.ErrSignature},
		{"no keyId", func(t *testing.T) (httpsig.Request, []byte) {
			r, body := post(t)
			r.Header.Set("Signature", regexp.MustCompile(`^keyId="[^"]*",`).ReplaceAllString(r.Header.Get("Signature"), ""))
			return r, body
		}, clock, nil, httpsig.ErrMalformed},
		{"an empty keyId", func(t *testing.T) (httpsig.Request, []byte) {
			r, body := post(t)
			r.Header.Set("Signature", regexp.MustCompile(`^keyId="[^"]*"`).ReplaceAllString(r.Header.Get("Signature"), `keyId=""`))
			return r, body
		}, clock, nil, httpsig.ErrMalformed},
		{"a parameter given twice", func(t *testing.T) (httpsig.Request, []byte) {
			return handSigned(t, "rsa-sha256", all, 0, `headers="date"`)
		}, clock, nil, httpsig.ErrMalformed},
		{"keyId given twice", func(t *testing.T) (httpsig.Request, []byte) {
			return handSigned(t, "rsa-sha256", all, 0, `keyId="https://c.example/key"`)
		}, clock, nil, httpsig.ErrMalformed},
		{"a header named twice in the list", func(t *testing.T) (httpsig.Request, []byte) {
			return handSigned(t, "rsa-sha256", append([]string{"date"}, all...), 0)
		}, clock, nil, httpsig.ErrMalformed},
		{"two Signature fields", func(t *testing.T) (httpsig.Request, []byte) {
			r, body := post(t)
			r.Header.Add("Signature", r.Header.Get("Signature"))
			return r, body
		}, clock, nil, httpsig.ErrMalformed},
		{"a signature that is not base64", func(t *testing.T) (httpsig.Request, []byte) {
			r, body := post(t)
			r.Header.Set("Signature", regexp.MustCompile(`signature="[^"]*"`).ReplaceAllString(r.Header.Get("Signature"), `signature="*"`))
			return r, body
		}, clock, nil, httpsig.ErrMalformed},
		{"a Signature field of 64 KiB", func(t *testing.T) (httpsig.Request, []byte) {
			r, body := post(t)
			s := r.Header.Get("Signature")
			r.Header.Set("Signature", s+","+`x="`+strings.Repeat("a", 64<<10-len(s)-5)+`"`)
			if n := len(r.Header.Get("Signature")); n != 64<<10 {
				t.Fatalf("field of %d bytes", n)
			}
			return r, body
		}, clock, nil, httpsig.ErrMalformed},
		{"a Signature-Input field, read as RFC 9421", func(t *testing.T) (httpsig.Request, []byte) {
			r, body := post(t)
			r.Header.Set("Signature-Input", `sig1=("@method");created=1`)
			return r, body
		}, clock, nil, httpsig.ErrMalformed},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, body := c.make(t)
			key := c.key
			if key == nil && c.name != "no key" {
				key = &signingKey(t).Private.PublicKey
			}
			s, err := httpsig.Parse(r)
			if err == nil {
				err = s.Verify(r, body, key, c.now, hour)
			}
			if !errors.Is(err, c.want) {
				t.Errorf("err = %v, want %v", err, c.want)
			}
		})
	}
}

// TestSignatureFieldLimit checks the size limit on both sides: a field of
// exactly MaxField bytes is read, and one byte more is refused.
func TestSignatureFieldLimit(t *testing.T) {
	r, body := newSigned(t, http.MethodPost, "https://b.example/inbox", []byte(`{}`))
	s := r.Header.Get("Signature")
	for _, c := range []struct {
		size int
		want error
	}{
		{httpsig.MaxField, nil},
		{httpsig.MaxField + 1, httpsig.ErrMalformed},
	} {
		r.Header.Set("Signature", s+`,x="`+strings.Repeat("a", c.size-len(s)-5)+`"`)
		if err := verify(t, received(r), body, clock, hour); !errors.Is(err, c.want) {
			t.Errorf("a field of %d bytes: %v, want %v", c.size, err, c.want)
		}
	}
}

func TestTargetWithAndWithoutQuery(t *testing.T) {
	for _, c := range []struct {
		name, signed, received string
		want                   error
	}{
		{"signed with its query", "https://b.example/users/bob/outbox?page=1", "https://b.example/users/bob/outbox?page=1", nil},
		{"signed without its query", "https://b.example/users/bob/outbox", "https://b.example/users/bob/outbox?page=1", nil},
		{"no query", "https://b.example/users/bob", "https://b.example/users/bob", nil},
		{"an escaped path", "https://b.example/users/a%2Fb?x=%20", "https://b.example/users/a%2Fb?x=%20", nil},
		{"the path unescaped", "https://b.example/users/a/b", "https://b.example/users/a%2Fb", httpsig.ErrSignature},
		{"another query", "https://b.example/users/bob/outbox?page=1", "https://b.example/users/bob/outbox?page=2", httpsig.ErrSignature},
		{"a query the request lacks", "https://b.example/users/bob/outbox?page=1", "https://b.example/users/bob/outbox", httpsig.ErrSignature},
		{"another path", "https://b.example/users/eve", "https://b.example/users/bob?page=1", httpsig.ErrSignature},
	} {
		r, _ := newSigned(t, http.MethodGet, c.signed, nil)
		target, err := url.Parse(c.received)
		if err != nil {
			t.Fatal(err)
		}
		got := verify(t, httpsig.Request{Method: http.MethodGet, Target: target, Header: r.Header}, nil, clock, hour)
		if !errors.Is(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
