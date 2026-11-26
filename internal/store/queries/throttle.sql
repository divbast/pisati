-- name: AccountFailures :one
-- AccountFailures returns the failed sign-ins the throttle counts against
-- the account user_id, and when the last was: no row when it counts none.
SELECT failures, last_failed_at FROM account_failures WHERE user_id = ?;

-- name: SetAccountFailures :exec
-- SetAccountFailures stores failures, the last at last_failed_at, as the
-- failed sign-ins the throttle counts against the account user_id.
INSERT INTO account_failures (user_id, failures, last_failed_at)
VALUES (?, ?, ?)
ON CONFLICT (user_id) DO UPDATE SET failures = excluded.failures, last_failed_at = excluded.last_failed_at;

-- name: DeleteAccountFailures :exec
-- DeleteAccountFailures deletes the failed sign-ins the throttle counts
-- against the account user_id, as a sign-in judged by them resets them.
DELETE FROM account_failures WHERE user_id = ?;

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

-- name: KeepDeviceCookie :exec
-- KeepDeviceCookie keeps the row of the browser whose device cookie's
-- token hashes to token_hash, at the account user_id, which has signed in
-- at now, until expires_at: a new row, with no failures, or the browser's
-- row renewed. A row that still lived at now keeps its failures and when
-- it was made; one that had expired starts again, as a new one.
INSERT INTO device_cookies (token_hash, user_id, failures, last_failed_at, created_at, expires_at)
VALUES (sqlc.arg(token_hash), sqlc.arg(user_id), 0, NULL, sqlc.arg(now), sqlc.arg(expires_at))
ON CONFLICT (token_hash, user_id) DO UPDATE SET
    failures = CASE WHEN device_cookies.expires_at > excluded.created_at THEN device_cookies.failures ELSE 0 END,
    last_failed_at = CASE
        WHEN device_cookies.expires_at > excluded.created_at THEN device_cookies.last_failed_at
    END,
    created_at = CASE
        WHEN device_cookies.expires_at > excluded.created_at THEN device_cookies.created_at
        ELSE excluded.created_at
    END,
    expires_at = excluded.expires_at;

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

-- name: SweepAccountFailures :execrows
-- SweepAccountFailures deletes at most batch of the accounts' failed
-- sign-ins whose last was at forgotten_by or before, which the throttle
-- has forgotten, those that failed first first, and returns how many it
-- deleted.
DELETE FROM account_failures
WHERE user_id IN (
    SELECT old.user_id FROM account_failures AS old
    WHERE old.last_failed_at <= sqlc.arg(forgotten_by)
    ORDER BY old.last_failed_at
    LIMIT sqlc.arg(batch)
);

-- name: SweepDeviceCookies :execrows
-- SweepDeviceCookies deletes at most batch of the device cookies' rows
-- that expire at now or before, those that expired first first, and
-- returns how many it deleted.
DELETE FROM device_cookies
WHERE (token_hash, user_id) IN (
    SELECT old.token_hash, old.user_id FROM device_cookies AS old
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
