-- name: DigestDue :many
-- DigestDue returns, for at most batch of the owners and admins whose
-- IDs come after after, in the order of their IDs, those who are active,
-- have the daily email on and a confirmed address, and were last sent it
-- at or before cutoff or never: each one's ID and when it was last sent,
-- NULL for never.
SELECT u.id, u.digest_at FROM users AS u
WHERE u.role IN ('owner', 'admin') AND u.state = 'active' AND u.digest_on = 1
    AND (u.digest_at IS NULL OR u.digest_at <= sqlc.arg(cutoff))
    AND u.id > sqlc.arg(after)
    AND EXISTS (SELECT 1 FROM account_addresses AS a WHERE a.user_id = u.id)
ORDER BY u.id
LIMIT sqlc.arg(batch);

-- name: DigestWaiting :one
-- DigestWaiting returns the applications and the open reports waiting,
-- and how many of each arrived after since: an application when its
-- account was set up, a report when it was made.
SELECT
    (SELECT count(*) FROM users AS a WHERE a.state = 'pending' AND a.enrolled_at IS NOT NULL) AS signups,
    (SELECT count(*) FROM users AS n WHERE n.state = 'pending' AND n.enrolled_at IS NOT NULL
        AND n.enrolled_at > sqlc.arg(since)) AS new_signups,
    (SELECT count(*) FROM fed_reports AS r WHERE r.state = 'open') AS reports,
    (SELECT count(*) FROM fed_reports AS m WHERE m.state = 'open' AND m.made_at > sqlc.arg(since)) AS new_reports;

-- name: ClaimDigest :execrows
-- ClaimDigest sets when the account id was last sent the daily email to
-- sent_at, if it is still an active owner or admin, its email is still
-- on and it was last sent it at last, NULL for never, and returns how
-- many rows it set: 1, or 0 when another sweep or the account got there
-- first, or the account was demoted or turned off.
UPDATE users SET digest_at = sqlc.arg(sent_at)
WHERE id = sqlc.arg(id) AND role IN ('owner', 'admin') AND state = 'active'
    AND digest_on = 1 AND digest_at IS sqlc.narg(last);

-- name: SetDigestOn :exec
-- SetDigestOn turns the account id's daily email on or off, on being 1
-- or 0.
UPDATE users SET digest_on = sqlc.arg(on) WHERE id = sqlc.arg(id);

-- name: DigestIsOn :one
-- DigestIsOn returns 1 when the account id has the daily email on, else
-- 0.
SELECT digest_on FROM users WHERE id = sqlc.arg(id);

-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
