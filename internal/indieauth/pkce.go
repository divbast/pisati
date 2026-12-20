// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieauth

import (
	"crypto/subtle"

	"golang.org/x/oauth2"
)

func alphaNumeric(c rune) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

func validPKCE(s string) bool {
	const minLength, maxLength = 43, 128
	if len(s) < minLength || len(s) > maxLength {
		return false
	}
	for _, c := range s {
		if !alphaNumeric(c) && c != '-' && c != '.' && c != '_' && c != '~' {
			return false
		}
	}
	return true
}

// VerifyS256 checks the RFC 7636 verifier syntax and compares the derived challenge in constant time.
func VerifyS256(challenge, verifier string) bool {
	if !validPKCE(verifier) {
		return false
	}
	derived := oauth2.S256ChallengeFromVerifier(verifier)
	return subtle.ConstantTimeCompare([]byte(derived), []byte(challenge)) == 1
}
