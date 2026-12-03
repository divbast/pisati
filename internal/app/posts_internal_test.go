// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

// SetBeforeWrite has each save of p run f once it has read and drawn what
// it needs, just before its write transaction begins, for the tests of a
// change made between.
func SetBeforeWrite(p *Posts, f func()) {
	p.beforeWrite = f
}

// SetAfterDraw has each preview of p run f once it has drawn a working
// copy, before it keeps the render, for the tests of a change made
// meanwhile.
func SetAfterDraw(p *Posts, f func()) {
	p.afterDraw = f
}

// SetAfterKeep has each preview of p run f once the write that keeps a
// working copy's render has committed, for the tests of a change made
// between the keep and the page.
func SetAfterKeep(p *Posts, f func()) {
	p.afterKeep = f
}

// PreviewTries is how many times a preview reads its post at most.
const PreviewTries = previewTries

// SetBlogsAfterDraw has each settings save of b run f once it has drawn
// the blog's texts, before its write transaction begins, for the tests of
// a change made between.
func SetBlogsAfterDraw(b *Blogs, f func()) {
	b.afterDraw = f
}

// SetAfterBlogDraw has each preview of p run f once it has drawn its
// blog's texts again, before the write transaction that keeps them.
func SetAfterBlogDraw(p *Posts, f func()) {
	p.afterBlogDraw = f
}
