// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package gopherserver serves Gopher over connections a net.Listener
// accepts: one request a connection, read within a deadline and a size
// limit, answered by a Handler within a deadline for the whole exchange,
// then the connection closed, as RFC 1436 and Gopher+ have it.
//
// It caps the connections open at once, closing one over the cap before
// reading a byte from it. It answers a request it cannot read itself, and
// a handler's panic, without stopping. Shutdown stops accepting, closes
// the connections that have not sent their request, waits for the
// exchanges under way, and cuts those still open when its context ends.
//
// The package imports the standard library and package gopher alone. It
// does not log and reads no clock but Options.Now: an Observer is told of
// each connection and exchange.
package gopherserver

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"runtime/debug"
	"sync"
	"time"

	"github.com/pisati-platform/pisati/internal/gopher"
)

// Handler answers one request. The context ends at the exchange's
// deadline, or when Shutdown's context ends. A handler must return soon
// after it ends: Shutdown does not return while one is running.
type Handler interface {
	ServeGopher(ctx context.Context, r gopher.Request) gopher.Answer
}

// Outcome is how an exchange ended. The zero Outcome is unspecified, and
// never reported.
type Outcome uint8

// The outcomes of an exchange.
const (
	// Answered is an answer written whole, other than a Failure.
	Answered Outcome = iota + 1
	// Failed is a Failure written whole: the handler's own, or the
	// server's when the handler panicked or its answer could not be
	// written.
	Failed
	// Malformed is a request the server refused without asking the
	// handler, with its own Failure: one it could not read, one longer
	// than MaxRequestBytes, or one that sends data.
	Malformed
	// TimedOut is an exchange cut at a deadline: the request not sent
	// within RequestTimeout, or the answer not taken within
	// ExchangeTimeout.
	TimedOut
	// Cut is an exchange that ended without its answer for any other
	// reason: the client closed the connection first, or Shutdown's
	// context ended.
	Cut
)

// Exchange is one connection's request and how it was answered.
type Exchange struct {
	// Request is the request read, without its search words, which are
	// never passed on. It is the zero Request when none was read, or the
	// request was Malformed: the line is never passed on either.
	Request gopher.Request
	// Outcome is how the exchange ended.
	Outcome Outcome
	// Code is the Failure's code, for Failed and Malformed, or zero.
	Code gopher.Code
	// Bytes is how many bytes of the answer were written.
	Bytes int
	// Took is the time from accepting the connection to the end of the
	// answer, or of the attempt.
	Took time.Duration
	// Panic is the stack of the goroutine where the handler panicked, or
	// nil. It never holds the panic's value, which may hold the request.
	Panic []byte
}

// Observer is told of each connection and exchange, from the goroutine
// serving it, and of each error accepting one. Its methods must be safe for concurrent use and must not
// block.
type Observer interface {
	// Opened is a connection accepted within the cap.
	Opened()
	// Closed is that connection closed, its slot under the cap free.
	Closed()
	// Refused is a connection closed at once, over the cap.
	Refused()
	// Done is the exchange on a connection, once it has ended.
	Done(ctx context.Context, e Exchange)
	// AcceptFailed is an error accepting a connection that Serve takes as
	// passing: it accepts again after wait.
	AcceptFailed(err error, wait time.Duration)
}

// Messages are the texts of the errors the server writes itself. Each is
// written as a plain error too, so it is one line of at most
// gopher.MaxDisplay characters.
type Messages struct {
	// Malformed answers a request the server cannot read.
	Malformed string
	// Data answers a request that sends data.
	Data string
	// Fault answers when the handler panics or its answer cannot be
	// written.
	Fault string
}

// Options are a server's settings. Every field is required.
type Options struct {
	Handler  Handler
	Observer Observer
	// Contact is the address every Failure the server writes names.
	Contact  string
	Messages Messages
	// MaxConns is the most connections open at once.
	MaxConns int
	// MaxRequestBytes is the longest request line, its line end
	// included.
	MaxRequestBytes int
	// RequestTimeout is the time a client has to send its request, no
	// more than ExchangeTimeout.
	RequestTimeout time.Duration
	// ExchangeTimeout is the time the whole exchange may take.
	ExchangeTimeout time.Duration
	// Now is the wall clock, such as time.Now: connections' deadlines
	// are set from it.
	Now func() time.Time
}

// Server serves Gopher. Make one with New.
type Server struct {
	o     Options
	slots chan struct{}
	// The answers the server writes itself, encoded once.
	malformed, data, faultPlain, faultPlus []byte

	mu        sync.Mutex
	stopping  bool
	stopped   chan struct{}
	listeners map[net.Listener]struct{}
	// conns holds each open connection.
	conns map[net.Conn]*open
	wg    sync.WaitGroup
}

// open is an open connection's state.
type open struct {
	// cancel ends its handler's context.
	cancel context.CancelFunc
	// phase is how far its exchange has come.
	phase phase
}

// phase is how far a connection's exchange has come. Shutdown waits only
// for a connection whose request is being served.
type phase uint8

const (
	// The zero phase, which has no name, is a connection whose request is
	// not read yet.
	_ phase = iota
	// serving is a connection whose request is read, and not yet
	// answered.
	serving
	// answered is a connection whose answer is written whole, waiting for
	// the client to close.
	answered
)

// New returns a server with o. It returns an error naming each field of o
// that is missing or out of range.
func New(o Options) (*Server, error) {
	var errs []error
	need := func(ok bool, field, want string) {
		if !ok {
			errs = append(errs, fmt.Errorf("gopherserver: Options.%s must be %s", field, want))
		}
	}
	need(o.Handler != nil, "Handler", "set")
	need(o.Observer != nil, "Observer", "set")
	need(o.MaxConns > 0, "MaxConns", "1 or more")
	need(o.MaxRequestBytes > 0, "MaxRequestBytes", "1 or more")
	need(o.RequestTimeout > 0, "RequestTimeout", "more than zero")
	need(o.ExchangeTimeout > 0, "ExchangeTimeout", "more than zero")
	need(o.RequestTimeout <= o.ExchangeTimeout, "RequestTimeout", "no more than ExchangeTimeout")
	need(o.Now != nil, "Now", "set")
	_, err := gopher.Encode(gopher.Failure{Code: gopher.CodeUnavailable, Contact: o.Contact, Message: "."}, gopher.Plain{})
	contact := o.Contact
	if err != nil || contact == "" {
		need(false, "Contact", "an address with no control character or angle bracket")
		contact = ""
	}
	failure := func(field, msg string, code gopher.Code, asks ...gopher.Ask) [][]byte {
		var out [][]byte
		for _, ask := range asks {
			b, err := gopher.Encode(gopher.Failure{Code: code, Contact: contact, Message: msg}, ask)
			if err != nil {
				errs = append(errs, fmt.Errorf("gopherserver: Options.Messages.%s: %w", field, err))
				return nil
			}
			out = append(out, b)
		}
		return out
	}
	malformed := failure("Malformed", o.Messages.Malformed, gopher.CodeUnavailable, gopher.Plain{})
	// Only a Gopher+ request can say it sends data.
	data := failure("Data", o.Messages.Data, gopher.CodeUnavailable, gopher.Fetch{})
	fault := failure("Fault", o.Messages.Fault, gopher.CodeTryLater, gopher.Plain{}, gopher.Fetch{})
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return &Server{
		o:          o,
		slots:      make(chan struct{}, o.MaxConns),
		malformed:  malformed[0],
		data:       data[0],
		faultPlain: fault[0],
		faultPlus:  fault[1],
		stopped:    make(chan struct{}),
		listeners:  map[net.Listener]struct{}{},
		conns:      map[net.Conn]*open{},
	}, nil
}

// The waits before accepting again after an accept error: the first,
// doubled after each error in a row, up to the last.
const (
	firstRetry = 5 * time.Millisecond
	lastRetry  = time.Second
)

// drainTimeout is how long an answered connection may stay open until its
// client closes it. What a client sends after its request comes with it or
// right after, and an answer still on its way is not cut: it is written
// whole, and the system sends the rest.
const drainTimeout = 5 * time.Second

// Serve accepts connections on ln and serves each in a goroutine of its
// own, until ln is closed. It returns nil once Shutdown has begun, ln
// closed, and otherwise the error that closed ln. Any accept error other
// than net.ErrClosed, such as running out of file descriptors, passes:
// Serve tells the Observer, waits a short, growing time and accepts again,
// until Shutdown.
func (s *Server) Serve(ln net.Listener) error {
	s.mu.Lock()
	if s.stopping {
		s.mu.Unlock()
		return closeListener(ln)
	}
	s.listeners[ln] = struct{}{}
	s.mu.Unlock()
	retry := firstRetry
	for {
		conn, err := ln.Accept()
		if err != nil {
			if s.isStopping() {
				return nil
			}
			if errors.Is(err, net.ErrClosed) {
				s.mu.Lock()
				delete(s.listeners, ln)
				s.mu.Unlock()
				return fmt.Errorf("gopherserver: accept: %w", err)
			}
			s.o.Observer.AcceptFailed(err, retry)
			select {
			case <-time.After(retry):
			case <-s.stopped:
			}
			retry = min(2*retry, lastRetry)
			continue
		}
		retry = firstRetry
		s.start(conn)
	}
}

// isStopping reports whether Shutdown has begun.
func (s *Server) isStopping() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stopping
}

// closeListener closes ln, already closed or not.
func closeListener(ln net.Listener) error {
	if err := ln.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		return fmt.Errorf("gopherserver: close the listener: %w", err)
	}
	return nil
}

// start serves conn in a goroutine of its own, or closes it at once when
// every slot is taken or Shutdown has begun.
func (s *Server) start(conn net.Conn) {
	select {
	case s.slots <- struct{}{}:
	default:
		// Reading the request, to answer it, would hold the very thing
		// that has run out.
		conn.Close() //nolint:errcheck // nothing was read or written, and the client sees the close either way
		s.o.Observer.Refused()
		return
	}
	began := s.o.Now()
	ctx, cancel := context.WithDeadline(context.Background(), began.Add(s.o.ExchangeTimeout))
	s.mu.Lock()
	if s.stopping {
		s.mu.Unlock()
		cancel()
		<-s.slots
		conn.Close() //nolint:errcheck // nothing was read or written, and the client sees the close either way
		return
	}
	s.conns[conn] = &open{cancel: cancel}
	s.wg.Add(1)
	s.mu.Unlock()
	s.o.Observer.Opened()
	go func() {
		defer s.wg.Done()
		e := s.exchange(ctx, conn, began)
		cancel()
		if err := conn.Close(); err != nil && !errors.Is(err, net.ErrClosed) && e.Outcome == Answered {
			e.Outcome = Cut
		}
		s.mu.Lock()
		delete(s.conns, conn)
		s.mu.Unlock()
		e.Request.Words = ""
		s.o.Observer.Done(context.WithoutCancel(ctx), e)
		<-s.slots
		s.o.Observer.Closed()
	}()
}

// exchange reads one request from conn, and writes its answer.
func (s *Server) exchange(ctx context.Context, conn net.Conn, began time.Time) Exchange {
	end := began.Add(s.o.ExchangeTimeout)
	e := Exchange{Outcome: Cut}
	took := func() Exchange {
		e.Took = s.o.Now().Sub(began)
		return e
	}
	if err := errors.Join(
		conn.SetReadDeadline(began.Add(s.o.RequestTimeout)),
		conn.SetWriteDeadline(end),
	); err != nil {
		return took()
	}
	limit := &io.LimitedReader{R: conn, N: int64(s.o.MaxRequestBytes)}
	br := bufio.NewReader(limit)
	line, err := br.ReadString('\n')
	var answer []byte
	// A request read after Shutdown began is not served: Shutdown has
	// closed the connection, as it closes every one still waiting.
	switch {
	case err == nil && s.advance(conn, serving):
		answer = s.answer(ctx, line, &e)
	case errors.Is(err, io.EOF) && limit.N == 0 && s.advance(conn, serving):
		answer, e.Outcome, e.Code = s.malformed, Malformed, gopher.CodeUnavailable
	default:
		if errors.Is(err, os.ErrDeadlineExceeded) {
			e.Outcome = TimedOut
		}
		return took()
	}
	e.Bytes, err = conn.Write(answer)
	switch {
	case err == nil:
	case errors.Is(err, os.ErrDeadlineExceeded):
		e.Outcome = TimedOut
	default:
		e.Outcome = Cut
	}
	took()
	if err == nil {
		s.drain(conn, br, limit, end)
	}
	return e
}

// answer parses line, asks the handler, and returns the answer to
// write, with e's request, outcome and code set.
func (s *Server) answer(ctx context.Context, line string, e *Exchange) []byte {
	r, err := gopher.ParseRequest(line)
	switch {
	case errors.Is(err, gopher.ErrData):
		e.Outcome, e.Code = Malformed, gopher.CodeUnavailable
		return s.data
	case err != nil:
		e.Outcome, e.Code = Malformed, gopher.CodeUnavailable
		return s.malformed
	}
	e.Request = r
	b, failure, stack, ok := s.serve(ctx, r)
	switch {
	case !ok:
		e.Outcome, e.Code, e.Panic = Failed, gopher.CodeTryLater, stack
		if _, plain := r.Ask.(gopher.Plain); plain {
			return s.faultPlain
		}
		return s.faultPlus
	case failure != 0:
		e.Outcome, e.Code = Failed, failure
	default:
		e.Outcome = Answered
	}
	return b
}

// serve asks the handler for its answer to r, and encodes it. It returns
// the answer's Failure code, if it is one, and false when the handler
// panicked, with its stack, or its answer cannot be written.
func (s *Server) serve(ctx context.Context, r gopher.Request) (b []byte, failure gopher.Code, stack []byte, ok bool) {
	defer func() {
		// One request's panic must not stop the server. Its value is
		// dropped: it may hold the request.
		if recover() != nil {
			b, failure, stack, ok = nil, 0, debug.Stack(), false
		}
	}()
	a := s.o.Handler.ServeGopher(ctx, r)
	b, err := gopher.Encode(a, r.Ask)
	if err != nil {
		return nil, 0, nil, false
	}
	if f, isFailure := a.(gopher.Failure); isFailure {
		return b, f.Code, nil, true
	}
	return b, 0, nil, true
}

// drain closes conn's writing half, where it can be, and reads what the
// client sent after its request, up to MaxRequestBytes more, until the
// client closes, drainTimeout has passed, the exchange's deadline, end, or
// Shutdown. Closing with bytes unread would reset the connection, and a
// client may lose an answer it has not read yet: a web browser sends
// headers after the line.
func (s *Server) drain(conn net.Conn, br *bufio.Reader, limit *io.LimitedReader, end time.Time) {
	cw, ok := conn.(interface{ CloseWrite() error })
	if !ok || cw.CloseWrite() != nil {
		return
	}
	if last := s.o.Now().Add(drainTimeout); last.Before(end) {
		end = last
	}
	if conn.SetReadDeadline(end) != nil || !s.advance(conn, answered) {
		return
	}
	limit.N = int64(s.o.MaxRequestBytes)
	io.Copy(io.Discard, br) //nolint:errcheck // the answer is written; what the client sent after is thrown away, however reading it ends
}

// advance moves conn's exchange to p, and reports true, unless Shutdown
// has begun.
func (s *Server) advance(conn net.Conn, p phase) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopping {
		return false
	}
	s.conns[conn].phase = p
	return true
}

// Shutdown stops accepting connections, closing every listener Serve
// accepts on, closes the connections still waiting for their request and
// those whose answers are written whole, and waits for the exchanges
// under way. When ctx ends first, it ends their handlers' contexts,
// closes their connections, waits for them to stop and returns ctx's
// error.
func (s *Server) Shutdown(ctx context.Context) error {
	var errs []error
	s.mu.Lock()
	if !s.stopping {
		s.stopping = true
		close(s.stopped)
		for ln := range s.listeners {
			errs = append(errs, closeListener(ln))
		}
		// No work is under way for a connection waiting for its request,
		// or for the client to close after its answer.
		for conn, c := range s.conns {
			if c.phase != serving {
				conn.Close() //nolint:errcheck // nothing is being served on it: its own goroutine reports how it ended
			}
		}
	}
	s.mu.Unlock()
	idle := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(idle)
	}()
	select {
	case <-idle:
		return errors.Join(errs...)
	case <-ctx.Done():
	}
	s.mu.Lock()
	for conn, c := range s.conns {
		c.cancel()
		conn.Close() //nolint:errcheck // the exchange is being cut: its own goroutine reports how it ended
	}
	s.mu.Unlock()
	<-idle
	return errors.Join(append(errs, ctx.Err())...)
}
