// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mail

import "strings"

// formulaStarts are the characters a spreadsheet reads a cell that starts
// with as a formula (OWASP's CSV Injection guidance).
const formulaStarts = "=+-@\t\r"

// CSVCell returns s fit for a cell of an exported CSV file: a cell that
// starts with =, +, -, @, a tab or a carriage return gets a leading ', so
// a spreadsheet shows it as text and never runs it as a formula; any other
// cell is unchanged. encoding/csv then quotes the cell as it needs.
func CSVCell(s string) string {
	if s != "" && strings.IndexByte(formulaStarts, s[0]) >= 0 {
		return "'" + s
	}
	return s
}
