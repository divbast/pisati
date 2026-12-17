// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package interop_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"syscall"
	"testing"
)

// TestTransient checks which errors a wait takes for "not yet".
func TestTransient(t *testing.T) {
	t.Parallel()
	dial := &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}
	read := &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", syscall.ECONNRESET)}
	// What a client's own timeout, or its wait for the answer's headers,
	// returns: a url.Error that times out, around a deadline.
	timedOut := &url.Error{Op: "Get", URL: "https://x.test/", Err: clientTimeoutError{}}
	for _, c := range []struct {
		name string
		err  error
		want bool
	}{
		{"a bad gateway", answered(http.StatusBadGateway, "502"), true},
		{"a service unavailable", answered(http.StatusServiceUnavailable, "503"), true},
		{"a gateway timeout", answered(http.StatusGatewayTimeout, "504"), true},
		{"a wrapped 503", fmt.Errorf("polling: %w", answered(http.StatusServiceUnavailable, "503")), true},
		{"a refused connection", fmt.Errorf("GET https://x.test/: %w", dial), true},
		{"a reset connection", fmt.Errorf("GET https://x.test/: %w", read), true},
		{"a client timeout", fmt.Errorf("GET /api/v1/statuses: %w", timedOut), true},
		{"a server error", answered(http.StatusInternalServerError, "500"), false},
		{"a not found", answered(http.StatusNotFound, "404"), false},
		{"a refusal", answered(http.StatusForbidden, "403"), false},
		{"an unreadable answer", errors.New("the answer is not what it should be"), false},
		{"an ended wait", context.DeadlineExceeded, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := transient(c.err); got != c.want {
				t.Errorf("transient(%v) = %t, want %t", c.err, got, c.want)
			}
		})
	}
}

// clientTimeoutError is what net/http's client wraps in a url.Error when its
// timeout ends a request: an error that times out, and is a deadline.
type clientTimeoutError struct{}

func (clientTimeoutError) Error() string {
	return "context deadline exceeded (Client.Timeout exceeded while awaiting headers)"
}
func (clientTimeoutError) Timeout() bool   { return true }
func (clientTimeoutError) Temporary() bool { return true }
func (clientTimeoutError) Unwrap() error   { return context.DeadlineExceeded }
