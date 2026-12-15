// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package gophertest checks Gopher answers against RFC 1436 and Gopher+
// as written, for tests: each reader refuses any departure from the
// standards, rather than accept what some client would. It shares no code
// with the writer it checks.
//
// Beyond the standards, the readers refuse what the writer promises never
// to send: text that is not UTF-8, and control characters other than the
// line breaks and the tabs that separate fields or stand in text. Ask
// sends one request to a server and reads its whole answer.
//
// The package imports the standard library alone.
package gophertest
