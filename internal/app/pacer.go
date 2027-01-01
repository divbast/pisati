// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/pisati-platform/pisati/internal/config"
)

// Priority is which messages a Pacer serves first. The zero Priority is
// unspecified, and Take refuses it.
type Priority uint8

// The priorities, the first served first.
const (
	// PriorityAccount is account and blog mail to one address: a reset
	// link or a security notice, which a reader waits for.
	PriorityAccount Priority = iota + 1
	// PriorityBulk is mail sent to many in chunks: newsletters and admin
	// messages.
	PriorityBulk
)

// burstShare is the share of a minute's budget a Pacer lets go at once.
const burstShare = 10

// Pacer holds the site's one budget of messages a minute, smtp.rate,
// spread evenly: a message every minute's rate-th part, with a burst of a
// tenth of a minute's budget, at least one, let through at once after a
// quiet spell. A waiter of PriorityAccount is always served before any of
// PriorityBulk; waiters of one priority are served in the order they
// came. Its methods are safe for concurrent use.
type Pacer struct {
	clock func() time.Time
	every time.Duration
	// slack is how far ahead of now the budget may be spent: the burst,
	// less the message being sent.
	slack time.Duration

	mu sync.Mutex
	// tat is when the budget spent so far is earned back: a message may
	// go once now is no earlier than tat less slack.
	tat     time.Time
	waiting []*paced
	// changed is closed, and replaced, whenever the waiters change, so
	// that each waiter looks again at whether it is served next.
	changed chan struct{}
}

// paced is one waiter of a Pacer.
type paced struct {
	p Priority
}

// NewPacer returns a Pacer of perMinute messages a minute, from 1 to
// config.MaxSMTPRate, reading the time with clock; or an error for a rate
// outside that range or a nil clock.
func NewPacer(perMinute int, clock func() time.Time) (*Pacer, error) {
	var errs []error
	if perMinute < 1 || perMinute > config.MaxSMTPRate {
		errs = append(errs, fmt.Errorf("app.NewPacer was given a rate of %d messages a minute, but it must be from 1 to "+
			"%d, %s", perMinute, config.MaxSMTPRate, bug))
	}
	if clock == nil {
		errs = append(errs, errors.New("app.NewPacer was given no clock, "+bug))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	every := time.Minute / time.Duration(perMinute)
	burst := max(1, perMinute/burstShare)
	return &Pacer{clock: clock, every: every, slack: time.Duration(burst-1) * every, changed: make(chan struct{})}, nil
}

// Take waits until the budget lets one message of priority p go, and
// spends it. It returns ctx's error, spending nothing, when ctx ends
// first, and an error for an unspecified priority.
func (pc *Pacer) Take(ctx context.Context, p Priority) error {
	if p != PriorityAccount && p != PriorityBulk {
		return fmt.Errorf("app.Pacer.Take was given the priority %d, which is none, %s", p, bug)
	}
	w := &paced{p: p}
	pc.mu.Lock()
	pc.waiting = append(pc.waiting, w)
	pc.change()
	for {
		// wait stays 0, no time limit, for a waiter that is not next.
		var wait time.Duration
		if pc.next() == w {
			now := pc.clock()
			from := pc.tat
			if from.Before(now) {
				from = now
			}
			wait = from.Add(-pc.slack).Sub(now)
			if wait <= 0 {
				pc.tat = from.Add(pc.every)
				pc.remove(w)
				pc.mu.Unlock()
				return nil
			}
		}
		changed := pc.changed
		pc.mu.Unlock()
		if err := pc.sleep(ctx, wait, changed); err != nil {
			pc.mu.Lock()
			pc.remove(w)
			pc.mu.Unlock()
			return err
		}
		pc.mu.Lock()
	}
}

// sleep waits until changed closes, or wait has passed, when it is not 0;
// it returns ctx's error when ctx ends first.
func (pc *Pacer) sleep(ctx context.Context, wait time.Duration, changed <-chan struct{}) error {
	var tick <-chan time.Time
	if wait != 0 {
		t := time.NewTimer(wait)
		defer t.Stop()
		tick = t.C
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-changed:
	case <-tick:
	}
	return nil
}

// next returns the waiter served next: the first of PriorityAccount, or
// else the first of all. pc.mu is held.
func (pc *Pacer) next() *paced {
	for _, w := range pc.waiting {
		if w.p == PriorityAccount {
			return w
		}
	}
	if len(pc.waiting) == 0 {
		return nil
	}
	return pc.waiting[0]
}

// remove takes w from the waiters, and tells the others. pc.mu is held.
func (pc *Pacer) remove(w *paced) {
	for i, x := range pc.waiting {
		if x == w {
			pc.waiting = append(pc.waiting[:i], pc.waiting[i+1:]...)
			break
		}
	}
	pc.change()
}

// change tells every waiter that the waiters changed. pc.mu is held.
func (pc *Pacer) change() {
	close(pc.changed)
	pc.changed = make(chan struct{})
}
