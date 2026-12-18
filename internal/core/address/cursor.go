// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package address

import (
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
)

// MaxCursorChars is the longest text ParseCursor reads as a cursor.
const MaxCursorChars = 128

// ErrCursor is a text ParseCursor refuses: one no cursor prints as, one
// made for another list, one cut short, or one longer than
// MaxCursorChars.
var ErrCursor = errors.New("the cursor is not one that this list gave")

// cursorEnd ends the list's name and the ID in a cursor's text, so that a
// text cut short never reads as a cursor: a list's name holds no NUL.
const cursorEnd = "\x00"

// Cursor is where the next page of a list starts: the list's name, which
// names the list and what it is cut to, so that a cursor cannot be read
// against another list, and the row ID of the last item of the page
// before. The zero Cursor is of the list "" and the ID 0.
type Cursor struct {
	list  string
	after int64
}

// NewCursor returns the cursor of the list named list after the row whose
// ID is after. A list's name holds no NUL, and is short enough that the
// cursor's text is within MaxCursorChars, else ParseCursor refuses it.
func NewCursor(list string, after int64) Cursor {
	return Cursor{list: list, after: after}
}

// ParseCursor returns the cursor whose text is s, when it is of the list
// named list, and ErrCursor for any other text: one longer than
// MaxCursorChars, one of another list, one cut short, and one that is not
// exactly the text a cursor prints as.
func ParseCursor(s, list string) (Cursor, error) {
	if len(s) > MaxCursorChars {
		return Cursor{}, ErrCursor
	}
	b, err := cursorText().DecodeString(s)
	if err != nil {
		return Cursor{}, ErrCursor
	}
	rest, ofList := strings.CutPrefix(string(b), list+cursorEnd)
	digits, whole := strings.CutSuffix(rest, cursorEnd)
	after, err := strconv.ParseInt(digits, 10, 64)
	c := Cursor{list: list, after: after}
	// The decoder passes over line ends, so the text is checked against
	// the one a cursor prints as, which also refuses a number written in
	// any but its shortest form.
	if !ofList || !whole || err != nil || c.String() != s {
		return Cursor{}, ErrCursor
	}
	return c, nil
}

// String returns c as opaque text: unpadded base64url.
func (c Cursor) String() string {
	return cursorText().EncodeToString([]byte(c.list + cursorEnd + strconv.FormatInt(c.after, 10) + cursorEnd))
}

// After returns the row ID of the last item of the page before.
func (c Cursor) After() int64 {
	return c.after
}

// cursorText returns the encoding of a cursor's text, which refuses
// trailing bits that are not zero, so that one cursor has one text.
func cursorText() *base64.Encoding {
	return base64.RawURLEncoding.Strict()
}
