// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gopherserver_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pisati-platform/pisati/internal/gopher"
	"github.com/pisati-platform/pisati/internal/gopher/gopherserver"
	"github.com/pisati-platform/pisati/internal/gopher/gophertest"
)

const (
	contact   = "admin@example.org"
	malformed = "The server did not understand the request."
	data      = "This server does not accept data."
	fault     = "Something went wrong. Try again later."
	notFound  = "There is nothing at this address."
)

// handlerFunc is a Handler made of a function.
type handlerFunc func(ctx context.Context, r gopher.Request) gopher.Answer

func (f handlerFunc) ServeGopher(ctx context.Context, r gopher.Request) gopher.Answer {
	return f(ctx, r)
}

// text is a handler that answers every request with body, and sends each
// request it gets to got, when got is not nil.
func text(body string, got chan<- gopher.Request) handlerFunc {
	return handlerFunc(func(_ context.Context, r gopher.Request) gopher.Answer {
		if got != nil {
			got <- r
		}
		return gopher.Text{Body: body}
	})
}

// observer records what the server tells it.
type observer struct {
	mu                      sync.Mutex
	opened, closed, refused int
	done                    []gopherserver.Exchange
	waits                   []time.Duration
}

func (o *observer) Opened() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.opened++
}

func (o *observer) Closed() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.closed++
}

func (o *observer) Refused() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.refused++
}

func (o *observer) Done(_ context.Context, e gopherserver.Exchange) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.done = append(o.done, e)
}

func (o *observer) AcceptFailed(_ error, wait time.Duration) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.waits = append(o.waits, wait)
}

// counts returns how often Opened, Closed and Refused were called.
func (o *observer) counts() (opened, closed, refused int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.opened, o.closed, o.refused
}

// exchanges returns the exchanges Done was given, in order.
func (o *observer) exchanges() []gopherserver.Exchange {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]gopherserver.Exchange{}, o.done...)
}

// wantExchanges fails the test unless the observer saw exactly want.
func (o *observer) wantExchanges(t *testing.T, want ...gopherserver.Exchange) {
	t.Helper()
	wantExchanges(t, o.exchanges(), want...)
}

// wantExchanges fails the test unless got is exactly want.
func wantExchanges(t *testing.T, got []gopherserver.Exchange, want ...gopherserver.Exchange) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("exchanges = %+v, want %+v", got, want)
	}
}

// options returns valid options with the values the server is meant to
// run with.
func options(h gopherserver.Handler, o gopherserver.Observer) gopherserver.Options {
	return gopherserver.Options{
		Handler:  h,
		Observer: o,
		Contact:  contact,
		Messages: gopherserver.Messages{
			Malformed: malformed,
			Data:      data,
			Fault:     fault,
		},
		MaxConns:        32,
		MaxRequestBytes: 4096,
		RequestTimeout:  10 * time.Second,
		ExchangeTimeout: 60 * time.Second,
		Now:             time.Now,
	}
}

// stopContext returns a context for a Shutdown that may wait d. It is
// not ended with the test's own context, so it can serve in a cleanup.
func stopContext(t *testing.T, d time.Duration) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), d)
	t.Cleanup(cancel)
	return ctx
}

// start serves a new server with o on ln. When the test ends, it shuts
// the server down and checks that Serve returned nil. The returned
// function waits for Serve's result.
func start(t *testing.T, o gopherserver.Options, ln net.Listener) (*gopherserver.Server, func() error) {
	t.Helper()
	s, err := gopherserver.New(o)
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- s.Serve(ln) }()
	result := sync.OnceValue(func() error { return <-served })
	t.Cleanup(func() {
		if err := s.Shutdown(stopContext(t, time.Minute)); err != nil {
			t.Errorf("Shutdown: %v", err)
		}
		if err := result(); err != nil {
			t.Errorf("Serve: %v", err)
		}
	})
	return s, result
}

// loopback returns a listener on a free loopback port.
func loopback(t *testing.T) net.Listener {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return ln
}

// ask sends line on c and reads the answer to the end.
func ask(t *testing.T, c net.Conn, line string) []byte {
	t.Helper()
	if _, err := io.WriteString(c, line); err != nil {
		t.Fatalf("send %q: %v", line, err)
	}
	b, err := io.ReadAll(c)
	if err != nil {
		t.Fatalf("read the answer to %q: %v", line, err)
	}
	return b
}

// readError reads a plain answer holding one error line, and returns its
// message.
func readError(t *testing.T, b []byte) string {
	t.Helper()
	ls, err := gophertest.ReadMenu(b)
	if err != nil || len(ls) != 1 || ls[0].Type != '3' {
		t.Fatalf("answer %q is not one error line: %v", b, err)
	}
	return ls[0].Display
}

// readFailure reads a Gopher+ error answer.
func readFailure(t *testing.T, b []byte) gophertest.Failure {
	t.Helper()
	p, err := gophertest.ReadPlus(b)
	if err != nil || !p.Failed {
		t.Fatalf("answer %q is not a Gopher+ error: %v", b, err)
	}
	return p.Failure
}

func TestNew(t *testing.T) {
	valid := options(text("", nil), &observer{})
	if _, err := gopherserver.New(valid); err != nil {
		t.Fatalf("New(valid options) = %v", err)
	}
	tests := []struct {
		name  string
		edit  func(o *gopherserver.Options)
		names []string
	}{
		{"zero options", func(o *gopherserver.Options) { *o = gopherserver.Options{} }, []string{
			"Handler", "Observer", "Contact", "Messages.Malformed", "Messages.Data",
			"Messages.Fault", "MaxConns", "MaxRequestBytes", "RequestTimeout", "ExchangeTimeout", "Now",
		}},
		{"negative numbers", func(o *gopherserver.Options) {
			o.MaxConns, o.MaxRequestBytes, o.RequestTimeout, o.ExchangeTimeout = -1, -1, -1, -1
		}, []string{"MaxConns", "MaxRequestBytes", "RequestTimeout", "ExchangeTimeout"}},
		{"request time longer than the exchange", func(o *gopherserver.Options) {
			o.RequestTimeout = o.ExchangeTimeout + 1
		}, []string{"RequestTimeout"}},
		{"contact in angle brackets", func(o *gopherserver.Options) { o.Contact = "<a@example.org>" }, []string{"Contact"}},
		{"contact with a control character", func(o *gopherserver.Options) { o.Contact = "a@example.org\x1b" }, []string{"Contact"}},
		{"messages too long for one error line", func(o *gopherserver.Options) {
			o.Messages.Malformed = strings.Repeat("a", 70)
			o.Messages.Fault = "two\nlines"
		}, []string{"Messages.Malformed", "Messages.Fault"}},
		{"data message with a tab", func(o *gopherserver.Options) { o.Messages.Data = "a\tb" }, []string{"Messages.Data"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o := valid
			tt.edit(&o)
			s, err := gopherserver.New(o)
			if err == nil || s != nil {
				t.Fatalf("New = %v, %v; want an error", s, err)
			}
			for _, n := range tt.names {
				if !strings.Contains(err.Error(), n) {
					t.Errorf("the error %q does not name %s", err, n)
				}
			}
		})
	}
}

func TestServesOneRequestThenCloses(t *testing.T) {
	got := make(chan gopher.Request, 2)
	obs := &observer{}
	ln := loopback(t)
	s, _ := start(t, options(text("hello\n", got), obs), ln)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	plain, err := gophertest.Ask(ctx, ln.Addr().String(), "/a")
	if err != nil {
		t.Fatal(err)
	}
	if body, err := gophertest.ReadText(plain); err != nil || body != "hello\n" {
		t.Errorf("plain answer = %q, %v", body, err)
	}
	plus, err := gophertest.Ask(ctx, ln.Addr().String(), "/b\t+")
	if err != nil {
		t.Fatal(err)
	}
	p, err := gophertest.ReadPlus(plus)
	if err != nil {
		t.Fatal(err)
	}
	if body, err := p.Text(); err != nil || body != "hello\n" {
		t.Errorf("Gopher+ answer = %q, %v", body, err)
	}

	if err := s.Shutdown(stopContext(t, time.Minute)); err != nil {
		t.Fatal(err)
	}
	reqA, reqB := <-got, <-got
	if !reflect.DeepEqual(reqA, gopher.Request{Selector: "/a", Ask: gopher.Plain{}}) ||
		!reflect.DeepEqual(reqB, gopher.Request{Selector: "/b", Ask: gopher.Fetch{}}) {
		t.Errorf("the handler got %+v and %+v", reqA, reqB)
	}
	if opened, closed, refused := obs.counts(); opened != 2 || closed != 2 || refused != 0 {
		t.Errorf("opened %d, closed %d, refused %d; want 2, 2, 0", opened, closed, refused)
	}
	ex := obs.exchanges()
	if len(ex) != 2 {
		t.Fatalf("exchanges = %+v, want 2", ex)
	}
	// The two connections end on their own goroutines, in either order.
	size := map[string]int{"/a": len(plain), "/b": len(plus)}
	for _, e := range ex {
		want, ok := size[e.Request.Selector]
		if !ok || e.Outcome != gopherserver.Answered || e.Code != 0 || e.Bytes != want || e.Took < 0 {
			t.Errorf("exchange %+v, want /a or /b answered in its bytes", e)
		}
		delete(size, e.Request.Selector)
	}
}

func TestBareLFAccepted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		got := make(chan gopher.Request, 1)
		ln := newPipeListener()
		start(t, options(text("hello\n", got), &observer{}), ln)
		b := ask(t, ln.dial(t), "/a\n")
		if body, err := gophertest.ReadText(b); err != nil || body != "hello\n" {
			t.Errorf("answer = %q, %v", body, err)
		}
		if r := <-got; r.Selector != "/a" {
			t.Errorf("selector = %q, want /a", r.Selector)
		}
	})
}

func TestObserverNeverSeesSearchWords(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		got := make(chan gopher.Request, 1)
		obs := &observer{}
		ln := newPipeListener()
		start(t, options(text("hello\n", got), obs), ln)
		b := ask(t, ln.dial(t), "/search\tharbour\r\n")
		if r := <-got; r.Words != "harbour" {
			t.Errorf("the handler got words %q, want harbour", r.Words)
		}
		synctest.Wait()
		obs.wantExchanges(t, gopherserver.Exchange{
			Request: gopher.Request{Selector: "/search", Ask: gopher.Plain{}},
			Outcome: gopherserver.Answered, Bytes: len(b),
		})
	})
}

func TestUnfinishedRequestIsClosed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		got := make(chan gopher.Request, 1)
		obs := &observer{}
		ln := newPipeListener()
		start(t, options(text("hello\n", got), obs), ln)
		c := ln.dial(t)
		if _, err := io.WriteString(c, "/a"); err != nil {
			t.Fatal(err)
		}
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if len(got) != 0 {
			t.Error("the handler was called")
		}
		obs.wantExchanges(t, gopherserver.Exchange{Outcome: gopherserver.Cut})
		if _, closed, _ := obs.counts(); closed != 1 {
			t.Errorf("closed %d, want 1", closed)
		}
	})
}

func TestRequestDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		obs := &observer{}
		ln := newPipeListener()
		start(t, options(text("hello\n", nil), obs), ln)
		c := ln.dial(t)
		began := time.Now()
		for {
			if _, err := io.WriteString(c, "a"); err != nil {
				break
			}
			time.Sleep(2 * time.Second)
		}
		synctest.Wait()
		if took := time.Since(began); took > 12*time.Second {
			t.Errorf("the connection was open %v, want no more than one write after 10s", took)
		}
		obs.wantExchanges(t, gopherserver.Exchange{Outcome: gopherserver.TimedOut, Took: 10 * time.Second})
	})
}

func TestExchangeDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		obs := &observer{}
		ln := newPipeListener()
		start(t, options(text("hello\n", nil), obs), ln)
		c := ln.dial(t)
		if _, err := io.WriteString(c, "/a\r\n"); err != nil {
			t.Fatal(err)
		}
		// The client stops reading: the server's write waits.
		time.Sleep(time.Hour)
		obs.wantExchanges(t, gopherserver.Exchange{
			Request: gopher.Request{Selector: "/a", Ask: gopher.Plain{}},
			Outcome: gopherserver.TimedOut,
			Took:    60 * time.Second,
		})
		if b, err := io.ReadAll(c); err != nil || len(b) != 0 {
			t.Errorf("after the cut the client read %q, %v; want nothing", b, err)
		}
	})
}

func TestOversizedRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		obs := &observer{}
		ln := newPipeListener()
		o := options(text("hello\n", nil), obs)
		o.MaxRequestBytes = 16
		start(t, o, ln)
		c := ln.dial(t)
		var sent sync.WaitGroup
		sent.Go(func() {
			// The server reads 16 bytes and answers; the rest finds the
			// connection closed.
			if _, err := io.WriteString(c, strings.Repeat("a", 40)+"\r\n"); !errors.Is(err, io.ErrClosedPipe) {
				t.Errorf("send = %v, want the pipe closed", err)
			}
		})
		b, err := io.ReadAll(c)
		sent.Wait()
		if err != nil {
			t.Fatal(err)
		}
		if msg := readError(t, b); msg != malformed {
			t.Errorf("message = %q, want %q", msg, malformed)
		}
		// The server closes the connection before it reports the
		// exchange: wait for the report.
		synctest.Wait()
		obs.wantExchanges(t, gopherserver.Exchange{
			Outcome: gopherserver.Malformed, Code: gopher.CodeUnavailable, Bytes: len(b),
		})
	})
}

func TestMalformedRequest(t *testing.T) {
	tests := []struct {
		name, line string
		plus       bool
		message    string
	}{
		{"five fields", "/a\tb\tc\td\te\r\n", false, malformed},
		{"not UTF-8", "/\xff\r\n", false, malformed},
		{"unknown Gopher+ field", "/a\t+\t2\r\n", false, malformed},
		{"data sent", "/a\t+\t1\r\n", true, data},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				got := make(chan gopher.Request, 1)
				obs := &observer{}
				ln := newPipeListener()
				start(t, options(text("hello\n", got), obs), ln)
				b := ask(t, ln.dial(t), tt.line)
				if tt.plus {
					f := readFailure(t, b)
					if f.Code != 1 || f.Contact != contact || !reflect.DeepEqual(f.Message, []string{tt.message}) {
						t.Errorf("error = %+v", f)
					}
				} else if msg := readError(t, b); msg != tt.message {
					t.Errorf("message = %q, want %q", msg, tt.message)
				}
				if len(got) != 0 {
					t.Error("the handler was called")
				}
				synctest.Wait()
				obs.wantExchanges(t, gopherserver.Exchange{
					Outcome: gopherserver.Malformed, Code: gopher.CodeUnavailable, Bytes: len(b),
				})
			})
		})
	}
}

func TestOverConnectionCap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		obs := &observer{}
		ln := newPipeListener()
		o := options(handlerFunc(func(context.Context, gopher.Request) gopher.Answer {
			<-release
			return gopher.Text{Body: "hello\n"}
		}), obs)
		o.MaxConns = 1
		start(t, o, ln)

		first := ln.dial(t)
		if _, err := io.WriteString(first, "/a\r\n"); err != nil {
			t.Fatal(err)
		}
		over := ln.dial(t)
		if b, err := io.ReadAll(over); err != nil || len(b) != 0 {
			t.Errorf("over the cap the client read %q, %v; want nothing", b, err)
		}
		synctest.Wait()
		if opened, _, refused := obs.counts(); opened != 1 || refused != 1 {
			t.Errorf("opened %d, refused %d; want 1, 1", opened, refused)
		}

		close(release)
		if b, err := io.ReadAll(first); err != nil || len(b) == 0 {
			t.Errorf("the first client read %q, %v", b, err)
		}
		synctest.Wait()
		b := ask(t, ln.dial(t), "/b\r\n")
		if body, err := gophertest.ReadText(b); err != nil || body != "hello\n" {
			t.Errorf("once a slot was free, the answer = %q, %v", body, err)
		}
		if _, _, refused := obs.counts(); refused != 1 {
			t.Errorf("refused %d, want 1", refused)
		}
	})
}

func TestHTTPRequestGetsNotFound(t *testing.T) {
	got := make(chan gopher.Request, 1)
	obs := &observer{}
	ln := loopback(t)
	s, _ := start(t, options(handlerFunc(func(_ context.Context, r gopher.Request) gopher.Answer {
		got <- r
		return gopher.Failure{Code: gopher.CodeUnavailable, Contact: contact, Message: notFound}
	}), obs), ln)

	c, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(t.Context(), "tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	// Headers longer than one request, so that some are still unread when
	// the answer has been sent.
	req := "GET / HTTP/1.1\r\nHost: x\r\nUser-Agent: " + strings.Repeat("a", 6000) + "\r\n\r\n"
	b := ask(t, c, req)
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if msg := readError(t, b); msg != notFound {
		t.Errorf("message = %q, want %q", msg, notFound)
	}
	want := gopher.Request{Selector: "GET / HTTP/1.1", Ask: gopher.Plain{}}
	if r := <-got; !reflect.DeepEqual(r, want) {
		t.Errorf("the handler got %+v, want %+v", r, want)
	}
	if err := s.Shutdown(stopContext(t, time.Minute)); err != nil {
		t.Fatal(err)
	}
	ex := obs.exchanges()
	if len(ex) != 1 || ex[0].Outcome != gopherserver.Failed || ex[0].Code != gopher.CodeUnavailable || ex[0].Bytes != len(b) {
		t.Errorf("exchanges = %+v, want one failed with code 1 in %d bytes", ex, len(b))
	}
}

func TestShutdownWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		ln := newPipeListener()
		// A connection answered after Shutdown began is closed without a drain.
		ln.halfClose = true
		s, served := start(t, options(handlerFunc(func(context.Context, gopher.Request) gopher.Answer {
			<-release
			return gopher.Text{Body: "hello\n"}
		}), &observer{}), ln)
		c := ln.dial(t)
		if _, err := io.WriteString(c, "/a\r\n"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()

		stopped := make(chan error, 1)
		go func() { stopped <- s.Shutdown(stopContext(t, 8*time.Second)) }()
		synctest.Wait()
		select {
		case err := <-stopped:
			t.Fatalf("Shutdown returned %v with an exchange open", err)
		default:
		}
		if err := served(); err != nil {
			t.Errorf("Serve = %v, want nil once Shutdown began", err)
		}

		close(release)
		b, err := io.ReadAll(c)
		if body, rerr := gophertest.ReadText(b); err != nil || rerr != nil || body != "hello\n" {
			t.Errorf("answer = %q, %v, %v", b, err, rerr)
		}
		if err := <-stopped; err != nil {
			t.Errorf("Shutdown = %v, want nil", err)
		}
		if err := s.Serve(newPipeListener()); err != nil {
			t.Errorf("Serve after Shutdown = %v, want nil", err)
		}
	})
}

func TestShutdownClosesAnsweredConnections(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		obs := &observer{}
		ln := newPipeListener()
		ln.halfClose = true
		s, _ := start(t, options(text("hello\n", nil), obs), ln)
		c := ln.dial(t)
		if _, err := io.WriteString(c, "/a\r\n"); err != nil {
			t.Fatal(err)
		}
		// The client reads its answer and never closes: the server waits
		// in its drain.
		want := "hello\r\n.\r\n"
		b := make([]byte, len(want))
		if _, err := io.ReadFull(c, b); err != nil || string(b) != want {
			t.Fatalf("answer = %q, %v", b, err)
		}
		synctest.Wait()

		began := time.Now()
		if err := s.Shutdown(stopContext(t, 8*time.Second)); err != nil {
			t.Errorf("Shutdown = %v, want nil", err)
		}
		if took := time.Since(began); took != 0 {
			t.Errorf("Shutdown took %v, want no wait", took)
		}
		obs.wantExchanges(t, gopherserver.Exchange{
			Request: gopher.Request{Selector: "/a", Ask: gopher.Plain{}},
			Outcome: gopherserver.Answered, Bytes: len(want),
		})
	})
}

// TestAnsweredConnectionIsClosed: a client that takes its answer and never
// closes holds its slot for 5 s, not for the whole exchange's time.
func TestAnsweredConnectionIsClosed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		obs := &observer{}
		ln := newPipeListener()
		ln.halfClose = true
		start(t, options(text("hello\n", nil), obs), ln)
		c := ln.dial(t)
		began := time.Now()
		b := ask(t, c, "/a\r\n")
		if took := time.Since(began); took != 5*time.Second {
			t.Errorf("the server closed after %v, want 5s", took)
		}
		synctest.Wait()
		obs.wantExchanges(t, gopherserver.Exchange{
			Request: gopher.Request{Selector: "/a", Ask: gopher.Plain{}},
			Outcome: gopherserver.Answered, Bytes: len(b),
		})
		if _, closed, _ := obs.counts(); closed != 1 {
			t.Errorf("%d connections are told closed, want 1", closed)
		}
	})
}

func TestShutdownClosesWaitingConnections(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		got := make(chan gopher.Request, 1)
		obs := &observer{}
		ln := newPipeListener()
		s, _ := start(t, options(text("hello\n", got), obs), ln)
		silent := ln.dial(t)
		half := ln.dial(t)
		if _, err := io.WriteString(half, "/a"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()

		began := time.Now()
		if err := s.Shutdown(stopContext(t, 8*time.Second)); err != nil {
			t.Errorf("Shutdown = %v, want nil", err)
		}
		if took := time.Since(began); took != 0 {
			t.Errorf("Shutdown took %v, want no wait", took)
		}
		for _, c := range []net.Conn{silent, half} {
			if b, err := io.ReadAll(c); err != nil || len(b) != 0 {
				t.Errorf("the client read %q, %v; want nothing", b, err)
			}
		}
		if len(got) != 0 {
			t.Error("the handler was called")
		}
		obs.wantExchanges(t, gopherserver.Exchange{Outcome: gopherserver.Cut}, gopherserver.Exchange{Outcome: gopherserver.Cut})
	})
}

func TestShutdownCutsAtDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ended := make(chan error, 1)
		obs := &observer{}
		ln := newPipeListener()
		s, _ := start(t, options(handlerFunc(func(ctx context.Context, _ gopher.Request) gopher.Answer {
			<-ctx.Done()
			ended <- ctx.Err()
			return gopher.Text{Body: "late\n"}
		}), obs), ln)
		c := ln.dial(t)
		if _, err := io.WriteString(c, "/a\r\n"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()

		began := time.Now()
		if err := s.Shutdown(stopContext(t, 8*time.Second)); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Shutdown = %v, want the deadline exceeded", err)
		}
		if took := time.Since(began); took != 8*time.Second {
			t.Errorf("Shutdown took %v, want 8s", took)
		}
		if err := <-ended; !errors.Is(err, context.Canceled) {
			t.Errorf("the handler's context ended with %v, want it cancelled", err)
		}
		if b, err := io.ReadAll(c); err != nil || len(b) != 0 {
			t.Errorf("the client read %q, %v; want nothing", b, err)
		}
		obs.wantExchanges(t, gopherserver.Exchange{
			Request: gopher.Request{Selector: "/a", Ask: gopher.Plain{}},
			Outcome: gopherserver.Cut,
			Took:    8 * time.Second,
		})
	})
}

func TestHandlerPanic(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		obs := &observer{}
		ln := newPipeListener()
		start(t, options(handlerFunc(func(_ context.Context, r gopher.Request) gopher.Answer {
			if r.Selector == "/panic" {
				panic("handler failed on harbour")
			}
			return gopher.Text{Body: "hello\n"}
		}), obs), ln)

		// Each connection's exchange is reported after its close, so
		// the test waits for one report before it dials the next, to
		// keep their order.
		plain := ask(t, ln.dial(t), "/panic\r\n")
		if msg := readError(t, plain); msg != fault {
			t.Errorf("plain message = %q, want %q", msg, fault)
		}
		synctest.Wait()
		plus := ask(t, ln.dial(t), "/panic\t$\r\n")
		if f := readFailure(t, plus); f.Code != 2 || f.Contact != contact || !reflect.DeepEqual(f.Message, []string{fault}) {
			t.Errorf("Gopher+ error = %+v", f)
		}
		synctest.Wait()
		after := ask(t, ln.dial(t), "/a\r\n")
		if body, err := gophertest.ReadText(after); err != nil || body != "hello\n" {
			t.Errorf("after the panics the answer = %q, %v", body, err)
		}
		synctest.Wait()
		ex := obs.exchanges()
		for i, e := range ex {
			switch {
			case e.Outcome == gopherserver.Failed && (len(e.Panic) == 0 || !bytes.Contains(e.Panic, []byte("ServeGopher"))):
				t.Errorf("exchange %d: Panic = %q, want the handler's stack", i, e.Panic)
			case bytes.Contains(e.Panic, []byte("harbour")):
				t.Errorf("exchange %d: Panic holds the panic's value: %s", i, e.Panic)
			}
			ex[i].Panic = nil
		}
		wantExchanges(t, ex,
			gopherserver.Exchange{
				Request: gopher.Request{Selector: "/panic", Ask: gopher.Plain{}},
				Outcome: gopherserver.Failed, Code: gopher.CodeTryLater, Bytes: len(plain),
			},
			gopherserver.Exchange{
				Request: gopher.Request{Selector: "/panic", Ask: gopher.AllAttributes{}},
				Outcome: gopherserver.Failed, Code: gopher.CodeTryLater, Bytes: len(plus),
			},
			gopherserver.Exchange{
				Request: gopher.Request{Selector: "/a", Ask: gopher.Plain{}},
				Outcome: gopherserver.Answered, Bytes: len(after),
			},
		)
	})
}

func TestUnwritableAnswer(t *testing.T) {
	tests := []struct {
		name   string
		answer gopher.Answer
	}{
		{"no answer", nil},
		{"attributes to a plain request", gopher.AttributeList{}},
		{"text with a control character", gopher.Text{Body: "\x1b[2J"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				obs := &observer{}
				ln := newPipeListener()
				start(t, options(handlerFunc(func(context.Context, gopher.Request) gopher.Answer {
					return tt.answer
				}), obs), ln)
				b := ask(t, ln.dial(t), "/a\r\n")
				if msg := readError(t, b); msg != fault {
					t.Errorf("message = %q, want %q", msg, fault)
				}
				synctest.Wait()
				obs.wantExchanges(t, gopherserver.Exchange{
					Request: gopher.Request{Selector: "/a", Ask: gopher.Plain{}},
					Outcome: gopherserver.Failed, Code: gopher.CodeTryLater, Bytes: len(b),
				})
			})
		})
	}
}

func TestServeAcceptErrors(t *testing.T) {
	t.Run("a passing error is retried", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ln := &failingListener{pipeListener: newPipeListener(), fails: 3}
			obs := &observer{}
			start(t, options(text("hello\n", nil), obs), ln)
			began := time.Now()
			b := ask(t, ln.dial(t), "/a\r\n")
			if body, err := gophertest.ReadText(b); err != nil || body != "hello\n" {
				t.Errorf("answer = %q, %v", body, err)
			}
			if time.Since(began) == 0 {
				t.Error("the server retried at once")
			}
			obs.mu.Lock()
			defer obs.mu.Unlock()
			want := []time.Duration{5 * time.Millisecond, 10 * time.Millisecond, 20 * time.Millisecond}
			if !slices.Equal(obs.waits, want) {
				t.Errorf("the observer was told of waits of %v, want %v", obs.waits, want)
			}
		})
	})
	t.Run("Shutdown ends the wait", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ln := &failingListener{pipeListener: newPipeListener(), fails: -1}
			s, served := start(t, options(text("hello\n", nil), &observer{}), ln)
			time.Sleep(time.Minute)
			if err := s.Shutdown(stopContext(t, time.Second)); err != nil {
				t.Fatal(err)
			}
			// Serve still waiting would leave the bubble deadlocked here.
			if err := served(); err != nil {
				t.Errorf("Serve = %v, want nil", err)
			}
		})
	})
	t.Run("Shutdown reports a listener that cannot close", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ln := &failingListener{pipeListener: newPipeListener(), closeErr: errPassing}
			s, err := gopherserver.New(options(text("hello\n", nil), &observer{}))
			if err != nil {
				t.Fatal(err)
			}
			served := make(chan error, 1)
			go func() { served <- s.Serve(ln) }()
			synctest.Wait()
			if err := s.Shutdown(stopContext(t, time.Second)); !errors.Is(err, errPassing) {
				t.Errorf("Shutdown = %v, want the listener's error", err)
			}
			if err := <-served; err != nil {
				t.Errorf("Serve = %v, want nil", err)
			}
		})
	})
	t.Run("a closed listener ends Serve", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ln := newPipeListener()
			s, err := gopherserver.New(options(text("hello\n", nil), &observer{}))
			if err != nil {
				t.Fatal(err)
			}
			if err := ln.Close(); err != nil {
				t.Fatal(err)
			}
			if err := s.Serve(ln); !errors.Is(err, net.ErrClosed) {
				t.Errorf("Serve = %v, want net.ErrClosed", err)
			}
		})
	})
}

// pipeListener is a net.Listener whose connections are in-memory pipes. A
// synctest bubble can wait on a pipe, as it cannot on a real socket, so a
// server on one can be timed with the bubble's fake clock. Make it inside
// the bubble that uses it.
type pipeListener struct {
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
	// halfClose gives the server's end a CloseWrite, as a TCP
	// connection has, that sends nothing: the client sees no end.
	halfClose bool
}

func newPipeListener() *pipeListener {
	return &pipeListener{conns: make(chan net.Conn), closed: make(chan struct{})}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (*pipeListener) Addr() net.Addr {
	return pipeAddr{}
}

// dial returns the client's end of a new connection, once the server has
// accepted it. The connection is closed when the test ends.
func (l *pipeListener) dial(t *testing.T) net.Conn {
	t.Helper()
	client, server := net.Pipe()
	if l.halfClose {
		server = halfConn{server}
	}
	select {
	case l.conns <- server:
	case <-l.closed:
		t.Fatal("dial: the listener is closed")
	}
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Errorf("closing the client's end: %v", err)
		}
	})
	return client
}

// halfConn is a pipe with a CloseWrite that does nothing.
type halfConn struct {
	net.Conn
}

func (halfConn) CloseWrite() error { return nil }

// pipeAddr is a pipeListener's address.
type pipeAddr struct{}

func (pipeAddr) Network() string { return "pipe" }
func (pipeAddr) String() string  { return "pipe" }

// errPassing is an accept error that passes, as running out of file
// descriptors does.
var errPassing = errors.New("too many open files")

// failingListener is a pipeListener whose Accept fails its first fails
// calls, or every call when fails is negative, and whose Close returns
// closeErr.
type failingListener struct {
	*pipeListener

	mu       sync.Mutex
	fails    int
	closeErr error
}

func (l *failingListener) Close() error {
	if err := l.pipeListener.Close(); err != nil {
		return err
	}
	return l.closeErr
}

func (l *failingListener) Accept() (net.Conn, error) {
	l.mu.Lock()
	fail := l.fails != 0
	if l.fails > 0 {
		l.fails--
	}
	l.mu.Unlock()
	if fail {
		select {
		case <-l.closed:
			return nil, net.ErrClosed
		default:
			return nil, errPassing
		}
	}
	return l.pipeListener.Accept()
}
