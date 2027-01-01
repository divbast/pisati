// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"

	"github.com/pisati-platform/pisati/internal/config"
)

// SetOnDraw has each draw r makes of a stale render run f once the render
// is drawn, before it is stored: for the tests that count draws, and that
// hold one while others ask.
func SetOnDraw(r *Reading, f func(context.Context)) {
	r.onDraw = f
}

// SetOnBlogDraw has each draw r makes of a blog's stale texts run f once
// they are drawn, before they are stored: for the tests that count those
// draws, and that hold one while others ask.
func SetOnBlogDraw(r *Reading, f func(context.Context)) {
	r.onBlogDraw = f
}

// MaxSitemapLoc is the longest address a sitemap lists.
const MaxSitemapLoc = maxSitemapLoc

// SitemapLocOf returns the absolute address of path, a path address.Path
// wrote, on the site at base, and whether a sitemap may list it.
func SitemapLocOf(base config.BaseURL, path string) (string, bool) {
	return sitemapLoc(base, path)
}
