-- name: GetKeyset :one
-- GetKeyset returns the keyset, encrypted, from its one row.
SELECT encrypted FROM keyset WHERE id = 1;

-- name: InsertKeyset :exec
-- InsertKeyset stores the first keyset, encrypted, as the one row. It
-- fails when there is one already.
INSERT INTO keyset (id, encrypted) VALUES (1, ?);

-- name: UpdateKeyset :execrows
-- UpdateKeyset replaces the keyset, encrypted, and returns how many rows
-- it changed: 1, or 0 when there is no keyset.
UPDATE keyset SET encrypted = ? WHERE id = 1;

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
