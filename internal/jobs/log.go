// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"strings"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"github.com/ncruces/go-sqlite3"
)

// riverLevel is the lowest level of River's own records that reach
// Pisati's log. River logs each job's progress at Info and below, and
// what an operator needs to know at warning level and above: a stop that
// cut tries off, a try that seems stuck, a panic.
const riverLevel = slog.LevelWarn

// fromRiver is the slog.Handler River logs through: it passes River's
// records at riverLevel and above to inner, and drops the rest, and two
// more.
//
// It drops River's record of a worker's panic, which gives the panic's
// value as it is: a value that may hold the job's data. The error handler
// logs Pisati's own record of the panic in its place.
//
// It drops too, once stopping is set, the elector's record of a failed
// re-election whose error is SQLite's for a query its context interrupted,
// as it is or wrapped by another, as when the interrupt cuts off the
// pragmas a new connection runs first.
// River ends the contexts of its services as it stops, and SQLite's driver
// then returns that error, which wraps no context error. The elector tells
// a stop from a failure by the context error alone, and so would log an
// error for each re-election it had running when Pisati stopped.
type fromRiver struct {
	inner    slog.Handler
	stopping *atomic.Bool
}

// The ends of the messages of the two records of River's that fromRiver
// drops: each starts with the name of the River service that logs it.
const (
	riverPanicked    = ": panic recovery; possible bug with Worker"
	riverReelectFail = ": Error attempting reelection"
)

func (h fromRiver) Enabled(ctx context.Context, level slog.Level) bool {
	return level >= riverLevel && h.inner.Enabled(ctx, level)
}

func (h fromRiver) Handle(ctx context.Context, r slog.Record) error {
	switch {
	case r.Level < riverLevel,
		strings.HasSuffix(r.Message, riverPanicked),
		h.stopping.Load() && strings.HasSuffix(r.Message, riverReelectFail) && interrupted(r):
		return nil
	}
	return h.inner.Handle(ctx, r)
}

// interrupted reports whether one of r's attributes is SQLite's error for
// a query its context interrupted, as isInterrupt reads one.
func interrupted(r slog.Record) bool {
	found := false
	r.Attrs(func(a slog.Attr) bool {
		found = isInterrupt(a.Value)
		return !found
	})
	return found
}

// isInterrupt reports whether v is SQLite's error for a query its context
// interrupted, or wraps it. River writes an error as its message, which is
// then the interrupt's, or ends with it after ": ", as the message of an
// error that wraps another ends with the other's. An error value is read
// through its chain.
func isInterrupt(v slog.Value) bool {
	if v.Kind() == slog.KindString {
		s, interrupt := v.String(), sqlite3.INTERRUPT.Error()
		return s == interrupt || strings.HasSuffix(s, ": "+interrupt)
	}
	err, ok := v.Any().(error)
	return ok && errors.Is(err, sqlite3.INTERRUPT)
}

func (h fromRiver) WithAttrs(attrs []slog.Attr) slog.Handler {
	return fromRiver{inner: h.inner.WithAttrs(attrs), stopping: h.stopping}
}

func (h fromRiver) WithGroup(name string) slog.Handler {
	return fromRiver{inner: h.inner.WithGroup(name), stopping: h.stopping}
}

// maxLoggedError bounds the error a record gives, in bytes.
const maxLoggedError = 1 << 10

// loggedError returns msg, an error's message, as a record gives it: a
// sentence, as sentence makes it, cut to at most 1 KiB at the start of a
// character, so that valid UTF-8 stays valid, and ending with its full
// stop still.
func loggedError(msg string) string {
	msg = sentence(msg)
	if len(msg) > maxLoggedError {
		cut := maxLoggedError - len(".")
		for cut > 0 && !utf8.RuneStart(msg[cut]) {
			cut--
		}
		msg = msg[:cut] + "."
	}
	return msg
}

// sentence returns msg, an error's message, as a sentence: its first
// letter a capital, and a full stop at its end, each added only where msg
// has none. An empty msg says that the job gave no reason.
func sentence(msg string) string {
	if msg == "" {
		return "The job failed, and gave no reason."
	}
	if r, n := utf8.DecodeRuneInString(msg); unicode.IsLower(r) {
		msg = string(unicode.ToUpper(r)) + msg[n:]
	}
	if !strings.HasSuffix(msg, ".") {
		msg += "."
	}
	return msg
}

// describePanic describes the value a worker panicked with, for the log.
// A runtime error's message holds no data of the job's. Any other value
// might hold the job's arguments, so only its type is given.
func describePanic(v any) string {
	if re, ok := v.(runtime.Error); ok {
		return re.Error()
	}
	return fmt.Sprintf("a value of type %T", v)
}
