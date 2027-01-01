// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package interop_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/test/interop"
)

// captureHandle is the handle of capture's account.
const captureHandle = "capture@" + interop.CaptureHost

// captureInboxes are the paths of capture's inbox and its shared one,
// which a server prefers.
var captureInboxes = []string{"/users/capture/inbox", "/inbox"}

// record is a request capture recorded, as GET /captured gives it.
type record struct {
	Method string      `json:"method"`
	URI    string      `json:"uri"`
	Host   string      `json:"host"`
	Header http.Header `json:"header"`
	Body   []byte      `json:"body"`
	Status int         `json:"status"`
}

// rfc9421 reports whether the record is signed by RFC 9421.
func (r record) rfc9421() bool { return r.Header.Get("Signature-Input") != "" }

// fixture is a captured request that becomes an httpsig fixture: its
// file's name, what it is, and the request.
type fixture struct {
	name, about string
	rec         record
}

// keyPEM matches a PEM public key in a document or a console's output.
var keyPEM = regexp.MustCompile(`(?s)-----BEGIN PUBLIC KEY-----.*?-----END PUBLIC KEY-----`)

func captured(t *testing.T, x *world) {
	acct, ok := x.r.findAccount(t, captureHandle)
	if !ok {
		t.Fatalf("%s finds no account %s", x.r.host, captureHandle)
	}
	x.r.act(t, "/api/v1/accounts/"+acct.ID+"/follow")
	// The reader's account signs a delivery; the server's own actor,
	// which signs its fetches, is left out.
	server := "https://" + x.r.host + "/"
	var fixtures []fixture
	await(t, "capture records the follow's requests", func(ctx context.Context) error {
		recs, err := captures(ctx, x.lab)
		if err != nil {
			return err
		}
		var inbox []record
		for _, r := range recs {
			if r.Method == http.MethodPost && slices.Contains(captureInboxes, r.URI) && strings.Contains(signatureKey(r), server) {
				inbox = append(inbox, r)
			}
		}
		fixtures = x.expect.captures(inbox)
		if fixtures == nil {
			var seen []string
			for _, r := range recs {
				seen = append(seen, fmt.Sprintf("%s %s %d %.80s", r.Method, r.URI, r.Status, signatureKey(r)))
			}
			return notYet("capture holds too few requests to its inbox from %s: %s", x.r.host, strings.Join(seen, "; "))
		}
		return nil
	})
	for _, f := range fixtures {
		text := fixtureText(t, f, senderKey(t, x, f.rec))
		for _, secret := range []string{x.r.token, "PRIVATE KEY", "Authorization", "Cookie"} {
			if strings.Contains(text, secret) {
				t.Fatalf("the fixture %s holds a secret, or a field that may hold one", f.name)
			}
		}
		if dir := os.Getenv("INTEROP_CAPTURE"); dir != "" {
			path := filepath.Join(dir, f.name)
			if err := os.WriteFile(path, []byte(text), 0o644); err != nil { //nolint:gosec // G306: a fixture, committed
				t.Fatal(err)
			}
			t.Logf("wrote %s", path)
		}
	}
}

// captures returns what capture recorded.
func captures(ctx context.Context, lab *interop.Lab) ([]record, error) {
	a, err := exchange(ctx, lab.Client(interop.CaptureHost), http.MethodGet, "https://"+interop.CaptureHost+"/captured", "", "", nil, nil)
	if err != nil {
		return nil, err
	}
	if a.status != http.StatusOK {
		return nil, answered(a.status, "capture answered %d: %s", a.status, clip(a.body))
	}
	var recs []record
	if err := json.Unmarshal(a.body, &recs); err != nil {
		return nil, fmt.Errorf("capture answered %d, not its records: %w", a.status, err)
	}
	return recs, nil
}

// signatureKey returns the part of r's signature that names its key.
func signatureKey(r record) string {
	if r.rfc9421() {
		return r.Header.Get("Signature-Input")
	}
	return r.Header.Get("Signature")
}

// proxyFields are the fields the lab's proxy adds to each request, which
// the sender neither sent nor signed.
var proxyFields = []string{"X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "Via"}

// fixtureText returns f as a fixture file: lines that say what it is,
// the clock its test reads, which is the request's Date, the address it
// was sent to, the sender's public key, then the request as it arrived.
func fixtureText(t *testing.T, f fixture, key string) string {
	t.Helper()
	date, err := http.ParseTime(f.rec.Header.Get("Date"))
	if err != nil {
		t.Fatalf("the captured request has no Date: %v", err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n", f.about)
	b.WriteString("# Recorded by the interop lab's capture account, which answered the first\n")
	b.WriteString("# draft-cavage request of each key and body 401. The fields the lab's proxy\n")
	b.WriteString("# adds are left out. Then the clock, the request's address and the\n")
	b.WriteString("# sender's public key, then the request.\n")
	fmt.Fprintf(&b, "now: %s\n", date.UTC().Format(time.RFC3339))
	fmt.Fprintf(&b, "target: https://%s%s\n", f.rec.Host, f.rec.URI)
	b.WriteString(strings.TrimSpace(key) + "\n")
	fmt.Fprintf(&b, "%s %s HTTP/1.1\n", f.rec.Method, f.rec.URI)
	fmt.Fprintf(&b, "Host: %s\n", f.rec.Host)
	header := f.rec.Header.Clone()
	for _, name := range proxyFields {
		header.Del(name)
	}
	header.Set("Content-Length", strconv.Itoa(len(f.rec.Body)))
	names := make([]string, 0, len(header))
	for name := range header {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		for _, v := range header[name] {
			fmt.Fprintf(&b, "%s: %s\n", name, v)
		}
	}
	b.WriteString("\n")
	b.Write(f.rec.Body)
	return b.String()
}

// firstWith returns the first record ok accepts, and false for none.
func firstWith(recs []record, ok func(record) bool) (record, bool) {
	for _, r := range recs {
		if ok(r) {
			return r, true
		}
	}
	return record{}, false
}

// keyIDShown matches the key ID of either kind of signature.
var keyIDShown = regexp.MustCompile(`(?i)keyid="([^"]+)"`)

// senderKey returns the PEM public key that signed r, from the actor
// document that lists its key ID, as the target gives it.
func senderKey(t *testing.T, x *world, r record) string {
	t.Helper()
	m := keyIDShown.FindStringSubmatch(signatureKey(r))
	if m == nil {
		t.Fatalf("the captured request names no key: %s", signatureKey(r))
	}
	keyID := m[1]
	body := x.expect.keyDocument(t, x, keyID)
	var actor struct {
		PublicKey json.RawMessage `json:"publicKey"`
	}
	if err := json.Unmarshal(body, &actor); err != nil {
		t.Fatalf("the document of %s is not JSON: %v: %s", keyID, err, clip(body))
	}
	type publicKey struct {
		ID  string `json:"id"`
		PEM string `json:"publicKeyPem"`
	}
	var keys []publicKey
	if err := json.Unmarshal(actor.PublicKey, &keys); err != nil {
		var one publicKey
		if err := json.Unmarshal(actor.PublicKey, &one); err != nil {
			t.Fatalf("the document of %s has no public key: %s", keyID, clip(body))
		}
		keys = []publicKey{one}
	}
	for _, k := range keys {
		if k.ID == keyID && keyPEM.MatchString(k.PEM) {
			return keyPEM.FindString(k.PEM)
		}
	}
	t.Fatalf("the document of %s does not list it: %s", keyID, clip(body))
	return ""
}

// unsignedDocument returns the document at keyID, without its fragment,
// fetched without a signature.
func unsignedDocument(t *testing.T, x *world, keyID string) []byte {
	t.Helper()
	doc, _, _ := strings.Cut(keyID, "#")
	a, err := exchange(t.Context(), x.lab.Client(x.r.host), http.MethodGet, doc, "", "", nil,
		http.Header{"Accept": {"application/activity+json"}})
	if err != nil {
		t.Fatal(err)
	}
	if a.status != http.StatusOK {
		t.Fatalf("GET %s answered %d: %s", doc, a.status, clip(a.body))
	}
	return a.body
}
