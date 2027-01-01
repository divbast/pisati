// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"sync/atomic"
	"testing"

	"github.com/pisati-platform/pisati/internal/storetest"
	"go.uber.org/goleak"
)

// templateDB is the migrated database that newSite copies into each
// site's state directory.
var templateDB storetest.Template

// proxied counts the connections made to the proxy that the test
// process's environment names, which TestMain stands in for: net/http's
// default client, and any client that honours the proxy settings, sends
// every request to a host but loopback there, so a serve that reached the
// network so would be seen.
var proxied atomic.Int64

// ignoreProxy is the goroutine the proxy's stand-in runs in, for the
// whole package, which no test's check of its goroutines counts.
var ignoreProxy = goleak.IgnoreAnyFunction("github.com/pisati-platform/pisati/cmd/pisati.standInProxy")

// standInProxy counts each connection ln takes, and closes it, until ln
// closes; then it closes done. A connection it cannot close marks
// unclosed.
func standInProxy(ln net.Listener, done chan<- struct{}, unclosed *atomic.Bool) {
	defer close(done)
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		proxied.Add(1)
		if err := c.Close(); err != nil {
			unclosed.Store(true)
		}
	}
}

// TestMain names a stand-in, which counts each connection and closes it,
// as the proxy in the process's environment before any test runs, as
// net/http reads it once; and fails the package when its tests leave a
// goroutine running: every command, serve among them, must stop all it
// started before run returns.
func TestMain(m *testing.M) {
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintln(os.Stderr, "the proxy's stand-in cannot listen:", err)
		os.Exit(1)
	}
	done := make(chan struct{})
	var unclosed atomic.Bool
	go standInProxy(ln, done, &unclosed)
	proxy := "http://" + ln.Addr().String()
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"} {
		if err := os.Setenv(name, proxy); err != nil {
			fmt.Fprintln(os.Stderr, "the proxy cannot be set:", err)
			os.Exit(1)
		}
	}
	code := m.Run()
	if err := ln.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		fmt.Fprintln(os.Stderr, "the proxy's stand-in cannot close:", err)
		code = 1
	}
	<-done
	if unclosed.Load() {
		fmt.Fprintln(os.Stderr, "the proxy's stand-in could not close a connection")
		code = 1
	}
	if code == 0 {
		if err := goleak.Find(ignoreProxy); err != nil {
			fmt.Fprintln(os.Stderr, "goleak:", err)
			code = 1
		}
	}
	os.Exit(code)
}
