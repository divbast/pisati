// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance_test

import (
	"slices"
	"testing"
)

// TestDialledInFindsOnlyFailedConnections: the egress check finds what
// Go's resolver and dialer write of a lookup or a connection that failed,
// and nothing in an ordinary record that only shares a word with them,
// such as a setting named timeout.
func TestDialledInFindsOnlyFailedConnections(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, logs string
		found      bool
	}{
		{"a lookup that failed", `{"level":"INFO","msg":"x","error":"dial tcp: lookup e.org on 127.0.0.11:53: no such host"}`, true},
		{"no route out", `{"error":"dial udp 1.1.1.1:53: connect: network is unreachable"}`, true},
		{"a connection that timed out", `{"error":"dial tcp 93.184.216.34:443: i/o timeout"}`, true},
		{"a refused connection", `{"error":"Dial TCP 10.0.0.1:443: connect: connection refused"}`, true},
		{"the settings", `{"level":"INFO","msg":"pisati serve is listening","read_timeout":"10s","shutdown_timeout":"8s"}`, false},
		{"a resolved address", `{"level":"INFO","msg":"the request was answered","path":"/resolve/lookup-dial"}`, false},
	} {
		got := dialledIn(tc.logs)
		if found := len(got) > 0; found != tc.found {
			t.Errorf("%s: dialledIn = %q, want a find: %v", tc.name, got, tc.found)
		}
	}
	if got := dialledIn(""); !slices.Equal(got, nil) {
		t.Errorf("dialledIn of no log = %q, want nothing", got)
	}
}
