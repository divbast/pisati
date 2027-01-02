// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package nodeinfo writes the NodeInfo 2.1 documents a federated server
// publishes so that other servers and directories can tell what it runs:
// the document itself, and the discovery document that points to it.
//
// The package only writes. Encode refuses a Document that lacks what the
// 2.1 schema requires, but it does not compare the protocols and services
// with the schema's lists, nor check that the repository and the homepage
// are addresses: those are the caller's to get right. No error repeats
// text from its input. It does no I/O, keeps no state, reads no clock and
// logs nothing.
package nodeinfo
