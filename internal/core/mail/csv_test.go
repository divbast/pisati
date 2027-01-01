// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mail_test

import (
	"bytes"
	"encoding/csv"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/mail"
)

// TestCSVCellTable: a cell that a spreadsheet would read as a formula
// gets a leading quote; any other is unchanged; encoding/csv then writes
// and reads the escaped cell back as it is.
func TestCSVCellTable(t *testing.T) {
	cases := []struct{ in, want string }{
		{"=1+1", "'=1+1"},
		{`=HYPERLINK("https://e.org","x")`, `'=HYPERLINK("https://e.org","x")`},
		{"+1", "'+1"},
		{"-1", "'-1"},
		{"@SUM(A1)", "'@SUM(A1)"},
		{"\t=1", "'\t=1"},
		{"\r=1", "'\r=1"},
		{"a=b", "a=b"},
		{"reader@example.org", "reader@example.org"},
		{"2026-12-10T09:00:00Z", "2026-12-10T09:00:00Z"},
		{"", ""},
		{" =1", " =1"},
		{"'=1", "'=1"},
	}
	for _, c := range cases {
		got := mail.CSVCell(c.in)
		if got != c.want {
			t.Errorf("CSVCell(%q) = %q, want %q", c.in, got, c.want)
		}
		var b bytes.Buffer
		w := csv.NewWriter(&b)
		if err := w.Write([]string{got, "x"}); err != nil {
			t.Fatal(err)
		}
		w.Flush()
		rec, err := csv.NewReader(strings.NewReader(b.String())).Read()
		if err != nil || len(rec) != 2 || rec[0] != got {
			t.Errorf("CSVCell(%q) through encoding/csv = %q, %v", c.in, rec, err)
		}
	}
}

// FuzzCSVCell: an escaped cell never starts with a character a
// spreadsheet reads as the start of a formula, and is the cell itself,
// or the cell after a quote.
func FuzzCSVCell(f *testing.F) {
	for _, s := range []string{"", "=1", "+", "-", "@", "\t", "\r", "a", "'"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got := mail.CSVCell(s)
		if got != "" && strings.ContainsRune("=+-@\t\r", rune(got[0])) {
			t.Fatalf("CSVCell(%q) = %q, which starts a formula", s, got)
		}
		if got != s && got != "'"+s {
			t.Fatalf("CSVCell(%q) = %q, neither the cell nor the cell after a quote", s, got)
		}
	})
}
