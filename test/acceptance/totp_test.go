// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	// Named apart from binary, the path of the app in the image.
	byteOrder "encoding/binary"
	"fmt"
	"testing"
	"time"

	"github.com/pisati-platform/ci/harness"
)

// What a TOTP code is, as the site makes and checks one (RFC 6238, with
// RFC 4226's HOTP): a step of 30 seconds, and 6 digits, the remainder of
// the truncated HMAC by codeModulus, 10 to the power 6.
const (
	totpStep    = 30 * time.Second
	codeModulus = 1_000_000
)

// stepMargin is how near either end of a step an authenticator gives no
// code. The site takes a code only for the step its own clock is in and
// the step before, so the margin is also how far apart the host's clock
// and the container's may be, either way, before a code an authenticator
// here gives lands in a step the site refuses. On Docker and Podman the
// container shares the clock of the host or of the engine's VM, which
// keeps it in step with the host's.
const stepMargin = 5 * time.Second

// totpKey is the key a TOTP page shows, in unpadded base32, as an
// authenticator app takes it.
var totpKey = base32.StdEncoding.WithPadding(base32.NoPadding)

// authenticator is what an authenticator app does for one account, from
// the key its TOTP page showed: it gives the code of a step, never twice
// the same step, nor a step before the last it gave, since the site takes
// each code once, and none after a later one. It keeps the key as it was
// shown, and every code it gave.
type authenticator struct {
	shown string
	key   []byte
	last  int64
	given []string
}

// newAuthenticator returns the authenticator of the key shown, as the
// TOTP page writes it.
func newAuthenticator(shown string) (*authenticator, error) {
	key, err := totpKey.DecodeString(shown)
	if err != nil {
		return nil, fmt.Errorf("the TOTP page's key %q is not unpadded base32: %w", shown, err)
	}
	return &authenticator{shown: shown, key: key, last: -1}, nil
}

// now returns the code of the step now is in, as an app shows it, once a
// step after the last code's has begun.
func (a *authenticator) now(ctx context.Context) (string, error) {
	return a.code(ctx, 0)
}

// previous returns the code of the step before the one now is in, as an
// app on a phone a little slow shows it, so that the code of the step now
// is in still signs in after it, without waiting for the next step.
func (a *authenticator) previous(ctx context.Context) (string, error) {
	return a.code(ctx, 1)
}

// code waits until now is at least stepMargin from either end of its
// step, and the step back steps before now's is after the last code's,
// then returns that step's code.
func (a *authenticator) code(ctx context.Context, back int64) (string, error) {
	for {
		now := time.Now()
		step := now.Unix() / int64(totpStep/time.Second)
		into := now.Sub(time.Unix(step*int64(totpStep/time.Second), 0))
		var wait time.Duration
		switch {
		case into < stepMargin:
			wait = stepMargin - into
		case into > totpStep-stepMargin || step-back <= a.last:
			wait = totpStep - into + stepMargin
		default:
			a.last = step - back
			code := hotp(a.key, uint64(a.last)) //nolint:gosec // G115: a step since 1970 is never negative
			a.given = append(a.given, code)
			return code, nil
		}
		if err := harness.Pause(ctx, wait); err != nil {
			return "", err
		}
	}
}

// hotp returns the 6-digit HOTP code of key at counter: HMAC-SHA-1 of the
// counter, dynamically truncated (RFC 4226 §5.3).
func hotp(key []byte, counter uint64) string {
	mac := hmac.New(sha1.New, key)
	mac.Write(byteOrder.BigEndian.AppendUint64(nil, counter))
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := byteOrder.BigEndian.Uint32(sum[offset:]) & 0x7fff_ffff
	return fmt.Sprintf("%06d", value%codeModulus)
}

// TestHOTP checks hotp against RFC 4226's test values (Appendix D), so
// that a code the site refuses is the site's doing, not the helper's.
func TestHOTP(t *testing.T) {
	t.Parallel()
	key := []byte("12345678901234567890")
	for counter, want := range []string{"755224", "287082", "359152", "969429", "338314"} {
		if got := hotp(key, uint64(counter)); got != want {
			t.Errorf("hotp(RFC 4226's key, %d) = %s, want %s", counter, got, want)
		}
	}
}
