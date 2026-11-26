// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package throttle_test

import (
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/divbast/pisati/internal/throttle"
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
	if got := waitsOf(t, th, tb.Counters("someone"), failedAt, len(growing)); !equalWaits(got, growing) {
		t.Errorf("the table's waits = %v, want %v", got, growing)
	}
	if got := waitsOf(t, th, &fakeCounters{}, failedAt, len(growing)); !equalWaits(got, growing) {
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
	th := newThrottle(t)
	tb := newTable(t, throttle.DefaultTableSize)
	for i := range 10 * throttle.DefaultTableSize {
		if err := th.Fail(t.Context(), tb.Counters("subject "+strconv.Itoa(i)), failedAt); err != nil {
			t.Fatalf("Fail: %v", err)
		}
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
	th := newThrottle(t)
	tb := newTable(t, 3)
	fail := func(key string, n int) {
		t.Helper()
		for range n {
			if err := th.Fail(t.Context(), tb.Counters(key), failedAt); err != nil {
				t.Fatal(err)
			}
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
	// A read is no failure, and keeps nothing.
	count("b")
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

// TestTableForgetsOnSuccess: a success forgets the subject, and frees its
// place.
func TestTableForgetsOnSuccess(t *testing.T) {
	th := newThrottle(t)
	tb := newTable(t, 2)
	c := tb.Counters("someone")
	if err := th.Fail(t.Context(), c, failedAt); err != nil {
		t.Fatal(err)
	}
	if err := th.Succeed(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	if f, err := c.Subject(t.Context()); err != nil || f != (throttle.Failures{}) || tb.Len() != 0 {
		t.Errorf("after a success, the subject has %+v (%v) and the table %d subjects; want none and 0", f, err, tb.Len())
	}
}

// TestTableKeysAreWhole: two keys are two subjects however alike, and a
// key as long as a form's whole body is one subject, as any other.
func TestTableKeysAreWhole(t *testing.T) {
	th := newThrottle(t)
	tb := newTable(t, 8)
	long := strings.Repeat("x", 64<<10)
	for _, key := range []string{"", "someone", "someone ", long, long + "y"} {
		if err := th.Fail(t.Context(), tb.Counters(key), failedAt); err != nil {
			t.Fatal(err)
		}
	}
	if n := tb.Len(); n != 5 {
		t.Errorf("five keys are %d subjects, want 5", n)
	}
	if f, err := tb.Counters(long).Subject(t.Context()); err != nil || f.Count != 1 {
		t.Errorf("the long key has %+v, %v; want 1 failure", f, err)
	}
}

// TestTableConcurrentFailures: failures at once, of one subject, each
// count: the table loses none.
func TestTableConcurrentFailures(t *testing.T) {
	th := newThrottle(t)
	tb := newTable(t, 4)
	const n = 64
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			if err := th.Fail(t.Context(), tb.Counters("someone"), failedAt.Add(time.Millisecond)); err != nil {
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
