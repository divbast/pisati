// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
)

// newPacer returns NewPacer(perMinute, time.Now), failing the test on an
// error.
func newPacer(t *testing.T, perMinute int) *app.Pacer {
	t.Helper()
	p, err := app.NewPacer(perMinute, time.Now)
	if err != nil {
		t.Fatalf("NewPacer(%d): %v", perMinute, err)
	}
	return p
}

// TestPacerRate: at 60 messages a minute the first 6, the burst, go at
// once; the 7th waits one second, and the 61st waits 55 s from the first.
func TestPacerRate(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		p := newPacer(t, 60)
		start := time.Now()
		var waited []time.Duration
		for range 61 {
			if err := p.Take(t.Context(), app.PriorityAccount); err != nil {
				t.Fatalf("Take: %v", err)
			}
			waited = append(waited, time.Since(start))
		}
		for i, want := range map[int]time.Duration{0: 0, 5: 0, 6: time.Second, 7: 2 * time.Second, 60: 55 * time.Second} {
			if waited[i] != want {
				t.Errorf("Take number %d went %v after the first, want %v", i+1, waited[i], want)
			}
		}
	})
}

// TestPacerPriority: with 20 bulk messages waiting for the budget, an
// account message is served next, before any of them.
func TestPacerPriority(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		p := newPacer(t, 60)
		for range 6 {
			if err := p.Take(t.Context(), app.PriorityBulk); err != nil {
				t.Fatalf("Take: %v", err)
			}
		}
		var mu sync.Mutex
		var order []app.Priority
		var wg sync.WaitGroup
		take := func(pr app.Priority) {
			wg.Go(func() {
				if err := p.Take(t.Context(), pr); err != nil {
					t.Errorf("Take: %v", err)
				}
				mu.Lock()
				order = append(order, pr)
				mu.Unlock()
			})
		}
		for range 20 {
			take(app.PriorityBulk)
		}
		synctest.Wait()
		take(app.PriorityAccount)
		synctest.Wait()
		wg.Wait()
		if len(order) != 21 || order[0] != app.PriorityAccount {
			t.Errorf("served %v, want the account message first of 21", order)
		}
	})
}

// TestPacerStopsWithItsContext: a Take that waits returns its context's
// error once it ends, and takes nothing from the budget.
func TestPacerStopsWithItsContext(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		p := newPacer(t, 60)
		for range 6 {
			if err := p.Take(t.Context(), app.PriorityAccount); err != nil {
				t.Fatalf("Take: %v", err)
			}
		}
		ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
		defer cancel()
		if err := p.Take(ctx, app.PriorityAccount); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Take past its deadline = %v, want DeadlineExceeded", err)
		}
		start := time.Now()
		if err := p.Take(t.Context(), app.PriorityAccount); err != nil {
			t.Fatalf("Take: %v", err)
		}
		if got := time.Since(start); got != 500*time.Millisecond {
			t.Errorf("the next Take waited %v, want the 500 ms left of its second", got)
		}
	})
}

// TestNewPacerRefuses: a rate outside 1 to 6,000 a minute, or no clock,
// is refused; so is a Take of no priority.
func TestNewPacerRefuses(t *testing.T) {
	t.Parallel()
	for _, n := range []int{0, -1, 6001} {
		if _, err := app.NewPacer(n, time.Now); err == nil {
			t.Errorf("NewPacer(%d) = nil error, want one", n)
		}
	}
	if _, err := app.NewPacer(60, nil); err == nil {
		t.Error("NewPacer with no clock = nil error, want one")
	}
	if err := newPacer(t, 6000).Take(t.Context(), 0); err == nil {
		t.Error("Take of no priority = nil error, want one")
	}
}
