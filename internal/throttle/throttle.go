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
// subject or device with no failures stored has the zero Failures. An
// update whose next returns the failures it was given changes nothing,
// and need not write.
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
// subject before is not slowed by failures from anywhere else; a success
// that the device's counter judged resets it, and a success never resets
// the subject's. A device whose failures reach Options.Device's Distrust
// is trusted no longer: its record judges nothing, and its attempts are
// the subject's counter's, as OWASP's device-cookie protocol proposes for
// a device cookie after ten times as many failures as it may make before
// it waits, as DevicePolicy's 100 is. Make one with New. It holds nothing
// but its options, so its methods are safe for concurrent use; the
// Counters each is given keep the failures.
//
// A Throttle never sleeps: an attempt refused is answered at once, with
// how long it has to wait. It reads no clock either: each method that
// needs the time takes it.
type Throttle struct {
	subject, device Policy
}

// New returns a Throttle that judges by o, or an error wrapping
// ErrInvalid, naming each field outside its range, when a policy's Free
// is below zero, its First or Memory not above zero, its Cap below its
// First, or its Distrust below zero, or when the subject's policy has a
// Distrust at all: a subject is never distrusted, so that none is refused
// for good.
func New(o Options) (*Throttle, error) {
	errs := append(o.Subject.problems("Subject"), o.Device.problems("Device")...)
	if o.Subject.Distrust != 0 {
		errs = append(errs, invalid("throttle.New was given options whose Subject.Distrust is %d, but it must be 0: "+
			"Distrust is a device's policy's alone, and a subject is never distrusted", o.Subject.Distrust))
	}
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
	if p.Distrust < 0 {
		errs = append(errs, invalid("%s %s.Distrust is %d, but it must be 0 or more", made, field, p.Distrust))
	}
	return errs
}

// distrusts reports whether f, a device's failures, have reached p's
// Distrust, however long ago the last was.
func (p Policy) distrusts(f Failures) bool {
	return p.Distrust > 0 && f.Count >= p.Distrust
}

// Check reports whether an attempt at now may be judged, by the counter
// that judges it, as c holds it: the device's when c has a record of the
// device that its policy still trusts, else the subject's. When it may
// not, retryAfter is how long is left of its wait. An error from c is
// returned, and admits nothing.
func (t *Throttle) Check(ctx context.Context, c Counters, now time.Time) (retryAfter time.Duration, admitted bool, err error) {
	if err := t.usable("Check", c); err != nil {
		return 0, false, err
	}
	f, onDevice, err := c.Device(ctx)
	if err != nil {
		return 0, false, err
	}
	p := t.device
	if onDevice && p.distrusts(f) {
		onDevice = false
	}
	if !onDevice {
		p = t.subject
		if f, err = c.Subject(ctx); err != nil {
			return 0, false, err
		}
	}
	retryAfter, admitted = p.Admit(f, now)
	return retryAfter, admitted, nil
}

// Outcome is what an attempt came to, as Record records it. The zero
// Outcome is none, which Record refuses.
type Outcome uint8

// The outcomes.
const (
	// Failed is an attempt that failed: it counts one failure on the
	// counter that judges it.
	Failed Outcome = iota + 1
	// Passed is an attempt that was right, but that its caller does not
	// count as done, as a first factor that a second one follows: it
	// counts nothing and resets nothing.
	Passed
	// Succeeded is an attempt that succeeded: when the device's own
	// counter judges it, it resets that counter; when the subject's does,
	// it resets nothing. A success never resets a subject's counter, which
	// forgets its failures only as its policy's Memory passes, so that no
	// success, the subject's own owner's included, ends the wait of others
	// guessing at the subject, as OWASP's device-cookie protocol has it.
	Succeeded
)

// Record records o, what an attempt at now came to, on the counter that
// judges it, as Check chooses it, and judges the attempt again against
// that counter as it stands then, in the same update. When the counter
// still admits the attempt, Failed counts a failure on it and Succeeded
// resets it when it is the device's, as Succeeded says, and Record
// reports it admitted. When the counter no longer
// admits it, Record records nothing and returns the wait, and the caller
// answers the attempt as Check's refusal, whatever its own outcome, a
// right secret included.
//
// Judging again is what keeps attempts sent together within the bound.
// Each passes Check before any of their failures is counted, so Check
// alone would let every one of them be judged. Recorded one at a time,
// each against the counter as the others left it, no more are admitted
// than the counter allows, and the rest learn nothing. A caller checks
// with Check before the costly part of judging an attempt, such as
// hashing a password, so that an attempt the counter already refuses
// costs nothing, and records with Record after it.
//
// For the judgement and the record to be one step, each update of c is
// one, as Counters requires; when c keeps both counters in one store, the
// caller runs Record in one transaction of it. An outcome that is none of
// the constants is a bug, and an error that records nothing.
func (t *Throttle) Record(ctx context.Context, c Counters, o Outcome, now time.Time) (retryAfter time.Duration, admitted bool, err error) {
	if err := t.usable("Record", c); err != nil {
		return 0, false, err
	}
	if o < Failed || o > Succeeded {
		return 0, false, misused("throttle.Throttle.Record was given the outcome %d, which is none of the outcomes", o)
	}
	// judged judges an attempt by p, and records o: success is what a
	// success leaves of the counter's failures.
	judged := func(p Policy, success func(Failures) Failures) func(Failures) Failures {
		return func(f Failures) Failures {
			if retryAfter, admitted = p.Admit(f, now); !admitted {
				return f
			}
			switch o {
			case Failed:
				return p.Fail(f, now)
			case Succeeded:
				return success(f)
			case Passed:
			}
			return f
		}
	}
	reset := func(Failures) Failures { return Failures{} }
	kept := func(f Failures) Failures { return f }
	// A device the device's policy distrusts is left as it is, and
	// marked, for the subject's counter to judge, as Check does: distrust
	// is tested here alone, never on the subject's counter.
	distrusted := false
	byDevice := judged(t.device, reset)
	onDevice, err := c.UpdateDevice(ctx, func(f Failures) Failures {
		if t.device.distrusts(f) {
			distrusted = true
			return f
		}
		return byDevice(f)
	})
	if err != nil {
		return 0, false, err
	}
	if !onDevice || distrusted {
		if err := c.UpdateSubject(ctx, judged(t.subject, kept)); err != nil {
			return 0, false, err
		}
	}
	return retryAfter, admitted, nil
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
