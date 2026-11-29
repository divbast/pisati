-- name: InsertUsernameTombstone :exec
-- InsertUsernameTombstone keeps username, the name of an account being
-- deleted, as a tombstone, so that no account takes it again. The account's
-- deletion, DeleteUser, and this run in one transaction.
INSERT INTO username_tombstones (username) VALUES (?);

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
