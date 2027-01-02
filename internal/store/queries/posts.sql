-- name: InsertPost :one
-- InsertPost stores a new post of the blog blog_id, and returns its ID.
INSERT INTO posts (public_id, blog_id, kind, state, slug, writer_date, scheduled_at, first_public_at, menu_place,
    create_key, title, body, font, lang, dir, rich, version, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
RETURNING id;

-- name: PostByCreateKey :one
-- PostByCreateKey returns the public ID of the post of the blog blog_id
-- that the pad page whose key is create_key made, so that the same form
-- sent twice makes one post.
SELECT public_id FROM posts WHERE blog_id = ? AND create_key = ?;

-- name: CountPostsOfBlog :one
-- CountPostsOfBlog returns how many posts and pages, together, the blog
-- blog_id has, and how many of them are pages.
SELECT count(*) AS posts, CAST(coalesce(sum(kind = 'page'), 0) AS INTEGER) AS pages FROM posts WHERE blog_id = ?;

-- name: HighestMenuPlace :one
-- HighestMenuPlace returns the highest place in the menu of the blog
-- blog_id that one of its pages has, 0 for no page.
SELECT CAST(coalesce(max(menu_place), 0) AS INTEGER) FROM posts WHERE blog_id = ? AND kind = 'page';

-- name: OwnedPostBySlug :one
-- An old slug can belong to a blog the post has left. Check ownership
-- of both and return their IDs so the caller can check its reach.
SELECT p.public_id, sl.blog_id AS address_blog, p.blog_id AS post_blog
FROM blogs AS b
JOIN post_slugs AS sl ON sl.blog_id = b.id
JOIN posts AS p ON p.id = sl.post_id
JOIN blogs AS dest ON dest.id = p.blog_id AND dest.user_id = b.user_id
WHERE b.name = ? AND sl.slug = ? AND b.user_id = ?;

-- name: OwnedPost :one
-- OwnedPost returns the post whose public ID is public_id, with its blog
-- and the blog's standing, when the account user_id owns its blog, and no
-- row otherwise: a post of another account and no post at all look the
-- same.
SELECT p.id, p.public_id, p.blog_id, p.kind, p.state, p.slug, p.writer_date, p.scheduled_at, p.first_public_at,
    p.menu_place, p.title, p.body, p.font, p.lang, p.dir, p.rich, p.version, p.created_at, p.updated_at,
    b.public_id AS blog_public_id, b.name AS blog_name, b.time_zone AS blog_time_zone, b.maths AS blog_maths,
    b.standing AS blog_standing
FROM posts AS p
JOIN blogs AS b ON b.id = p.blog_id
WHERE p.public_id = sqlc.arg(public_id) AND b.user_id = sqlc.arg(user_id);

-- name: PostsOfBlog :many
-- PostsOfBlog returns at most most of the posts and pages of the blog
-- blog_id in the state state, the latest writer's date first, and those
-- with none last.
SELECT id, public_id, kind, state, slug, writer_date, scheduled_at, first_public_at, menu_place, title, version,
    updated_at
FROM posts
WHERE blog_id = sqlc.arg(blog_id) AND state = sqlc.arg(state)
ORDER BY writer_date DESC, id DESC
LIMIT sqlc.arg(most);

-- name: SaveWorkingCopy :execrows
-- SaveWorkingCopy replaces the working copy of the post id when it is at
-- version, moving it one version on, and returns how many rows it
-- changed: 1, or 0 when the post is at another version or there is none.
UPDATE posts
SET title = sqlc.arg(title), body = sqlc.arg(body), font = sqlc.arg(font), lang = sqlc.arg(lang), dir = sqlc.arg(dir),
    rich = sqlc.arg(rich), version = version + 1, updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) AND version = sqlc.arg(version);

-- name: SetPostState :execrows
-- SetPostState replaces the state, dates, kind and place of the post id,
-- and returns how many rows it changed: 1, or 0 when there is no such
-- post.
UPDATE posts
SET kind = sqlc.arg(kind), state = sqlc.arg(state), writer_date = sqlc.arg(writer_date),
    scheduled_at = sqlc.arg(scheduled_at), first_public_at = sqlc.arg(first_public_at),
    menu_place = sqlc.arg(menu_place), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id);

-- name: SetPostSlug :execrows
-- SetPostSlug replaces the current slug of the post id, which post_slugs
-- holds too, and returns how many rows it changed: 1, or 0 when there is
-- no such post.
UPDATE posts SET slug = sqlc.arg(slug), updated_at = sqlc.arg(updated_at) WHERE id = sqlc.arg(id);

-- name: MovePost :execrows
-- MovePost moves the post id to the blog blog_id, at the slug slug, and
-- returns how many rows it changed: 1, or 0 when there is no such post.
UPDATE posts SET blog_id = sqlc.arg(blog_id), slug = sqlc.arg(slug), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id);

-- name: DuePost :one
-- DuePost returns what the publish job of the post id decides by: its
-- state and dates, its version, its blog, its writer's account's state,
-- and its blog's standing; no row when the post is gone.
SELECT p.id, p.public_id, p.blog_id, p.kind, p.state, p.slug, p.writer_date, p.scheduled_at, p.first_public_at,
    p.menu_place, p.version, b.user_id, u.state AS writer_state, b.standing
FROM posts AS p
JOIN blogs AS b ON b.id = p.blog_id
JOIN users AS u ON u.id = b.user_id
WHERE p.id = ?;

-- name: ScheduledBefore :many
-- ScheduledBefore returns at most most of the IDs of the scheduled posts
-- whose time is at or before before, the earliest first.
SELECT id FROM posts
WHERE state = 'scheduled' AND scheduled_at <= sqlc.arg(before)
ORDER BY scheduled_at
LIMIT sqlc.arg(most);

-- name: PostsOfUserFrom :many
-- PostsOfUserFrom returns at most most of the IDs of the posts of the
-- account user_id's blogs above after, in order, for a job that renders
-- them again.
SELECT p.id FROM posts AS p
JOIN blogs AS b ON b.id = p.blog_id
WHERE b.user_id = sqlc.arg(user_id) AND p.id > sqlc.arg(after)
ORDER BY p.id
LIMIT sqlc.arg(most);

-- name: PostsOfBlogFrom :many
-- PostsOfBlogFrom returns at most most of the IDs of the posts of the
-- blog blog_id above after, in order, for a job that renders them again.
SELECT id FROM posts
WHERE blog_id = sqlc.arg(blog_id) AND id > sqlc.arg(after)
ORDER BY id
LIMIT sqlc.arg(most);

-- name: DeletePost :execrows
-- DeletePost deletes the post id, and with it its revisions, its working
-- render, its slugs, its tags and its share link, and returns how many
-- rows it deleted: 1, or 0 when there is no such post.
DELETE FROM posts WHERE id = ?;

-- name: DraftsOfBlog :many
-- DraftsOfBlog returns at most most of the draft posts of the blog
-- blog_id, past the first skip, the last saved first, as
-- the list of its posts shows them: each post's state, dates, kind,
-- place in the menu, title and when its working copy was saved; the
-- display title of its newest revision, '' for none; and whether its
-- working copy differs from the revision its readers see, its public one
-- when published and its scheduled one when scheduled, 0 for a draft.
SELECT p.public_id, p.kind, p.state, p.writer_date, p.scheduled_at, p.first_public_at, p.menu_place, p.title,
    p.updated_at,
    CAST(coalesce((
        SELECT n.display_title FROM revisions AS n WHERE n.post_id = p.id ORDER BY n.number DESC LIMIT 1
    ), '') AS TEXT) AS newest_display_title,
    CAST(coalesce((
        SELECT NOT (r.title = p.title AND r.body = p.body AND r.font = p.font AND r.lang = p.lang AND r.dir = p.dir)
        FROM revisions AS r
        WHERE r.post_id = p.id AND r.role = CASE p.state WHEN 'published' THEN 'public' ELSE 'scheduled' END
    ), p.state <> 'draft') AS INTEGER) AS changed
FROM posts AS p
WHERE p.blog_id = sqlc.arg(blog_id) AND p.kind = 'post' AND p.state = 'draft'
ORDER BY p.updated_at DESC, p.id DESC
LIMIT sqlc.arg(most) OFFSET sqlc.arg(skip);

-- name: ScheduledOfBlog :many
-- ScheduledOfBlog returns at most most of the scheduled posts of the
-- blog blog_id, past the first skip, the soonest first, as
-- the list of its posts shows them: each post's state, dates, kind,
-- place in the menu, title and when its working copy was saved; the
-- display title of its newest revision, '' for none; and whether its
-- working copy differs from the revision its readers see, its public one
-- when published and its scheduled one when scheduled, 0 for a draft.
SELECT p.public_id, p.kind, p.state, p.writer_date, p.scheduled_at, p.first_public_at, p.menu_place, p.title,
    p.updated_at,
    CAST(coalesce((
        SELECT n.display_title FROM revisions AS n WHERE n.post_id = p.id ORDER BY n.number DESC LIMIT 1
    ), '') AS TEXT) AS newest_display_title,
    CAST(coalesce((
        SELECT NOT (r.title = p.title AND r.body = p.body AND r.font = p.font AND r.lang = p.lang AND r.dir = p.dir)
        FROM revisions AS r
        WHERE r.post_id = p.id AND r.role = CASE p.state WHEN 'published' THEN 'public' ELSE 'scheduled' END
    ), p.state <> 'draft') AS INTEGER) AS changed
FROM posts AS p
WHERE p.blog_id = sqlc.arg(blog_id) AND p.kind = 'post' AND p.state = 'scheduled'
ORDER BY p.scheduled_at, p.id
LIMIT sqlc.arg(most) OFFSET sqlc.arg(skip);

-- name: PublishedOfBlog :many
-- PublishedOfBlog returns at most most of the published posts of the
-- blog blog_id, past the first skip, the latest by the blog's order (its
-- writer's date, else when it first went public) first, as
-- the list of its posts shows them: each post's state, dates, kind,
-- place in the menu, title and when its working copy was saved; the
-- display title of its newest revision, '' for none; and whether its
-- working copy differs from the revision its readers see, its public one
-- when published and its scheduled one when scheduled, 0 for a draft.
SELECT p.public_id, p.kind, p.state, p.writer_date, p.scheduled_at, p.first_public_at, p.menu_place, p.title,
    p.updated_at,
    CAST(coalesce((
        SELECT n.display_title FROM revisions AS n WHERE n.post_id = p.id ORDER BY n.number DESC LIMIT 1
    ), '') AS TEXT) AS newest_display_title,
    CAST(coalesce((
        SELECT NOT (r.title = p.title AND r.body = p.body AND r.font = p.font AND r.lang = p.lang AND r.dir = p.dir)
        FROM revisions AS r
        WHERE r.post_id = p.id AND r.role = CASE p.state WHEN 'published' THEN 'public' ELSE 'scheduled' END
    ), p.state <> 'draft') AS INTEGER) AS changed
FROM posts AS p
WHERE p.blog_id = sqlc.arg(blog_id) AND p.kind = 'post' AND p.state = 'published'
ORDER BY p.ordered_at DESC, p.id DESC
LIMIT sqlc.arg(most) OFFSET sqlc.arg(skip);

-- name: PagesOfBlog :many
-- PagesOfBlog returns at most most of the pages of the blog blog_id, in
-- any state, past the first skip, by their place in the menu, as
-- the list of its posts shows them: each post's state, dates, kind,
-- place in the menu, title and when its working copy was saved; the
-- display title of its newest revision, '' for none; and whether its
-- working copy differs from the revision its readers see, its public one
-- when published and its scheduled one when scheduled, 0 for a draft.
SELECT p.public_id, p.kind, p.state, p.writer_date, p.scheduled_at, p.first_public_at, p.menu_place, p.title,
    p.updated_at,
    CAST(coalesce((
        SELECT n.display_title FROM revisions AS n WHERE n.post_id = p.id ORDER BY n.number DESC LIMIT 1
    ), '') AS TEXT) AS newest_display_title,
    CAST(coalesce((
        SELECT NOT (r.title = p.title AND r.body = p.body AND r.font = p.font AND r.lang = p.lang AND r.dir = p.dir)
        FROM revisions AS r
        WHERE r.post_id = p.id AND r.role = CASE p.state WHEN 'published' THEN 'public' ELSE 'scheduled' END
    ), p.state <> 'draft') AS INTEGER) AS changed
FROM posts AS p
WHERE p.blog_id = sqlc.arg(blog_id) AND p.kind = 'page'
ORDER BY p.menu_place, p.id
LIMIT sqlc.arg(most) OFFSET sqlc.arg(skip);

-- name: BlogIDOfPost :one
-- BlogIDOfPost returns the blog of the post id.
SELECT blog_id FROM posts WHERE id = sqlc.arg(id);

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
