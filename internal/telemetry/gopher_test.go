// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package telemetry_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/gopher"
	"github.com/pisati-platform/pisati/internal/gopher/gopherserver"
	"github.com/pisati-platform/pisati/internal/telemetry"
)

// The Gopher instruments in the Prometheus text format.
const (
	gopherRequests    = "pisati_gopher_requests_total"
	gopherDuration    = "pisati_gopher_request_duration_seconds"
	gopherConnections = "pisati_gopher_connections"
	gopherRefusals    = "pisati_gopher_refusals_total"
)

// kindOf names a request's kind as the tests' classifier does: by its
// selector's first letter.
func kindOf(r gopher.Request) string {
	if strings.HasPrefix(r.Selector, "/s") {
		return "search"
	}
	return "menu"
}

func TestGopherRecordsExchanges(t *testing.T) {
	t.Parallel()

	p := newProviders(t, config.Telemetry{})
	var logged bytes.Buffer
	g, err := p.Gopher(kindOf, slog.New(slog.NewJSONHandler(&logged, nil)))
	if err != nil {
		t.Fatalf("Gopher: %v", err)
	}
	var _ gopherserver.Observer = g

	g.Opened()
	g.Opened()
	g.Opened()
	g.Closed()
	g.Refused()
	g.Refused()
	g.Busy()
	g.Done(t.Context(), gopherserver.Exchange{
		Request: gopher.Request{Selector: "/mia/", Ask: gopher.Plain{}}, Outcome: gopherserver.Answered,
		Bytes: 120, Took: 30 * time.Millisecond,
	})
	g.Done(t.Context(), gopherserver.Exchange{
		Request: gopher.Request{Selector: "/search", Ask: gopher.Fetch{}}, Outcome: gopherserver.Failed,
		Code: gopher.CodeTryLater, Bytes: 40, Took: 2 * time.Second, Panic: []byte("goroutine 7 [running]:"),
	})
	g.Done(t.Context(), gopherserver.Exchange{Outcome: gopherserver.Malformed, Code: gopher.CodeUnavailable, Bytes: 50})
	g.Done(t.Context(), gopherserver.Exchange{Outcome: gopherserver.TimedOut, Took: 10 * time.Second})
	g.AcceptFailed(errors.New("too many open files"), 10*time.Millisecond)

	all := samples(t, scrape(t, p))
	for _, tc := range []struct {
		name   string
		labels map[string]string
		want   string
	}{
		{gopherConnections, nil, "2"},
		{gopherRefusals, map[string]string{"cap": "connections"}, "2"},
		{gopherRefusals, map[string]string{"cap": "searches"}, "1"},
		{gopherRequests, map[string]string{"kind": "menu", "outcome": "answered"}, "1"},
		{gopherRequests, map[string]string{"kind": "search", "outcome": "failed"}, "1"},
		{gopherRequests, map[string]string{"kind": "none", "outcome": "malformed"}, "1"},
		{gopherRequests, map[string]string{"kind": "none", "outcome": "timed_out"}, "1"},
		{gopherDuration + "_count", map[string]string{"kind": "none"}, "2"},
		{gopherDuration + "_sum", map[string]string{"kind": "search"}, "2"},
		{gopherDuration + "_bucket", map[string]string{"kind": "none", "le": "60"}, "2"},
	} {
		if got := value(t, all, tc.name, tc.labels); got != tc.want {
			t.Errorf("%s%v = %s, want %s", tc.name, tc.labels, got, tc.want)
		}
	}

	var records []map[string]any
	for line := range strings.Lines(logged.String()) {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("read the log line %q: %v", line, err)
		}
		records = append(records, rec)
	}
	want := []map[string]any{
		{"msg": "gopher request answered", "kind": "menu", "outcome": "answered", "selector": "/mia/", "bytes": 120.0, "duration": "30ms"},
		{"msg": "gopher handler panicked", "stack": "goroutine 7 [running]:"},
		{"msg": "gopher request answered", "kind": "search", "outcome": "failed", "selector": "/search", "code": 2.0, "bytes": 40.0, "duration": "2s"},
		{"msg": "gopher request answered", "kind": "none", "outcome": "malformed", "code": 1.0, "bytes": 50.0, "duration": "0s"},
		{"msg": "gopher request answered", "kind": "none", "outcome": "timed_out", "bytes": 0.0, "duration": "10s"},
		{"msg": "a new gopher connection could not be accepted, so Pisati waits and tries again", "wait": "10ms", "error": "too many open files"},
	}
	if len(records) != len(want) {
		t.Fatalf("Gopher logged %d records, want %d:\n%s", len(records), len(want), logged.String())
	}
	for i, rec := range records {
		delete(rec, "time")
		level := rec["level"]
		delete(rec, "level")
		wantLevel := "INFO"
		if want[i]["msg"] != "gopher request answered" {
			wantLevel = "ERROR"
		}
		if level != wantLevel || len(rec) != len(want[i]) {
			t.Errorf("record %d = %v at %v, want %v at %s", i, rec, level, want[i], wantLevel)
			continue
		}
		for k, v := range want[i] {
			if rec[k] != v {
				t.Errorf("record %d = %v, want %v", i, rec, want[i])
				break
			}
		}
	}
}

func TestGopherRefusesMisuse(t *testing.T) {
	t.Parallel()

	p := newProviders(t, config.Telemetry{})
	if _, err := p.Gopher(nil, nil); !errors.Is(err, telemetry.ErrInvalid) ||
		!strings.Contains(err.Error(), "classifier") || !strings.Contains(err.Error(), "logger") {
		t.Errorf("Gopher(nil, nil) = %v, want ErrInvalid naming both", err)
	}
	g, err := p.Gopher(kindOf, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if recover() == nil {
			t.Error("Done with the zero Outcome did not panic")
		}
	}()
	g.Done(t.Context(), gopherserver.Exchange{})
}
