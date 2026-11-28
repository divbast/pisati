-- name: ApplicationNote :one
-- ApplicationNote returns the note the account id wrote as it applied:
-- NULL when it wrote none, as an account that did not apply has none.
SELECT application_note FROM users WHERE id = ?;

-- name: OpenInvitesOf :many
-- OpenInvitesOf returns at most most of the invites of the account
-- maker_id that still work at now: not withdrawn, not run out of time, and
-- not used up; the oldest first, each with how many accounts it has made
-- and may make, when it was made and when it runs out, and never its
-- token's hash. invites_by_maker serves it.
SELECT uses, max_uses, expires_at, created_at
FROM invites
WHERE maker_id = sqlc.arg(maker_id) AND revoked_at IS NULL AND expires_at > sqlc.arg(now) AND uses < max_uses
ORDER BY created_at, id
LIMIT sqlc.arg(most);

-- name: ProviderLinkedAt :one
-- ProviderLinkedAt returns when the account user_id was linked to the
-- provider's account at issuer: no row when it is linked to none there.
SELECT created_at FROM oidc_identities WHERE user_id = ? AND issuer = ?;

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
