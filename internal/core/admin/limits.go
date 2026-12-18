// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package admin

import "time"

// The limits the panel keeps to.
const (
	// MaxReason is the most characters a Reason given to a writer has.
	MaxReason = 500
	// MaxComment is the most characters of a fediverse report's comment
	// that are kept; the rest is cut.
	MaxComment = 1000
	// MaxReportPosts is the most posts of one report that are kept.
	MaxReportPosts = 20
	// MaxOpenReportsPerServer is the most open reports one server may
	// have; past it, its reports are dropped.
	MaxOpenReportsPerServer = 50
	// ClosedReportsKept is how long a closed report is kept before it is
	// erased.
	ClosedReportsKept = 90 * 24 * time.Hour
	// LiftShown is how long a writer's blogs page tells them an admin
	// made one of their blogs normal again, from when the admin did.
	LiftShown = 30 * 24 * time.Hour
	// HistoryKept is how long an entry of the panel's history is kept
	// before it is erased.
	HistoryKept = 365 * 24 * time.Hour
	// DigestEvery is the least time between two of the daily emails that
	// tell an owner or an admin what waits for them.
	DigestEvery = 24 * time.Hour
)
