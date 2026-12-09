-- name: InsertOutbox :one
-- InsertOutbox stores an activity to send, from the local actor actor_id,
-- and returns its ID. A create and an update name their post and the
-- number of its object; a delete names the object by its address, and no
-- post; an accept and a reject name the follow and the account that
-- followed. Its body is built when it is fanned out.
INSERT INTO outbox (actor_id, kind, post_id, number, object_iri, follow_iri, follower_iri, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
RETURNING id;

-- name: OutboxByID :one
-- OutboxByID returns the activity id, for a job that names it by its ID,
-- and no row once it is done.
SELECT id, actor_id, kind, post_id, number, object_iri, follow_iri, follower_iri, body, created_at, fanned_at
FROM outbox WHERE id = ?;

-- name: SetOutboxBody :execrows
-- SetOutboxBody stores the body built for the activity id, and that it is
-- fanned out at fanned_at, and returns 1, or 0 when the activity is gone.
UPDATE outbox SET body = ?, fanned_at = ? WHERE id = sqlc.arg(id);

-- name: DeleteOutbox :execrows
-- DeleteOutbox deletes the activity id with its inboxes and its body, and
-- returns 1, or 0 when it is gone.
DELETE FROM outbox WHERE id = ?;

-- name: DeleteOutboxIfDone :execrows
-- DeleteOutboxIfDone deletes the activity id, with its body, when it is
-- fanned out and no inbox of it is left to reach, and returns 1, or 0 when
-- one is left, or it is not fanned out, or it is gone.
DELETE FROM outbox
WHERE outbox.id = sqlc.arg(id) AND fanned_at IS NOT NULL
    AND NOT EXISTS (SELECT 1 FROM outbox_inboxes AS i WHERE i.outbox_id = outbox.id);

-- name: DeleteOutboxOfPost :execrows
-- DeleteOutboxOfPost deletes the activities that name the post post_id and
-- are still to be sent, so that a post returned to a draft is not sent as
-- it was; it returns how many it deleted. A delete names no post, and stays.
DELETE FROM outbox WHERE post_id = ?;

-- name: DeleteOldOutbox :execrows
-- DeleteOldOutbox deletes at most limit activities made before made_before,
-- the oldest first, whatever is left of them, and returns how many it
-- deleted: those a delivery gave up on.
DELETE FROM outbox WHERE id IN (
    SELECT o.id FROM outbox AS o WHERE o.created_at < sqlc.arg(made_before) ORDER BY o.created_at LIMIT sqlc.arg(max)
);

-- name: OutboxOfActorExists :one
-- OutboxOfActorExists reports whether any activity of the local actor
-- actor_id is left, 1 or 0.
SELECT CAST(EXISTS (SELECT 1 FROM outbox WHERE actor_id = ?) AS INTEGER) AS waiting;

-- name: OutboxInboxesOf :many
-- OutboxInboxesOf returns the inboxes the activity outbox_id has still to
-- reach, after the inbox row after, in order, at most limit of them.
SELECT id, outbox_id, inbox, host FROM outbox_inboxes
WHERE outbox_id = sqlc.arg(outbox_id) AND id > sqlc.arg(after) ORDER BY id LIMIT sqlc.arg(max);

-- name: OutboxInboxByID :one
-- OutboxInboxByID returns the inbox row id, for a delivery job that names
-- it by its ID, and no row once it is done.
SELECT id, outbox_id, inbox, host FROM outbox_inboxes WHERE id = ?;

-- name: DeleteOutboxInbox :execrows
-- DeleteOutboxInbox deletes the inbox row id, on a success or a final
-- refusal, and returns 1, or 0 when it is gone.
DELETE FROM outbox_inboxes WHERE id = ?;

-- name: DeleteOutboxInboxesOfHost :execrows
-- DeleteOutboxInboxesOfHost deletes at most limit of the inbox rows of the
-- server host, as a block or a dead server drops them, and returns how many
-- it deleted.
DELETE FROM outbox_inboxes WHERE id IN (SELECT i.id FROM outbox_inboxes AS i WHERE i.host = sqlc.arg(host) LIMIT sqlc.arg(max));

-- name: InsertPostRecipients :execrows
-- InsertPostRecipients copies into the activity outbox_id the inboxes of
-- everyone an activity about an object reaches: the followers of the blog
-- blog_id, the remote accounts the post post_id mentions, and the accounts
-- that liked or boosted the object numbered number of it, but an account
-- the blog blocked. A mentioned account is reached when every_mention is
-- 1, or when its mention, as written, in lower case, is in mentions, a
-- JSON array of those the post's text still holds. It makes one row for
-- each inbox, the shared one where an account offers it, and returns how
-- many it made. The rows are made in
-- the transaction of the change, so that a deletion still reaches those
-- whose rows it removes.
INSERT INTO outbox_inboxes (outbox_id, inbox, host)
SELECT DISTINCT sqlc.arg(outbox_id), coalesce(a.shared_inbox, a.inbox), a.host
FROM remote_actors AS a
WHERE a.id IN (
    SELECT f.actor_id FROM followers AS f WHERE f.blog_id = sqlc.arg(blog_id)
    UNION
    SELECT m.actor_id FROM post_mentions AS m WHERE m.post_id = sqlc.arg(post_id) AND m.actor_id IS NOT NULL
        AND (CAST(sqlc.arg(every_mention) AS INTEGER) = 1 OR lower(m.written) IN (SELECT value FROM json_each(CAST(sqlc.arg(mentions) AS TEXT))))
    UNION
    SELECT r.actor_id FROM reactions AS r WHERE r.post_id = sqlc.arg(post_id) AND r.number = sqlc.arg(number)
)
    AND NOT EXISTS (SELECT 1 FROM blog_blocks AS b WHERE b.blog_id = sqlc.arg(blog_id) AND b.actor_iri = a.iri)
ON CONFLICT (outbox_id, inbox) DO NOTHING;

-- name: InsertFollowerInbox :execrows
-- InsertFollowerInbox copies into the activity outbox_id the inbox of one
-- remote account, actor_id, as an Accept or a Reject goes to the account
-- alone, and returns 1, or 0 when Pisati holds nothing of it.
INSERT INTO outbox_inboxes (outbox_id, inbox, host)
SELECT sqlc.arg(outbox_id), coalesce(a.shared_inbox, a.inbox), a.host FROM remote_actors AS a WHERE a.id = sqlc.arg(actor_id)
ON CONFLICT (outbox_id, inbox) DO NOTHING;

-- name: InsertDepartureRecipients :execrows
-- InsertDepartureRecipients copies into the activity outbox_id the inboxes
-- of the followers of the blog blog_id, as the update or the deletion of
-- the blog's actor reaches them, and returns how many it made. A deletion
-- makes them before the followers go with the blog.
INSERT INTO outbox_inboxes (outbox_id, inbox, host)
SELECT DISTINCT sqlc.arg(outbox_id), coalesce(a.shared_inbox, a.inbox), a.host
FROM followers AS f JOIN remote_actors AS a ON a.id = f.actor_id
WHERE f.blog_id = sqlc.arg(blog_id)
ON CONFLICT (outbox_id, inbox) DO NOTHING;

-- name: WaitingActivitiesOfPost :many
-- WaitingActivitiesOfPost returns the IDs of the Create and the Updates of
-- the post post_id that are not fanned out yet, the oldest first.
SELECT id FROM outbox WHERE post_id = ? AND kind IN ('create', 'update') AND fanned_at IS NULL ORDER BY id;

-- name: InsertMentionRecipients :execrows
-- InsertMentionRecipients copies into the activity outbox_id the inboxes of
-- the remote accounts the post post_id mentions, but an account its blog
-- blog_id blocked, one row for each inbox, the shared one where an account
-- offers it, and returns how many it made.
INSERT INTO outbox_inboxes (outbox_id, inbox, host)
SELECT DISTINCT sqlc.arg(outbox_id), coalesce(a.shared_inbox, a.inbox), a.host
FROM post_mentions AS m JOIN remote_actors AS a ON a.id = m.actor_id
WHERE m.post_id = sqlc.arg(post_id)
    AND NOT EXISTS (SELECT 1 FROM blog_blocks AS b WHERE b.blog_id = sqlc.arg(blog_id) AND b.actor_iri = a.iri)
ON CONFLICT (outbox_id, inbox) DO NOTHING;

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
