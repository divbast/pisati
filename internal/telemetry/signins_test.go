// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package telemetry_test

import (
	"strconv"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/telemetry"
)

// attempts is the counter of sign-in attempts in the Prometheus text
// format.
const attempts = "pisati_sign_in_attempts_total"

func TestSignInsCountsByOutcome(t *testing.T) {
	t.Parallel()

	p := newProviders(t, config.Telemetry{})
	signIns := p.SignIns()
	if err := signIns.Made(); err != nil {
		t.Fatalf("Made of the Providers' SignIns: %v", err)
	}
	counts := map[telemetry.SignInOutcome]int{
		telemetry.SignInSignedIn:  3,
		telemetry.SignInWrong:     5,
		telemetry.SignInThrottled: 2,
		telemetry.SignInStartOver: 1,
	}
	for o, n := range counts {
		for range n {
			signIns.Count(t.Context(), o)
		}
	}
	text := scrape(t, p)
	if !strings.Contains(text, "# TYPE "+attempts+" counter\n") {
		t.Errorf("no counter %s in:\n%s", attempts, text)
	}
	all := samples(t, text)
	for o, spelt := range map[telemetry.SignInOutcome]string{
		telemetry.SignInSignedIn:  "signed_in",
		telemetry.SignInWrong:     "wrong",
		telemetry.SignInThrottled: "throttled",
		telemetry.SignInStartOver: "start_over",
	} {
		if o.String() != spelt {
			t.Errorf("%d spells %q, want %q", o, o.String(), spelt)
		}
		want := strconv.Itoa(counts[o])
		if got := value(t, all, attempts, map[string]string{"outcome": spelt}); got != want {
			t.Errorf("outcome %s counted %s, want %s", spelt, got, want)
		}
	}
	// The one attribute is the outcome: no account, name or client.
	for _, s := range find(all, attempts, nil) {
		for k := range s.labels {
			if k != "outcome" && !strings.HasPrefix(k, "otel_scope_") {
				t.Errorf("the counter has a label %s, want outcome alone", k)
			}
		}
	}
	// A copy counts in the same counter.
	copied := p.SignIns()
	copied.Count(t.Context(), telemetry.SignInWrong)
	if got := value(t, samples(t, scrape(t, p)), attempts, map[string]string{"outcome": "wrong"}); got != "6" {
		t.Errorf("after a copy's count, wrong counted %s, want 6", got)
	}
}

func TestSignInsRefusesMisuse(t *testing.T) {
	t.Parallel()

	if err := (telemetry.SignIns{}).Made(); err == nil {
		t.Error("Made of the zero SignIns = nil, want an error")
	}
	for name, count := range map[string]func(){
		"the zero SignIns": func() { telemetry.SignIns{}.Count(t.Context(), telemetry.SignInWrong) },
		"the zero outcome": func() { newProviders(t, config.Telemetry{}).SignIns().Count(t.Context(), 0) },
		"an outcome past the constants": func() {
			newProviders(t, config.Telemetry{}).SignIns().Count(t.Context(), telemetry.SignInStartOver+1)
		},
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Error("Count did not panic")
				}
			}()
			count()
		})
	}
	for _, o := range []telemetry.SignInOutcome{0, telemetry.SignInStartOver + 1} {
		if s := o.String(); s != "" {
			t.Errorf("%d spells %q, want \"\"", o, s)
		}
	}
}
