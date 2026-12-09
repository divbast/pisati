// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package httpsig

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"strings"

	"github.com/dunglas/httpsfv"
)

// ContentDigest returns the Content-Digest field (RFC 9530) for body: its
// SHA-256, as sha-256=:<base64>:.
func ContentDigest(body []byte) string {
	sum := sha256.Sum256(body)
	return "sha-256=:" + base64.StdEncoding.EncodeToString(sum[:]) + ":"
}

// LegacyDigest returns the Digest field (RFC 3230) for body: its SHA-256,
// as SHA-256=<base64>, which is the form draft-cavage signatures cover.
func LegacyDigest(body []byte) string {
	sum := sha256.Sum256(body)
	return "SHA-256=" + base64.StdEncoding.EncodeToString(sum[:])
}

// CheckContentDigest checks a Content-Digest field (RFC 9530), an RFC 9651
// dictionary, against body. The field must hold a sha-256 member whose
// byte sequence is body's SHA-256; members of other algorithms are
// ignored. A field with no sha-256 member, one that does not parse, one
// past the size limit, or one whose digest differs is refused with
// ErrDigest.
func CheckContentDigest(field string, body []byte) error {
	if len(field) > maxField {
		return refuse(ErrDigest, "field past the size limit")
	}
	d, err := httpsfv.UnmarshalDictionary([]string{field})
	if err != nil {
		// The parser's error is dropped, never wrapped: no error of this
		// package repeats a field's text.
		return refuse(ErrDigest, "field is not a dictionary")
	}
	m, ok := d.Get("sha-256")
	if !ok {
		return refuse(ErrDigest, "no sha-256 digest")
	}
	item, ok := m.(httpsfv.Item)
	if !ok {
		return refuse(ErrDigest, "sha-256 digest is not an item")
	}
	got, ok := item.Value.([]byte)
	if !ok {
		return refuse(ErrDigest, "sha-256 digest is not a byte sequence")
	}
	return sameDigest(got, body)
}

// CheckLegacyDigest checks a Digest field (RFC 3230) against body. The
// field is a comma-separated list of algorithm=base64 entries, and must
// hold exactly one SHA-256 entry, its name in any case, whose value is
// body's SHA-256; entries of other algorithms are ignored. Any other field
// is refused with ErrDigest.
func CheckLegacyDigest(field string, body []byte) error {
	if len(field) > maxField {
		return refuse(ErrDigest, "field past the size limit")
	}
	var found []byte
	for entry := range strings.SplitSeq(field, ",") {
		name, value, ok := strings.Cut(strings.Trim(entry, " \t"), "=")
		if !ok || name == "" {
			return refuse(ErrDigest, "entry without an algorithm")
		}
		if !strings.EqualFold(name, "sha-256") {
			continue
		}
		if found != nil {
			return refuse(ErrDigest, "sha-256 given twice")
		}
		sum, err := base64.StdEncoding.DecodeString(value)
		if err != nil {
			return refuse(ErrDigest, "sha-256 digest is not base64")
		}
		found = sum
	}
	if found == nil {
		return refuse(ErrDigest, "no sha-256 digest")
	}
	return sameDigest(found, body)
}

// sameDigest compares a received SHA-256 with body's.
func sameDigest(got, body []byte) error {
	sum := sha256.Sum256(body)
	if subtle.ConstantTimeCompare(got, sum[:]) != 1 {
		return refuse(ErrDigest, "sha-256 differs")
	}
	return nil
}
