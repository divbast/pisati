// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package throttle_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/divbast/pisati/internal/throttle"
)

// fakeCounters is the tests' storage: one subject's counter and, when
// hasDevice, one device's, kept in fields, as a caller's store keeps them.
// fail, when set, is what every method returns instead.
type fakeCounters struct {
	mu                sync.Mutex
	subject, device   throttle.Failures
	hasDevice         bool
	fail              error
	subjectW, deviceW int
}

func (c *fakeCounters) Subject(context.Context) (throttle.Failures, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.subject, c.fail
}

func (c *fakeCounters) Device(context.Context) (throttle.Failures, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.device, c.hasDevice, c.fail
}

func (c *fakeCounters) UpdateSubject(_ context.Context, next func(throttle.Failures) throttle.Failures) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fail != nil {
		return c.fail
	}
	c.subject = next(c.subject)
	c.subjectW++
	return nil
}

func (c *fakeCounters) UpdateDevice(_ context.Context, next func(throttle.Failures) throttle.Failures) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fail != nil || !c.hasDevice {
		return false, c.fail
	}
	c.device = next(c.device)
	c.deviceW++
	return true, nil
}

// newThrottle returns a Throttle with the default options, failing the
// test on an error.
func newThrottle(t *testing.T) *throttle.Throttle {
	t.Helper()
	th, err := throttle.New(throttle.DefaultOptions())
	if err != nil {
		t.Fatalf("New(DefaultOptions()): %v", err)
	}
	return th
}

// waitsOf fails at now, over and over, through th on c, and returns the
// wait Check gives before each of n attempts.
func waitsOf(t *testing.T, th *throttle.Throttle, c throttle.Counters, now time.Time, n int) []time.Duration {
	t.Helper()
	waits := make([]time.Duration, 0, n)
	for range n {
		wait, admitted, err := th.Check(t.Context(), c, now)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if admitted != (wait == 0) {
			t.Fatalf("Check = %v, %t: a wait of 0 is admitted, and only that", wait, admitted)
		}
		waits = append(waits, wait)
		if err := th.Fail(t.Context(), c, now); err != nil {
			t.Fatalf("Fail: %v", err)
		}
	}
	return waits
}

// growing is the waits before each of the first 16 attempts that all
// fail at once, under SubjectPolicy: 6 free, then 2 s doubling to the cap.
var growing = []time.Duration{
	0, 0, 0, 0, 0, 0,
	2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 32 * time.Second, 64 * time.Second,
	128 * time.Second, 256 * time.Second, 5 * time.Minute, 5 * time.Minute,
}

func equalWaits(a, b []time.Duration) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestDefaultOptions(t *testing.T) {
	o := throttle.DefaultOptions()
	if o.Subject != throttle.SubjectPolicy() || o.Device != throttle.DevicePolicy() {
		t.Errorf("DefaultOptions() = %+v, want SubjectPolicy and DevicePolicy", o)
	}
}

// TestThrottleJudgesBySubject: with no device record, the subject's
// counter judges, by the subject's policy.
func TestThrottleJudgesBySubject(t *testing.T) {
	th := newThrottle(t)
	c := &fakeCounters{}
	if got := waitsOf(t, th, c, failedAt, len(growing)); !equalWaits(got, growing) {
		t.Errorf("the waits = %v, want %v", got, growing)
	}
	if c.subject.Count != len(growing) || !c.subject.Last.Equal(failedAt) || c.deviceW != 0 {
		t.Errorf("the subject's counter = %+v and %d device writes; want %d failures at %v and none", c.subject,
			c.deviceW, len(growing), failedAt)
	}
}

// TestThrottleJudgesByDevice: a device with a record for the subject is
// judged by its own counter, by the device's policy, however many
// failures the subject's counter holds, and its failures count there
// alone.
func TestThrottleJudgesByDevice(t *testing.T) {
	th := newThrottle(t)
	c := &fakeCounters{subject: throttle.Failures{Count: 50, Last: failedAt}, hasDevice: true}
	want := append([]time.Duration{0, 0, 0, 0, 0}, growing...)
	if got := waitsOf(t, th, c, failedAt, len(want)); !equalWaits(got, want) {
		t.Errorf("the device's waits = %v, want %v", got, want)
	}
	if c.subject.Count != 50 || c.subjectW != 0 || c.device.Count != len(want) {
		t.Errorf("the subject has %d failures (%d writes) and the device %d; want 50 (none) and %d", c.subject.Count,
			c.subjectW, c.device.Count, len(want))
	}
}

// TestEachCounterForgetsByItsPolicy: a failure counts on the counter
// that judges it as that counter's own policy says, so each forgets old
// failures after its own Memory.
func TestEachCounterForgetsByItsPolicy(t *testing.T) {
	th, err := throttle.New(throttle.Options{
		Subject: throttle.Policy{Free: 5, First: time.Second, Cap: time.Minute, Memory: time.Hour},
		Device:  throttle.Policy{Free: 5, First: time.Second, Cap: time.Minute, Memory: 24 * time.Hour},
	})
	if err != nil {
		t.Fatal(err)
	}
	twoHoursAgo := throttle.Failures{Count: 9, Last: failedAt.Add(-2 * time.Hour)}
	device := &fakeCounters{device: twoHoursAgo, hasDevice: true}
	subject := &fakeCounters{subject: twoHoursAgo}
	for _, c := range []*fakeCounters{device, subject} {
		if err := th.Fail(t.Context(), c, failedAt); err != nil {
			t.Fatal(err)
		}
	}
	if device.device.Count != 10 {
		t.Errorf("the device remembers failures for a day, so it has %d, want 10", device.device.Count)
	}
	if subject.subject.Count != 1 {
		t.Errorf("the subject forgets failures after an hour, so it has %d, want 1", subject.subject.Count)
	}
}

// TestThrottleWaitPasses: once its wait has passed, an attempt is admitted
// with the same failures, and the wait is what is left of it.
func TestThrottleWaitPasses(t *testing.T) {
	th := newThrottle(t)
	c := &fakeCounters{subject: throttle.Failures{Count: 6, Last: failedAt}}
	for _, step := range []struct {
		after time.Duration
		wait  time.Duration
	}{
		{0, 2 * time.Second},
		{500 * time.Millisecond, 1500 * time.Millisecond},
		{2 * time.Second, 0},
	} {
		wait, admitted, err := th.Check(t.Context(), c, failedAt.Add(step.after))
		if err != nil || wait != step.wait || admitted != (step.wait == 0) {
			t.Errorf("Check %v after the 6th failure = %v, %t, %v; want %v", step.after, wait, admitted, err, step.wait)
		}
	}
}

// TestSucceedResetsOnlyItsCounter: a success resets the counter that
// judged it, and leaves the other as it is.
func TestSucceedResetsOnlyItsCounter(t *testing.T) {
	th := newThrottle(t)
	stranger := throttle.Failures{Count: 40, Last: failedAt}
	c := &fakeCounters{subject: stranger, device: throttle.Failures{Count: 3, Last: failedAt}, hasDevice: true}
	if err := th.Succeed(t.Context(), c); err != nil {
		t.Fatalf("Succeed: %v", err)
	}
	if c.device != (throttle.Failures{}) || c.subject != stranger {
		t.Errorf("after a success judged by the device, the device has %+v and the subject %+v; want none and %+v",
			c.device, c.subject, stranger)
	}

	c = &fakeCounters{subject: stranger}
	if err := th.Succeed(t.Context(), c); err != nil {
		t.Fatalf("Succeed: %v", err)
	}
	if c.subject != (throttle.Failures{}) {
		t.Errorf("after a success judged by the subject, it has %+v, want none", c.subject)
	}
}

// TestCheckNeverWaits: a refused attempt is answered at once, with the
// time to wait; no method sleeps, so the bubble's clock never moves.
func TestCheckNeverWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		th := newThrottle(t)
		c := &fakeCounters{subject: throttle.Failures{Count: 1000, Last: time.Now()}}
		before := time.Now()
		wait, admitted, err := th.Check(t.Context(), c, before)
		if err != nil || admitted || wait != 5*time.Minute {
			t.Fatalf("Check = %v, %t, %v; want 5m0s, refused", wait, admitted, err)
		}
		if err := th.Fail(t.Context(), c, before); err != nil {
			t.Fatal(err)
		}
		if err := th.Succeed(t.Context(), c); err != nil {
			t.Fatal(err)
		}
		if after := time.Now(); !after.Equal(before) {
			t.Errorf("the clock moved %v while the throttle judged", after.Sub(before))
		}
	})
}

// TestThrottleReturnsCountersErrors: an error of the storage is returned,
// and decides nothing.
func TestThrottleReturnsCountersErrors(t *testing.T) {
	th := newThrottle(t)
	broken := errors.New("the storage is broken")
	for _, hasDevice := range []bool{false, true} {
		c := &fakeCounters{hasDevice: hasDevice, fail: broken}
		if _, admitted, err := th.Check(t.Context(), c, failedAt); !errors.Is(err, broken) || admitted {
			t.Errorf("Check with a broken storage = %t, %v; want refused, and its error", admitted, err)
		}
		if err := th.Fail(t.Context(), c, failedAt); !errors.Is(err, broken) {
			t.Errorf("Fail with a broken storage = %v, want its error", err)
		}
		if err := th.Succeed(t.Context(), c); !errors.Is(err, broken) {
			t.Errorf("Succeed with a broken storage = %v, want its error", err)
		}
	}
}

// TestThrottleRefusesMisuse: a Throttle New did not make, or no Counters,
// is an error from every method, never a judgement.
func TestThrottleRefusesMisuse(t *testing.T) {
	made := newThrottle(t)
	for _, c := range []struct {
		name     string
		th       *throttle.Throttle
		counters throttle.Counters
	}{
		{"a nil Throttle", nil, &fakeCounters{}},
		{"the zero Throttle", &throttle.Throttle{}, &fakeCounters{}},
		{"no Counters", made, nil},
	} {
		if _, admitted, err := c.th.Check(t.Context(), c.counters, failedAt); err == nil || admitted {
			t.Errorf("%s: Check = %t, %v; want refused, and an error", c.name, admitted, err)
		}
		if err := c.th.Fail(t.Context(), c.counters, failedAt); err == nil {
			t.Errorf("%s: Fail = nil, want an error", c.name)
		}
		if err := c.th.Succeed(t.Context(), c.counters); err == nil {
			t.Errorf("%s: Succeed = nil, want an error", c.name)
		}
	}
}

func TestNewRefuses(t *testing.T) {
	good := throttle.SubjectPolicy()
	for _, c := range []struct {
		name  string
		o     throttle.Options
		names []string
	}{
		{"the zero Options", throttle.Options{}, []string{"Subject.First", "Device.First", "Subject.Memory", "Device.Memory"}},
		{
			"Free below zero",
			throttle.Options{Subject: throttle.Policy{Free: -1, First: 1, Cap: 1, Memory: 1}, Device: good},
			[]string{"Subject.Free"},
		},
		{
			"a Cap below First",
			throttle.Options{Subject: good, Device: throttle.Policy{First: 2, Cap: 1, Memory: 1}},
			[]string{"Device.Cap"},
		},
	} {
		th, err := throttle.New(c.o)
		if th != nil || !errors.Is(err, throttle.ErrInvalid) {
			t.Errorf("%s: New = %v, %v; want nil and an error wrapping ErrInvalid", c.name, th, err)
			continue
		}
		for _, name := range c.names {
			if !strings.Contains(err.Error(), name) {
				t.Errorf("%s: New's error %q does not name %s", c.name, err, name)
			}
		}
	}
}
