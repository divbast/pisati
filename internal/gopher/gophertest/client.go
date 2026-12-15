// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gophertest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"time"
)

// maxAnswer is the most bytes Ask reads: far more than any answer a test
// expects, so a server that never stops sending fails the test instead of
// filling memory.
const maxAnswer = 16 << 20

// Ask connects to the Gopher server at addr over TCP, sends line followed
// by CRLF, and returns every byte the server sends until it closes the
// connection. It gives up when ctx ends, and refuses an answer of more
// than 16 MiB.
func Ask(ctx context.Context, addr, line string) (answer []byte, err error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("gophertest: connect to %s: %w", addr, err)
	}
	defer func() {
		if cerr := conn.Close(); cerr != nil && err == nil {
			answer, err = nil, fmt.Errorf("gophertest: close: %w", cerr)
		}
	}()
	stopped := make(chan error, 1)
	stop := context.AfterFunc(ctx, func() {
		// A deadline in the past ends the write or read under way.
		stopped <- conn.SetDeadline(time.Unix(1, 0))
	})
	defer func() {
		if stop() {
			return
		}
		// The function has started: wait for it, before the connection closes.
		if serr := <-stopped; serr != nil && err == nil {
			answer, err = nil, fmt.Errorf("gophertest: stop: %w", serr)
		}
	}()
	if _, err := io.WriteString(conn, line+"\r\n"); err != nil {
		return nil, fmt.Errorf("gophertest: send: %w", errors.Join(err, ctx.Err()))
	}
	b, err := io.ReadAll(io.LimitReader(conn, maxAnswer+1))
	if err != nil {
		return nil, fmt.Errorf("gophertest: read: %w", errors.Join(err, ctx.Err()))
	}
	if len(b) > maxAnswer {
		return nil, fmt.Errorf("gophertest: an answer of more than %d bytes", maxAnswer)
	}
	return b, nil
}
