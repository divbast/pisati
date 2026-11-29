-- name: LiveNotices :many
-- LiveNotices returns at most most of the notices of user_id that expire
-- after now and that the session session_id has not dismissed, the newest
-- first, each with the browser and system it names, if any.
SELECT n.public_id, n.kind, n.agent_browser, n.agent_system, n.created_at
FROM notices AS n
WHERE n.user_id = sqlc.arg(user_id) AND n.expires_at > sqlc.arg(now)
    AND NOT EXISTS (
        SELECT 1 FROM notice_dismissals AS d WHERE d.notice_id = n.id AND d.session_id = sqlc.arg(session_id)
    )
ORDER BY n.created_at DESC, n.id DESC
LIMIT sqlc.arg(most);

-- name: NoticeOf :one
-- NoticeOf returns the row ID of the notice of user_id whose public ID is
-- public_id: no row when user_id has none.
SELECT id FROM notices WHERE public_id = sqlc.arg(public_id) AND user_id = sqlc.arg(user_id);

-- name: DismissNotice :exec
-- DismissNotice records that the session session_id has dismissed the
-- notice notice_id; once is enough, and a second time changes nothing.
INSERT INTO notice_dismissals (notice_id, session_id) VALUES (?, ?) ON CONFLICT DO NOTHING;

-- name: SweepNotices :execrows
-- SweepNotices deletes at most batch of the notices that expired at before
-- or earlier, the first to expire first, their dismissals with them, and
-- returns how many it deleted.
DELETE FROM notices
WHERE id IN (
    SELECT old.id FROM notices AS old
    WHERE old.expires_at <= sqlc.arg(before)
    ORDER BY old.expires_at
    LIMIT sqlc.arg(batch)
);

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
