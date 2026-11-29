-- name: InsertInvite :exec
-- InsertInvite stores a new invite, by its token's hash: made by the
-- account maker_id, or by the operator when maker_id is NULL.
INSERT INTO invites (public_id, token_hash, maker_id, made_by, max_uses, expires_at, created_at)
VALUES (
    sqlc.arg(public_id), sqlc.arg(token_hash), sqlc.narg(maker_id),
    CASE WHEN sqlc.narg(maker_id) IS NULL THEN 'operator' ELSE 'user' END,
    sqlc.arg(max_uses), sqlc.arg(expires_at), sqlc.arg(created_at)
);

-- name: LiveInvitesOf :one
-- LiveInvitesOf returns how many invites of the account maker_id still
-- work at now: not withdrawn, not run out of time, and not used up.
SELECT count(*) FROM invites
WHERE maker_id = sqlc.arg(maker_id) AND revoked_at IS NULL AND expires_at > sqlc.arg(now) AND uses < max_uses;

-- name: LiveInvite :one
-- LiveInvite returns the invite whose token hashes to token_hash, when it
-- has not ended at now: not withdrawn, not run out of time, and not used
-- up; with its maker's role and state, NULL for the operator's, by which
-- the caller judges whether its maker may still make invites.
SELECT i.id, i.public_id, i.expires_at, m.role AS maker_role, m.state AS maker_state
FROM invites AS i
LEFT JOIN users AS m ON m.id = i.maker_id
WHERE i.token_hash = sqlc.arg(token_hash) AND i.revoked_at IS NULL AND i.expires_at > sqlc.arg(now)
    AND i.uses < i.max_uses;

-- name: TakeInviteUse :execrows
-- TakeInviteUse counts one more use of the invite id, when it has not
-- ended at now, as LiveInvite says, and returns how many rows it changed:
-- 1, or 0 for an invite that has ended.
UPDATE invites SET uses = uses + 1, last_used_at = sqlc.arg(now)
WHERE id = sqlc.arg(id) AND revoked_at IS NULL AND expires_at > sqlc.arg(now) AND uses < max_uses;

-- name: ListInvitesOf :many
-- ListInvitesOf returns at most batch of the invites of the account
-- maker_id whose IDs come before before, the newest first, each with its
-- maker's username, role and state: one page of the list, which the next
-- page continues from its last ID. invites_by_maker serves it.
SELECT i.id, i.public_id, m.username AS maker, m.role AS maker_role, m.state AS maker_state, i.uses, i.max_uses,
    i.expires_at, i.revoked_at
FROM invites AS i
LEFT JOIN users AS m ON m.id = i.maker_id
WHERE i.maker_id = sqlc.arg(maker_id) AND i.id < sqlc.arg(before)
ORDER BY i.id DESC
LIMIT sqlc.arg(batch);

-- name: ListAllInvites :many
-- ListAllInvites returns at most batch of every invite whose ID comes
-- before before, the newest first, as ListInvitesOf does an account's,
-- its maker's username, role and state NULL for the operator's.
SELECT i.id, i.public_id, m.username AS maker, m.role AS maker_role, m.state AS maker_state, i.uses, i.max_uses,
    i.expires_at, i.revoked_at
FROM invites AS i
LEFT JOIN users AS m ON m.id = i.maker_id
WHERE i.id < sqlc.arg(before)
ORDER BY i.id DESC
LIMIT sqlc.arg(batch);

-- name: ShownInvitesOf :many
-- ShownInvitesOf returns at most batch of the invites of the account
-- maker_id that have not ended at now when live is 1, or that have when
-- it is 0, the newest first, as ListInvitesOf does. invites_by_maker
-- serves it.
SELECT i.id, i.public_id, m.username AS maker, m.role AS maker_role, m.state AS maker_state, i.uses, i.max_uses,
    i.expires_at, i.revoked_at
FROM invites AS i
LEFT JOIN users AS m ON m.id = i.maker_id
WHERE i.maker_id = sqlc.arg(maker_id)
    AND (i.revoked_at IS NULL AND i.expires_at > sqlc.arg(now) AND i.uses < i.max_uses) = CAST(sqlc.arg(live) AS INTEGER)
ORDER BY i.id DESC
LIMIT sqlc.arg(batch);

-- name: InviteOf :one
-- InviteOf returns the ID of the invite public_id, and whether it is
-- withdrawn, when the account maker_id made it.
SELECT id, revoked_at IS NOT NULL AS revoked FROM invites
WHERE public_id = sqlc.arg(public_id) AND maker_id = sqlc.arg(maker_id);

-- name: AnyInviteOf :one
-- AnyInviteOf returns the ID of the invite public_id, whoever made it,
-- and whether it is withdrawn.
SELECT id, revoked_at IS NOT NULL AS revoked FROM invites WHERE public_id = sqlc.arg(public_id);

-- name: RevokeInvite :execrows
-- RevokeInvite withdraws the invite id at now, unless it is withdrawn
-- already, and returns how many rows it changed.
UPDATE invites SET revoked_at = sqlc.arg(now) WHERE id = sqlc.arg(id) AND revoked_at IS NULL;

-- name: RevokeMakersInvites :many
-- RevokeMakersInvites withdraws for good, at now, every invite the
-- account maker_id made that still works, as when it may no longer make
-- invites, and returns the public ID of each.
UPDATE invites SET revoked_at = CAST(sqlc.arg(now) AS INTEGER)
WHERE maker_id = sqlc.arg(maker_id) AND revoked_at IS NULL AND expires_at > sqlc.arg(now) AND uses < max_uses
RETURNING public_id;

-- name: RevokeRolesInvites :many
-- RevokeRolesInvites withdraws for good, at now, every invite that still
-- works made by an account of the role role, as when the site's settings
-- no longer let that role make invites, and returns the public ID of
-- each.
UPDATE invites SET revoked_at = CAST(sqlc.arg(now) AS INTEGER)
WHERE maker_id IN (SELECT u.id FROM users AS u WHERE u.role = sqlc.arg(role))
    AND revoked_at IS NULL AND expires_at > sqlc.arg(now) AND uses < max_uses
RETURNING public_id;

-- name: SweepInvites :execrows
-- SweepInvites deletes at most batch of the invites that ended at ended
-- or before, and returns how many it deleted: an invite ends when it runs
-- out of time, when it is withdrawn, or when its last use is taken,
-- whichever comes first.
DELETE FROM invites
WHERE id IN (
    SELECT old.id FROM invites AS old
    WHERE min(
        old.expires_at,
        coalesce(old.revoked_at, old.expires_at),
        CASE WHEN old.uses >= old.max_uses THEN coalesce(old.last_used_at, old.expires_at) ELSE old.expires_at END
    ) <= sqlc.arg(ended)
    ORDER BY min(
        old.expires_at,
        coalesce(old.revoked_at, old.expires_at),
        CASE WHEN old.uses >= old.max_uses THEN coalesce(old.last_used_at, old.expires_at) ELSE old.expires_at END
    )
    LIMIT sqlc.arg(batch)
);

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
