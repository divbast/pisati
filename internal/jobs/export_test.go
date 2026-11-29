// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package jobs

import (
	"log/slog"
	"sync/atomic"
)

// RiverFilter is the handler River logs through, as New gives River one,
// passing to inner what it keeps, for the tests: with stopping as Run's
// mark of a stop under way.
func RiverFilter(inner slog.Handler, stopping *atomic.Bool) slog.Handler {
	return fromRiver{inner: inner, stopping: stopping}
}
