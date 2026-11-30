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
	"preview rss search share sitemap static subscribe tag tags unsubscribe"

// ReservedRoutes returns the addresses under a blog that its own pages
// use, sorted: no post's slug is ever one of them. Each is a slug as
// Slugify spells it. The slice is the caller's.
func ReservedRoutes() []string {
	return strings.Fields(reservedRoutes)
}

// reserved reports whether s is one of ReservedRoutes.
func reserved(s string) bool {
	return slices.Contains(ReservedRoutes(), s)
}
