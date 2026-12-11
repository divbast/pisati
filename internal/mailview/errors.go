// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mailview

import "errors"

// The errors the package returns.
var (
	// ErrKind reports a kind of message the function does not write.
	ErrKind = errors.New("mailview: not a kind of message this writes")
	// ErrFormat reports a format that is not one of mail's.
	ErrFormat = errors.New("mailview: not a mail format")
	// ErrMissing reports a message without a value it names.
	ErrMissing = errors.New("mailview: a value the message names is missing")
	// ErrPlaceholder reports an unsubscribe placeholder that Placeholder
	// did not make.
	ErrPlaceholder = errors.New("mailview: not an unsubscribe placeholder")
)
