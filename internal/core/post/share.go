// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package post

import (
	"errors"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
)

// ShareLifetime is how long a share link works after it is made.
const ShareLifetime = 7 * 24 * time.Hour

// ErrNotDraft is a post that is not a draft, which no share link shares.
var ErrNotDraft = errors.New("only a draft can be shared")

// ShareLink is a link that shows a draft to whoever has it: when it was
// made and when it stops working.
type ShareLink struct {
	Made    time.Time
	Expires time.Time
}

// NewShareLink returns a link made at made, which works for
// ShareLifetime.
func NewShareLink(made time.Time) ShareLink {
	return ShareLink{Made: made, Expires: made.Add(ShareLifetime)}
}

// CanShare returns ErrNotDraft unless p is a draft, which alone may have a
// share link.
func CanShare(p Post) error {
	switch p.State.(type) {
	case Draft, nil:
		return nil
	case Scheduled, Published:
	}
	return ErrNotDraft
}

// ShareLive reports whether l shows p at now: true until l expires, while
// p is a draft and its writer's account, in the state writer, is active.
// A link whose writer is turned off works again if the account is turned
// on before the link expires.
func ShareLive(l ShareLink, now time.Time, p Post, writer account.State) bool {
	return now.Before(l.Expires) && CanShare(p) == nil && writer == account.StateActive
}
