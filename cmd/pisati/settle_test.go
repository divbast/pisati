// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// deepThenWait calls itself n times, then waits for release: a goroutine
// whose stack is deep enough that the runtime elides frames from its
// trace, as a command left running past a halt is while goja parses
// Temml.
func deepThenWait(n int, release <-chan struct{}) int {
	if n == 0 {
		<-release
		return 0
	}
	return deepThenWait(n-1, release) + 1
}

// TestSettleWaitsForDeepStacks: settle waits for a goroutine whose trace
// has frames elided, which goleak cannot read, as for any other, and
// returns once it has ended.
func TestSettleWaitsForDeepStacks(t *testing.T) {
	release := make(chan struct{})
	done := make(chan int, 1)
	go func() { done <- deepThenWait(500, release) }()
	// Long enough for the goroutine to reach the bottom.
	time.Sleep(100 * time.Millisecond)
	go func() {
		time.Sleep(300 * time.Millisecond)
		close(release)
	}()
	settle(t)
	select {
	case <-done:
	default:
		t.Fatal("settle returned while the deep goroutine still ran")
	}
}

// TestFindLeaksKeepsWhyItCouldNotRead: the error for a trace goleak could
// not read is errElided, with goleak's own words beside it.
func TestFindLeaksKeepsWhyItCouldNotRead(t *testing.T) {
	release := make(chan struct{})
	done := make(chan int, 1)
	go func() { done <- deepThenWait(500, release) }()
	time.Sleep(100 * time.Millisecond)
	err := findLeaks()
	close(release)
	<-done
	if !errors.Is(err, errElided) || !strings.Contains(err.Error(), "frames elided") {
		t.Errorf("findLeaks = %v, want errElided with goleak's reason", err)
	}
}
