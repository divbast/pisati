// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package httpsig

import (
	"errors"
	"fmt"
)

// The errors a refusal wraps, one for each reason a request is refused.
var (
	// ErrUnsigned is a request that carries no signature at all.
	ErrUnsigned = errors.New("httpsig: request is not signed")
	// ErrMalformed is a signature that cannot be read: a parameter missing,
	// given twice or badly written, or a field past the size limit.
	ErrMalformed = errors.New("httpsig: signature is malformed")
	// ErrAlgorithm is a signature made with an algorithm or a scheme this
	// package does not accept.
	ErrAlgorithm = errors.New("httpsig: signature algorithm not accepted")
	// ErrCoverage is a signature that leaves out a part of the request it
	// must cover, or covers one the request does not carry.
	ErrCoverage = errors.New("httpsig: signature does not cover the request")
	// ErrDate is a signature whose date is missing, unreadable, or outside
	// the window.
	ErrDate = errors.New("httpsig: signature date outside the window")
	// ErrDigest is a digest field that is missing, unreadable, or does not
	// match the body.
	ErrDigest = errors.New("httpsig: digest does not match the body")
	// ErrSignature is a signature that does not verify with the key.
	ErrSignature = errors.New("httpsig: signature does not verify")
)

// refuse wraps sentinel with a fixed reason. reason is always a constant of
// this package, never text from a request.
func refuse(sentinel error, reason string) error {
	return fmt.Errorf("%w: %s", sentinel, reason)
}
