// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package post

import (
	"cmp"
	"slices"
	"time"
)

// RevisionsKept is how many of a post's RoleSaved revisions Prune keeps:
// the newest. Its RoleScheduled and RolePublic revisions are kept too.
const RevisionsKept = 50

// RevisionID names a revision in the database. IDs are positive; the zero
// RevisionID names none.
type RevisionID int64

// RevisionInfo is what Prune reads of a revision: its ID, its role and
// when it was saved.
type RevisionInfo struct {
	ID    RevisionID
	Role  RevisionRole
	Saved time.Time
}

// Prune returns the IDs of the revisions in rs to delete, oldest first:
// the RoleSaved ones beyond the newest keep (none kept when keep is 0 or
// less). It never returns a RoleScheduled or RolePublic revision's. Of
// two saved at one time, the higher ID is the newer. It does not change
// rs.
func Prune(rs []RevisionInfo, keep int) []RevisionID {
	var saved []RevisionInfo
	for _, r := range rs {
		if r.Role == RoleSaved {
			saved = append(saved, r)
		}
	}
	slices.SortFunc(saved, func(a, b RevisionInfo) int {
		return cmp.Or(a.Saved.Compare(b.Saved), cmp.Compare(a.ID, b.ID))
	})
	var ids []RevisionID
	for _, r := range saved[:max(0, len(saved)-max(0, keep))] {
		ids = append(ids, r.ID)
	}
	return ids
}
