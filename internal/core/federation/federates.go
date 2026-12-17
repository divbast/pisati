// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package federation

import (
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/blog"
	"github.com/divbast/pisati/internal/core/site"
)

// Federates reports whether a blog is federated: federation is on, the
// site is not members-only, the blog is public, its writer's account is
// active, and its standing is normal or hidden. A suspended blog, and
// one of the zero Standing, never federates.
func Federates(f Settings, s site.Settings, v blog.Visibility, writer account.State, standing blog.Standing) bool {
	shown := standing == blog.StandingNormal || standing == blog.StandingHidden
	return f.Federation == site.On && s.MembersOnly != site.On &&
		v == blog.VisibilityPublic && writer == account.StateActive && shown
}

// WouldFederate reports whether a blog of visibility v would be federated
// under the settings f and s: Federates for an active writer's blog of
// normal standing. It is the settings' half of the rule, asked where no
// one blog is meant.
func WouldFederate(f Settings, s site.Settings, v blog.Visibility) bool {
	return Federates(f, s, v, account.StateActive, blog.StandingNormal)
}
