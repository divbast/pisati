// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package telemetry

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/pisati-platform/pisati/internal/explain"
	"github.com/pisati-platform/pisati/internal/gopher"
	"github.com/pisati-platform/pisati/internal/gopher/gopherserver"
)

// The names of the Gopher instruments, which Prometheus's format shows as
// pisati_gopher_requests_total, pisati_gopher_request_duration_seconds,
// pisati_gopher_connections and pisati_gopher_refusals_total.
const (
	gopherRequests    = "pisati.gopher.requests"
	gopherDuration    = "pisati.gopher.request.duration"
	gopherConnections = "pisati.gopher.connections"
	gopherRefusals    = "pisati.gopher.refusals"
)

// The Gopher instruments' attributes.
const (
	kindKey = "kind"
	capKey  = "cap"
)

// noRequest is the kind of an exchange in which no request was read: one
// cut or timed out before its line ended, or one the server could not
// read.
const noRequest = "none"

// Gopher is a gopherserver.Observer that records the Gopher server's work:
// it counts requests by kind and outcome, in pisati.gopher.requests, and
// times them by kind, in pisati.gopher.request.duration; it keeps the
// connections open, in pisati.gopher.connections; and it counts the
// refusals by the cap that refused them, in pisati.gopher.refusals:
// connections, for the observer's Refused, and searches, for Busy. It logs
// one record for each request, one more for a handler's panic, and one for
// each error that kept a connection from being accepted.
//
// No instrument and no record holds a request's search words, which the
// server never passes on, nor any part of a request it could not read:
// the record names the selector of a request it read alone. The kind
// comes from the classifier Providers.Gopher was given, so the series stay
// as few as its kinds. Its methods are safe for concurrent use, and never
// block. A copy records in the same instruments.
type Gopher struct {
	requests    metric.Int64Counter
	duration    metric.Float64Histogram
	connections metric.Int64UpDownCounter
	refusals    metric.Int64Counter
	// byConnections and bySearches are the refusals' attribute sets, made
	// once.
	byConnections, bySearches metric.AddOption
	kind                      func(gopher.Request) string
	log                       *slog.Logger
}

// Gopher returns the Gopher that records in p's meters, and logs to log,
// naming each request's kind with kind: a closed set of names, never
// anything a client wrote. It returns an error for a nil kind or log, and
// any error the SDK returns in making the instruments. The zero Providers
// is a bug, and Gopher panics on it.
func (p Providers) Gopher(kind func(gopher.Request) string, log *slog.Logger) (Gopher, error) {
	p.made()
	var errs []error
	if kind == nil {
		errs = append(errs, explain.New(ErrInvalid, "telemetry.Providers.Gopher was given no classifier of requests, %s", bug))
	}
	if log == nil {
		errs = append(errs, explain.New(ErrInvalid, "telemetry.Providers.Gopher was given no logger, %s", bug))
	}
	if err := errors.Join(errs...); err != nil {
		return Gopher{}, err
	}
	meter := p.meters.Meter(scope)
	requests, rerr := meter.Int64Counter(gopherRequests,
		metric.WithUnit("{request}"),
		metric.WithDescription("The Gopher requests answered, by kind and by how each ended."))
	duration, derr := meter.Float64Histogram(gopherDuration,
		metric.WithUnit("s"),
		metric.WithDescription("How long each Gopher exchange took, from its connection to the end of its answer."),
		// The semantic conventions' bounds for HTTP, then 30 s and 60 s, as
		// a Gopher exchange may take up to a minute.
		metric.WithExplicitBucketBoundaries(0.005, 0.01, 0.025, 0.05, 0.075, 0.1, 0.25, 0.5, 0.75, 1, 2.5, 5, 7.5, 10, 30, 60))
	connections, cerr := meter.Int64UpDownCounter(gopherConnections,
		metric.WithUnit("{connection}"),
		metric.WithDescription("The Gopher connections open."))
	refusals, ferr := meter.Int64Counter(gopherRefusals,
		metric.WithUnit("{refusal}"),
		metric.WithDescription("The Gopher connections and searches refused, by the cap that refused them."))
	if err := errors.Join(rerr, derr, cerr, ferr); err != nil {
		return Gopher{}, explain.Wrap(err, "Pisati cannot set up the Gopher measures, which /metrics serves")
	}
	return Gopher{
		requests: requests, duration: duration, connections: connections, refusals: refusals,
		byConnections: metric.WithAttributeSet(attribute.NewSet(attribute.String(capKey, "connections"))),
		bySearches:    metric.WithAttributeSet(attribute.NewSet(attribute.String(capKey, "searches"))),
		kind:          kind,
		log:           log,
	}, nil
}

// Opened counts a connection open.
func (g Gopher) Opened() {
	g.connections.Add(context.Background(), 1)
}

// Closed counts a connection closed.
func (g Gopher) Closed() {
	g.connections.Add(context.Background(), -1)
}

// Refused counts a connection refused, over the cap of connections.
func (g Gopher) Refused() {
	g.refusals.Add(context.Background(), 1, g.byConnections)
}

// Busy counts a search refused, over the cap of searches at once.
func (g Gopher) Busy() {
	g.refusals.Add(context.Background(), 1, g.bySearches)
}

// AcceptFailed logs err, which kept a new connection from being accepted,
// and the wait before the next try. No instrument counts it: a process out
// of file descriptors cannot serve /metrics either.
func (g Gopher) AcceptFailed(err error, wait time.Duration) {
	g.log.Error("a new gopher connection could not be accepted, so Pisati waits and tries again",
		"wait", wait.String(), "error", err.Error())
}

// Done records the exchange e: it counts and times it, logs it with its
// failure's code, if any, and logs the stack of a handler that panicked,
// without the request. An outcome
// the server does not report is a bug, and Done panics on it.
func (g Gopher) Done(ctx context.Context, e gopherserver.Exchange) {
	outcome := outcomeName(e.Outcome)
	kind := noRequest
	read := e.Request.Ask != nil
	if read {
		kind = g.kind(e.Request)
	}
	byKind := attribute.String(kindKey, kind)
	g.requests.Add(ctx, 1, metric.WithAttributeSet(attribute.NewSet(byKind, attribute.String(outcomeKey, outcome))))
	g.duration.Record(ctx, e.Took.Seconds(), metric.WithAttributeSet(attribute.NewSet(byKind)))
	if e.Panic != nil {
		g.log.ErrorContext(ctx, "gopher handler panicked", "stack", string(e.Panic))
	}
	args := make([]any, 0, 12)
	args = append(args, "kind", kind, "outcome", outcome)
	if read {
		args = append(args, "selector", e.Request.Selector)
	}
	// The code tells a failure apart from another: not found from an
	// answer that could not be written, say.
	if e.Code != 0 {
		args = append(args, "code", int(e.Code))
	}
	args = append(args, "bytes", e.Bytes, "duration", e.Took.String())
	g.log.InfoContext(ctx, "gopher request answered", args...)
}

// outcomeName returns o as the counter and the log spell it. An outcome
// that is not one of gopherserver's is a bug, and it panics on it.
func outcomeName(o gopherserver.Outcome) string {
	switch o {
	case gopherserver.Answered:
		return "answered"
	case gopherserver.Failed:
		return "failed"
	case gopherserver.Malformed:
		return "malformed"
	case gopherserver.TimedOut:
		return "timed_out"
	case gopherserver.Cut:
		return "cut"
	}
	panic("telemetry.Gopher.Done was given the outcome " + strconv.Itoa(int(o)) + ", " + bug)
}
