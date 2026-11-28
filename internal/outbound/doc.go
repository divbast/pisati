// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package outbound is an HTTP client for requests to addresses a program
// does not control, such as a URL a user supplies. It refuses to connect
// to private and special-purpose addresses, and it bounds every exchange.
//
// What it refuses: any address in the IANA IPv4 and IPv6 special-purpose
// address registries, the deprecated ranges included. The few globally
// reachable service addresses some of those ranges hold are refused too,
// as none of them serves the web. An
// address is judged where each connection is made, after the host name is
// looked up, so a name whose answer changes between lookups is judged
// again on every connection, and a redirect is judged as the first request
// is. Only http and https URLs are sent. The registries' two CSV files in
// testdata are the tests' oracle: every range they list is checked.
//
// What it bounds: the time a whole exchange takes, from the lookup to the
// last byte of the body; how many bytes of a body are read; and how many
// redirects are followed. No proxy is used, whatever the environment
// says.
//
// Make a Client with New, from Options. The package imports the standard
// library alone, so that it can be used by any program.
package outbound
