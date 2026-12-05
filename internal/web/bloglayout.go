// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

// PromisedClasses returns the classes blog CSS is promised, in a slice of
// the caller's own: the classes Pisati's blog layout and its render give
// a blog's pages, which a blog's own CSS may rely on. It is a contract,
// not a filter: any selector works inside the blog's area.
func PromisedClasses() []string {
	return []string{
		"blog-area", "blog-header", "blog-title", "blog-description", "blog-menu", "post", "post-header",
		"post-title", "post-date", "post-body", "post-signature", "post-tags", "hashtag", "mention", "task", "done",
		"footnotes", "footnote-ref", "footnote-backref", "chroma", "math-failed", "font-serif", "font-sans", "font-mono",
		"font-wrap", "font-code", "post-list", "post-excerpt", "read-more", "paging", "paging-newer", "paging-older",
		"tag-heading", "archive", "archive-year", "archive-list", "search-form", "search-input", "search-results",
		"search-result", "search-snippet", "post-nav", "post-nav-previous", "post-nav-next",
	}
}
