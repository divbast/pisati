// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package admin holds the rules of the site's admin panel, as pure
// functions that take values and return decisions. It reads no clock and
// does no I/O, and of Pisati's packages it imports account, for an
// account's Role, and closed, which reads its closed sets back.
//
// May says who may do what in the panel: each Act is done On the Site,
// or On an Account of a given role. A Reason is what an admin tells a
// writer, from NewReason. Kind names each kind of entry in the panel's
// history, as the database holds it. The limits the panel keeps to are
// constants: MaxReason, MaxComment, MaxReportPosts,
// MaxOpenReportsPerServer, ClosedReportsKept, HistoryKept and DigestEvery.
package admin
