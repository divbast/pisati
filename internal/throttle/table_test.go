// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package throttle_test

import (
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/pisati-platform/pisati/internal/throttle"
)

// newTable returns a Table of size, failing the test on an error.
func newTable(t *testing.T, size int) *throttle.Table {
	t.Helper()
	tb, err := throttle.NewTable(size)
	if err != nil {
		t.Fatalf("NewTable(%d): %v", size, err)
	}
	return tb
}

func TestDefaultTableSize(t *testing.T) {
	if throttle.DefaultTableSize != 65536 {
		t.Errorf("DefaultTableSize = %d, want 65,536", throttle.DefaultTableSize)
	}
}

// TestTableSameWaits: a subject the table keeps waits as one a caller's
// storage keeps does, by the subject's policy.
func TestTableSameWaits(t *testing.T) {
	th := newThrottle(t)
	tb := newTable(t, throttle.DefaultTableSize)
	if got := waitsOf(t, th, tb.Counters("someone"), failedAt, len(growing)); !slices.Equal(got, growing) {
		t.Errorf("the table's waits = %v, want %v", got, growing)
	}
	if got := waitsOf(t, th, &fakeCounters{}, failedAt, len(growing)); !slices.Equal(got, growing) {
		t.Errorf("the storage's waits = %v, want %v", got, growing)
	}
}

// TestTableHasNoDevices: the table keeps no device, so its subjects are
// judged by their own counters alone.
func TestTableHasNoDevices(t *testing.T) {
	c := newTable(t, 4).Counters("someone")
	if _, ok, err := c.Device(t.Context()); ok || err != nil {
		t.Errorf("Device = %t, %v; want none", ok, err)
	}
	ok, err := c.UpdateDevice(t.Context(), func(f throttle.Failures) throttle.Failures {
		t.Error("UpdateDevice called next, with no device")
		return f
	})
	if ok || err != nil {
		t.Errorf("UpdateDevice = %t, %v; want no device", ok, err)
	}
}

// TestTableBounded: ten times as many subjects as the table holds never
// grow it past its size.
func TestTableBounded(t *testing.T) {
	// A slow test, which the fast group, run with -short, skips.
	if testing.Short() {
		t.Skip("a slow test: \"just slow\" runs it")
	}
	th := newThrottle(t)
	tb := newTable(t, throttle.DefaultTableSize)
	for i := range 10 * throttle.DefaultTableSize {
		record(t, th, tb.Counters("subject "+strconv.Itoa(i)), throttle.Failed, failedAt)
		if n := tb.Len(); n > throttle.DefaultTableSize {
			t.Fatalf("after %d subjects, the table holds %d, more than %d", i+1, n, throttle.DefaultTableSize)
		}
	}
	if n := tb.Len(); n != throttle.DefaultTableSize {
		t.Errorf("the table holds %d subjects, want %d", n, throttle.DefaultTableSize)
	}
}

// TestTableDropsTheOldest: a new subject in a full table takes the place
// of the one whose last failure is the oldest, and every other is kept.
func TestTableDropsTheOldest(t *testing.T) {
	tb := newTable(t, 3)
	fail := func(key string, n int) {
		t.Helper()
		if err := tb.Counters(key).UpdateSubject(t.Context(), func(f throttle.Failures) throttle.Failures {
			return throttle.Failures{Count: f.Count + n, Last: failedAt}
		}); err != nil {
			t.Fatal(err)
		}
	}
	count := func(key string) int {
		t.Helper()
		f, err := tb.Counters(key).Subject(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return f.Count
	}
	fail("a", 7)
	fail("b", 7)
	fail("c", 7)
	// a fails again, so b's last failure is now the oldest.
	fail("a", 1)
	// A read is no failure, and keeps nothing; nor is an update that
	// changes nothing.
	count("b")
	fail("b", 0)
	fail("d", 1)
	for key, want := range map[string]int{"a": 8, "b": 0, "c": 7, "d": 1} {
		if got := count(key); got != want {
			t.Errorf("%s has %d failures, want %d", key, got, want)
		}
	}
	if n := tb.Len(); n != 3 {
		t.Errorf("the table holds %d subjects, want 3", n)
	}
}

// TestTableForgetsNoFailures: a subject whose failures are reset to none
// is forgotten, and frees its place; a success leaves its failures, as it
// leaves any subject's.
func TestTableForgetsNoFailures(t *testing.T) {
	th := newThrottle(t)
	tb := newTable(t, 2)
	c := tb.Counters("someone")
	record(t, th, c, throttle.Failed, failedAt)
	record(t, th, c, throttle.Succeeded, failedAt)
	if f, err := c.Subject(t.Context()); err != nil || f.Count != 1 || tb.Len() != 1 {
		t.Errorf("after a success, the subject has %+v (%v) and the table %d subjects; want 1 failure, 1", f, err, tb.Len())
	}
	if err := c.UpdateSubject(t.Context(), func(throttle.Failures) throttle.Failures { return throttle.Failures{} }); err != nil {
		t.Fatal(err)
	}
	if f, err := c.Subject(t.Context()); err != nil || f != (throttle.Failures{}) || tb.Len() != 0 {
		t.Errorf("reset to none, the subject has %+v (%v) and the table %d subjects; want none and 0", f, err, tb.Len())
	}
}

// TestTableKeysAreWhole: two keys are two subjects however alike, and a
// key as long as a form's whole body is one subject, as any other.
func TestTableKeysAreWhole(t *testing.T) {
	th := newThrottle(t)
	tb := newTable(t, 8)
	long := strings.Repeat("x", 64<<10)
	for _, key := range []string{"", "someone", "someone ", long, long + "y"} {
		record(t, th, tb.Counters(key), throttle.Failed, failedAt)
	}
	if n := tb.Len(); n != 5 {
		t.Errorf("five keys are %d subjects, want 5", n)
	}
	if f, err := tb.Counters(long).Subject(t.Context()); err != nil || f.Count != 1 {
		t.Errorf("the long key has %+v, %v; want 1 failure", f, err)
	}
}

// TestTableConcurrentFailures: updates at once, of one subject, are each
// one step: the table loses none.
func TestTableConcurrentFailures(t *testing.T) {
	tb := newTable(t, 4)
	const n = 64
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			if err := tb.Counters("someone").UpdateSubject(t.Context(), func(f throttle.Failures) throttle.Failures {
				return throttle.Failures{Count: f.Count + 1, Last: failedAt}
			}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if f, err := tb.Counters("someone").Subject(t.Context()); err != nil || f.Count != n {
		t.Errorf("after %d failures at once, the subject has %+v, %v", n, f, err)
	}
}

// TestTableRefusesMisuse: a size below 1 is refused, and a Table that
// NewTable did not make holds nothing and gives Counters that are errors.
func TestTableRefusesMisuse(t *testing.T) {
	for _, size := range []int{0, -1} {
		if tb, err := throttle.NewTable(size); tb != nil || err == nil {
			t.Errorf("NewTable(%d) = %v, %v; want nil and an error", size, tb, err)
		}
	}
	for name, tb := range map[string]*throttle.Table{"a nil Table": nil, "the zero Table": {}} {
		if n := tb.Len(); n != 0 {
			t.Errorf("%s: Len = %d, want 0", name, n)
		}
		c := tb.Counters("someone")
		if _, err := c.Subject(t.Context()); err == nil {
			t.Errorf("%s: Subject = nil error, want one", name)
		}
		if err := c.UpdateSubject(t.Context(), func(f throttle.Failures) throttle.Failures { return f }); err == nil {
			t.Errorf("%s: UpdateSubject = nil error, want one", name)
		}
	}
}
