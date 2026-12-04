// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"errors"
	"sync"
)

// errDrawAbandoned is what the callers waiting on a draw get when the
// draw ended with neither a render nor an error, which is a bug.
var errDrawAbandoned = errors.New("a render being drawn again ended with nothing, " + bug)

// onceFor is the gate a reader's request draws a stale render again
// through: one caller at a time draws a revision, and the callers that
// ask for it meanwhile wait for that draw and share what it made, rather
// than draw it each. Its zero value is not ready: newOnceFor makes one.
type onceFor struct {
	mu sync.Mutex
	// calls holds the draw running for each revision, by its ID, until
	// it ends.
	calls map[int64]*drawCall
}

// drawCall is one draw of a revision: done is closed once drawn and err
// are set.
type drawCall struct {
	done  chan struct{}
	drawn drawnRender
	err   error
}

// newOnceFor returns a gate with no draw running.
func newOnceFor() *onceFor {
	return &onceFor{calls: map[int64]*drawCall{}}
}

// do returns what draw makes of the revision key: drawn by this caller,
// at once, when no other caller draws key now; otherwise by the caller
// drawing it, once that draw ends. A wait ends early when ctx ends, with
// ctx's error, and the draw goes on for the others. A draw that ends with
// no answer, as a panic does, gives the callers waiting on it an error.
func (o *onceFor) do(ctx context.Context, key int64, draw func() (drawnRender, error)) (drawnRender, error) {
	o.mu.Lock()
	if c, ok := o.calls[key]; ok {
		o.mu.Unlock()
		select {
		case <-c.done:
			return c.drawn, c.err
		case <-ctx.Done():
			return drawnRender{}, ctx.Err()
		}
	}
	c := &drawCall{done: make(chan struct{}), err: errDrawAbandoned}
	o.calls[key] = c
	o.mu.Unlock()
	defer func() {
		o.mu.Lock()
		delete(o.calls, key)
		o.mu.Unlock()
		close(c.done)
	}()
	c.drawn, c.err = draw()
	return c.drawn, c.err
}
