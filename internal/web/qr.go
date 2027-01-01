// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"fmt"
	"image/color"
	"strconv"
	"strings"

	"github.com/a-h/templ"
	"github.com/boombuler/barcode/qr"

	"github.com/pisati-platform/pisati/internal/web/msg"
)

// qrQuietZone is the light border, in modules, around a QR code, which a
// reader needs to find it: 4, as ISO/IEC 18004 asks.
const qrQuietZone = 4

// errQRTooLong is content more than a QR code holds at level M. Its
// message is fixed: the content, an otpauth URI, holds the TOTP key.
var errQRTooLong = errors.New("the authenticator app's key cannot be drawn as a QR code: its URI is longer than a QR " +
	"code holds")

// qrSVG returns content as a QR code, an SVG image drawn by qrImage: the
// code boombuler/barcode's qr.Encode makes of it at error correction
// level M, which recovers 15% of the code, as a phone's camera may need,
// in the encoding that takes the fewest modules. Its dark modules are one
// path, a run of dark modules on a row at a time, inside a quiet zone of
// qrQuietZone modules, on a light square, named msg.TOTPQRLabel for a
// screen reader. It holds no script, no style and nothing it loads.
//
// content is an otpauth URI, which holds the TOTP key, so the drawing is
// a secret as the key is, and so is content: the error for content longer
// than a code holds never repeats it, as qr.Encode's own error would.
func qrSVG(l msg.Lang, content string) (templ.ComponentFunc, error) {
	code, err := qr.Encode(content, qr.M, qr.Auto)
	if err != nil {
		// qr.Encode's error quotes the content: it is dropped for one of
		// Pisati's own, which says how long the content was alone.
		return nil, fmt.Errorf("%w (it is %d bytes)", errQRTooLong, len(content))
	}
	b := code.Bounds()
	n := b.Dx()
	var d strings.Builder
	for y := range n {
		for x := 0; x < n; {
			if !dark(code.At(b.Min.X+x, b.Min.Y+y)) {
				x++
				continue
			}
			run := 1
			for x+run < n && dark(code.At(b.Min.X+x+run, b.Min.Y+y)) {
				run++
			}
			w := strconv.Itoa(run)
			d.WriteString("M" + strconv.Itoa(x+qrQuietZone) + " " + strconv.Itoa(y+qrQuietZone) + "h" + w + "v1h-" + w + "z")
			x += run
		}
	}
	return qrImage(msg.TOTPQRLabel(l), n+2*qrQuietZone, d.String()).Render, nil
}

// dark reports whether c, a module's colour, is a dark module's: qr.Encode
// paints those black and the others white.
func dark(c color.Color) bool {
	// GrayModel converts every colour to a color.Gray.
	gray, ok := color.GrayModel.Convert(c).(color.Gray)
	return ok && gray.Y < 0x80
}
