// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package telemetry

import (
	"context"
	"errors"
	"strconv"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// signInAttempts is the name of the counter of sign-in attempts, which
// Prometheus's format shows as pisati_sign_in_attempts_total.
const signInAttempts = "pisati.sign_in.attempts"

// outcomeKey is the counter's one attribute.
const outcomeKey = "outcome"

// SignInOutcome is how the answer to one step of a sign-in ended, as the
// counter of sign-in attempts counts it. String spells each as the
// counter's outcome attribute holds it. The zero SignInOutcome is none,
// which Count refuses.
type SignInOutcome uint8

// The outcomes the counter counts.
const (
	// SignInSignedIn is a sign-in done: a session started.
	SignInSignedIn SignInOutcome = iota + 1
	// SignInWrong is a wrong password or a wrong code, and every sign-in
	// answered as one.
	SignInWrong
	// SignInThrottled is a step the throttle held back, answered with a
	// wait.
	SignInThrottled
	// SignInStartOver is a second step that had ended, whose browser is
	// told to start again.
	SignInStartOver
)

// String returns o as the counter spells it, as in signed_in; "" for the
// zero SignInOutcome and for any value that is not one of the constants.
func (o SignInOutcome) String() string {
	switch o {
	case SignInSignedIn:
		return "signed_in"
	case SignInWrong:
		return "wrong"
	case SignInThrottled:
		return "throttled"
	case SignInStartOver:
		return "start_over"
	}
	return ""
}

// SignIns counts the answers to sign-in steps by their outcome, in the
// pisati.sign_in.attempts counter that Metrics serves beside the request
// histogram. Its one attribute is outcome, one of SignInOutcome's four
// spellings, so it holds four series at most, and never names an
// account, a typed name, a client or a browser. A copy counts in the same
// counter. The zero SignIns counts nothing: Made says so, and Count
// panics on it, as a bug.
type SignIns struct {
	counter metric.Int64Counter
	// outcomes holds each outcome's attribute set, made once.
	outcomes map[SignInOutcome]metric.AddOption
}

// newSignIns returns the SignIns that counts in meter's counter.
func newSignIns(meter metric.Meter) (SignIns, error) {
	counter, err := meter.Int64Counter(signInAttempts,
		metric.WithUnit("{attempt}"),
		metric.WithDescription("The answers to sign-in steps, by how each ended."),
	)
	if err != nil {
		return SignIns{}, err
	}
	outcomes := make(map[SignInOutcome]metric.AddOption)
	for o := SignInSignedIn; o <= SignInStartOver; o++ {
		outcomes[o] = metric.WithAttributeSet(attribute.NewSet(attribute.String(outcomeKey, o.String())))
	}
	return SignIns{counter: counter, outcomes: outcomes}, nil
}

// SignIns returns the counter of sign-in attempts. The zero Providers is
// a bug, and SignIns panics on it.
func (p Providers) SignIns() SignIns {
	p.made()
	return p.signIns
}

// Made returns nil for a SignIns that Providers.SignIns returned, and an
// error for the zero SignIns, which counts nothing: as a caller wiring it
// up checks.
func (s SignIns) Made() error {
	if s.counter == nil {
		return errors.New("telemetry.SignIns was used without telemetry.Providers.SignIns, " + bug)
	}
	return nil
}

// Count counts one answer to a sign-in step that ended as o. An o that is
// not one of the constants, or the zero SignIns, is a bug, and Count
// panics on it.
func (s SignIns) Count(ctx context.Context, o SignInOutcome) {
	opt, ok := s.outcomes[o]
	if s.counter == nil || !ok {
		panic("telemetry.SignIns.Count was given the outcome " + strconv.Itoa(int(o)) +
			", or used without telemetry.Providers.SignIns, " + bug)
	}
	s.counter.Add(ctx, 1, opt)
}
