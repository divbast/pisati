// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package blog

import (
	"errors"
	"net/url"
)

// MaxVerificationBytes is the longest verification link, in bytes: the
// length RFC 9110 section 4.1 advises every sender and recipient to
// support.
const MaxVerificationBytes = 2048

// ErrVerificationForm is a link ParseVerification refuses. It is returned
// as it is, so its message is fixed and never holds the link.
var ErrVerificationForm = errors.New("the verification link must be an https address of at most 2,048 bytes, " +
	"with no user name or password in it")

// Verification is a blog's verification link, emitted as rel="me" so
// that a fediverse profile can show the blog as verified. The zero
// Verification is none.
type Verification struct {
	link string
}

// ParseVerification returns s as a Verification, kept exactly as it was
// given. It returns the zero Verification for "", and ErrVerificationForm
// unless s is at most MaxVerificationBytes long and parses as an absolute
// https URL with a host and no user info.
func ParseVerification(s string) (Verification, error) {
	if s == "" {
		return Verification{}, nil
	}
	if len(s) > MaxVerificationBytes {
		return Verification{}, ErrVerificationForm
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return Verification{}, ErrVerificationForm
	}
	return Verification{link: s}, nil
}

// URL returns the link and true, or "" and false when there is none.
func (v Verification) URL() (string, bool) {
	return v.link, v.link != ""
}
