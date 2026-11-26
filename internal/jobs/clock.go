// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package jobs

import "time"

// clock gives River the time from the clock main gives the Client, as a
// rivertype.TimeGenerator, which River takes in its configuration for
// tests. River then takes from it the times its queries compare and
// write: an insert's created_at and scheduled_at, each try's, and each
// outcome's. Without it, an insert would take them from SQLite's
// datetime('now'), which the SQLite driver reads from time.Now. River's own
// services, its cleaner, rescuer and elector, read time.Now themselves.
type clock struct {
	now func() time.Time
}

// Now returns the clock's time.
func (c clock) Now() time.Time {
	return c.now()
}

// NowOrNil returns the clock's time, never nil: River uses its own time
// in place of the database's only when this is not nil.
func (c clock) NowOrNil() *time.Time {
	t := c.now()
	return &t
}
