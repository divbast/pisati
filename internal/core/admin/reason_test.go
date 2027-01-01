// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package admin_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/admin"
)

// TestNewReason: a reason is at most MaxReason characters, counted as
// characters and not bytes, on one line, with no control character; the
// empty reason is no reason, and allowed.
func TestNewReason(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   string
		want error
	}{
		{"empty", "", nil},
		{"a sentence", "Spam links in every post.", nil},
		{"500 characters", strings.Repeat("a", admin.MaxReason), nil},
		{"500 two-byte characters", strings.Repeat("é", admin.MaxReason), nil},
		{"an emoji with joiners", "Spam \U0001F469\u200d\U0001F4BB", nil},
		{"501 characters", strings.Repeat("a", admin.MaxReason+1), admin.ErrReasonLong},
		{"501 two-byte characters", strings.Repeat("é", admin.MaxReason+1), admin.ErrReasonLong},
		{"a line break", "Spam\nlinks", admin.ErrReasonForm},
		{"a browser's line break", "Spam\r\nlinks", admin.ErrReasonForm},
		{"a line separator", "Spam\u2028links", admin.ErrReasonForm},
		{"a paragraph separator", "Spam\u2029links", admin.ErrReasonForm},
		{"a terminal's escape", "\x1b[2J", admin.ErrReasonForm},
		{"a tab", "Spam\tlinks", admin.ErrReasonForm},
		{"an order mark", "Spam \u202elinks", admin.ErrReasonForm},
		{"bytes that are not UTF-8", "Spam \xff", admin.ErrReasonForm},
		{"a no-break space", "Spam\u00a0links", nil},
		{"a private-use character", "Spam \ue000", admin.ErrReasonForm},
		{"an unassigned code point", "Spam \u0378", admin.ErrReasonForm},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := admin.NewReason(tc.in)
			if !errors.Is(err, tc.want) || (tc.want == nil) != (err == nil) {
				t.Fatalf("NewReason = %v, want %v", err, tc.want)
			}
			if err == nil && r.String() != tc.in {
				t.Errorf("String() = %q, want the reason as given", r.String())
			}
			if err != nil && strings.Contains(err.Error(), tc.in) && tc.in != "" {
				t.Errorf("the error %q repeats the reason", err)
			}
		})
	}
}
