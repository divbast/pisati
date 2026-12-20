-- name: InsertAppCode :one
INSERT INTO app_codes (digest, user_id, blog_id, client_id, client_name, redirect_uri, challenge,
    may_read, may_create, may_update, may_delete, may_draft, profile, life, created_at, expires_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id;

-- name: SpendAppCode :one
UPDATE app_codes SET used_at = CAST(sqlc.arg(now) AS INTEGER)
WHERE digest = sqlc.arg(digest) AND used_at IS NULL AND expires_at > sqlc.arg(now)
RETURNING *;

-- name: AppCodeByDigest :one
SELECT * FROM app_codes WHERE digest = ?;

-- name: SetAppCodeToken :exec
UPDATE app_codes SET token_id = ? WHERE id = ?;

-- name: RevokeCodeToken :one
UPDATE api_tokens SET ended_at = CAST(sqlc.arg(now) AS INTEGER), ended_why = 'revoked'
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id) AND ended_at IS NULL AND expires_at > sqlc.arg(now)
RETURNING name;

-- name: InvalidateAppCodesOfUser :exec
UPDATE app_codes SET used_at = CAST(sqlc.arg(now) AS INTEGER)
WHERE user_id = sqlc.arg(user_id) AND used_at IS NULL;

-- name: SweepAppCodes :execrows
DELETE FROM app_codes WHERE created_at < sqlc.arg(cutoff);

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
