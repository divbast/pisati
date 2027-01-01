// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package throttle_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pisati-platform/pisati/internal/throttle"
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
	// An update that changes nothing writes nothing, as Counters allows.
	if f := next(c.subject); f != c.subject {
		c.subject = f
		c.subjectW++
	}
	return nil
}

func (c *fakeCounters) UpdateDevice(_ context.Context, next func(throttle.Failures) throttle.Failures) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fail != nil || !c.hasDevice {
		return false, c.fail
	}
	if f := next(c.device); f != c.device {
		c.device = f
		c.deviceW++
	}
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

// waitsOf makes n failed attempts through th on c, from now on: each
// asks Check, waits out what it is told to, and fails, as Record records
// it. It returns the wait Check gives before each, and the time after the
// last.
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
		now = now.Add(wait)
		if _, admitted, err := th.Record(t.Context(), c, throttle.Failed, now); err != nil || !admitted {
			t.Fatalf("Record once the wait passed = %t, %v; want it counted", admitted, err)
		}
	}
	return waits
}

// growing is the waits before each of the first 16 failed attempts,
// each made once the one before it may be, under SubjectPolicy: 6 free,
// then 2 s doubling to the cap.
var growing = []time.Duration{
	0, 0, 0, 0, 0, 0,
	2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 32 * time.Second, 64 * time.Second,
	128 * time.Second, 256 * time.Second, 5 * time.Minute, 5 * time.Minute,
}

// record records o at now through th on c, failing the test on an error,
// and returns what Record reports.
func record(t *testing.T, th *throttle.Throttle, c throttle.Counters, o throttle.Outcome, now time.Time) (time.Duration, bool) {
	t.Helper()
	wait, admitted, err := th.Record(t.Context(), c, o, now)
	if err != nil {
		t.Fatalf("Record(%d): %v", o, err)
	}
	return wait, admitted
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
	if got := waitsOf(t, th, c, failedAt, len(growing)); !slices.Equal(got, growing) {
		t.Errorf("the waits = %v, want %v", got, growing)
	}
	if c.subject.Count != len(growing) || c.deviceW != 0 {
		t.Errorf("the subject's counter = %+v and %d device writes; want %d failures and none", c.subject,
			c.deviceW, len(growing))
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
	if got := waitsOf(t, th, c, failedAt, len(want)); !slices.Equal(got, want) {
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
		record(t, th, c, throttle.Failed, failedAt)
	}
	if device.device.Count != 10 {
		t.Errorf("the device remembers failures for a day, so it has %d, want 10", device.device.Count)
	}
	if subject.subject.Count != 1 {
		t.Errorf("the subject forgets failures after an hour, so it has %d, want 1", subject.subject.Count)
	}
}

// TestDeviceDistrusted: a device whose failures have reached its
// policy's Distrust, 100 by default, is judged as one with no record: by
// the subject's counter, which then counts its failures. Its failures are
// not forgotten for this: it stays distrusted until its record goes.
func TestDeviceDistrusted(t *testing.T) {
	th := newThrottle(t)
	for _, c := range []struct {
		name     string
		device   throttle.Failures
		onDevice bool
	}{
		{"99 failures", throttle.Failures{Count: 99, Last: failedAt}, true},
		{"100 failures", throttle.Failures{Count: 100, Last: failedAt}, false},
		{"100 failures, the last two days ago", throttle.Failures{Count: 100, Last: failedAt.Add(-48 * time.Hour)}, false},
	} {
		f := &fakeCounters{device: c.device, hasDevice: true}
		// Judged by the device, 99 failures wait the cap; judged by the
		// subject, which has none, nothing.
		wait, admitted, err := th.Check(t.Context(), f, failedAt)
		if err != nil || admitted == c.onDevice || (c.onDevice && wait != 5*time.Minute) {
			t.Errorf("%s: Check = %v, %t, %v; judged by the device %t wanted", c.name, wait, admitted, err, c.onDevice)
		}
		if c.onDevice {
			continue
		}
		record(t, th, f, throttle.Failed, failedAt)
		if f.subject.Count != 1 || f.device != c.device || f.deviceW != 0 {
			t.Errorf("%s: a failure counted the subject %d and the device %+v (%d writes); want the subject's alone",
				c.name, f.subject.Count, f.device, f.deviceW)
		}
		record(t, th, f, throttle.Succeeded, failedAt)
		if f.device != c.device {
			t.Errorf("%s: a success the subject judged reset the distrusted device to %+v", c.name, f.device)
		}
	}
}

// TestSubjectNeverDistrusted: Distrust is a device's alone: a subject
// with as many failures as the device's Distrust, or more, is judged by
// its wait, and Record judges it as Check does, so it is never refused
// for good.
func TestSubjectNeverDistrusted(t *testing.T) {
	th := newThrottle(t)
	// 150 failures, the last an hour ago: the 5-minute cap has passed.
	c := &fakeCounters{subject: throttle.Failures{Count: 150, Last: failedAt.Add(-time.Hour)}}
	if _, admitted, err := th.Check(t.Context(), c, failedAt); err != nil || !admitted {
		t.Fatalf("Check = %t, %v; want admitted, its wait over", admitted, err)
	}
	if wait, admitted := record(t, th, c, throttle.Failed, failedAt); !admitted || wait != 0 || c.subject.Count != 151 {
		t.Errorf("Record = %v, %t, leaving %d failures; want admitted, as Check, and 151", wait, admitted, c.subject.Count)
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

// TestSucceedResetsOnlyItsCounter: a success resets the device's counter
// that judged it, and leaves the subject's as it is; a success judged by
// the subject's counter resets nothing.
func TestSucceedResetsOnlyItsCounter(t *testing.T) {
	th := newThrottle(t)
	stranger := throttle.Failures{Count: 40, Last: failedAt}
	c := &fakeCounters{subject: stranger, device: throttle.Failures{Count: 3, Last: failedAt}, hasDevice: true}
	if _, admitted := record(t, th, c, throttle.Succeeded, failedAt); !admitted {
		t.Fatal("a success the device's counter admits was not admitted")
	}
	if c.device != (throttle.Failures{}) || c.subject != stranger {
		t.Errorf("after a success judged by the device, the device has %+v and the subject %+v; want none and %+v",
			c.device, c.subject, stranger)
	}

	three := throttle.Failures{Count: 3, Last: failedAt}
	c = &fakeCounters{subject: three}
	if _, admitted := record(t, th, c, throttle.Succeeded, failedAt); !admitted {
		t.Fatal("a success the subject's counter admits was not admitted")
	}
	if c.subject != three {
		t.Errorf("after a success judged by the subject, it has %+v, want %+v, as before", c.subject, three)
	}
}

// TestRecordJudgesAgain: Record judges each outcome against the counter
// as it stands when it is recorded, and records it only when that
// counter admits it, however the attempt came out.
func TestRecordJudgesAgain(t *testing.T) {
	th := newThrottle(t)
	// free is how many failures each counter's policy has free: after
	// free+1 failures, the last 3 s ago, one more attempt may be judged,
	// and after free+2 at once the next waits 4 s.
	for _, counter := range []struct {
		name string
		free int
		make func(f throttle.Failures) *fakeCounters
		of   func(c *fakeCounters) throttle.Failures
	}{
		{
			"the subject", 5, func(f throttle.Failures) *fakeCounters { return &fakeCounters{subject: f} },
			func(c *fakeCounters) throttle.Failures { return c.subject },
		},
		{"a device", 10, func(f throttle.Failures) *fakeCounters {
			return &fakeCounters{subject: throttle.Failures{Count: 99, Last: failedAt}, device: f, hasDevice: true}
		}, func(c *fakeCounters) throttle.Failures { return c.device }},
	} {
		admits := throttle.Failures{Count: counter.free + 1, Last: failedAt.Add(-3 * time.Second)}
		refuses := throttle.Failures{Count: counter.free + 2, Last: failedAt}
		for _, c := range []struct {
			name     string
			o        throttle.Outcome
			before   throttle.Failures
			admitted bool
			after    int
		}{
			{"a failure admitted", throttle.Failed, admits, true, counter.free + 2},
			{"a failure refused", throttle.Failed, refuses, false, counter.free + 2},
			{"a pass admitted", throttle.Passed, admits, true, counter.free + 1},
			{"a pass refused", throttle.Passed, refuses, false, counter.free + 2},
			{"a success admitted", throttle.Succeeded, admits, true, map[int]int{5: 6, 10: 0}[counter.free]},
			{"a success refused", throttle.Succeeded, refuses, false, counter.free + 2},
		} {
			f := counter.make(c.before)
			wait, admitted := record(t, th, f, c.o, failedAt)
			want := time.Duration(0)
			if !c.admitted {
				want = 4 * time.Second
			}
			if wait != want || admitted != c.admitted || counter.of(f).Count != c.after {
				t.Errorf("%s, %s: Record = %v, %t, leaving %d failures; want %v, %t, %d", counter.name, c.name, wait,
					admitted, counter.of(f).Count, want, c.admitted, c.after)
			}
			if counter.free == 10 && f.subject.Count != 99 {
				t.Errorf("%s, %s: the subject's counter changed to %d", counter.name, c.name, f.subject.Count)
			}
		}
	}
}

// TestRecordBoundsAttemptsSentTogether: attempts that all passed Check
// before any was recorded are admitted, as Record judges them again, no
// more often than one at a time would be: of 16 failures at a counter
// that admits one more, one counts, and the rest are refused.
func TestRecordBoundsAttemptsSentTogether(t *testing.T) {
	th := newThrottle(t)
	tb := newTable(t, 4)
	for name, c := range map[string]throttle.Counters{
		"a caller's storage": &fakeCounters{subject: throttle.Failures{Count: 6, Last: failedAt.Add(-3 * time.Second)}},
		"the table":          tb.Counters("someone"),
	} {
		if name == "the table" {
			for i := range 6 {
				record(t, th, c, throttle.Failed, failedAt.Add(time.Duration(i-1000)*time.Second))
			}
		}
		const n = 16
		for range n {
			if _, admitted, err := th.Check(t.Context(), c, failedAt); err != nil || !admitted {
				t.Fatalf("%s: Check before any record = %t, %v; want each admitted", name, admitted, err)
			}
		}
		var wg sync.WaitGroup
		var mu sync.Mutex
		admitted, refused := 0, 0
		for range n {
			wg.Go(func() {
				wait, ok, err := th.Record(t.Context(), c, throttle.Failed, failedAt)
				mu.Lock()
				defer mu.Unlock()
				switch {
				case err != nil:
					t.Error(err)
				case ok:
					admitted++
				case wait == 4*time.Second:
					refused++
				default:
					t.Errorf("%s: a refusal with the wait %v, want 4s", name, wait)
				}
			})
		}
		wg.Wait()
		f, err := c.Subject(t.Context())
		if admitted != 1 || refused != n-1 || err != nil || f.Count != 7 {
			t.Errorf("%s: of %d failures together, %d counted and %d refused, leaving %d failures (%v); want 1, %d and 7",
				name, n, admitted, refused, f.Count, err, n-1)
		}
	}
}

// TestRecordRefusesNoOutcome: an outcome that is none of the constants is
// a bug, and records nothing.
func TestRecordRefusesNoOutcome(t *testing.T) {
	th := newThrottle(t)
	for _, o := range []throttle.Outcome{0, throttle.Succeeded + 1} {
		c := &fakeCounters{subject: throttle.Failures{Count: 3, Last: failedAt}}
		if _, admitted, err := th.Record(t.Context(), c, o, failedAt); err == nil || admitted || c.subjectW != 0 {
			t.Errorf("Record(%d) = %t, %v, with %d writes; want an error and nothing written", o, admitted, err, c.subjectW)
		}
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
		for _, o := range []throttle.Outcome{throttle.Failed, throttle.Passed, throttle.Succeeded} {
			if _, _, err := th.Record(t.Context(), c, o, before); err != nil {
				t.Fatal(err)
			}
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
		if _, admitted, err := th.Record(t.Context(), c, throttle.Failed, failedAt); !errors.Is(err, broken) || admitted {
			t.Errorf("Record with a broken storage = %t, %v; want refused, and its error", admitted, err)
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
		if _, admitted, err := c.th.Record(t.Context(), c.counters, throttle.Failed, failedAt); err == nil || admitted {
			t.Errorf("%s: Record = %t, %v; want refused, and an error", c.name, admitted, err)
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
		{
			"Distrust below zero",
			throttle.Options{Subject: good, Device: throttle.Policy{First: 1, Cap: 1, Memory: 1, Distrust: -1}},
			[]string{"Device.Distrust"},
		},
		{
			"a subject's Distrust",
			throttle.Options{Subject: throttle.Policy{First: 1, Cap: 1, Memory: 1, Distrust: 3}, Device: good},
			[]string{"Subject.Distrust is 3"},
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
