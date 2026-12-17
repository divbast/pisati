-- name: ReaderPosts :many
-- ReaderPosts returns at most most of the published posts, not pages, of
-- the public blogs in normal standing of active accounts, after the first
-- skip, those that went public last first: each with what the reader shows
-- of it, its public revision's summary, titles and tags, and what made its
-- render; its blog's name, title, visibility, standing and maths switch;
-- and its writer's username, state and role. It walks
-- posts_by_first_public from its newest end, so it reads the rows it shows
-- and those it skips.
SELECT p.id, p.slug, p.first_public_at, r.id AS revision_id, r.title, r.lang, r.dir, r.saved_at, r.rendered_at,
    r.summary, r.display_title, r.renderer_version, r.rendered_role, r.render_stamp, b.name AS blog_name,
    b.title AS blog_title, b.visibility, b.standing, b.maths, b.user_id, u.username, u.state AS writer_state,
    u.role AS writer_role, CAST('' AS TEXT) AS written
FROM posts AS p INDEXED BY posts_by_first_public
CROSS JOIN revisions AS r ON r.post_id = p.id AND r.role = 'public'
CROSS JOIN blogs AS b ON b.id = p.blog_id
CROSS JOIN users AS u ON u.id = b.user_id
WHERE p.state = 'published' AND p.kind = 'post' AND b.visibility = 'public' AND b.standing = 'normal'
    AND u.state = 'active'
ORDER BY p.first_public_at DESC, p.id DESC
LIMIT sqlc.arg(most) OFFSET sqlc.arg(skip);

-- name: ReaderTaggedPosts :many
-- ReaderTaggedPosts returns what ReaderPosts does, of the posts whose
-- public revision has the tag tag_key, each with the tag as it writes
-- it.
SELECT p.id, p.slug, p.first_public_at, r.id AS revision_id, r.title, r.lang, r.dir, r.saved_at, r.rendered_at,
    r.summary, r.display_title, r.renderer_version, r.rendered_role, r.render_stamp, b.name AS blog_name,
    b.title AS blog_title, b.visibility, b.standing, b.maths, b.user_id, u.username, u.state AS writer_state,
    u.role AS writer_role, t.written
FROM post_tags AS t
CROSS JOIN posts AS p ON p.id = t.post_id AND p.blog_id = t.blog_id
CROSS JOIN revisions AS r ON r.post_id = p.id AND r.role = 'public'
CROSS JOIN blogs AS b ON b.id = p.blog_id
CROSS JOIN users AS u ON u.id = b.user_id
WHERE t.tag_key = sqlc.arg(tag_key) AND p.state = 'published' AND p.kind = 'post' AND b.visibility = 'public'
    AND b.standing = 'normal' AND u.state = 'active'
ORDER BY p.first_public_at DESC, p.id DESC
LIMIT sqlc.arg(most) OFFSET sqlc.arg(skip);

-- name: ReaderFeedPosts :many
-- ReaderFeedPosts returns at most most of the published posts, not pages,
-- of the public blogs in normal standing of active accounts, those that
-- went public last first, as the reader's feed lists them: each one's ID
-- and public ID, and its blog's name. It walks posts_by_first_public as
-- ReaderPosts does.
SELECT p.id, p.public_id, b.name AS blog_name
FROM posts AS p INDEXED BY posts_by_first_public
CROSS JOIN blogs AS b ON b.id = p.blog_id
CROSS JOIN users AS u ON u.id = b.user_id
WHERE p.state = 'published' AND p.kind = 'post' AND b.visibility = 'public' AND b.standing = 'normal'
    AND u.state = 'active'
ORDER BY p.first_public_at DESC, p.id DESC
LIMIT sqlc.arg(most);

-- name: FeedPostsOfBlog :many
-- FeedPostsOfBlog returns at most most of the published posts, not
-- pages, of the blog blog_id, those that went public last first, as
-- NewestPostsOfBlog returns each, walking posts_by_blog_first_public.
SELECT p.id, p.public_id, p.kind, p.slug, p.writer_date, p.first_public_at, r.id AS revision_id, r.title, r.font,
    r.lang, r.dir, r.saved_at, r.rendered_at, r.html, r.excerpt_html, r.summary, r.display_title, r.tags,
    r.needs_maths, r.needs_styles, r.frame_origins, r.media_origins, r.signature_hidden, r.maths_failed,
    r.renderer_version, r.rendered_role, r.render_stamp, p.ordered_at
FROM posts AS p
CROSS JOIN revisions AS r ON r.post_id = p.id AND r.role = 'public'
WHERE p.blog_id = sqlc.arg(blog_id) AND p.kind = 'post' AND p.state = 'published'
ORDER BY p.first_public_at DESC, p.id DESC
LIMIT sqlc.arg(most);

-- name: FeedTaggedPostsOfBlog :many
-- FeedTaggedPostsOfBlog returns what FeedPostsOfBlog does, of the posts
-- whose public revision has the tag tag_key.
SELECT p.id, p.public_id, p.kind, p.slug, p.writer_date, p.first_public_at, r.id AS revision_id, r.title, r.font,
    r.lang, r.dir, r.saved_at, r.rendered_at, r.html, r.excerpt_html, r.summary, r.display_title, r.tags,
    r.needs_maths, r.needs_styles, r.frame_origins, r.media_origins, r.signature_hidden, r.maths_failed,
    r.renderer_version, r.rendered_role, r.render_stamp, p.ordered_at
FROM post_tags AS t
CROSS JOIN posts AS p ON p.id = t.post_id
CROSS JOIN revisions AS r ON r.post_id = p.id AND r.role = 'public'
WHERE t.blog_id = sqlc.arg(blog_id) AND t.tag_key = sqlc.arg(tag_key) AND p.blog_id = sqlc.arg(blog_id)
    AND p.kind = 'post' AND p.state = 'published'
ORDER BY p.first_public_at DESC, p.id DESC
LIMIT sqlc.arg(most);

-- name: FeedPostsByID :many
-- FeedPostsByID returns those of the posts ids that are published posts,
-- not pages, of the blog blog_id, as FeedPostsOfBlog returns each: the
-- reader's feed reads a blog's entries again in the snapshot that read
-- the blog.
SELECT p.id, p.public_id, p.kind, p.slug, p.writer_date, p.first_public_at, r.id AS revision_id, r.title, r.font,
    r.lang, r.dir, r.saved_at, r.rendered_at, r.html, r.excerpt_html, r.summary, r.display_title, r.tags,
    r.needs_maths, r.needs_styles, r.frame_origins, r.media_origins, r.signature_hidden, r.maths_failed,
    r.renderer_version, r.rendered_role, r.render_stamp, p.ordered_at
FROM posts AS p
CROSS JOIN revisions AS r ON r.post_id = p.id AND r.role = 'public'
WHERE p.blog_id = sqlc.arg(blog_id) AND p.id IN (sqlc.slice(ids)) AND p.kind = 'post' AND p.state = 'published'
ORDER BY p.first_public_at DESC, p.id DESC;

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

-- name: ListedBlogsChangedAt :one
-- ListedBlogsChangedAt returns when what readers see of any blog the
-- reader lists, a public blog in normal standing of an active account,
-- last changed: the newest changed_at among them, 0 for none. A post that
-- leaves the reader moves its blog's changed_at, which no post left there
-- shows.
SELECT CAST(coalesce(max(b.changed_at), 0) AS INTEGER) AS changed_at
FROM blogs AS b
JOIN users AS u ON u.id = b.user_id
WHERE b.visibility = 'public' AND b.standing = 'normal' AND u.state = 'active';
