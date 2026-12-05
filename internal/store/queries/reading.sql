-- name: ReadingBlogNamed :one
-- ReadingBlogNamed returns the blog name as its readers' pages need it:
-- the blog, its writer's account's state, role and username, and its
-- CSS file's hash, whether that loads remote fonts, and the role it was
-- rewritten for, all NULL when it has no CSS row.
SELECT sqlc.embed(b), u.state AS writer_state, u.role AS writer_role, u.username AS writer_username,
    c.hash AS css_hash, c.remote_fonts AS css_remote_fonts, c.rewritten_role AS css_role
FROM blogs AS b
CROSS JOIN users AS u ON u.id = b.user_id
LEFT JOIN blog_css AS c ON c.blog_id = b.id
WHERE b.name = ?;

-- name: ReadingBlogByID :one
-- ReadingBlogByID returns what ReadingBlogNamed does, of the blog id:
-- the blog a post moved to, from an old address.
SELECT sqlc.embed(b), u.state AS writer_state, u.role AS writer_role, u.username AS writer_username,
    c.hash AS css_hash, c.remote_fonts AS css_remote_fonts, c.rewritten_role AS css_role
FROM blogs AS b
CROSS JOIN users AS u ON u.id = b.user_id
LEFT JOIN blog_css AS c ON c.blog_id = b.id
WHERE b.id = ?;

-- name: NewestPostsOfBlog :many
-- NewestPostsOfBlog returns at most most of the published posts, not
-- pages, of the blog blog_id, after the first skip, the newest in the
-- blog's order first: each with its public revision, the text and
-- render its readers see, what made that render, and where it sits in the
-- blog's order.
SELECT p.id, p.public_id, p.kind, p.slug, p.writer_date, p.first_public_at, r.id AS revision_id, r.title, r.font,
    r.lang, r.dir, r.saved_at, r.rendered_at, r.html, r.excerpt_html, r.summary, r.display_title, r.tags,
    r.needs_maths, r.needs_styles, r.frame_origins, r.media_origins, r.signature_hidden, r.maths_failed,
    r.renderer_version, r.rendered_role, r.render_stamp, p.ordered_at
FROM posts AS p
CROSS JOIN revisions AS r ON r.post_id = p.id AND r.role = 'public'
WHERE p.blog_id = sqlc.arg(blog_id) AND p.kind = 'post' AND p.state = 'published'
ORDER BY p.ordered_at DESC, p.id DESC
LIMIT sqlc.arg(most) OFFSET sqlc.arg(skip);

-- name: OldestPostsOfBlog :many
-- OldestPostsOfBlog returns what NewestPostsOfBlog does, the oldest in
-- the blog's order first, as a novel reads.
SELECT p.id, p.public_id, p.kind, p.slug, p.writer_date, p.first_public_at, r.id AS revision_id, r.title, r.font,
    r.lang, r.dir, r.saved_at, r.rendered_at, r.html, r.excerpt_html, r.summary, r.display_title, r.tags,
    r.needs_maths, r.needs_styles, r.frame_origins, r.media_origins, r.signature_hidden, r.maths_failed,
    r.renderer_version, r.rendered_role, r.render_stamp, p.ordered_at
FROM posts AS p
CROSS JOIN revisions AS r ON r.post_id = p.id AND r.role = 'public'
WHERE p.blog_id = sqlc.arg(blog_id) AND p.kind = 'post' AND p.state = 'published'
ORDER BY p.ordered_at, p.id
LIMIT sqlc.arg(most) OFFSET sqlc.arg(skip);

-- name: NewestTaggedPosts :many
-- NewestTaggedPosts returns what NewestPostsOfBlog does, of the posts
-- whose public revision has the tag tag_key.
SELECT p.id, p.public_id, p.kind, p.slug, p.writer_date, p.first_public_at, r.id AS revision_id, r.title, r.font,
    r.lang, r.dir, r.saved_at, r.rendered_at, r.html, r.excerpt_html, r.summary, r.display_title, r.tags,
    r.needs_maths, r.needs_styles, r.frame_origins, r.media_origins, r.signature_hidden, r.maths_failed,
    r.renderer_version, r.rendered_role, r.render_stamp, p.ordered_at
FROM post_tags AS t
CROSS JOIN posts AS p ON p.id = t.post_id
CROSS JOIN revisions AS r ON r.post_id = p.id AND r.role = 'public'
WHERE t.blog_id = sqlc.arg(blog_id) AND t.tag_key = sqlc.arg(tag_key) AND p.kind = 'post' AND p.state = 'published'
ORDER BY p.ordered_at DESC, p.id DESC
LIMIT sqlc.arg(most) OFFSET sqlc.arg(skip);

-- name: OldestTaggedPosts :many
-- OldestTaggedPosts returns what NewestTaggedPosts does, the oldest in
-- the blog's order first.
SELECT p.id, p.public_id, p.kind, p.slug, p.writer_date, p.first_public_at, r.id AS revision_id, r.title, r.font,
    r.lang, r.dir, r.saved_at, r.rendered_at, r.html, r.excerpt_html, r.summary, r.display_title, r.tags,
    r.needs_maths, r.needs_styles, r.frame_origins, r.media_origins, r.signature_hidden, r.maths_failed,
    r.renderer_version, r.rendered_role, r.render_stamp, p.ordered_at
FROM post_tags AS t
CROSS JOIN posts AS p ON p.id = t.post_id
CROSS JOIN revisions AS r ON r.post_id = p.id AND r.role = 'public'
WHERE t.blog_id = sqlc.arg(blog_id) AND t.tag_key = sqlc.arg(tag_key) AND p.kind = 'post' AND p.state = 'published'
ORDER BY p.ordered_at, p.id
LIMIT sqlc.arg(most) OFFSET sqlc.arg(skip);

-- name: SlugInBlog :one
-- SlugInBlog returns the post whose slug, current or old, is slug in the
-- blog blog_id: its ID, whether slug is its current one, and where it is
-- now, its blog, slug and state; no row when no post has had it there.
SELECT s.post_id, s.current, p.blog_id, p.slug, p.state
FROM post_slugs AS s
CROSS JOIN posts AS p ON p.id = s.post_id
WHERE s.blog_id = sqlc.arg(blog_id) AND s.slug = sqlc.arg(slug);

-- name: PublicPostByID :one
-- PublicPostByID returns the post id, a post or a page, with its public
-- revision, as NewestPostsOfBlog returns each; no row when it has no
-- public revision.
SELECT p.id, p.public_id, p.kind, p.slug, p.writer_date, p.first_public_at, r.id AS revision_id, r.title, r.font,
    r.lang, r.dir, r.saved_at, r.rendered_at, r.html, r.excerpt_html, r.summary, r.display_title, r.tags,
    r.needs_maths, r.needs_styles, r.frame_origins, r.media_origins, r.signature_hidden, r.maths_failed,
    r.renderer_version, r.rendered_role, r.render_stamp, p.ordered_at
FROM posts AS p
CROSS JOIN revisions AS r ON r.post_id = p.id AND r.role = 'public'
WHERE p.id = sqlc.arg(id);

-- name: PostBefore :one
-- PostBefore returns the published post, not page, of the blog blog_id
-- just before the place ordered_at, id in the blog's order, as
-- NewestPostsOfBlog returns each; no row for none.
SELECT p.id, p.public_id, p.kind, p.slug, p.writer_date, p.first_public_at, r.id AS revision_id, r.title, r.font,
    r.lang, r.dir, r.saved_at, r.rendered_at, r.html, r.excerpt_html, r.summary, r.display_title, r.tags,
    r.needs_maths, r.needs_styles, r.frame_origins, r.media_origins, r.signature_hidden, r.maths_failed,
    r.renderer_version, r.rendered_role, r.render_stamp, p.ordered_at
FROM posts AS p
CROSS JOIN revisions AS r ON r.post_id = p.id AND r.role = 'public'
WHERE p.blog_id = sqlc.arg(blog_id) AND p.kind = 'post' AND p.state = 'published'
    AND (p.ordered_at, p.id) < (sqlc.arg(ordered_at), sqlc.arg(id))
ORDER BY p.ordered_at DESC, p.id DESC
LIMIT 1;

-- name: PostAfter :one
-- PostAfter returns the published post, not page, of the blog blog_id
-- just after the place ordered_at, id in the blog's order, as PostBefore
-- does; no row for none.
SELECT p.id, p.public_id, p.kind, p.slug, p.writer_date, p.first_public_at, r.id AS revision_id, r.title, r.font,
    r.lang, r.dir, r.saved_at, r.rendered_at, r.html, r.excerpt_html, r.summary, r.display_title, r.tags,
    r.needs_maths, r.needs_styles, r.frame_origins, r.media_origins, r.signature_hidden, r.maths_failed,
    r.renderer_version, r.rendered_role, r.render_stamp, p.ordered_at
FROM posts AS p
CROSS JOIN revisions AS r ON r.post_id = p.id AND r.role = 'public'
WHERE p.blog_id = sqlc.arg(blog_id) AND p.kind = 'post' AND p.state = 'published'
    AND (p.ordered_at, p.id) > (sqlc.arg(ordered_at), sqlc.arg(id))
ORDER BY p.ordered_at, p.id
LIMIT 1;

-- name: NewestArchiveOfBlog :many
-- NewestArchiveOfBlog returns at most most of the published posts, not
-- pages, of the blog blog_id, after the first skip, the newest in the
-- blog's order first, as its archive lists them: each one's slug and
-- dates, and its public revision's title, display title, language and
-- direction, times, and what made its render.
SELECT p.id, p.slug, p.writer_date, p.first_public_at, r.id AS revision_id, r.title, r.display_title, r.lang, r.dir,
    r.saved_at, r.rendered_at, r.renderer_version, r.rendered_role, r.render_stamp
FROM posts AS p
CROSS JOIN revisions AS r ON r.post_id = p.id AND r.role = 'public'
WHERE p.blog_id = sqlc.arg(blog_id) AND p.kind = 'post' AND p.state = 'published'
ORDER BY p.ordered_at DESC, p.id DESC
LIMIT sqlc.arg(most) OFFSET sqlc.arg(skip);

-- name: OldestArchiveOfBlog :many
-- OldestArchiveOfBlog returns what NewestArchiveOfBlog does, the oldest
-- in the blog's order first.
SELECT p.id, p.slug, p.writer_date, p.first_public_at, r.id AS revision_id, r.title, r.display_title, r.lang, r.dir,
    r.saved_at, r.rendered_at, r.renderer_version, r.rendered_role, r.render_stamp
FROM posts AS p
CROSS JOIN revisions AS r ON r.post_id = p.id AND r.role = 'public'
WHERE p.blog_id = sqlc.arg(blog_id) AND p.kind = 'post' AND p.state = 'published'
ORDER BY p.ordered_at, p.id
LIMIT sqlc.arg(most) OFFSET sqlc.arg(skip);

-- name: MenuOfBlog :many
-- MenuOfBlog returns at most most of the published pages of the blog
-- blog_id, as its menu shows them, in the order of their places in it:
-- each one's slug, place, and the title, display title, language and
-- direction of its public revision, and when that was saved and its
-- render last drawn again.
SELECT p.slug, p.menu_place, r.title, r.display_title, r.lang, r.dir, r.saved_at, r.rendered_at
FROM posts AS p
CROSS JOIN revisions AS r ON r.post_id = p.id AND r.role = 'public'
WHERE p.blog_id = sqlc.arg(blog_id) AND p.state = 'published' AND p.kind = 'page'
ORDER BY p.menu_place, p.id
LIMIT sqlc.arg(most);

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
