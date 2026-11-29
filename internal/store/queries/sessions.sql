-- name: InsertSession :exec
-- InsertSession stores a new session of the account user_id.
INSERT INTO sessions (
    public_id, id_hash, user_id, method, role_seen, agent_browser, agent_system,
    from_link, signed_in_at, step_up_at, created_at, last_seen_at, expires_at
)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetSession :one
-- GetSession returns the session whose ID hashes to id_hash, in one read
-- with its account and the sign-in methods the account holds, counted as
-- AccountByID counts them.
SELECT
    s.id, s.public_id, s.method, s.role_seen, s.agent_browser, s.agent_system, s.from_link,
    s.signed_in_at, s.step_up_at, s.created_at, s.last_seen_at, s.expires_at,
    u.id AS user_id, u.public_id AS user_public_id, u.username, u.role, u.state,
    u.created_at AS user_created_at,
    (SELECT count(*) FROM passkeys AS p WHERE p.user_id = u.id) AS passkeys,
    (SELECT count(*) FROM oidc_identities AS o WHERE o.user_id = u.id AND o.issuer = sqlc.narg(issuer)) AS providers,
    u.password_hash IS NOT NULL AS has_password,
    u.totp_secret IS NOT NULL AS has_totp
FROM sessions AS s
JOIN users AS u ON u.id = s.user_id
WHERE s.id_hash = sqlc.arg(id_hash);

-- name: SessionExists :one
-- SessionExists reports whether the session whose row is id is there
-- still.
SELECT CAST(EXISTS (SELECT 1 FROM sessions WHERE id = ?) AS INTEGER) AS found;

-- name: SessionHoldsID :one
-- SessionHoldsID reports whether the session whose row is id still has
-- the ID that hashes to id_hash: not once another request has given it a
-- new one, or ended it.
SELECT CAST(EXISTS (
    SELECT 1 FROM sessions WHERE id = sqlc.arg(id) AND id_hash = sqlc.arg(id_hash)
) AS INTEGER) AS held;

-- name: TouchSession :execrows
-- TouchSession sets a session's last_seen_at and expires_at, unless it was
-- last seen after touch_before: of two requests that find a touch due at
-- once, only the first writes. It returns how many rows it changed.
UPDATE sessions
SET last_seen_at = sqlc.arg(last_seen_at), expires_at = sqlc.arg(expires_at)
WHERE id_hash = sqlc.arg(id_hash) AND last_seen_at <= sqlc.arg(touch_before);

-- name: RotateSession :execrows
-- RotateSession gives the session id the ID hash new_hash, the method
-- method and the step-up time step_up_at, and as role_seen the role its
-- account has now, keeping every other column, so that what belongs to
-- the session stays with it. It changes nothing when the session's ID
-- hash is no longer old_hash, as when another request has replaced it, or
-- the session has ended, and returns how many rows it changed.
UPDATE sessions
SET id_hash = sqlc.arg(new_hash), method = sqlc.arg(method), step_up_at = sqlc.narg(step_up_at),
    role_seen = (SELECT u.role FROM users AS u WHERE u.id = sessions.user_id)
WHERE sessions.id = sqlc.arg(id) AND sessions.id_hash = sqlc.arg(old_hash);

-- name: PruneUserSessions :many
-- PruneUserSessions deletes the sessions of user_id that have expired at
-- now, and of its live ones all but the keep most recently used, and
-- returns the public ID and the expiry of each it deleted. Of sessions
-- last used at the same time, the newer is kept.
DELETE FROM sessions
WHERE sessions.user_id = sqlc.arg(user_id) AND (sessions.expires_at <= sqlc.arg(now) OR sessions.id IN (
    SELECT live.id FROM sessions AS live
    WHERE live.user_id = sqlc.arg(user_id) AND live.expires_at > sqlc.arg(now)
    ORDER BY live.last_seen_at DESC, live.id DESC
    LIMIT -1 OFFSET sqlc.arg(keep)
))
RETURNING public_id, expires_at;

-- name: ListUserSessions :many
-- ListUserSessions returns at most most of the sessions of user_id that
-- are live at now, the most recently used first.
SELECT public_id, agent_browser, agent_system, created_at, last_seen_at
FROM sessions
WHERE user_id = sqlc.arg(user_id) AND expires_at > sqlc.arg(now)
ORDER BY last_seen_at DESC, id DESC
LIMIT sqlc.arg(most);

-- name: DeleteSession :execrows
-- DeleteSession deletes the session id, if there is one, and returns how
-- many rows it deleted.
DELETE FROM sessions WHERE id = ?;

-- name: DeleteUserSessions :many
-- DeleteUserSessions deletes every session of user_id, and returns the
-- public ID of each it deleted.
DELETE FROM sessions WHERE user_id = ?
RETURNING public_id;

-- name: ExpiredSessions :many
-- ExpiredSessions returns at most batch of the sessions that expire at
-- now or before, those that expired first first, each with its public ID
-- and its account's, for the sweep to delete.
SELECT s.id, s.public_id, u.public_id AS user_public_id
FROM sessions AS s
JOIN users AS u ON u.id = s.user_id
WHERE s.expires_at <= sqlc.arg(now)
ORDER BY s.expires_at
LIMIT sqlc.arg(batch);

-- name: SessionEnded :one
-- SessionEnded reports whether id_hash is the hash of a session's ID that
-- has ended, or that a new ID replaced, while a cookie of it may still be
-- sent at now; or of a session that is still stored, expired or not.
SELECT EXISTS (SELECT 1 FROM ended_sessions AS e WHERE e.id_hash = sqlc.arg(id_hash) AND e.ends_at > sqlc.arg(now))
    OR EXISTS (SELECT 1 FROM sessions AS s WHERE s.id_hash = sqlc.arg(id_hash)) AS ended;

-- name: SweepEndedSessions :execrows
-- SweepEndedSessions deletes at most batch of the ended sessions' ID
-- hashes whose cookies' life has ended at now or before, those that ended
-- first first, and returns how many it deleted.
DELETE FROM ended_sessions
WHERE id_hash IN (
    SELECT old.id_hash FROM ended_sessions AS old
    WHERE old.ends_at <= sqlc.arg(now)
    ORDER BY old.ends_at
    LIMIT sqlc.arg(batch)
);

-- name: DeleteUserSession :execrows
-- DeleteUserSession deletes the session of user_id whose public ID is
-- public_id, unless it is the session keep, or has expired at now, and
-- returns how many rows it deleted: 1, or 0.
DELETE FROM sessions
WHERE user_id = sqlc.arg(user_id) AND public_id = sqlc.arg(public_id) AND id <> sqlc.arg(keep)
    AND expires_at > sqlc.arg(now);

-- name: DeleteOtherUserSessions :many
-- DeleteOtherUserSessions deletes every session of user_id but the
-- session keep and those that have expired at now, which the sweep
-- deletes, and returns the public ID of each it deleted.
DELETE FROM sessions WHERE user_id = sqlc.arg(user_id) AND id <> sqlc.arg(keep) AND expires_at > sqlc.arg(now)
RETURNING public_id;

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
