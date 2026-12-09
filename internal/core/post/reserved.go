// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package post

import (
	"slices"
	"strings"
)

// reservedRoutes are the addresses under a blog that its own pages use,
// which no post's slug may take.
const reservedRoutes = "archive archives atom css draft drafts edit feed feeds page pages " +
	"preview rss search share sitemap static subscribe tag tags unlock unsubscribe"

// rootRoutes are the first parts of the site's own addresses, served now
// or held for a later feature, which no post's slug may take: in
// single-user mode a blog's posts sit beside them at the site's root.
// Names with a dot or an underscore need no entry, since no slug holds
// either.
const rootRoutes = "account actor admin api auth blogs enrol inbox invite link login logout " +
	"media nodeinfo oauth oidc outbox posts read setup share signup static uploads users"

// ReservedRoutes returns the addresses under a blog that its own pages
// use, sorted: no post's slug is ever one of them. Each is a slug as
// Slugify spells it. The slice is the caller's.
func ReservedRoutes() []string {
	return strings.Fields(reservedRoutes)
}

// RootRoutes returns the first parts of the site's own addresses, sorted:
// no post's slug is ever one of them either, so a blog's posts can sit at
// the site's root in either mode. Each is a slug as Slugify spells it.
// The slice is the caller's.
func RootRoutes() []string {
	return strings.Fields(rootRoutes)
}

// reserved reports whether s is one of ReservedRoutes or RootRoutes.
func reserved(s string) bool {
	return slices.Contains(ReservedRoutes(), s) || slices.Contains(RootRoutes(), s)
}
