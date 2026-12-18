// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package importfile reads one Markdown or text file a writer imports:
// its name, its text, the front matter at its top and the tags that front
// matter names. It gives the draft the file makes, with notes on what was
// left out, or the reason the file is refused. It takes no context, does
// no I/O and reads no clock, and it holds the file, its front matter and
// the YAML parser's nesting to fixed limits.
package importfile
