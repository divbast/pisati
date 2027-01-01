// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"fmt"
	"io"
	"strings"

	"github.com/pisati-platform/pisati/internal/core/auth"
)

// DeviceTokensKept is how many accounts' tokens a browser's device cookie
// holds at most: 20, so that the cookie, 44 bytes a token, stays well
// within the 4,096 bytes a browser keeps of one. A sign-in to one more
// account drops the token the browser was given longest ago.
const DeviceTokensKept = 20

// deviceSeparator joins a device cookie's tokens: no token, spelt in
// unpadded base64url, holds it.
const deviceSeparator = "."

// DeviceCookie is what a browser's device cookie holds: a token of its own
// for each account the browser has signed in to, at most
// DeviceTokensKept, the one given longest ago first. Which account a token
// is for only the database knows: each token's SHA-256 names one row, of
// one account, so a token judges the browser at that account alone.
// ParseDeviceCookie reads one from a cookie's value. The zero
// DeviceCookie holds none, as a browser with no device cookie has.
//
// fmt (every verb), slog and encoding/json show a DeviceCookie as
// [redacted], as they show a Token.
type DeviceCookie struct {
	tokens []auth.Token
}

// ParseDeviceCookie returns the DeviceCookie that value spells, or false
// unless value is 1 to DeviceTokensKept tokens, each as auth.ParseToken
// reads one, joined by dots, none twice: the one spelling the throttle
// writes. A caller takes a cookie it refuses for none.
func ParseDeviceCookie(value string) (DeviceCookie, bool) {
	// One part more than may be kept is enough to refuse a longer value,
	// whatever its length.
	parts := strings.SplitN(value, deviceSeparator, DeviceTokensKept+1)
	if value == "" || len(parts) > DeviceTokensKept {
		return DeviceCookie{}, false
	}
	seen := make(map[auth.Digest]bool, len(parts))
	tokens := make([]auth.Token, 0, len(parts))
	for _, part := range parts {
		tok, ok := auth.ParseToken(part)
		if !ok || seen[tok.Digest()] {
			return DeviceCookie{}, false
		}
		seen[tok.Digest()] = true
		tokens = append(tokens, tok)
	}
	return DeviceCookie{tokens: tokens}, true
}

// value returns d as its cookie holds it: its tokens, joined by dots.
func (d DeviceCookie) value() string {
	parts := make([]string, len(d.tokens))
	for i, t := range d.tokens {
		parts[i] = t.Reveal()
	}
	return strings.Join(parts, deviceSeparator)
}

// digests returns the SHA-256 of each of d's tokens, in d's order.
func (d DeviceCookie) digests() []auth.Digest {
	ds := make([]auth.Digest, len(d.tokens))
	for i, t := range d.tokens {
		ds[i] = t.Digest()
	}
	return ds
}

// Format prints the DeviceCookie as [redacted], whatever the verb and
// flags.
func (DeviceCookie) Format(f fmt.State, _ rune) {
	io.WriteString(f, "[redacted]") //nolint:errcheck // fmt.State writes into fmt's own buffer, which cannot fail, and Format has no error to return
}

// MarshalText returns [redacted], so encoding/json and slog's handlers,
// which use it, never show the tokens.
func (DeviceCookie) MarshalText() ([]byte, error) {
	return []byte("[redacted]"), nil
}
