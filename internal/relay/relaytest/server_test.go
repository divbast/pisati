// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package relaytest_test

import (
	"testing"

	"github.com/pisati-platform/pisati/internal/relay/relaytest"
)

// TestCloseWithNoClient: a server started and closed with no connection
// ever made ends at once, whichever of its serve loop and its close runs
// first, and leaves no goroutine behind.
func TestCloseWithNoClient(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]relaytest.Config{
		"plain":    {Security: relaytest.Plain},
		"implicit": {Security: relaytest.Implicit, Cert: relaytest.NewCA(t, "127.0.0.1").Cert},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			relaytest.Start(t, c)
		})
	}
}
