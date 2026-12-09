// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package federation

import (
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/blog"
	"github.com/divbast/pisati/internal/core/site"
)

// Federates reports whether a blog is federated: federation is on, the
// site is not members-only, the blog is public, and its writer's account
// is active.
func Federates(f Settings, s site.Settings, v blog.Visibility, writer account.State) bool {
	return f.Federation == site.On && s.MembersOnly != site.On &&
		v == blog.VisibilityPublic && writer == account.StateActive
}
