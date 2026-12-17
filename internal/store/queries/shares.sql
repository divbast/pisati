-- name: UpsertShare :exec
-- UpsertShare stores the share link of the post post_id, by its token's
-- hash, in place of the one it had.
INSERT INTO share_links (post_id, token_hash, created_at, expires_at) VALUES (?, ?, ?, ?)
ON CONFLICT (post_id) DO UPDATE SET token_hash = excluded.token_hash, created_at = excluded.created_at,
    expires_at = excluded.expires_at;

-- name: ShareByHash :one
-- ShareByHash returns the share link whose token hashes to token_hash,
-- with what decides whether it shows its post: when it was made and
-- expires, the post and its state, its writer's account's state and
-- role, and its blog's standing.
SELECT s.post_id, s.created_at, s.expires_at, p.public_id, p.blog_id, p.state, p.version, b.user_id,
    u.state AS writer_state, u.role AS writer_role, b.standing
FROM share_links AS s
JOIN posts AS p ON p.id = s.post_id
JOIN blogs AS b ON b.id = p.blog_id
JOIN users AS u ON u.id = b.user_id
WHERE s.token_hash = ?;

-- name: ShareOfPost :one
-- ShareOfPost returns when the share link of the post post_id was made
-- and expires; no row when it has none.
SELECT created_at, expires_at FROM share_links WHERE post_id = ?;

-- name: DeleteShare :execrows
-- DeleteShare deletes the share link of the post post_id, and returns how
-- many rows it deleted: 1, or 0 when it had none.
DELETE FROM share_links WHERE post_id = ?;

-- name: DeleteExpiredShares :execrows
-- DeleteExpiredShares deletes at most batch of the share links that have
-- expired at now, the earliest first, and returns how many it deleted.
DELETE FROM share_links
WHERE post_id IN (
    SELECT old.post_id FROM share_links AS old
    WHERE old.expires_at <= sqlc.arg(now)
    ORDER BY old.expires_at
    LIMIT sqlc.arg(batch)
);

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
