// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package jobs

import (
	"context"
	"log/slog"
	"sync/atomic"

	"github.com/ncruces/go-sqlite3"
)

// riverLevel is the lowest level of River's own records that reach
// Pisati's log. River logs each job's progress at Info and below, and
// what an operator needs to know at warning level and above: a stop that
// cut tries off, a try that seems stuck, a panic.
const riverLevel = slog.LevelWarn

// fromRiver is the slog.Handler River logs through: it passes River's
// records at riverLevel and above to inner, and drops the rest.
//
// It drops too, once stopping is set, a record whose error is SQLite's
// for a query its context interrupted. River ends the contexts of its
// services as it stops, and SQLite's driver then returns that error,
// which wraps no context error. One of River's services, the elector,
// tells a stop from a failure by the context error alone, and so would
// log an error for each query it had running when Pisati stopped.
type fromRiver struct {
	inner    slog.Handler
	stopping *atomic.Bool
}

func (h fromRiver) Enabled(ctx context.Context, level slog.Level) bool {
	return level >= riverLevel && h.inner.Enabled(ctx, level)
}

func (h fromRiver) Handle(ctx context.Context, r slog.Record) error {
	if r.Level < riverLevel || h.stopping.Load() && interrupted(r) {
		return nil
	}
	return h.inner.Handle(ctx, r)
}

// interrupted reports whether one of r's attributes is SQLite's error for
// a query its context interrupted, as River writes an error: its message.
func interrupted(r slog.Record) bool {
	found := false
	r.Attrs(func(a slog.Attr) bool {
		found = a.Value.Kind() == slog.KindString && a.Value.String() == sqlite3.INTERRUPT.Error()
		return !found
	})
	return found
}

func (h fromRiver) WithAttrs(attrs []slog.Attr) slog.Handler {
	return fromRiver{inner: h.inner.WithAttrs(attrs), stopping: h.stopping}
}

func (h fromRiver) WithGroup(name string) slog.Handler {
	return fromRiver{inner: h.inner.WithGroup(name), stopping: h.stopping}
}
