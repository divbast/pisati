-- name: InsertAdminHistory :exec
-- InsertAdminHistory stores one entry of the panel's history.
INSERT INTO admin_history (
    at, by_kind, by_user, by_public, kind, target_kind, target_user, target_blog, target_public, target_name,
    old_value, new_value, reason
)
VALUES (
    sqlc.arg(at), sqlc.arg(by_kind), sqlc.narg(by_user), sqlc.narg(by_public), sqlc.arg(kind), sqlc.arg(target_kind),
    sqlc.narg(target_user), sqlc.narg(target_blog), sqlc.narg(target_public), sqlc.narg(target_name),
    sqlc.narg(old_value), sqlc.narg(new_value), sqlc.narg(reason)
);

-- name: AdminHistoryBefore :many
-- AdminHistoryBefore returns at most batch of the history's entries whose
-- IDs come before before, the newest first, each with the username of
-- the admin who made it, NULL for the command line and once the account
-- is gone.
SELECT h.id, h.at, h.by_kind, u.username AS by_username, h.by_public, h.kind, h.target_kind,
    h.target_user IS NOT NULL AS user_exists, h.target_blog IS NOT NULL AS blog_exists, h.target_public, h.target_name,
    h.old_value, h.new_value, h.reason
FROM admin_history AS h
LEFT JOIN users AS u ON u.id = h.by_user
WHERE h.id < sqlc.arg(before)
ORDER BY h.id DESC
LIMIT sqlc.arg(batch);

-- name: SweepAdminHistory :execrows
-- SweepAdminHistory deletes at most batch of the history's entries made
-- before before, the oldest first, and returns how many it deleted.
DELETE FROM admin_history
WHERE id IN (
    SELECT old.id FROM admin_history AS old
    WHERE old.at < sqlc.arg(before)
    ORDER BY old.at
    LIMIT sqlc.arg(batch)
);

-- name: BlogByName :one
-- BlogByName returns the blog named name, as an admin names one: its ID,
-- public ID, writer and standing.
SELECT id, public_id, user_id, name, standing FROM blogs WHERE name = ?;

-- name: SetBlogStanding :execrows
-- SetBlogStanding gives the blog id the standing standing, with the
-- reason its writer is shown, empty for none, and when it changed, and
-- returns how many rows it changed: 1, or 0 when there is no such blog.
UPDATE blogs SET standing = sqlc.arg(standing), standing_reason = sqlc.arg(reason), standing_at = sqlc.arg(at)
WHERE id = sqlc.arg(id);

-- name: BlogsHeld :one
-- BlogsHeld returns what keeps the account id from making a new blog:
-- own, its own block, 1 once one of its blogs was deleted while
-- suspended; and suspended, 1 while one of its blogs is suspended.
SELECT u.blogs_held AS own, CAST(EXISTS (
    SELECT 1 FROM blogs AS b WHERE b.user_id = u.id AND b.standing = 'suspended'
) AS INTEGER) AS suspended
FROM users AS u
WHERE u.id = ?;

-- name: SetBlogsHeld :exec
-- SetBlogsHeld sets the account id's own block on new blogs to held, 1
-- or 0.
UPDATE users SET blogs_held = sqlc.arg(held) WHERE id = sqlc.arg(id);

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
