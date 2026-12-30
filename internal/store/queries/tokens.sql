-- name: InsertToken :one
-- InsertToken adds a token of user_id, named name, whose SHA-256 is
-- digest, a personal one or, with app_client_id and app_name, the one of
-- that app, with the five things it may do and whether it reaches every
-- blog of its account, made at created_at and working until expires_at,
-- and returns its row ID.
INSERT INTO api_tokens (public_id, user_id, name, digest, may_read, may_create, may_update, may_delete, may_draft, app_client_id, app_name, all_blogs,
    created_at, expires_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
RETURNING id;

-- name: InsertTokenBlog :exec
-- InsertTokenBlog limits the token token_id to the blog blog_id, as one
-- of its blogs.
INSERT INTO api_token_blogs (token_id, blog_id) VALUES (?, ?);

-- name: TokenByDigest :one
-- TokenByDigest returns the token whose SHA-256 is digest, with its
-- account's public ID, username, role, state and when it was made, and
-- the site's switches for the API and writing apps, in one read: no row
-- when no token has the digest.
SELECT t.id, t.public_id, t.user_id, t.name, t.may_read, t.may_create, t.may_update, t.may_delete, t.may_draft, t.app_client_id, t.app_name, t.all_blogs,
    t.created_at, t.expires_at, t.last_used_at, t.ended_at, t.ended_why, t.refused_logged_at,
    u.public_id AS user_public_id, u.username AS user_username, u.role AS user_role, u.state AS user_state,
    u.created_at AS user_created_at, s.api AS site_api, s.apps AS site_apps
FROM api_tokens AS t
JOIN users AS u ON u.id = t.user_id
JOIN site_settings AS s ON s.id = 1
WHERE t.digest = ?;

-- name: TokenBlogs :many
-- TokenBlogs returns the ID, public ID and name of each blog the token
-- token_id is limited to, the lowest ID first.
SELECT b.id, b.public_id, b.name, b.lang, b.dir, b.maths, b.time_zone
FROM api_token_blogs AS tb
JOIN blogs AS b ON b.id = tb.blog_id
WHERE tb.token_id = ?
ORDER BY tb.blog_id;

-- name: TokenOfUser :one
-- TokenOfUser returns the token whose public ID is public_id when it is
-- one of user_id: no row for another account's token, or none.
SELECT id, public_id, name, may_read, may_create, may_update, may_delete, may_draft, app_client_id, app_name, all_blogs, created_at, expires_at,
    last_used_at, ended_at, ended_why
FROM api_tokens
WHERE public_id = ? AND user_id = ?;

-- name: TokensOfUser :many
-- TokensOfUser returns the tokens of user_id, the newest first.
SELECT id, public_id, name, may_read, may_create, may_update, may_delete, may_draft, app_client_id, app_name, all_blogs, created_at, expires_at,
    last_used_at, ended_at, ended_why
FROM api_tokens
WHERE user_id = ?
ORDER BY created_at DESC, id DESC;

-- name: CountLiveTokens :one
-- CountLiveTokens returns how many tokens of user_id have not ended and
-- are not yet past their expiry at now.
SELECT count(*) FROM api_tokens WHERE user_id = sqlc.arg(user_id) AND ended_at IS NULL AND expires_at > sqlc.arg(now);

-- name: RevokeToken :execrows
-- RevokeToken ends the token whose public ID is public_id, if it is one
-- of user_id and has not ended, as revoked at now, and returns how many
-- tokens it ended.
UPDATE api_tokens SET ended_at = CAST(sqlc.arg(now) AS INTEGER), ended_why = 'revoked'
WHERE public_id = sqlc.arg(public_id) AND user_id = sqlc.arg(user_id) AND ended_at IS NULL;

-- name: EndTokensOfUser :execrows
-- EndTokensOfUser ends every token of user_id that has not ended and is
-- not past its expiry at now, as why at now, and returns how many it
-- ended.
UPDATE api_tokens SET ended_at = CAST(sqlc.arg(now) AS INTEGER), ended_why = CAST(sqlc.arg(why) AS TEXT)
WHERE user_id = sqlc.arg(user_id) AND ended_at IS NULL AND expires_at > CAST(sqlc.arg(now) AS INTEGER);

-- name: TouchToken :exec
-- TouchToken sets the last use of the token token_id to now, where it has
-- none or its last use is before bound.
UPDATE api_tokens SET last_used_at = CAST(sqlc.arg(now) AS INTEGER)
WHERE id = sqlc.arg(id) AND (last_used_at IS NULL OR last_used_at < CAST(sqlc.arg(bound) AS INTEGER));

-- name: MarkTokenRefused :execrows
-- MarkTokenRefused sets the last refused use of the token token_id,
-- written to the security log, to now, where it has none or it is before
-- bound, and returns how many tokens it changed: 1 when the refusal is to
-- be logged.
UPDATE api_tokens SET refused_logged_at = CAST(sqlc.arg(now) AS INTEGER)
WHERE id = sqlc.arg(id) AND (refused_logged_at IS NULL OR refused_logged_at < CAST(sqlc.arg(bound) AS INTEGER));

-- name: SweepTokens :execrows
-- SweepTokens deletes the tokens that ended, or whose expiry came, before
-- cutoff, and returns how many it deleted.
DELETE FROM api_tokens WHERE ended_at < CAST(sqlc.arg(cutoff) AS INTEGER) OR expires_at < CAST(sqlc.arg(cutoff) AS INTEGER);

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
