// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package outbound_test

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/pisati-platform/pisati/internal/outbound"
)

// TestClientTrustsRootCAs: a client given RootCAs reaches an https server
// whose certificate chains to them, and one without refuses the same
// server's certificate, as the system's roots do not hold it.
func TestClientTrustsRootCAs(t *testing.T) {
	t.Parallel()

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if _, err := w.Write([]byte("ok")); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(srv.Close)
	// httptest's certificate is for example.com, among others.
	n := &fakeNet{
		names:   map[string][]netip.Addr{"example.com": {netip.MustParseAddr("1.2.3.4")}},
		connect: toLoopback(srv),
	}

	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	trusting := outbound.DefaultOptions()
	trusting.RootCAs = pool
	status, body, err := fetch(t.Context(), t, guarded(t, trusting, n), "https://example.com/")
	if err != nil || status != http.StatusOK || body != "ok" {
		t.Errorf("with the server's root: %d %q %v, want 200 \"ok\"", status, body, err)
	}

	_, _, err = fetch(t.Context(), t, guarded(t, outbound.DefaultOptions(), n), "https://example.com/")
	if _, ok := errors.AsType[*tls.CertificateVerificationError](err); !ok {
		t.Errorf("without RootCAs: %v, want the certificate refused", err)
	}
}
