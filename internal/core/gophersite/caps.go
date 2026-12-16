// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gophersite

import "strings"

// capsHead is the start of every caps.txt: the word that marks the file,
// the format's version, the path separator under both spellings clients
// read, and the encoding under both names in use.
const capsHead = "CAPS\n" +
	"CapsVersion=1\n" +
	"PathDelimeter=/\n" +
	"PathDelimiter=/\n" +
	"ServerDefaultEncoding=utf-8\n" +
	"DefaultEncoding=utf-8\n"

// Caps returns the text of caps.txt, which tells a client how the
// server's selectors are built and what it is: its path separator, its
// encoding, UTF-8, and its name and description, each on one line. An
// empty name or description is left out, as on a site for members only.
// It never names the server's software or version.
func Caps(name, description string) string {
	var b strings.Builder
	b.WriteString(capsHead)
	if n := oneLine(name); n != "" {
		b.WriteString("ServerName=" + n + "\n")
	}
	if d := oneLine(description); d != "" {
		b.WriteString("ServerDescription=" + d + "\n")
	}
	return b.String()
}
