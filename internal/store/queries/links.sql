-- name: DeleteUserLinks :exec
-- DeleteUserLinks deletes the one-time link of the account user_id, if it
-- has one: a new link replaces it.
DELETE FROM one_time_links WHERE user_id = ?;

-- name: InsertLink :exec
-- InsertLink stores a new one-time link of the account user_id, by its
-- token's hash.
INSERT INTO one_time_links (token_hash, user_id, purpose, created_at, expires_at) VALUES (?, ?, ?, ?, ?);

-- name: LiveLink :one
-- LiveLink returns the one-time link whose token hashes to token_hash,
-- when it is live at now: its purpose, and its account's username and
-- state.
SELECT l.purpose, u.username, u.state
FROM one_time_links AS l
JOIN users AS u ON u.id = l.user_id
WHERE l.token_hash = sqlc.arg(token_hash) AND l.expires_at > sqlc.arg(now);

-- name: SpendLink :one
-- SpendLink deletes the one-time link whose token hashes to token_hash,
-- when it is live at now, and returns its account and its purpose: of two
-- requests that spend it at once, one alone finds it.
DELETE FROM one_time_links
WHERE token_hash = sqlc.arg(token_hash) AND expires_at > sqlc.arg(now)
RETURNING user_id, purpose;

-- name: SweepLinks :execrows
-- SweepLinks deletes at most batch of the one-time links that expire at
-- now or before, those that expired first first, and returns how many it
-- deleted.
DELETE FROM one_time_links
WHERE id IN (
    SELECT old.id FROM one_time_links AS old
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
