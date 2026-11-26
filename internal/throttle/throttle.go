// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package throttle

import (
	"context"
	"errors"
	"time"
)

// Options are how a Throttle judges: Subject is the policy of a
// subject's own counter, and Device the policy of a device's counter for
// a subject the device has succeeded for. New refuses a policy with a
// field outside its range, the zero Policy among them. DefaultOptions
// returns SubjectPolicy and DevicePolicy.
type Options struct {
	Subject, Device Policy
}

// DefaultOptions returns the package's default options: SubjectPolicy
// and DevicePolicy.
func DefaultOptions() Options {
	return Options{Subject: SubjectPolicy(), Device: DevicePolicy()}
}

// Counters are the two counters one attempt is judged by, wherever its
// caller keeps them: the subject's own, and the device's, when the device
// the attempt came from has a record for the subject, as one that has
// succeeded for it before. The caller implements Counters on its storage,
// as a value bound to the attempt's subject and device, and to a
// transaction of its storage when it has one. Table's Counters keep
// subjects in memory, with no devices.
//
// Each method may do I/O, and takes ctx. The zero Failures is none: a
// subject or device with no failures stored has the zero Failures.
type Counters interface {
	// Subject returns the subject's failures.
	Subject(ctx context.Context) (Failures, error)
	// Device returns the device's failures for the subject, or false when
	// the device has no record for the subject.
	Device(ctx context.Context) (Failures, bool, error)
	// UpdateSubject stores next's result in place of the subject's
	// failures, as one step that no other update of the subject runs
	// within, so that no failure is lost to another at the same time.
	UpdateSubject(ctx context.Context, next func(Failures) Failures) error
	// UpdateDevice does the same for the device's failures, and returns
	// false, calling no next, when the device has no record for the
	// subject.
	UpdateDevice(ctx context.Context, next func(Failures) Failures) (bool, error)
}

// Throttle judges attempts by the failures before them, as its Options
// say: an attempt from a device with a record for the subject by the
// device's own counter, under Options.Device, and any other by the
// subject's, under Options.Subject. So a device that has succeeded for a
// subject before is not slowed by failures from anywhere else, and a
// success resets only the counter that judged it. Make one with New. It
// holds nothing but its options, so its methods are safe for concurrent
// use; the Counters each is given keep the failures.
//
// A Throttle never sleeps: an attempt refused is answered at once, with
// how long it has to wait. It reads no clock either: each method that
// needs the time takes it.
type Throttle struct {
	subject, device Policy
}

// New returns a Throttle that judges by o, or an error wrapping
// ErrInvalid, naming each field outside its range, when a policy's Free
// is below zero, its First or Memory not above zero, or its Cap below
// its First.
func New(o Options) (*Throttle, error) {
	errs := append(o.Subject.problems("Subject"), o.Device.problems("Device")...)
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &Throttle{subject: o.Subject, device: o.Device}, nil
}

// problems returns an error for each of p's fields outside its range, p
// being the field of Options named field.
func (p Policy) problems(field string) []error {
	const made = "throttle.New was given options whose"
	var errs []error
	if p.Free < 0 {
		errs = append(errs, invalid("%s %s.Free is %d, but it must be 0 or more", made, field, p.Free))
	}
	if p.First <= 0 {
		errs = append(errs, invalid("%s %s.First is %v, but it must be longer than 0", made, field, p.First))
	}
	if p.Cap < p.First {
		errs = append(errs, invalid("%s %s.Cap is %v, but it must be no shorter than %s.First, %v", made, field,
			p.Cap, field, p.First))
	}
	if p.Memory <= 0 {
		errs = append(errs, invalid("%s %s.Memory is %v, but it must be longer than 0", made, field, p.Memory))
	}
	return errs
}

// Check reports whether an attempt at now may be judged, by the counter
// that judges it, as c holds it: the device's when c has a record of the
// device, else the subject's. When it may not, retryAfter is how long is
// left of its wait. An error from c is returned, and admits nothing.
func (t *Throttle) Check(ctx context.Context, c Counters, now time.Time) (retryAfter time.Duration, admitted bool, err error) {
	if err := t.usable("Check", c); err != nil {
		return 0, false, err
	}
	f, onDevice, err := c.Device(ctx)
	if err != nil {
		return 0, false, err
	}
	p := t.device
	if !onDevice {
		p = t.subject
		if f, err = c.Subject(ctx); err != nil {
			return 0, false, err
		}
	}
	retryAfter, admitted = p.Admit(f, now)
	return retryAfter, admitted, nil
}

// Fail counts a failed attempt at now on the counter that judges it, as
// Check chooses it, and on that counter alone: the device's when c has a
// record of the device, else the subject's.
func (t *Throttle) Fail(ctx context.Context, c Counters, now time.Time) error {
	if err := t.usable("Fail", c); err != nil {
		return err
	}
	onDevice, err := c.UpdateDevice(ctx, func(f Failures) Failures { return t.device.Fail(f, now) })
	if err != nil || onDevice {
		return err
	}
	return c.UpdateSubject(ctx, func(f Failures) Failures { return t.subject.Fail(f, now) })
}

// Succeed resets the counter that judges an attempt that succeeded, as
// Check chooses it, to the zero Failures, and leaves the other as it is:
// so a success from a device with a record resets the device's counter
// alone, and the failures others caused the subject still count against
// them.
func (t *Throttle) Succeed(ctx context.Context, c Counters) error {
	if err := t.usable("Succeed", c); err != nil {
		return err
	}
	reset := func(Failures) Failures { return Failures{} }
	onDevice, err := c.UpdateDevice(ctx, reset)
	if err != nil || onDevice {
		return err
	}
	return c.UpdateSubject(ctx, reset)
}

// usable returns an error, naming method, unless New made t and c is
// Counters: a Throttle New made has a subject policy whose First is above
// zero.
func (t *Throttle) usable(method string, c Counters) error {
	if t == nil || t.subject.First <= 0 {
		return misused("throttle.Throttle.%s was called on a Throttle that throttle.New did not make", method)
	}
	if c == nil {
		return misused("throttle.Throttle.%s was given no Counters", method)
	}
	return nil
}
