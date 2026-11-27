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

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
