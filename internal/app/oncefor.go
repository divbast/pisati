// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

// errDrawAbandoned is what the callers waiting on a draw get when the
// draw ended with neither an answer nor an error, as a panic ends one,
// which is a bug.
var errDrawAbandoned = errors.New("a draw of a stale render ended with nothing, " + bug)

// errDrawsClosed is what a caller gets once the draws' group is closed:
// no draw starts for it.
var errDrawsClosed = errors.New("stale renders are no longer drawn, as Pisati is stopping")

// draws is the group every draw a Reading starts runs in: each runs on a
// goroutine of its own, which the group owns, so that it can outlive the
// request that started it and still be waited for. Close stops it taking
// more.
type draws struct {
	mu     sync.Mutex
	closed bool
	wg     sync.WaitGroup
}

// start runs f on a goroutine of the group, and reports false, running
// nothing, once the group is closed.
func (d *draws) start(f func()) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return false
	}
	d.wg.Go(f)
	return true
}

// close stops the group starting draws, and waits until each one running
// ends, or ctx does, with ctx's error. The goroutine that waits ends with
// the last draw, each bounded by the renderer's own limits.
func (d *draws) close(ctx context.Context) error {
	d.mu.Lock()
	d.closed = true
	d.mu.Unlock()
	done := make(chan struct{})
	go func() {
		d.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// onceFor is a gate a reader's request draws something stale again
// through, one T for each key: the first caller for a key starts its
// draw, in the group, and the callers that ask for the key meanwhile wait
// for that draw and share what it made, rather than draw it each. Its
// zero value is not ready: newOnceFor makes one.
type onceFor[T any] struct {
	group *draws
	mu    sync.Mutex
	// calls holds the draw running for each key until it ends.
	calls map[int64]*drawCall[T]
}

// drawCall is one draw: done is closed once val and err are set.
type drawCall[T any] struct {
	done chan struct{}
	val  T
	err  error
}

// newOnceFor returns a gate with no draw running, whose draws run in
// group.
func newOnceFor[T any](group *draws) *onceFor[T] {
	return &onceFor[T]{group: group, calls: map[int64]*drawCall[T]{}}
}

// do returns what draw makes for key: started now, when no draw of key
// runs, else the one running. Every caller, the one that started it too,
// waits until the draw ends or limit does, which answers limit's error
// while the draw goes on and keeps what it makes for the callers after.
// Once the group is closed, a key with no draw running is errDrawsClosed.
func (o *onceFor[T]) do(limit context.Context, key int64, draw func() (T, error)) (T, error) {
	var zero T
	o.mu.Lock()
	c, ok := o.calls[key]
	if !ok {
		c = &drawCall[T]{done: make(chan struct{}), err: errDrawAbandoned}
		// The call is in calls before its draw can end and take it out.
		o.calls[key] = c
		if !o.group.start(func() { o.run(key, c, draw) }) {
			delete(o.calls, key)
			o.mu.Unlock()
			return zero, errDrawsClosed
		}
	}
	o.mu.Unlock()
	select {
	case <-c.done:
		return c.val, c.err
	case <-limit.Done():
		return zero, limit.Err()
	}
}

// run draws c for key, on the group's goroutine, and ends it: a panic,
// a bug, is recovered here, at the top of the goroutine, and given to
// the callers as an error.
func (o *onceFor[T]) run(key int64, c *drawCall[T], draw func() (T, error)) {
	defer func() {
		if p := recover(); p != nil {
			c.err = fmt.Errorf("%w: %v", errDrawAbandoned, p)
		}
		o.mu.Lock()
		delete(o.calls, key)
		o.mu.Unlock()
		close(c.done)
	}()
	c.val, c.err = draw()
}
