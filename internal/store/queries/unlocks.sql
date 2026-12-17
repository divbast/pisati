-- name: UnlockBlogNamed :one
-- UnlockBlogNamed returns what an unlock needs of the blog name: its ID
-- and public ID, visibility, standing and password hash, and its writer's
-- account's state.
SELECT b.id, b.public_id, b.visibility, b.standing, b.password_hash, u.state AS writer_state
FROM blogs AS b
JOIN users AS u ON u.id = b.user_id
WHERE b.name = ?;

-- name: UnlockBlogByID :one
-- UnlockBlogByID returns what UnlockBlogNamed does, of the blog id, for
-- the transaction that stores an unlock to check it again.
SELECT b.id, b.public_id, b.visibility, b.standing, b.password_hash, u.state AS writer_state
FROM blogs AS b
JOIN users AS u ON u.id = b.user_id
WHERE b.id = ?;

-- name: InsertBlogUnlock :exec
-- InsertBlogUnlock stores an unlock of the blog blog_id: its token's
-- SHA-256, and when it was made and expires.
INSERT INTO blog_unlocks (token_hash, blog_id, created_at, expires_at) VALUES (?, ?, ?, ?);

-- name: BlogUnlockLive :one
-- BlogUnlockLive reports whether token_hash is the hash of an unlock of
-- the blog blog_id that has not expired at now.
SELECT CAST(EXISTS (
    SELECT 1 FROM blog_unlocks AS l
    WHERE l.token_hash = sqlc.arg(token_hash) AND l.blog_id = sqlc.arg(blog_id) AND l.expires_at > sqlc.arg(now)
) AS INTEGER) AS live;

-- name: EndBlogUnlocks :execrows
-- EndBlogUnlocks deletes every unlock of the blog blog_id, and returns how
-- many it deleted.
DELETE FROM blog_unlocks WHERE blog_id = ?;

-- name: SweepBlogUnlocks :execrows
-- SweepBlogUnlocks deletes at most batch of the unlocks expired at now,
-- those that expired first first, and returns how many it deleted.
DELETE FROM blog_unlocks
WHERE token_hash IN (
    SELECT old.token_hash FROM blog_unlocks AS old
    WHERE old.expires_at <= sqlc.arg(now)
    ORDER BY old.expires_at
    LIMIT sqlc.arg(batch)
);

-- name: UpgradeBlogPasswordHash :execrows
-- UpgradeBlogPasswordHash stores upgraded, a new hash of the password
-- that checked hashes, made with today's params, as the password hash of
-- the blog id, only while the blog still holds checked, so that it never
-- replaces a password changed meanwhile. The password is the same, so it
-- ends no unlock and leaves changed_at as it is. It returns how many rows
-- it changed: 1, or 0.
UPDATE blogs SET password_hash = sqlc.arg(upgraded)
WHERE id = sqlc.arg(id) AND password_hash = sqlc.arg(checked);

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
