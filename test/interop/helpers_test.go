// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package interop_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/divbast/pisati/test/interop"
)

// pollEvery is how often a wait asks again whether what it waits for has
// happened.
const pollEvery = 500 * time.Millisecond

// answer is what a server answered one request with.
type answer struct {
	status int
	header http.Header
	body   []byte
}

// location returns where the answer sends the browser.
func (a answer) location() string { return a.header.Get("Location") }

// exchange sends method to u with body, of the type kind when body is not
// nil, and the bearer token when it is not "", and returns the answer,
// its body read up to 1 MiB.
func exchange(ctx context.Context, c *http.Client, method, u, token, kind string, body io.Reader, header http.Header,
) (answer, error) {
	if body == nil {
		body = http.NoBody
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return answer{}, fmt.Errorf("%s %s: %w", method, u, err)
	}
	maps.Copy(req.Header, header)
	if kind != "" {
		req.Header.Set("Content-Type", kind)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.Do(req)
	if err != nil {
		return answer{}, fmt.Errorf("%s %s: %w", method, u, err)
	}
	defer resp.Body.Close() //nolint:errcheck // the body is read whole below
	got, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return answer{}, fmt.Errorf("%s %s: reading the answer: %w", method, u, err)
	}
	return answer{status: resp.StatusCode, header: resp.Header, body: got}, nil
}

// statusError is an answer whose status is not the one asked for.
type statusError struct {
	status int
	msg    string
}

func (e *statusError) Error() string { return e.msg }

// answered returns a statusError for status, which the message describes.
func answered(status int, format string, args ...any) error {
	return &statusError{status: status, msg: fmt.Sprintf(format, args...)}
}

// transient reports whether err may pass if the request is sent again:
// the proxy found the server down or busy, the connection was refused or
// reset, or the client's own timeout ended the request, as a slow server
// on a slow runner makes it. await still ends at its own limit: an error
// once its wait is over is never taken for "not yet".
func transient(err error) bool {
	if se, ok := errors.AsType[*statusError](err); ok {
		switch se.status {
		case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
			return true
		}
		return false
	}
	if ue, ok := errors.AsType[*url.Error](err); ok && ue.Timeout() {
		return true
	}
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET)
}

// formBody returns form as a request body.
func formBody(form url.Values) io.Reader { return strings.NewReader(form.Encode()) }

// errNotYet is what a check returns while what it waits for has not
// happened.
var errNotYet = errors.New("not yet")

// notYet returns an error that says what has not happened yet, which
// await asks again after.
func notYet(format string, args ...any) error {
	return fmt.Errorf("%w: %s", errNotYet, fmt.Sprintf(format, args...))
}

// await asks check, every pollEvery, until it returns nil, for at most
// interop.ArriveWithin, and fails t with what, and the last thing check
// said had not happened, when it never does, or at once when it fails
// with anything but notYet. It returns how long it waited.
func await(t *testing.T, what string, check func(ctx context.Context) error) time.Duration {
	t.Helper()
	start := time.Now()
	ctx, cancel := context.WithTimeout(t.Context(), interop.ArriveWithin)
	defer cancel()
	tick := time.NewTicker(pollEvery)
	defer tick.Stop()
	var last error
	for {
		err := check(ctx)
		switch {
		case err == nil:
			took := time.Since(start)
			t.Logf("%s after %s", what, took.Round(100*time.Millisecond))
			return took
		case errors.Is(err, errNotYet), transient(err) && ctx.Err() == nil:
			last = err
		case ctx.Err() == nil:
			t.Fatalf("waiting until %s: %v", what, err)
		}
		select {
		case <-ctx.Done():
			t.Fatalf("%s did not happen within %s: %v", what, interop.ArriveWithin, last)
		case <-tick.C:
		}
	}
}
