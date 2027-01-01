// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package httpsig_test

import (
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/activitypub/httpsig"
)

type fedifyVector struct {
	Name    string            `json:"name"`
	From    string            `json:"from"`
	Note    string            `json:"note"`
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
	Now     time.Time         `json:"now"`
	Window  struct {
		Past   int `json:"past"`
		Future int `json:"future"`
	} `json:"window"`
	KeyID string `json:"keyId"`
	Key   string `json:"key"`
	Want  string `json:"want"`
	// Base, when given, is the RFC 9421 signature base the request's
	// signature must have.
	Base string `json:"base"`
}

var sentinels = map[string]error{
	"ErrUnsigned":  httpsig.ErrUnsigned,
	"ErrMalformed": httpsig.ErrMalformed,
	"ErrAlgorithm": httpsig.ErrAlgorithm,
	"ErrCoverage":  httpsig.ErrCoverage,
	"ErrDate":      httpsig.ErrDate,
	"ErrDigest":    httpsig.ErrDigest,
	"ErrSignature": httpsig.ErrSignature,
}

func publicKey(t *testing.T, p string) *rsa.PublicKey {
	t.Helper()
	b, _ := pem.Decode([]byte(p))
	if b == nil {
		t.Fatal("key is not PEM")
	}
	k, err := x509.ParsePKIXPublicKey(b.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	rk, ok := k.(*rsa.PublicKey)
	if !ok {
		t.Fatalf("key is a %T", k)
	}
	return rk
}

// TestFedifyVectors runs every draft-cavage and RFC 9421 request Fedify's
// tests keep: each verifies, or is refused with the error its note gives.
func TestFedifyVectors(t *testing.T) {
	for _, file := range []string{"cavage.json", "rfc9421.json"} {
		t.Run(file, func(t *testing.T) { runFedifyVectors(t, file) })
	}
}

// runFedifyVectors runs the vectors of file, under testdata/fedify.
func runFedifyVectors(t *testing.T, file string) {
	t.Helper()
	raw, err := fs.ReadFile(os.DirFS("testdata/fedify"), file)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Keys    map[string]string `json:"keys"`
		Vectors []fedifyVector    `json:"vectors"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Vectors) == 0 {
		t.Fatal("no vectors")
	}
	for _, v := range doc.Vectors {
		t.Run(v.Name, func(t *testing.T) {
			want, ok := sentinels[v.Want]
			if !ok && v.Want != "" {
				t.Fatalf("unknown outcome %q", v.Want)
			}
			target, err := url.Parse(v.URL)
			if err != nil {
				t.Fatal(err)
			}
			h := http.Header{}
			for name, value := range v.Headers {
				h.Set(name, value)
			}
			r := httpsig.Request{Method: v.Method, Target: target, Header: h}
			w := httpsig.Window{Past: time.Duration(v.Window.Past) * time.Second, Future: time.Duration(v.Window.Future) * time.Second}
			s, err := httpsig.Parse(r)
			if s.KeyID() != v.KeyID {
				t.Errorf("KeyID = %q, want %q", s.KeyID(), v.KeyID)
			}
			if err == nil && v.Base != "" {
				if base, berr := httpsig.SignatureBase(r, s); berr != nil || base != v.Base {
					t.Errorf("base = %q, %v; want %q", base, berr, v.Base)
				}
			}
			if err == nil {
				err = s.Verify(r, []byte(v.Body), publicKey(t, doc.Keys[v.Key]), v.Now, w)
			}
			if !errors.Is(err, want) {
				t.Errorf("%v, want %v (%s; %s)", err, want, v.Note, v.From)
			}
		})
	}
}
