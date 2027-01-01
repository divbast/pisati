// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package httpsig_test

import (
	"bufio"
	"bytes"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/activitypub/httpsig"
)

// captured is a request the interop lab recorded as a real server sent
// it: what verifying it needs, read from its fixture.
type captured struct {
	req  httpsig.Request
	body []byte
	key  *rsa.PublicKey
	now  time.Time
}

// readCaptured reads the fixture name, under testdata: comment lines,
// the clock ("now: " and RFC 3339) and the request's address ("target:
// "), the sender's PEM public key, then the request as HTTP/1.1 wrote it.
func readCaptured(t *testing.T, name string) captured {
	t.Helper()
	raw, err := fs.ReadFile(os.DirFS("testdata"), name)
	if err != nil {
		t.Fatal(err)
	}
	start := bytes.Index(raw, []byte("-----BEGIN PUBLIC KEY-----"))
	if start < 0 {
		t.Fatalf("%s holds no public key", name)
	}
	var c captured
	var target *url.URL
	for line := range strings.Lines(string(raw[:start])) {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "#"), line == "":
		case strings.HasPrefix(line, "now: "):
			if c.now, err = time.Parse(time.RFC3339, strings.TrimPrefix(line, "now: ")); err != nil {
				t.Fatal(err)
			}
		case strings.HasPrefix(line, "target: "):
			if target, err = url.Parse(strings.TrimPrefix(line, "target: ")); err != nil {
				t.Fatal(err)
			}
		default:
			t.Fatalf("%s: a line the fixture's head does not hold: %q", name, line)
		}
	}
	if c.now.IsZero() || target == nil {
		t.Fatalf("%s names no clock or no target", name)
	}
	block, rest := pem.Decode(raw[start:])
	if block == nil {
		t.Fatalf("%s: the public key is not PEM", name)
	}
	pub, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	var ok bool
	if c.key, ok = pub.(*rsa.PublicKey); !ok {
		t.Fatalf("%s: the key is a %T, not RSA", name, pub)
	}
	r, err := http.ReadRequest(bufio.NewReader(bytes.NewReader(rest)))
	if err != nil {
		t.Fatalf("%s: the request does not read: %v", name, err)
	}
	if c.body, err = io.ReadAll(r.Body); err != nil {
		t.Fatal(err)
	}
	if r.Host != target.Host || r.RequestURI != target.RequestURI() {
		t.Fatalf("%s: the request is for %s%s, its target %s", name, r.Host, r.RequestURI, target)
	}
	c.req = httpsig.Request{Method: r.Method, Target: target, Header: r.Header}
	return c
}

// TestCapturedRequestsVerify verifies the signed requests the interop lab
// captured from Mastodon 5.0.0, by draft-cavage-12 and, sent again once
// refused, by RFC 9421, and from GoToSocial 0.22.3, by draft-cavage-12,
// each with its sender's public key at the clock of its Date: so a change
// that stops either server's signatures verifying fails here, with no lab.
// Each also fails once one byte of its body changes.
func TestCapturedRequestsVerify(t *testing.T) {
	for _, tc := range []struct {
		file   string
		scheme httpsig.Scheme
		keyID  string
	}{
		{"mastodon-cavage.txt", httpsig.Cavage, "https://mastodon.interop.test/ap/users/117752518661663628#rsa-318bed9f266529cc"},
		{"mastodon-rfc9421.txt", httpsig.RFC9421, "https://mastodon.interop.test/ap/users/117752518661663628#rsa-318bed9f266529cc"},
		{"gotosocial-cavage.txt", httpsig.Cavage, "https://gotosocial.interop.test/users/alice/main-key"},
	} {
		t.Run(tc.file, func(t *testing.T) {
			t.Parallel()
			c := readCaptured(t, tc.file)
			s, err := httpsig.Parse(c.req)
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if s.Scheme() != tc.scheme || s.KeyID() != tc.keyID {
				t.Errorf("Parse gave scheme %v, key %q; want %v, %q", s.Scheme(), s.KeyID(), tc.scheme, tc.keyID)
			}
			if err := s.Verify(c.req, c.body, c.key, c.now, hour); err != nil {
				t.Errorf("Verify: %v", err)
			}
			changed := bytes.Clone(c.body)
			changed[len(changed)/2] ^= 0x01
			if err := s.Verify(c.req, changed, c.key, c.now, hour); !errors.Is(err, httpsig.ErrDigest) {
				t.Errorf("Verify of the body with one byte changed: %v, want %v", err, httpsig.ErrDigest)
			}
		})
	}
}
