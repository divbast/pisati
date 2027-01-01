// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gophertest_test

import (
	"bufio"
	"context"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/gopher/gophertest"
)

// serve answers one connection on a loopback listener: it reads the
// request line, hands it to got, writes answer and closes. It returns
// the listener's address and a function that waits for it to finish.
func serve(t *testing.T, answer string, got chan<- string) (string, func()) {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		defer func() {
			if err := ln.Close(); err != nil {
				t.Error(err)
			}
		}()
		conn, err := ln.Accept()
		if err != nil {
			t.Error(err)
			return
		}
		line, err := bufio.NewReader(conn).ReadString('\n')
		if err != nil {
			t.Error(err)
		}
		got <- line
		if answer != "" {
			if _, err := conn.Write([]byte(answer)); err != nil {
				t.Error(err)
			}
			if err := conn.Close(); err != nil {
				t.Error(err)
			}
			return
		}
		// No answer: hold the connection until the client gives up.
		if _, err := conn.Read(make([]byte, 1)); err == nil {
			t.Error("the client sent more than its request")
		}
		if err := conn.Close(); err != nil {
			t.Error(err)
		}
	})
	return ln.Addr().String(), wg.Wait
}

func TestAsk(t *testing.T) {
	got := make(chan string, 1)
	addr, wait := serve(t, "+3\r\nab\n", got)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	b, err := gophertest.Ask(ctx, addr, "/a\t+")
	wait()
	if err != nil || string(b) != "+3\r\nab\n" {
		t.Errorf("Ask = %q, %v", b, err)
	}
	if line := <-got; line != "/a\t+\r\n" {
		t.Errorf("the server read %q", line)
	}
}

func TestAskStopsWithItsContext(t *testing.T) {
	got := make(chan string, 1)
	addr, wait := serve(t, "", got)
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		<-got
		cancel()
	}()
	_, err := gophertest.Ask(ctx, addr, "/a")
	wait()
	if err == nil {
		t.Error("Ask returned no error after its context ended")
	}
}

func TestAskRefusesAnAddress(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := gophertest.Ask(ctx, "127.0.0.1:1", "/a"); !errors.Is(err, context.Canceled) {
		t.Errorf("Ask with an ended context = %v", err)
	}
}
