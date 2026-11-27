-- name: InsertSecurityEvent :exec
-- InsertSecurityEvent adds an event to the security log of user_id.
INSERT INTO security_events (user_id, kind, method, factor, detail, actor, agent_browser, agent_system, at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: NewestSecurityEvents :many
-- NewestSecurityEvents returns at most most of the events in the security
-- log of user_id that happened after after, the newest first. Its columns
-- are AllSecurityEvents', so that one function reads both.
SELECT kind, method, factor, detail, actor, agent_browser, agent_system, at
FROM security_events
WHERE user_id = sqlc.arg(user_id) AND at > sqlc.arg(after)
ORDER BY at DESC, id DESC
LIMIT sqlc.arg(most);

-- name: AllSecurityEvents :many
-- AllSecurityEvents returns every event in the security log of user_id
-- that happened after after, the oldest first.
SELECT kind, method, factor, detail, actor, agent_browser, agent_system, at
FROM security_events
WHERE user_id = sqlc.arg(user_id) AND at > sqlc.arg(after)
ORDER BY at, id;

-- name: SweepSecurityEvents :execrows
-- SweepSecurityEvents deletes at most batch of the events that happened at
-- before or earlier, the oldest first, and returns how many it deleted.
DELETE FROM security_events
WHERE id IN (
    SELECT old.id FROM security_events AS old
    WHERE old.at <= sqlc.arg(before)
    ORDER BY old.at
    LIMIT sqlc.arg(batch)
);

-- name: InsertNotice :exec
-- InsertNotice raises a notice for user_id, which its sessions show until
-- expires_at, naming the browser and system of what it tells of, when its
-- kind names one.
INSERT INTO notices (public_id, user_id, kind, agent_browser, agent_system, created_at, expires_at)
VALUES (?, ?, ?, ?, ?, ?, ?);

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
