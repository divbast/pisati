// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package httpsig

import "slices"

// MaxField is the longest signature or digest field the package reads, so
// that the tests can probe both sides of the limit.
const MaxField = maxField

// SignatureBase returns the RFC 9421 signature base the package builds
// for s over r, so that the tests can hold it to the RFC's examples.
func SignatureBase(r Request, s Signature) (string, error) { return signatureBase(r, s) }

// Covered returns the parts s covers, in its order.
func Covered(s Signature) []string { return slices.Clone(s.headers) }
