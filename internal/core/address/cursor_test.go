// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package address_test

import (
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/address"
)

// TestCursorRoundTrip: a cursor reads back from its own text as the list
// it was made for and the same ID, and its text is unpadded base64url,
// within MaxCursorChars for a list's name of a list's size.
func TestCursorRoundTrip(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		list  string
		after int64
	}{
		{"blogs", 1},
		{"blogs", 0},
		{"posts:42:any:any", math.MaxInt64},
		{"posts:9223372036854775807:page:published", 9_223_372_036_854_775_806},
		{"posts:3:post:draft", -1},
	} {
		s := address.NewCursor(tc.list, tc.after).String()
		if len(s) > address.MaxCursorChars || strings.ContainsFunc(s, notBase64URL) {
			t.Errorf("NewCursor(%q, %d) = %q, want at most %d characters of unpadded base64url", tc.list, tc.after, s,
				address.MaxCursorChars)
		}
		c, err := address.ParseCursor(s, tc.list)
		if err != nil || c.After() != tc.after || c.String() != s {
			t.Errorf("ParseCursor(%q, %q) = %d, %q, %v; want %d, the same text", s, tc.list, c.After(), c.String(), err,
				tc.after)
		}
	}
}

// notBase64URL reports whether r is none of base64url's characters.
func notBase64URL(r rune) bool {
	return !strings.ContainsRune("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_", r)
}

// FuzzCursor holds the cursor's promises for any text and list's name:
// ParseCursor never panics; what it refuses is ErrCursor; what it reads
// prints as the same text, within MaxCursorChars; and a cursor made for
// a list reads back as that list's, with the same ID, whenever its text
// is short enough to be read at all.
func FuzzCursor(f *testing.F) {
	for _, seed := range []struct {
		s, list string
		after   int64
	}{
		{"YmxvZ3MAMQA", "blogs", 1},
		{"YmxvZ3MAMQA", "posts:1:any:any", 1},
		{"YmxvZ3MAMQ", "blogs", 1},
		{"YmxvZ3MAMQB", "blogs", 0},
		{"YmxvZ3MAMDEA", "blogs", 1},
		{"YmxvZ3MALTAA", "blogs", -1},
		{"YmxvZ3MA\nMQA", "blogs", 1},
		{"YmxvZ3MAMQA=", "blogs", 1},
		{"", "blogs", 0},
		{"", "", 0},
		{"AA", "", 0},
		{strings.Repeat("A", 10_000), "blogs", 7},
		{"cG9zdHM6NDI6YW55OmFueQA5MjIzMzcyMDM2ODU0Nzc1ODA3AA", "posts:42:any:any", math.MaxInt64},
		{"\xff\xfe", "posts:\x00", math.MinInt64},
	} {
		f.Add(seed.s, seed.list, seed.after)
	}
	f.Fuzz(func(t *testing.T, s, list string, after int64) {
		c, err := address.ParseCursor(s, list)
		switch {
		case err != nil && !errors.Is(err, address.ErrCursor):
			t.Fatalf("ParseCursor(%q, %q) = %v, want ErrCursor", s, list, err)
		case err == nil && (c.String() != s || len(s) > address.MaxCursorChars):
			t.Fatalf("ParseCursor(%q, %q) read a cursor that prints as %q", s, list, c.String())
		}
		made := address.NewCursor(list, after).String()
		if len(made) > address.MaxCursorChars {
			return
		}
		back, err := address.ParseCursor(made, list)
		if err != nil || back.After() != after || back.String() != made {
			t.Fatalf("NewCursor(%q, %d) = %q, read back as %d, %v", list, after, made, back.After(), err)
		}
	})
}
