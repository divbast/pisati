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

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
