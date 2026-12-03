-- name: DeleteTags :exec
-- DeleteTags deletes the tags the post post_id records. With InsertTag,
-- in one transaction, it replaces them.
DELETE FROM post_tags WHERE post_id = ?;

-- name: InsertTag :exec
-- InsertTag records the tag whose key is tag_key, first written as
-- written, of the post post_id in the blog blog_id.
INSERT INTO post_tags (post_id, blog_id, tag_key, written) VALUES (?, ?, ?, ?);

-- name: MoveTags :exec
-- MoveTags moves the tags the post post_id records to the blog blog_id,
-- as the post moves there.
UPDATE post_tags SET blog_id = sqlc.arg(blog_id) WHERE post_id = sqlc.arg(post_id);

-- name: TagsOfPost :many
-- TagsOfPost returns the tags the post post_id records, by key.
SELECT tag_key, written FROM post_tags WHERE post_id = ? ORDER BY tag_key;

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
