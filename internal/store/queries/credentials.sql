-- name: SetPasswordHash :execrows
-- SetPasswordHash stores password_hash, a password's argon2id hash in its
-- PHC form, as the password of the account id, and returns how many rows
-- it changed: 1, or 0 when there is no such account.
UPDATE users SET password_hash = ? WHERE id = ?;

-- name: SetTOTP :execrows
-- SetTOTP stores totp_secret, the account's TOTP key, sealed,
-- totp_last_step, the step of the code last accepted for it, and
-- totp_drift, that code's drift, as the TOTP of the account id, set up
-- by no recovery, and returns how many rows it changed: 1, or 0 when
-- there is no such account.
UPDATE users SET totp_secret = ?, totp_last_step = ?, totp_drift = ?, totp_recovered_at = NULL WHERE id = ?;

-- name: MarkTOTPRecovered :execrows
-- MarkTOTPRecovered records that a recovery set up the TOTP key of the
-- account id at recovered_at, and returns how many rows it changed: 1, or
-- 0 when the account has no such key.
UPDATE users SET totp_recovered_at = sqlc.arg(recovered_at) WHERE id = sqlc.arg(id) AND totp_secret IS NOT NULL;

-- name: TOTPRecoveredAt :one
-- TOTPRecoveredAt returns when a recovery set up the TOTP key of the
-- account id, NULL when none did.
SELECT totp_recovered_at FROM users WHERE id = ?;

-- name: GetTOTP :one
-- GetTOTP returns the sealed TOTP key of the account id, and the step of
-- the code last accepted for it: each NULL when the account has no TOTP.
SELECT totp_secret, totp_last_step FROM users WHERE id = ?;

-- name: AcceptTOTPStep :execrows
-- AcceptTOTPStep records step as the step of the code last accepted for
-- the account id, and drift as that code's drift, in the one statement,
-- unless a code of that step or a later one has been accepted already, or
-- the account no longer holds sealed, the TOTP key the code was checked
-- against. So of two checks of one code at once, only one changes the
-- row. It returns how many rows it changed.
UPDATE users SET totp_last_step = CAST(sqlc.arg(step) AS INTEGER), totp_drift = CAST(sqlc.arg(drift) AS INTEGER)
WHERE id = sqlc.arg(id) AND totp_secret = sqlc.arg(sealed) AND totp_last_step < sqlc.arg(step);

-- name: DeleteRecoveryCodes :exec
-- DeleteRecoveryCodes deletes every recovery code of the account user_id.
DELETE FROM recovery_codes WHERE user_id = ?;

-- name: InsertRecoveryCode :exec
-- InsertRecoveryCode stores code_hash, the SHA-256 of a recovery code, as
-- one of the account user_id.
INSERT INTO recovery_codes (user_id, code_hash) VALUES (?, ?);

-- name: UseRecoveryCode :one
-- UseRecoveryCode deletes the recovery code of the account user_id whose
-- SHA-256 is code_hash, and returns it: no row when there is none. Of two
-- uses of one code at once, only one deletes it.
DELETE FROM recovery_codes WHERE user_id = ? AND code_hash = ? RETURNING code_hash;

-- name: CountRecoveryCodes :one
-- CountRecoveryCodes returns how many recovery codes the account user_id
-- has left.
SELECT count(*) FROM recovery_codes WHERE user_id = ?;

-- name: ReplacePasswordHash :execrows
-- ReplacePasswordHash stores rehashed, a new hash of the password that
-- checked hashes, as the password hash of the account id, only while the
-- account still holds checked, so that a hash made again never replaces a
-- password changed meanwhile. It returns how many rows it changed: 1, or
-- 0.
UPDATE users SET password_hash = sqlc.arg(rehashed)
WHERE id = sqlc.arg(id) AND password_hash = sqlc.arg(checked);

-- name: PasswordPepper :one
-- PasswordPepper returns the pepper every password hash is made under,
-- sealed: no row before Pisati has made it.
SELECT sealed FROM password_pepper WHERE id = 1;

-- name: InsertPasswordPepper :exec
-- InsertPasswordPepper stores sealed, the new pepper, sealed, as the one
-- every password hash is made under.
INSERT INTO password_pepper (id, sealed) VALUES (1, ?);

-- name: ClearPasswordHash :execrows
-- ClearPasswordHash removes the password of the account id, and returns
-- how many rows it changed: 1, or 0 when there is no such account.
UPDATE users SET password_hash = NULL WHERE id = ?;

-- name: ClearTOTP :execrows
-- ClearTOTP removes the TOTP key of the account id, with the step last
-- accepted for it and its drift, and returns how many rows it changed: 1,
-- or 0 when there is no such account.
UPDATE users SET totp_secret = NULL, totp_last_step = NULL, totp_drift = 0, totp_recovered_at = NULL WHERE id = ?;

-- name: DeleteUserPasskeys :exec
-- DeleteUserPasskeys deletes every passkey of the account user_id.
DELETE FROM passkeys WHERE user_id = ?;

-- name: DeleteUserIdentities :exec
-- DeleteUserIdentities unlinks every OIDC provider account linked to the
-- account user_id.
DELETE FROM oidc_identities WHERE user_id = ?;

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
