// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package httpsig_test

import (
	"bytes"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/activitypub/httpsig"
)

// handBase builds an RFC 9421 signature base by hand, from the RFC's rules
// rather than the package's, for the components the tests sign: @method,
// @target-uri, @authority, and header fields read from r.Header. params is
// the signature parameters as they follow the inner list.
func handBase(r httpsig.Request, components []string, params string) string {
	lines := make([]string, 0, len(components)+1)
	quoted := make([]string, 0, len(components))
	for _, c := range components {
		var v string
		switch c {
		case "@method":
			v = r.Method
		case "@target-uri":
			v = r.Target.String()
		case "@authority":
			v = r.Target.Host
		default:
			v = strings.Join(r.Header.Values(c), ", ")
		}
		lines = append(lines, `"`+c+`": `+v)
		quoted = append(quoted, `"`+c+`"`)
	}
	lines = append(lines, `"@signature-params": (`+strings.Join(quoted, " ")+`)`+params)
	return strings.Join(lines, "\n")
}

// handSignRFC signs r by hand with k under label, over components and
// params, and sets its Signature-Input and Signature fields.
func handSignRFC(t *testing.T, k *rsa.PrivateKey, r httpsig.Request, label string, components []string, params string) {
	t.Helper()
	sum := sha256.Sum256([]byte(handBase(r, components, params)))
	sig, err := rsa.SignPKCS1v15(nil, k, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	quoted := make([]string, 0, len(components))
	for _, c := range components {
		quoted = append(quoted, `"`+c+`"`)
	}
	r.Header.Set("Signature-Input", label+"=("+strings.Join(quoted, " ")+")"+params)
	r.Header.Set("Signature", label+"=:"+base64.StdEncoding.EncodeToString(sig)+":")
}

// rfcParams is the signature parameters the tests sign with: created at
// the clock, and the signing key's ID.
func rfcParams(t *testing.T) string {
	t.Helper()
	return ";created=" + strconv.FormatInt(clock.Unix(), 10) + `;keyid="` + signingKey(t).ID + `"`
}

// handRFC returns a request of method to https://b.example/inbox, with
// Content-Digest set to body's when body is not nil, signed by hand over
// components with params.
func handRFC(t *testing.T, method string, body []byte, components []string, params string) (httpsig.Request, []byte) {
	t.Helper()
	target, err := url.Parse("https://b.example/inbox")
	if err != nil {
		t.Fatal(err)
	}
	r := httpsig.Request{Method: method, Target: target, Header: http.Header{"Content-Type": {"application/activity+json"}}}
	if body != nil {
		r.Header.Set("Content-Digest", httpsig.ContentDigest(body))
	}
	handSignRFC(t, keys(t)[0], r, "sig1", components, params)
	return r, body
}

// newSignedRFC returns a request to target, signed at clock with
// signingKey by SignRFC9421, and its body.
func newSignedRFC(t *testing.T, method, target string, body []byte) (*http.Request, []byte) {
	t.Helper()
	r, err := http.NewRequestWithContext(t.Context(), method, target, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if err := httpsig.SignRFC9421(r, body, signingKey(t), clock); err != nil {
		t.Fatalf("SignRFC9421: %v", err)
	}
	return r, body
}

var (
	signatureInputField = regexp.MustCompile(`^sig1=\(("@method" "@target-uri"(?: "content-digest")?)\);created=(\d+);keyid="([^"]+)"$`)
	rfcSignatureField   = regexp.MustCompile(`^sig1=:([A-Za-z0-9+/=]+):$`)
)

func TestSignThenVerifyRFC9421(t *testing.T) {
	for _, c := range []struct {
		method     string
		components []string
		body       []byte
	}{
		{http.MethodGet, []string{"@method", "@target-uri"}, nil},
		{http.MethodPost, []string{"@method", "@target-uri", "content-digest"}, []byte(`{"type":"Follow"}`)},
	} {
		r, body := newSignedRFC(t, c.method, "https://b.example/users/bob/inbox?page=1", c.body)
		if r.Host != "b.example" {
			t.Errorf("%s: Host = %q, want b.example", c.method, r.Host)
		}
		wantDigest := ""
		if c.body != nil {
			wantDigest = httpsig.ContentDigest(c.body)
		}
		if got := r.Header.Get("Content-Digest"); got != wantDigest {
			t.Errorf("%s: Content-Digest = %q, want %q", c.method, got, wantDigest)
		}
		m := signatureInputField.FindStringSubmatch(r.Header.Get("Signature-Input"))
		if m == nil {
			t.Fatalf("%s: Signature-Input = %q, not in the expected form", c.method, r.Header.Get("Signature-Input"))
		}
		if want := `"` + strings.Join(c.components, `" "`) + `"`; m[1] != want || m[2] != strconv.FormatInt(clock.Unix(), 10) || m[3] != signingKey(t).ID {
			t.Errorf("%s: covers %s, created %s, keyid %q", c.method, m[1], m[2], m[3])
		}
		sm := rfcSignatureField.FindStringSubmatch(r.Header.Get("Signature"))
		if sm == nil {
			t.Fatalf("%s: Signature = %q, not in the expected form", c.method, r.Header.Get("Signature"))
		}
		// The signature must verify over a base built by hand, so that the
		// signer is held to the RFC and not only to the package's builder.
		sig, err := base64.StdEncoding.DecodeString(sm[1])
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256([]byte(handBase(received(r), c.components, ";created="+m[2]+`;keyid="`+m[3]+`"`)))
		if err := rsa.VerifyPKCS1v15(&signingKey(t).Private.PublicKey, crypto.SHA256, sum[:], sig); err != nil {
			t.Errorf("%s: signature does not verify over the hand-built base: %v", c.method, err)
		}

		s, err := httpsig.Parse(received(r))
		if err != nil {
			t.Fatalf("%s: Parse: %v", c.method, err)
		}
		if s.KeyID() != signingKey(t).ID || s.Scheme() != httpsig.RFC9421 {
			t.Errorf("%s: KeyID %q, Scheme %v", c.method, s.KeyID(), s.Scheme())
		}
		if got := httpsig.Covered(s); !slices.Equal(got, c.components) {
			t.Errorf("%s: Covered = %q, want %q", c.method, got, c.components)
		}
		for _, now := range []time.Time{clock, clock.Add(time.Hour), clock.Add(-time.Hour)} {
			if err := s.Verify(received(r), body, &signingKey(t).Private.PublicKey, now, hour); err != nil {
				t.Errorf("%s at %v: Verify: %v", c.method, now, err)
			}
		}
	}
}

func TestSignRFC9421RefusesBadKeys(t *testing.T) {
	for _, c := range []struct {
		name string
		key  httpsig.Key
	}{
		{"no private key", httpsig.Key{ID: "https://a.example/k"}},
		{"no key ID", httpsig.Key{Private: keys(t)[0]}},
		{"a key ID with a line feed", httpsig.Key{ID: "https://a.example/k\n", Private: keys(t)[0]}},
	} {
		r, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://b.example/", nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := httpsig.SignRFC9421(r, nil, c.key, clock); err == nil {
			t.Errorf("%s: SignRFC9421 = nil, want an error", c.name)
		}
		if r.Header.Get("Signature") != "" || r.Header.Get("Signature-Input") != "" {
			t.Errorf("%s: a refused signing left signature fields", c.name)
		}
	}
}

func TestVerifyRFC9421Refusals(t *testing.T) {
	follow := []byte(`{"type":"Follow"}`)
	all := []string{"@method", "@target-uri", "content-digest"}
	post := func(params string) func(t *testing.T) (httpsig.Request, []byte) {
		return func(t *testing.T) (httpsig.Request, []byte) {
			t.Helper()
			return handRFC(t, http.MethodPost, follow, all, rfcParams(t)+params)
		}
	}
	stranger := &keys(t)[1].PublicKey
	for _, c := range []struct {
		name string
		make func(t *testing.T) (httpsig.Request, []byte)
		now  time.Time
		key  *rsa.PublicKey
		want error
	}{
		{"the control: a signature that verifies", post(""), clock, nil, nil},
		{"the control with alg given", post(`;alg="rsa-v1_5-sha256"`), clock, nil, nil},
		{"the control with nonce and tag", post(`;nonce="n";tag="t"`), clock, nil, nil},
		{"two signatures", func(t *testing.T) (httpsig.Request, []byte) {
			r, body := post("")(t)
			r.Header.Set("Signature-Input", r.Header.Get("Signature-Input")+`, sig2=("@method");created=1;keyid="k"`)
			r.Header.Set("Signature", r.Header.Get("Signature")+", sig2=:AAAA:")
			return r, body
		}, clock, nil, httpsig.ErrMalformed},
		{"two Signature-Input fields", func(t *testing.T) (httpsig.Request, []byte) {
			r, body := post("")(t)
			r.Header.Add("Signature-Input", `sig2=("@method");created=1;keyid="k"`)
			return r, body
		}, clock, nil, httpsig.ErrMalformed},
		{"a label in one field only", func(t *testing.T) (httpsig.Request, []byte) {
			r, body := post("")(t)
			r.Header.Set("Signature", strings.Replace(r.Header.Get("Signature"), "sig1=", "sig2=", 1))
			return r, body
		}, clock, nil, httpsig.ErrMalformed},
		{"no Signature field", func(t *testing.T) (httpsig.Request, []byte) {
			r, body := post("")(t)
			r.Header.Del("Signature")
			return r, body
		}, clock, nil, httpsig.ErrMalformed},
		{"a Signature that is not a byte sequence", func(t *testing.T) (httpsig.Request, []byte) {
			r, body := post("")(t)
			r.Header.Set("Signature", `sig1="AAAA"`)
			return r, body
		}, clock, nil, httpsig.ErrMalformed},
		{"an empty signature", func(t *testing.T) (httpsig.Request, []byte) {
			r, body := post("")(t)
			r.Header.Set("Signature", `sig1=::`)
			return r, body
		}, clock, nil, httpsig.ErrMalformed},
		{"a Signature-Input member that is not an inner list", func(t *testing.T) (httpsig.Request, []byte) {
			r, body := post("")(t)
			r.Header.Set("Signature-Input", `sig1="@method";created=1;keyid="k"`)
			return r, body
		}, clock, nil, httpsig.ErrMalformed},
		{"no created", func(t *testing.T) (httpsig.Request, []byte) {
			return handRFC(t, http.MethodPost, follow, all, `;keyid="`+signingKey(t).ID+`"`)
		}, clock, nil, httpsig.ErrMalformed},
		{"created not an integer", func(t *testing.T) (httpsig.Request, []byte) {
			return handRFC(t, http.MethodPost, follow, all, `;created="1";keyid="`+signingKey(t).ID+`"`)
		}, clock, nil, httpsig.ErrMalformed},
		{"created before 1970", func(t *testing.T) (httpsig.Request, []byte) {
			return handRFC(t, http.MethodPost, follow, all, `;created=-1;keyid="`+signingKey(t).ID+`"`)
		}, clock, nil, httpsig.ErrMalformed},
		{"no keyid", func(t *testing.T) (httpsig.Request, []byte) {
			return handRFC(t, http.MethodPost, follow, all, ";created="+strconv.FormatInt(clock.Unix(), 10))
		}, clock, nil, httpsig.ErrMalformed},
		{"an empty keyid", func(t *testing.T) (httpsig.Request, []byte) {
			return handRFC(t, http.MethodPost, follow, all, ";created="+strconv.FormatInt(clock.Unix(), 10)+`;keyid=""`)
		}, clock, nil, httpsig.ErrMalformed},
		{"keyid a token", func(t *testing.T) (httpsig.Request, []byte) {
			return handRFC(t, http.MethodPost, follow, all, ";created="+strconv.FormatInt(clock.Unix(), 10)+`;keyid=k`)
		}, clock, nil, httpsig.ErrMalformed},
		{"alg a token", post(`;alg=rsa`), clock, nil, httpsig.ErrMalformed},
		{"expires a string", post(`;expires="1"`), clock, nil, httpsig.ErrMalformed},
		{`alg="ed25519"`, post(`;alg="ed25519"`), clock, nil, httpsig.ErrAlgorithm},
		{`alg="rsa-pss-sha512"`, post(`;alg="rsa-pss-sha512"`), clock, nil, httpsig.ErrAlgorithm},
		{"no @target-uri", func(t *testing.T) (httpsig.Request, []byte) {
			return handRFC(t, http.MethodPost, follow, []string{"@method", "content-digest"}, rfcParams(t))
		}, clock, nil, httpsig.ErrCoverage},
		{"no @method", func(t *testing.T) (httpsig.Request, []byte) {
			return handRFC(t, http.MethodPost, follow, []string{"@target-uri", "content-digest"}, rfcParams(t))
		}, clock, nil, httpsig.ErrCoverage},
		{"a POST without content-digest covered", func(t *testing.T) (httpsig.Request, []byte) {
			return handRFC(t, http.MethodPost, follow, []string{"@method", "@target-uri"}, rfcParams(t))
		}, clock, nil, httpsig.ErrCoverage},
		{"an empty POST without content-digest covered", func(t *testing.T) (httpsig.Request, []byte) {
			return handRFC(t, http.MethodPost, nil, []string{"@method", "@target-uri"}, rfcParams(t))
		}, clock, nil, httpsig.ErrCoverage},
		{"a GET with a body, without content-digest covered", func(t *testing.T) (httpsig.Request, []byte) {
			r, _ := handRFC(t, http.MethodGet, nil, []string{"@method", "@target-uri"}, rfcParams(t))
			return r, follow
		}, clock, nil, httpsig.ErrCoverage},
		{"a covered field the request lacks", func(t *testing.T) (httpsig.Request, []byte) {
			r, body := handRFC(t, http.MethodPost, follow, append(slices.Clone(all), "accept"), rfcParams(t))
			return r, body
		}, clock, nil, httpsig.ErrCoverage},
		{"a Content-Digest of another body", func(t *testing.T) (httpsig.Request, []byte) {
			r, _ := post("")(t)
			return r, []byte(`{"type":"Undo"}`)
		}, clock, nil, httpsig.ErrDigest},
		{"content-digest covered, no Content-Digest field", func(t *testing.T) (httpsig.Request, []byte) {
			r, body := post("")(t)
			r.Header.Del("Content-Digest")
			return r, body
		}, clock, nil, httpsig.ErrDigest},
		{"a Content-Digest without sha-256", func(t *testing.T) (httpsig.Request, []byte) {
			body := []byte(`{"type":"Follow"}`)
			target := &url.URL{Scheme: "https", Host: "b.example", Path: "/inbox"}
			r := httpsig.Request{Method: http.MethodPost, Target: target, Header: http.Header{"Content-Digest": {"sha-512=:AAAA:"}}}
			handSignRFC(t, keys(t)[0], r, "sig1", all, rfcParams(t))
			return r, body
		}, clock, nil, httpsig.ErrDigest},
		{`"content-type";sf`, func(t *testing.T) (httpsig.Request, []byte) {
			r, body := post("")(t)
			r.Header.Set("Signature-Input", strings.Replace(r.Header.Get("Signature-Input"), `"content-digest"`, `"content-digest" "content-type";sf`, 1))
			return r, body
		}, clock, nil, httpsig.ErrMalformed},
		{`"@query-param";name="a"`, func(t *testing.T) (httpsig.Request, []byte) {
			r, body := post("")(t)
			r.Header.Set("Signature-Input", strings.Replace(r.Header.Get("Signature-Input"), `"content-digest"`, `"content-digest" "@query-param";name="a"`, 1))
			return r, body
		}, clock, nil, httpsig.ErrMalformed},
		{"a component with a parameter of no known name", func(t *testing.T) (httpsig.Request, []byte) {
			r, body := post("")(t)
			r.Header.Set("Signature-Input", strings.Replace(r.Header.Get("Signature-Input"), `"content-digest"`, `"content-digest";x=1`, 1))
			return r, body
		}, clock, nil, httpsig.ErrMalformed},
		{"@status, a response's component", func(t *testing.T) (httpsig.Request, []byte) {
			r, body := post("")(t)
			r.Header.Set("Signature-Input", strings.Replace(r.Header.Get("Signature-Input"), `"content-digest"`, `"content-digest" "@status"`, 1))
			return r, body
		}, clock, nil, httpsig.ErrMalformed},
		{"a field name in upper case", func(t *testing.T) (httpsig.Request, []byte) {
			r, body := post("")(t)
			r.Header.Set("Signature-Input", strings.Replace(r.Header.Get("Signature-Input"), `"content-digest"`, `"Content-Digest"`, 1))
			return r, body
		}, clock, nil, httpsig.ErrMalformed},
		{"a component that is a token", func(t *testing.T) (httpsig.Request, []byte) {
			r, body := post("")(t)
			r.Header.Set("Signature-Input", strings.Replace(r.Header.Get("Signature-Input"), `"content-digest"`, `content-digest`, 1))
			return r, body
		}, clock, nil, httpsig.ErrMalformed},
		{"a component named twice", func(t *testing.T) (httpsig.Request, []byte) {
			return handRFC(t, http.MethodPost, follow, append(slices.Clone(all), "@method"), rfcParams(t))
		}, clock, nil, httpsig.ErrMalformed},
		{"expires past", post(";expires=" + strconv.FormatInt(clock.Add(-time.Second).Unix(), 10)), clock, nil, httpsig.ErrDate},
		{"expires now", post(";expires=" + strconv.FormatInt(clock.Unix(), 10)), clock, nil, httpsig.ErrDate},
		{"expires to come", post(";expires=" + strconv.FormatInt(clock.Add(time.Second).Unix(), 10)), clock, nil, nil},
		{"created more than an hour ago", post(""), clock.Add(time.Hour + time.Second), nil, httpsig.ErrDate},
		{"created more than an hour ahead", post(""), clock.Add(-time.Hour - time.Second), nil, httpsig.ErrDate},
		{"a target on another host", func(t *testing.T) (httpsig.Request, []byte) {
			r, body := post("")(t)
			r.Target = &url.URL{Scheme: "https", Host: "c.example", Path: "/inbox"}
			return r, body
		}, clock, nil, httpsig.ErrSignature},
		{"a target with another path", func(t *testing.T) (httpsig.Request, []byte) {
			r, body := post("")(t)
			r.Target = &url.URL{Scheme: "https", Host: "b.example", Path: "/users/bob/inbox"}
			return r, body
		}, clock, nil, httpsig.ErrSignature},
		{"another method", func(t *testing.T) (httpsig.Request, []byte) {
			r, body := post("")(t)
			r.Method = http.MethodPut
			return r, body
		}, clock, nil, httpsig.ErrSignature},
		{"a stranger's key", post(""), clock, stranger, httpsig.ErrSignature},
		{"no target", func(t *testing.T) (httpsig.Request, []byte) {
			r, body := post("")(t)
			r.Target = nil
			return r, body
		}, clock, nil, httpsig.ErrCoverage},
		{"a Signature-Input past the size limit", func(t *testing.T) (httpsig.Request, []byte) {
			r, body := post(`;nonce="` + strings.Repeat("n", httpsig.MaxField) + `"`)(t)
			return r, body
		}, clock, nil, httpsig.ErrMalformed},
		{"a Signature past the size limit", func(t *testing.T) (httpsig.Request, []byte) {
			r, body := post("")(t)
			r.Header.Set("Signature", r.Header.Get("Signature")+";p=:"+strings.Repeat("A", httpsig.MaxField)+":")
			return r, body
		}, clock, nil, httpsig.ErrMalformed},
		{"a Content-Digest past the size limit", func(t *testing.T) (httpsig.Request, []byte) {
			body := []byte(`{"type":"Follow"}`)
			target := &url.URL{Scheme: "https", Host: "b.example", Path: "/inbox"}
			r := httpsig.Request{Method: http.MethodPost, Target: target, Header: http.Header{
				"Content-Digest": {httpsig.ContentDigest(body) + ", sha-512=:" + strings.Repeat("A", httpsig.MaxField) + ":"},
			}}
			handSignRFC(t, keys(t)[0], r, "sig1", all, rfcParams(t))
			return r, body
		}, clock, nil, httpsig.ErrDigest},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, body := c.make(t)
			s, err := httpsig.Parse(r)
			if err == nil {
				if s.Scheme() != httpsig.RFC9421 {
					t.Fatalf("Scheme = %v, want RFC9421", s.Scheme())
				}
				key := c.key
				if key == nil {
					key = &signingKey(t).Private.PublicKey
				}
				err = s.Verify(r, body, key, c.now, hour)
			}
			if c.want == nil {
				if err != nil {
					t.Errorf("= %v, want nil", err)
				}
				return
			}
			if !errors.Is(err, c.want) {
				t.Errorf("= %v, want %v", err, c.want)
			}
		})
	}
}

// TestVerifyRFC9421WithNoKey checks that a signature that would verify
// is refused when the caller has no key for it.
func TestVerifyRFC9421WithNoKey(t *testing.T) {
	r, body := newSignedRFC(t, http.MethodPost, "https://b.example/inbox", []byte(`{}`))
	s, err := httpsig.Parse(received(r))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Verify(received(r), body, nil, clock, hour); !errors.Is(err, httpsig.ErrSignature) {
		t.Errorf("Verify with no key = %v, want ErrSignature", err)
	}
}

// TestRFC9421WinsWhenBothArePresent checks that a request carrying a
// Signature-Input field is read as RFC 9421, whatever else it carries, and
// never falls back to draft-cavage.
func TestRFC9421WinsWhenBothArePresent(t *testing.T) {
	body := []byte(`{"type":"Follow"}`)

	// Signed both ways: the RFC 9421 Signature replaces the draft-cavage
	// one, and the Date and Digest fields stay.
	r, _ := newSigned(t, http.MethodPost, "https://b.example/inbox", body)
	if err := httpsig.SignRFC9421(r, body, signingKey(t), clock); err != nil {
		t.Fatal(err)
	}
	if r.Header.Get("Date") == "" || r.Header.Get("Digest") == "" {
		t.Fatal("the draft-cavage fields are gone")
	}
	s, err := httpsig.Parse(received(r))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if s.Scheme() != httpsig.RFC9421 {
		t.Errorf("Scheme = %v, want RFC9421", s.Scheme())
	}
	if err := s.Verify(received(r), body, &signingKey(t).Private.PublicKey, clock, hour); err != nil {
		t.Errorf("Verify: %v", err)
	}

	// A draft-cavage signature beside a Signature-Input: the field is read
	// as RFC 9421's, and refused, though the draft-cavage one verifies.
	cavage, _ := newSigned(t, http.MethodPost, "https://b.example/inbox", body)
	if err := verify(t, received(cavage), body, clock, hour); err != nil {
		t.Fatalf("the draft-cavage signature does not verify: %v", err)
	}
	cavage.Header.Set("Signature-Input", r.Header.Get("Signature-Input"))
	s, err = httpsig.Parse(received(cavage))
	if !errors.Is(err, httpsig.ErrMalformed) {
		t.Errorf("Parse = %v, want ErrMalformed", err)
	}
	if s.Scheme() == httpsig.Cavage {
		t.Error("Parse fell back to draft-cavage")
	}
}

type rfcExample struct {
	Name           string `json:"name"`
	Note           string `json:"note"`
	SignatureInput string `json:"signatureInput"`
	Signature      string `json:"signature"`
	Base           string `json:"base"`
	Want           string `json:"want"`
}

// TestSignatureBasesOfTheRFC checks, for each example of RFC 9421
// Appendix B.2, that the base the package builds is the RFC's, byte for
// byte, or that the example is refused for the reason its note gives.
func TestSignatureBasesOfTheRFC(t *testing.T) {
	raw, err := os.ReadFile("testdata/rfc9421/appendix-b2.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Request struct {
			Method  string            `json:"method"`
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"request"`
		Examples []rfcExample `json:"examples"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Examples) != 6 {
		t.Fatalf("%d examples, want the 6 of Appendix B.2", len(doc.Examples))
	}
	target, err := url.Parse(doc.Request.URL)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range doc.Examples {
		t.Run(e.Name, func(t *testing.T) {
			h := http.Header{}
			for name, value := range doc.Request.Headers {
				h.Set(name, value)
			}
			h.Set("Signature-Input", e.SignatureInput)
			h.Set("Signature", e.Signature)
			r := httpsig.Request{Method: doc.Request.Method, Target: target, Header: h}
			s, err := httpsig.Parse(r)
			if e.Want != "" {
				if !errors.Is(err, sentinels[e.Want]) {
					t.Errorf("Parse = %v, want %s (%s)", err, e.Want, e.Note)
				}
				return
			}
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			got, err := httpsig.SignatureBase(r, s)
			if err != nil {
				t.Fatalf("SignatureBase: %v", err)
			}
			if got != e.Base {
				t.Errorf("base:\n%s\nwant:\n%s", got, e.Base)
			}
		})
	}
}

// TestSignatureBaseDerivedComponents checks the derived components the
// RFC's examples leave out, and the authority without its default port.
func TestSignatureBaseDerivedComponents(t *testing.T) {
	components := `"@method" "@target-uri" "@authority" "@scheme" "@request-target" "@path" "@query" "host" "accept"`
	for _, c := range []struct {
		target string
		want   []string
	}{
		{"https://B.example:443/users/bob?page=1&x=%20", []string{
			`"@method": GET`,
			`"@target-uri": https://B.example:443/users/bob?page=1&x=%20`,
			`"@authority": b.example`,
			`"@scheme": https`,
			`"@request-target": /users/bob?page=1&x=%20`,
			`"@path": /users/bob`,
			`"@query": ?page=1&x=%20`,
			`"host": B.example:443`,
		}},
		{"http://b.example:8080", []string{
			`"@method": GET`,
			`"@target-uri": http://b.example:8080/`,
			`"@authority": b.example:8080`,
			`"@scheme": http`,
			`"@request-target": /`,
			`"@path": /`,
			`"@query": ?`,
			`"host": b.example:8080`,
		}},
		{"https://b.example/a%2Fb?", []string{
			`"@method": GET`,
			`"@target-uri": https://b.example/a%2Fb?`,
			`"@authority": b.example`,
			`"@scheme": https`,
			`"@request-target": /a%2Fb?`,
			`"@path": /a%2Fb`,
			`"@query": ?`,
			`"host": b.example`,
		}},
	} {
		target, err := url.Parse(c.target)
		if err != nil {
			t.Fatal(err)
		}
		r := httpsig.Request{Method: http.MethodGet, Target: target, Header: http.Header{
			"Accept":          {" text/html ", "\tapplication/json"},
			"Signature-Input": {"sig1=(" + components + `);created=1;keyid="k"`},
			"Signature":       {"sig1=:AA==:"},
		}}
		s, err := httpsig.Parse(r)
		if err != nil {
			t.Fatalf("%s: Parse: %v", c.target, err)
		}
		got, err := httpsig.SignatureBase(r, s)
		if err != nil {
			t.Fatalf("%s: SignatureBase: %v", c.target, err)
		}
		want := strings.Join(append(c.want, `"accept": text/html, application/json`, `"@signature-params": (`+components+`);created=1;keyid="k"`), "\n")
		if got != want {
			t.Errorf("%s: base:\n%s\nwant:\n%s", c.target, got, want)
		}
	}
}
