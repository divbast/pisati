// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package jobs_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/riverqueue/river"

	"github.com/divbast/pisati/internal/jobs"
	"github.com/divbast/pisati/internal/store"
)

// TestDeliveryWorkersDefault: Pisati runs 8 deliveries at once by
// default, beside the 4 workers of the default queue.
func TestDeliveryWorkersDefault(t *testing.T) {
	o := jobs.DefaultOptions()
	if o.DeliveryWorkers != 8 || o.Workers != 4 {
		t.Errorf("DefaultOptions has %d delivery workers and %d others, want 8 and 4", o.DeliveryWorkers, o.Workers)
	}
	if jobs.QueueDeliveries != "deliveries" {
		t.Errorf("QueueDeliveries = %q, want deliveries", jobs.QueueDeliveries)
	}
}

// TestDeliveriesHaveTheirOwnWorkers: jobs of the deliveries queue run on
// its own workers, at most DeliveryWorkers at once, and a job of the
// default queue runs while every one of them is busy.
func TestDeliveriesHaveTheirOwnWorkers(t *testing.T) {
	inBubble(t, func(t *testing.T, s *store.Store) {
		opts := jobs.DefaultOptions()
		opts.Workers, opts.DeliveryWorkers = 1, 2
		release := make(chan struct{})
		var mu sync.Mutex
		running, most := 0, 0
		var ran []int
		r := registry{
			delivery: func(ctx context.Context, _ *river.Job[deliveryArgs]) error {
				mu.Lock()
				running++
				most = max(most, running)
				mu.Unlock()
				defer func() {
					mu.Lock()
					running--
					mu.Unlock()
				}()
				select {
				case <-release:
				case <-ctx.Done():
				}
				return nil
			},
			do: func(_ context.Context, j *river.Job[testArgs]) error {
				mu.Lock()
				ran = append(ran, j.Args.N)
				mu.Unlock()
				return nil
			},
		}
		c, _ := newClient(t, s, r, opts, half)
		insert(t, s, c, deliveryArgs{N: 1}, deliveryArgs{N: 2}, deliveryArgs{N: 3}, testArgs{N: 1})
		stop := start(t, c)
		time.Sleep(2 * opts.Poll)
		mu.Lock()
		gotMost, gotRan := most, append([]int(nil), ran...)
		mu.Unlock()
		if gotMost != 2 {
			t.Errorf("%d deliveries ran at once, want 2", gotMost)
		}
		if len(gotRan) != 1 {
			t.Errorf("the default queue's job ran %d times while the deliveries were busy, want once", len(gotRan))
		}
		close(release)
		time.Sleep(2 * opts.Poll)
		stopped(t, stop)
		var queues []string
		rows, err := s.DB().QueryContext(t.Context(), `SELECT queue, state FROM river_job WHERE kind = 'test.delivery' ORDER BY id`)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var q, st string
			if err := rows.Scan(&q, &st); err != nil {
				t.Fatal(errors.Join(err, rows.Close()))
			}
			if st != "completed" {
				t.Errorf("a delivery is %s, want completed", st)
			}
			queues = append(queues, q)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			t.Fatal(err)
		}
		if len(queues) != 3 || queues[0] != jobs.QueueDeliveries {
			t.Errorf("the deliveries were queued on %v, want deliveries", queues)
		}
	})
}
