// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package throttle

import (
	"errors"
	"fmt"
)

// ErrInvalid is a value its rule refuses: options given to New, or a
// size given to NewTable. Every error the package returns for one wraps
// it and says which rule.
var ErrInvalid = errors.New("invalid")

// bug ends the message of what only a mistake in the calling code does.
const bug = "which is a bug in the code that calls the throttle"

// sentence is an error whose message is msg, and which wraps cause, or
// nothing when cause is nil.
type sentence struct {
	msg   string
	cause error
}

func (e *sentence) Error() string { return e.msg }
func (e *sentence) Unwrap() error { return e.cause }

// invalid returns an error wrapping ErrInvalid whose message is format
// and args, as fmt.Sprintf formats them, and nothing more.
func invalid(format string, args ...any) error {
	return &sentence{msg: fmt.Sprintf(format, args...), cause: ErrInvalid}
}

// misused returns the error of a method called on what its constructor
// did not make, or given nothing to work on: a bug, as format and args
// say.
func misused(format string, args ...any) error {
	return &sentence{msg: fmt.Sprintf(format, args...) + ", " + bug}
}
