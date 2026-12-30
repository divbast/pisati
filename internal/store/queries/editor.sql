-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

-- name: SetEditor :exec
-- SetEditor saves the account's editor choice.
UPDATE users SET editor = sqlc.arg(editor) WHERE id = sqlc.arg(id);

-- name: EditorOf :one
-- EditorOf reads the account's editor choice.
SELECT editor FROM users WHERE id = sqlc.arg(id);
