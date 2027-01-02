-- name: IdentityOwner :one
-- IdentityOwner returns the account the provider's account subject, at
-- issuer, is linked to: no row when it is linked to none.
SELECT user_id FROM oidc_identities WHERE issuer = ? AND subject = ?;

-- name: InsertIdentity :exec
-- InsertIdentity links the provider's account subject, at issuer, to the
-- account user_id, at created_at.
INSERT INTO oidc_identities (user_id, issuer, subject, created_at) VALUES (?, ?, ?, ?);

-- name: ProviderLinked :one
-- ProviderLinked counts the provider's accounts at issuer linked to the
-- account user_id: 0 or 1.
SELECT COUNT(*) FROM oidc_identities WHERE user_id = ? AND issuer = ?;

-- name: DeleteIdentity :execrows
-- DeleteIdentity unlinks the provider's account at issuer from the
-- account user_id, and returns how many it unlinked.
DELETE FROM oidc_identities WHERE user_id = ? AND issuer = ?;

-- name: DeleteOtherIdentities :many
-- DeleteOtherIdentities unlinks at most most of the accounts linked at any
-- issuer but issuer, and returns the account each link was of. Two ranges
-- rather than <> let it read the index on the issuer.
DELETE FROM oidc_identities WHERE id IN (
    SELECT old.id FROM oidc_identities AS old
    WHERE old.issuer < sqlc.arg(issuer) OR old.issuer > sqlc.arg(issuer)
    LIMIT sqlc.arg(most)
) RETURNING user_id;

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
