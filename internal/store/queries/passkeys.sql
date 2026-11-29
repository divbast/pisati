-- name: UserHandle :one
-- UserHandle returns the WebAuthn user handle of the account id, the
-- random bytes its passkeys carry in place of anything that names it.
SELECT webauthn_handle FROM users WHERE id = ?;

-- name: UserPasskeys :many
-- UserPasskeys returns every passkey of the account user_id, the oldest
-- first, by its index on user_id.
SELECT id, public_id, credential_id, credential, name, created_at, last_used_at, recovered_at
FROM passkeys
WHERE user_id = ?
ORDER BY created_at, id;

-- name: PasskeyOwner :one
-- PasskeyOwner returns the account whose passkey has the credential ID
-- credential_id: no row when no account's has.
SELECT user_id FROM passkeys WHERE credential_id = ?;

-- name: InsertPasskey :exec
-- InsertPasskey stores a new passkey of the account user_id: its public
-- ID, its credential ID, the credential as go-webauthn writes it, its
-- name, and when a recovery added it, NULL when none did.
INSERT INTO passkeys (public_id, user_id, credential_id, credential, name, created_at, recovered_at)
VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: UsePasskey :execrows
-- UsePasskey stores credential, the passkey id of the account user_id as
-- it is after a ceremony it signed, its counter and flags moved on, and
-- last_used_at as when it was last used, and returns how many rows it
-- changed: 1, or 0 when the account holds no such passkey.
UPDATE passkeys SET credential = ?, last_used_at = ? WHERE id = ? AND user_id = ?;

-- name: RenamePasskey :execrows
-- RenamePasskey names the passkey of the account user_id whose public ID
-- is public_id name, and returns how many rows it changed: 1, or 0 when
-- the account holds no such passkey.
UPDATE passkeys SET name = ? WHERE public_id = ? AND user_id = ?;

-- name: DeletePasskey :execrows
-- DeletePasskey deletes the passkey of the account user_id whose public
-- ID is public_id, and returns how many rows it deleted: 1, or 0 when the
-- account holds no such passkey.
DELETE FROM passkeys WHERE public_id = ? AND user_id = ?;

-- name: ListPasskeys :many
-- ListPasskeys returns the name and the dates of every passkey of the
-- account user_id, the oldest first, by its index on user_id: what the
-- account's export shows of them, and never the credential.
SELECT name, created_at, last_used_at
FROM passkeys
WHERE user_id = ?
ORDER BY created_at, id;

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
