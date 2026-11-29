// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package outbound

import (
	"errors"
	"fmt"
	"strconv"
)

// ErrInvalid is a value its rule refuses: options given to New, a request
// Client.Do will not send as it is, or a response it will not return as
// it came, as its body is still encoded. Every error the package returns
// for one wraps it and says which rule.
var ErrInvalid = errors.New("invalid")

// ByteLimit is how many bytes of a response's body may be read.
type ByteLimit int64

// bug ends the message of what only a mistake in the calling code does.
const bug = "which is a bug in the code that calls the guard"

// badOptions is the error for options that the constructor named made
// gives, whose field breaks its rule, as format and args say: a program
// gives its options in code, so it is a bug.
func badOptions(made, format string, args ...any) error {
	return newError(ErrInvalid, "%s was given options whose %s, %s", made, fmt.Sprintf(format, args...), bug)
}

// sentence is an error whose message is msg, and which wraps cause, or
// nothing when cause is nil. It has Unwrap() error, never Unwrap()
// []error, so that it is one problem however many errors cause joins.
type sentence struct {
	msg   string
	cause error
}

func (e *sentence) Error() string { return e.msg }
func (e *sentence) Unwrap() error { return e.cause }

// newError returns an error whose message is format and args, as
// fmt.Sprintf formats them, and nothing more: the cause's own message
// never shows. It wraps cause, so errors.Is and errors.AsType find it. A
// nil cause wraps nothing.
func newError(cause error, format string, args ...any) error {
	return &sentence{msg: fmt.Sprintf(format, args...), cause: cause}
}

// wrapError returns an error whose message is format and args, then ": "
// and cause's message as it is. It wraps cause as newError does. A nil
// cause gives the message format and args give, alone, wrapping nothing.
func wrapError(cause error, format string, args ...any) error {
	words := fmt.Sprintf(format, args...)
	if cause == nil {
		return &sentence{msg: words}
	}
	return &sentence{msg: words + ": " + cause.Error(), cause: cause}
}

// byteCount returns n as a count of bytes, its digits in groups of three
// joined by commas, as in "1,048,576 bytes", or "1 byte" for 1.
func byteCount(n int64) string {
	return count(n, "byte", "bytes")
}

// count returns n, its digits in groups of three joined by commas, then
// one, the singular, when n is 1, and many otherwise: "1 value", "0
// values", "1,500 values".
func count(n int64, one, many string) string {
	digits := strconv.FormatInt(n, 10)
	sign := ""
	if n < 0 {
		sign, digits = "-", digits[1:]
	}
	for i := len(digits) - 3; i > 0; i -= 3 {
		digits = digits[:i] + "," + digits[i:]
	}
	if n == 1 {
		return "1 " + one
	}
	return sign + digits + " " + many
}
