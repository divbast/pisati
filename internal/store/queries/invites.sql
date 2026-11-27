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
-- LiveInvite returns when the invite whose token hashes to token_hash
-- stops working, when it works at now: not withdrawn, not run out of
-- time, not used up, and made by the operator or by an account that is
-- active.
SELECT i.expires_at FROM invites AS i
WHERE i.token_hash = sqlc.arg(token_hash) AND i.revoked_at IS NULL AND i.expires_at > sqlc.arg(now)
    AND i.uses < i.max_uses
    AND (i.made_by = 'operator' OR EXISTS (SELECT 1 FROM users AS m WHERE m.id = i.maker_id AND m.state = 'active'));

-- name: TakeInviteUse :one
-- TakeInviteUse counts one more use of the invite whose token hashes to
-- token_hash, when it works at now, as LiveInvite says, and returns its
-- ID and public ID: of two requests that take its last use at once, one
-- alone finds it working.
UPDATE invites SET uses = uses + 1, last_used_at = sqlc.arg(now)
WHERE token_hash = sqlc.arg(token_hash) AND revoked_at IS NULL AND expires_at > sqlc.arg(now) AND uses < max_uses
    AND (made_by = 'operator' OR EXISTS (SELECT 1 FROM users AS m WHERE m.id = invites.maker_id AND m.state = 'active'))
RETURNING id, public_id;

-- name: ListInvitesOf :many
-- ListInvitesOf returns at most batch of the invites of the account
-- maker_id, or of the operator's when maker_id is NULL, whose IDs come
-- before before, the newest first: one page of the list, which the next
-- page continues from its last ID.
SELECT id, public_id, uses, max_uses, expires_at, revoked_at FROM invites
WHERE maker_id IS sqlc.narg(maker_id) AND id < sqlc.arg(before)
ORDER BY id DESC
LIMIT sqlc.arg(batch);

-- name: InviteOf :one
-- InviteOf returns the ID of the invite public_id, and whether it is
-- withdrawn, when the account maker_id made it, or the operator did when
-- maker_id is NULL.
SELECT id, revoked_at IS NOT NULL AS revoked FROM invites
WHERE public_id = sqlc.arg(public_id) AND maker_id IS sqlc.narg(maker_id);

-- name: RevokeInvite :execrows
-- RevokeInvite withdraws the invite id at now, unless it is withdrawn
-- already, and returns how many rows it changed.
UPDATE invites SET revoked_at = sqlc.arg(now) WHERE id = sqlc.arg(id) AND revoked_at IS NULL;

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
    ORDER BY old.id
    LIMIT sqlc.arg(batch)
);

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
