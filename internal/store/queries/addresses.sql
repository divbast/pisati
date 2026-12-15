-- name: AccountAddress :one
-- AccountAddress returns the confirmed address of the account user_id,
-- sealed, with its keyed hash and when it was confirmed: no row for none.
SELECT address, lookup, confirmed_at FROM account_addresses WHERE user_id = ?;

-- name: AccountByAddress :one
-- AccountByAddress returns the account whose confirmed address has the
-- keyed hash lookup: no row for none.
SELECT user_id FROM account_addresses WHERE lookup = ?;

-- name: SetAccountAddress :exec
-- SetAccountAddress stores address, sealed, with its keyed hash, as the
-- confirmed address of the account user_id, replacing the one before.
INSERT INTO account_addresses (user_id, address, lookup, confirmed_at)
VALUES (?, ?, ?, ?)
ON CONFLICT (user_id) DO UPDATE SET
    address = excluded.address, lookup = excluded.lookup, confirmed_at = excluded.confirmed_at;

-- name: DeleteAccountAddress :execrows
-- DeleteAccountAddress deletes the address of the account user_id, and
-- returns how many rows it deleted.
DELETE FROM account_addresses WHERE user_id = ?;

-- name: PrivilegedWithAddress :many
-- PrivilegedWithAddress returns each active owner and admin with a
-- confirmed address, but the account except_id, in the order of their
-- IDs.
SELECT u.id FROM users AS u
JOIN account_addresses AS a ON a.user_id = u.id
WHERE u.role IN ('owner', 'admin') AND u.state = 'active' AND u.id <> sqlc.arg(except_id)
ORDER BY u.id;

-- name: MailableAccountsAfter :many
-- MailableAccountsAfter returns up to limit of the active accounts with a
-- confirmed address whose IDs come after after_id, in the order of their
-- IDs.
SELECT a.user_id FROM account_addresses AS a
JOIN users AS u ON u.id = a.user_id
WHERE a.user_id > sqlc.arg(after_id) AND u.state = 'active'
ORDER BY a.user_id
LIMIT sqlc.arg(limit);

-- name: InsertAddressChange :one
-- InsertAddressChange stores a change of kind of the account's address,
-- with the new address's keyed hash, NULL for a removal, and returns its
-- ID. Each address it holds is empty, for SealAddressChange to replace in
-- the same transaction: an address is sealed for the row's ID, which is
-- known only now. A removal is confirmed when made.
INSERT INTO address_changes (public_id, user_id, kind, new_address, new_lookup, old_address, created_at, confirm_by,
    report_by, confirmed_at)
VALUES (
    sqlc.arg(public_id), sqlc.arg(user_id), sqlc.arg(kind),
    CASE WHEN sqlc.arg(kind) <> 'remove' THEN x'' END, sqlc.narg(new_lookup),
    CASE WHEN sqlc.arg(kind) <> 'add' THEN x'' END,
    sqlc.arg(created_at), sqlc.arg(confirm_by), sqlc.arg(report_by), sqlc.narg(confirmed_at)
)
RETURNING id;

-- name: SealAddressChange :exec
-- SealAddressChange stores the change's addresses, sealed for its row,
-- once its ID is known.
UPDATE address_changes SET new_address = sqlc.narg(new_address), old_address = sqlc.narg(old_address)
WHERE id = sqlc.arg(id);

-- name: AddressChange :one
-- AddressChange returns the change id: no row once it is gone.
SELECT id, public_id, user_id, kind, new_address, new_lookup, old_address, created_at, confirm_by, report_by,
    confirmed_at, ended_at
FROM address_changes WHERE id = ?;

-- name: PendingAddressChange :one
-- PendingAddressChange returns the change of the account user_id that
-- waits for its confirmation: no row for none.
SELECT id, public_id, user_id, kind, new_address, new_lookup, old_address, created_at, confirm_by, report_by,
    confirmed_at
FROM address_changes WHERE user_id = ? AND confirmed_at IS NULL;

-- name: DeletePendingAddressChange :execrows
-- DeletePendingAddressChange deletes the change of the account user_id
-- that waits for its confirmation, and returns how many rows it deleted.
DELETE FROM address_changes WHERE user_id = ? AND confirmed_at IS NULL;

-- name: SetAddressConfirmToken :execrows
-- SetAddressConfirmToken stores the hash of the token of the change's
-- confirmation link, while it waits, and returns how many rows it
-- changed.
UPDATE address_changes SET confirm_token = sqlc.arg(confirm_token)
WHERE id = sqlc.arg(id) AND confirmed_at IS NULL AND ended_at IS NULL;

-- name: SetAddressReportToken :execrows
-- SetAddressReportToken stores the hash of the token of the change's
-- report link, and returns how many rows it changed: none for a change a
-- report has ended, whose links never work again.
UPDATE address_changes SET report_token = sqlc.arg(report_token) WHERE id = sqlc.arg(id) AND ended_at IS NULL;

-- name: AddressChangeByConfirmToken :one
-- AddressChangeByConfirmToken returns the change the token hashing to
-- confirm_token confirms: no row for none.
SELECT id, public_id, user_id, kind, new_address, new_lookup, old_address, created_at, confirm_by, report_by,
    confirmed_at, ended_at
FROM address_changes WHERE confirm_token = ?;

-- name: AddressChangeByReportToken :one
-- AddressChangeByReportToken returns the change the token hashing to
-- report_token reports: no row for none.
SELECT id, public_id, user_id, kind, new_address, new_lookup, old_address, created_at, confirm_by, report_by,
    confirmed_at, ended_at
FROM address_changes WHERE report_token = ?;

-- name: ConfirmAddressChange :execrows
-- ConfirmAddressChange confirms the change id, at confirmed_at, if it
-- still waits, and returns how many rows it changed.
UPDATE address_changes SET confirmed_at = sqlc.arg(confirmed_at), confirm_token = NULL
WHERE id = sqlc.arg(id) AND confirmed_at IS NULL;

-- name: EndAddressChange :execrows
-- EndAddressChange ends the change id, which its report link reported,
-- at ended_at: one that waited no longer waits, as if confirmed then, and
-- neither of its links works any more. The row stays, as the messages to
-- the admins about it name it. It returns how many rows it changed: 0
-- once its report link no longer works, so a report counts once.
UPDATE address_changes
SET confirmed_at = coalesce(confirmed_at, sqlc.arg(ended_at)), confirm_token = NULL, report_token = NULL,
    ended_at = sqlc.arg(ended_at)
WHERE id = sqlc.arg(id) AND report_token IS NOT NULL AND ended_at IS NULL;

-- name: EndLaterAddressChanges :execrows
-- EndLaterAddressChanges ends, at ended_at, every confirmed change of the
-- account user_id made after the change id, which a report undid: none
-- of their links works any more, and returns how many rows it changed.
UPDATE address_changes SET confirm_token = NULL, report_token = NULL, ended_at = coalesce(ended_at, sqlc.arg(ended_at))
WHERE user_id = sqlc.arg(user_id) AND id > sqlc.arg(id) AND confirmed_at IS NOT NULL;

-- name: DeleteAddressChange :execrows
-- DeleteAddressChange deletes the change id, and returns how many rows it
-- deleted.
DELETE FROM address_changes WHERE id = ?;

-- name: SweepAddressChanges :execrows
-- SweepAddressChanges deletes at most batch of the changes whose report
-- links ended by now, the first to end first, and returns how many it
-- deleted. A change a waiting message is about is kept until the message
-- has gone, as deleting the change would delete the message.
DELETE FROM address_changes
WHERE id IN (
    SELECT old.id FROM address_changes AS old
    WHERE old.report_by <= sqlc.arg(now)
        AND NOT EXISTS (SELECT 1 FROM mail_outbox WHERE mail_outbox.change_id = old.id)
    ORDER BY old.report_by
    LIMIT sqlc.arg(batch)
);

-- name: SetResetToken :exec
-- SetResetToken stores the hash of the token of the account's reset link,
-- made at made_at and ending at expires_at, replacing the one before.
INSERT INTO reset_tokens (user_id, token, made_at, expires_at)
VALUES (?, ?, ?, ?)
ON CONFLICT (user_id) DO UPDATE SET token = excluded.token, made_at = excluded.made_at, expires_at = excluded.expires_at;

-- name: ResetTokenByToken :one
-- ResetTokenByToken returns the account whose reset link's token hashes
-- to token, if it lives at now: no row for none.
SELECT user_id, made_at, expires_at FROM reset_tokens WHERE token = sqlc.arg(token) AND expires_at > sqlc.arg(now);

-- name: DeleteResetToken :execrows
-- DeleteResetToken deletes the reset link of the account user_id, and
-- returns how many rows it deleted.
DELETE FROM reset_tokens WHERE user_id = ?;

-- name: SweepResetTokens :execrows
-- SweepResetTokens deletes at most batch of the reset links that ended by
-- now, the first to end first, and returns how many it deleted.
DELETE FROM reset_tokens
WHERE user_id IN (
    SELECT old.user_id FROM reset_tokens AS old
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
