// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render_test

import (
	"testing"

	"go.uber.org/goleak"
)

// regexpClock is regexp2's clock goroutine. chroma bounds each match of a
// lexer's rules with regexp2's timeout, and regexp2 then keeps this one
// goroutine running until 1 s after the last match's deadline, when it
// stops by itself. It sleeps between ticks, so time.Sleep, not runClock,
// is most often its top frame: it is matched anywhere in the stack.
const regexpClock = "github.com/dlclark/regexp2/v2.runClock"

// TestMain fails the package when its tests leave a goroutine running,
// but regexp2's clock.
func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m, goleak.IgnoreAnyFunction(regexpClock))
}
