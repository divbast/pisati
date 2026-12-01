-- name: SlugTaken :one
-- SlugTaken reports whether slug is taken in the blog blog_id by a post
-- other than post_id, as its current slug or an old one; 0 for post_id
-- counts every post's.
SELECT CAST(EXISTS (
    SELECT 1 FROM post_slugs
    WHERE blog_id = sqlc.arg(blog_id) AND slug = sqlc.arg(slug) AND post_id <> sqlc.arg(post_id)
) AS INTEGER) AS taken;

-- name: InsertSlug :exec
-- InsertSlug gives the post post_id the slug slug in the blog blog_id, as
-- its current slug when current is 1. A slug the blog holds already is
-- refused: a post that takes back one of its own old slugs deletes it
-- first.
INSERT INTO post_slugs (blog_id, slug, post_id, current, made_at) VALUES (?, ?, ?, ?, ?);

-- name: RetireCurrentSlug :execrows
-- RetireCurrentSlug makes the current slug of the post post_id an old
-- one, and returns how many rows it changed: 1, or 0 when it has none.
UPDATE post_slugs SET current = 0 WHERE post_id = ? AND current = 1;

-- name: OldSlugsOfPost :many
-- OldSlugsOfPost returns the old slugs of the post post_id, with their
-- blogs, the oldest first, and by slug among those made at one time.
SELECT blog_id, slug, made_at FROM post_slugs WHERE post_id = ? AND current = 0 ORDER BY made_at, slug;

-- name: DeleteSlug :execrows
-- DeleteSlug deletes the slug slug of the blog blog_id, and returns how
-- many rows it deleted.
DELETE FROM post_slugs WHERE blog_id = ? AND slug = ?;

-- name: DeleteSlugsOfPost :execrows
-- DeleteSlugsOfPost deletes every slug of the post post_id, as a draft's
-- are when it moves, and returns how many rows it deleted.
DELETE FROM post_slugs WHERE post_id = ?;

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
