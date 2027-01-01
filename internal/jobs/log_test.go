// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package jobs_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ncruces/go-sqlite3"

	"github.com/pisati-platform/pisati/internal/jobs"
)

// kept is a handler that keeps the messages of the records it is given.
type kept struct {
	messages *[]string
}

func (kept) Enabled(context.Context, slog.Level) bool { return true }

func (k kept) Handle(_ context.Context, r slog.Record) error {
	*k.messages = append(*k.messages, r.Message)
	return nil
}

func (k kept) WithAttrs([]slog.Attr) slog.Handler { return k }

func (k kept) WithGroup(string) slog.Handler { return k }

// reelection is River's record of a failed re-election, as its elector
// writes one: the error as a string, beside its attempt, client and sleep.
func reelection(err string) slog.Record {
	r := slog.NewRecord(time.Time{}, slog.LevelError, "leadership.Elector: Error attempting reelection", 0)
	r.AddAttrs(slog.Int("attempt", 1), slog.String("client_id", "c"), slog.String("err", err),
		slog.String("sleep_duration", "1s"))
	return r
}

// TestRiverFilter: the handler River logs through drops, once the stop is
// under way, the elector's record of a re-election whose error is
// SQLite's interrupt, as it is or at the end of the error it wraps, as
// when the interrupt cuts off a new connection's pragma, or as an error
// value that is it; and keeps the same record while running, a
// re-election's real error, and every other record at warning level or
// above. It drops River's record of a panic, and what is below warning,
// stopping or not. No record's keeping hangs on the timing of a stop, as
// a test of a real stop's would.
func TestRiverFilter(t *testing.T) {
	t.Parallel()
	interrupt := sqlite3.INTERRUPT.Error()
	wrapped := "sqlite3: invalid _pragma: " + interrupt
	asValue := slog.NewRecord(time.Time{}, slog.LevelError, "leadership.Elector: Error attempting reelection", 0)
	asValue.AddAttrs(slog.Any("err", fmt.Errorf("re-election: %w", sqlite3.INTERRUPT)))
	panicked := slog.NewRecord(time.Time{}, slog.LevelError, "jobexecutor.JobExecutor: panic recovery; possible bug with Worker", 0)
	warning := slog.NewRecord(time.Time{}, slog.LevelWarn, "producer: job appears stuck", 0)
	info := slog.NewRecord(time.Time{}, slog.LevelInfo, "producer: job ran", 0)
	for _, tc := range []struct {
		name     string
		record   slog.Record
		stopping bool
		kept     bool
	}{
		{"the interrupt, while stopping", reelection(interrupt), true, false},
		{"the interrupt, wrapped, while stopping", reelection(wrapped), true, false},
		{"the interrupt as an error value, while stopping", asValue, true, false},
		{"the interrupt, while running", reelection(interrupt), false, true},
		{"the interrupt, wrapped, while running", reelection(wrapped), false, true},
		{"a real error, while stopping", reelection("sqlite3: database is locked"), true, true},
		{"an error that holds the interrupt's words mid-way", reelection(interrupt + " while busy"), true, true},
		{"a panic", panicked, false, false},
		{"a warning, while stopping", warning, true, true},
		{"an info record", info, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stopping atomic.Bool
			stopping.Store(tc.stopping)
			var got []string
			log := slog.New(jobs.RiverFilter(kept{messages: &got}, &stopping))
			if err := log.Handler().Handle(t.Context(), tc.record); err != nil {
				t.Fatal(err)
			}
			if kept := len(got) == 1; kept != tc.kept {
				t.Errorf("kept %t, want %t", kept, tc.kept)
			}
		})
	}
	if !errors.Is(fmt.Errorf("x: %w", sqlite3.INTERRUPT), sqlite3.INTERRUPT) {
		t.Fatal("the interrupt wrapped is not the interrupt, as the test takes it to be")
	}
}
