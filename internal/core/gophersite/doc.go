// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package gophersite names and builds what the site shows over Gopher:
// the selector of each place, read back with ParseSelector; the lines
// of a menu with their attributes, from Origin.Build; gopher:// addresses;
// caps.txt; and the page a URL: selector answers with. It does no I/O,
// reads no clock and holds no visitor text: the caller passes the words.
//
// A selector is a web address's path written as plain UTF-8, with "%"
// written "%25" and a slash inside a segment "%2F", so that no name can
// be read two ways. A valid %XX in a selector is always decoded, and a
// lone "%" stands for itself, so a percent-encoded selector is read too.
package gophersite
