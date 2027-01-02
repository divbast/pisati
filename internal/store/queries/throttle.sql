-- name: NameFailures :one
-- NameFailures returns the failed sign-ins the throttle counts against
-- the name whose HMAC is name_hash, and when the last was: no row when it
-- counts none.
SELECT failures, last_failed_at FROM name_failures WHERE name_hash = ?;

-- name: SetNameFailures :exec
-- SetNameFailures stores failures, the last at last_failed_at, as the
-- failed sign-ins the throttle counts against the name whose HMAC is
-- name_hash.
INSERT INTO name_failures (name_hash, failures, last_failed_at)
VALUES (?, ?, ?)
ON CONFLICT (name_hash) DO UPDATE SET failures = excluded.failures, last_failed_at = excluded.last_failed_at;

-- name: DeleteNameFailures :exec
-- DeleteNameFailures deletes the failed sign-ins the throttle counts
-- against the name whose HMAC is name_hash.
DELETE FROM name_failures WHERE name_hash = ?;

-- name: NamesCounted :one
-- NamesCounted returns how many names name_failures holds.
SELECT names FROM name_failure_count WHERE id = 1;

-- name: DropOldestNames :execrows
-- DropOldestNames deletes the drop names whose last failure is the
-- oldest, but the one whose HMAC is kept, and returns how many it
-- deleted.
DELETE FROM name_failures
WHERE name_hash IN (
    SELECT old.name_hash FROM name_failures AS old
    WHERE old.name_hash <> sqlc.arg(kept)
    ORDER BY old.last_failed_at, old.name_hash
    LIMIT sqlc.arg(drop)
);

-- name: ThrottleKey :one
-- ThrottleKey returns the throttle's key, sealed: no row until it is
-- made.
SELECT sealed FROM throttle_key WHERE id = 1;

-- name: InsertThrottleKey :exec
-- InsertThrottleKey stores sealed as the throttle's key.
INSERT INTO throttle_key (id, sealed) VALUES (1, ?);

-- name: DeviceFailures :one
-- DeviceFailures returns the failed sign-ins of the browser whose device
-- cookie's token hashes to token_hash, at the account user_id, and when
-- the last was, NULL for none: no row when the browser has no row for the
-- account that lives at now.
SELECT failures, last_failed_at FROM device_cookies
WHERE token_hash = sqlc.arg(token_hash) AND user_id = sqlc.arg(user_id) AND expires_at > sqlc.arg(now);

-- name: SetDeviceFailures :execrows
-- SetDeviceFailures stores failures, the last at last_failed_at, NULL for
-- none, as the failed sign-ins of the browser whose device cookie's token
-- hashes to token_hash, at the account user_id, and returns how many rows
-- it changed: 1, or 0 when there is no such row.
UPDATE device_cookies SET failures = sqlc.arg(failures), last_failed_at = sqlc.narg(last_failed_at)
WHERE token_hash = sqlc.arg(token_hash) AND user_id = sqlc.arg(user_id);

-- name: InsertDeviceCookie :exec
-- InsertDeviceCookie stores the row of the browser whose device token for
-- the account user_id hashes to token_hash, which has signed in at now,
-- with no failures, until expires_at.
INSERT INTO device_cookies (token_hash, user_id, failures, last_failed_at, created_at, expires_at)
VALUES (sqlc.arg(token_hash), sqlc.arg(user_id), 0, NULL, sqlc.arg(now), sqlc.arg(expires_at));

-- name: RotateDeviceCookie :execrows
-- RotateDeviceCookie gives the live row of the browser whose device token
-- for the account user_id hashed to old_hash the token that hashes to
-- new_hash, with no failures, until expires_at, keeping when the browser
-- first signed in to the account, and returns how many rows it changed:
-- 1, or 0 when that token has no live row of that account.
UPDATE device_cookies
SET token_hash = sqlc.arg(new_hash), failures = 0, last_failed_at = NULL, expires_at = sqlc.arg(expires_at)
WHERE token_hash = sqlc.arg(old_hash) AND user_id = sqlc.arg(user_id) AND expires_at > sqlc.arg(now);

-- name: DeviceTokenLive :one
-- DeviceTokenLive reports whether the device token that hashes to
-- token_hash has a row, of whichever account, that lives at now.
SELECT EXISTS (
    SELECT 1 FROM device_cookies WHERE token_hash = sqlc.arg(token_hash) AND expires_at > sqlc.arg(now)
) AS live;

-- name: DeviceTokenAtAccount :one
-- DeviceTokenAtAccount reports whether the device token that hashes to
-- token_hash has a row at the account user_id, live or not.
SELECT EXISTS (
    SELECT 1 FROM device_cookies WHERE token_hash = sqlc.arg(token_hash) AND user_id = sqlc.arg(user_id)
) AS held;

-- name: DeleteDeviceToken :exec
-- DeleteDeviceToken deletes the rows of the device token that hashes to
-- token_hash, as when the browser's cookie no longer holds it.
DELETE FROM device_cookies WHERE token_hash = ?;

-- name: PruneUserDeviceCookies :execrows
-- PruneUserDeviceCookies deletes the rows of the account user_id but the
-- one whose token hashes to renewed, which it never deletes: those that
-- have expired at now, and of the live ones all but the also_kept whose last
-- sign-in is the newest. It returns how many it deleted.
DELETE FROM device_cookies
WHERE device_cookies.user_id = sqlc.arg(user_id) AND device_cookies.token_hash <> sqlc.arg(renewed) AND (
    device_cookies.expires_at <= sqlc.arg(now) OR device_cookies.token_hash IN (
        SELECT live.token_hash FROM device_cookies AS live
        WHERE live.user_id = sqlc.arg(user_id) AND live.expires_at > sqlc.arg(now) AND live.token_hash <> sqlc.arg(renewed)
        ORDER BY live.expires_at DESC, live.created_at DESC
        LIMIT -1 OFFSET sqlc.arg(also_kept)
    )
);

-- name: DeleteUserDeviceCookies :execrows
-- DeleteUserDeviceCookies deletes the device cookies of user_id, but the
-- one whose hash is keep, if keep is not NULL, and returns how many it
-- deleted. With keep NULL, it deletes them all.
DELETE FROM device_cookies
WHERE user_id = sqlc.arg(user_id) AND token_hash IS NOT sqlc.narg(keep);

-- name: SweepNameFailures :execrows
-- SweepNameFailures deletes at most batch of the names' failed sign-ins
-- whose last was at forgotten_by or before, which the throttle has
-- forgotten, those that failed first first, and returns how many it
-- deleted.
DELETE FROM name_failures
WHERE name_hash IN (
    SELECT old.name_hash FROM name_failures AS old
    WHERE old.last_failed_at <= sqlc.arg(forgotten_by)
    ORDER BY old.last_failed_at
    LIMIT sqlc.arg(batch)
);

-- name: SweepDeviceCookies :execrows
-- SweepDeviceCookies deletes at most batch of the device cookies' rows
-- that expire at now or before, those that expired first first, and
-- returns how many it deleted. The rows are a list of their own, as
-- SweepMailWindows's are and for its reason.
DELETE FROM device_cookies
WHERE (token_hash, user_id) IN (
    SELECT page.token_hash, page.user_id FROM (
        SELECT old.token_hash, old.user_id FROM device_cookies AS old
        WHERE old.expires_at <= sqlc.arg(now)
        ORDER BY old.expires_at
        LIMIT sqlc.arg(batch)
    ) AS page
);

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
