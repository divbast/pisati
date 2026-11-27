-- name: ListApplications :many
-- ListApplications returns at most batch of the applications waiting:
-- the pending accounts that have set up how they sign in, made after the
-- account after_id, made at after_created, the oldest first, each with
-- its username, its note and when it was made: one page of the list,
-- which the next page continues from its last account.
SELECT id, username, application_note, created_at FROM users
WHERE state = 'pending' AND enrolled_at IS NOT NULL
    AND (created_at > sqlc.arg(after_created) OR (created_at = sqlc.arg(after_created) AND id > sqlc.arg(after_id)))
ORDER BY created_at, id
LIMIT sqlc.arg(batch);

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
