-- name: InsertSubscriber :one
-- InsertSubscriber stores an address, by its keyed hash lookup, as a
-- subscriber of the blog blog_id waiting for its confirmation until
-- expires_at, and returns its ID. Its address is empty, for
-- SealSubscriber to replace in the same transaction: the address is
-- sealed for the row's ID, which is known only now.
INSERT INTO subscribers (public_id, blog_id, address, lookup, created_at, expires_at)
VALUES (?, ?, x'', ?, ?, ?)
RETURNING id;

-- name: SealSubscriber :exec
-- SealSubscriber stores the subscriber's address, sealed for its row.
UPDATE subscribers SET address = sqlc.arg(address) WHERE id = sqlc.arg(id) AND address IS NOT NULL;

-- name: InsertMemberSubscriber :execrows
-- InsertMemberSubscriber stores the member user_id as a subscriber of the
-- blog blog_id, confirmed when made, with the nonce its unsubscribe link
-- is made from, and returns 1, or 0 when the member subscribes already.
INSERT INTO subscribers (public_id, blog_id, user_id, created_at, confirmed_at, nonce)
VALUES (sqlc.arg(public_id), sqlc.arg(blog_id), sqlc.arg(user_id), sqlc.arg(created_at), sqlc.arg(created_at), sqlc.arg(nonce))
ON CONFLICT DO NOTHING;

-- name: SubscriberByLookup :one
-- SubscriberByLookup returns the subscriber of the blog blog_id whose
-- address has the keyed hash lookup: no row for none.
SELECT id, public_id, expires_at, confirmed_at FROM subscribers WHERE blog_id = ? AND lookup = ?;

-- name: MemberSubscriber :one
-- MemberSubscriber returns the subscription of the member user_id to the
-- blog blog_id: no row for none.
SELECT id, public_id, confirmed_at FROM subscribers WHERE blog_id = ? AND user_id = ?;

-- name: DeleteMemberSubscriptions :execrows
-- DeleteMemberSubscriptions deletes every subscription of the member
-- user_id, and returns how many it deleted.
DELETE FROM subscribers WHERE user_id = ?;

-- name: Subscriber :one
-- Subscriber returns the subscriber id: no row once it is gone. Its
-- address is NULL for a member.
SELECT id, public_id, blog_id, user_id, address, nonce, created_at, expires_at, confirmed_at, refusal_days,
    last_refusal_day
FROM subscribers WHERE id = ?;

-- name: SubscriberByPublicID :one
-- SubscriberByPublicID returns the subscriber public_id, as its
-- unsubscribe link names it: no row for none.
SELECT id, blog_id, nonce, confirmed_at FROM subscribers WHERE public_id = ?;

-- name: SetSubscriberConfirmToken :execrows
-- SetSubscriberConfirmToken stores the hash of the token of the
-- subscriber's confirmation link, which waits now until expires_at, and
-- returns how many rows it changed: 1, or 0 once it is confirmed or gone.
UPDATE subscribers SET confirm_token = sqlc.arg(confirm_token), expires_at = sqlc.arg(expires_at)
WHERE id = sqlc.arg(id) AND confirmed_at IS NULL;

-- name: SubscriberByConfirmToken :one
-- SubscriberByConfirmToken returns the subscriber the token hashing to
-- confirm_token confirms, if it lives at now: no row for none.
SELECT id, public_id, blog_id, expires_at FROM subscribers
WHERE confirm_token = sqlc.arg(confirm_token) AND expires_at > sqlc.arg(now);

-- name: ConfirmSubscriber :execrows
-- ConfirmSubscriber confirms the subscriber id at confirmed_at, with the
-- nonce its unsubscribe link is made from, if it still waits, and returns
-- how many rows it changed.
UPDATE subscribers SET confirmed_at = sqlc.arg(confirmed_at), nonce = sqlc.arg(nonce), confirm_token = NULL,
    expires_at = NULL
WHERE id = sqlc.arg(id) AND confirmed_at IS NULL;

-- name: DeleteSubscriber :execrows
-- DeleteSubscriber deletes the subscriber id, and returns how many rows
-- it deleted.
DELETE FROM subscribers WHERE id = ?;

-- name: DeleteBlogSubscriber :execrows
-- DeleteBlogSubscriber deletes the subscriber public_id of the blog
-- blog_id, and returns how many rows it deleted: 1, or 0 when the blog
-- has no such subscriber.
DELETE FROM subscribers WHERE blog_id = ? AND public_id = ?;

-- name: CountSubscribers :one
-- CountSubscribers returns how many subscribers the blog blog_id has,
-- confirmed or not.
SELECT count(*) FROM subscribers WHERE blog_id = ?;

-- name: CountConfirmedSubscribers :one
-- CountConfirmedSubscribers returns how many confirmed subscribers the
-- blog blog_id has.
SELECT count(*) FROM subscribers WHERE blog_id = ? AND confirmed_at IS NOT NULL;

-- name: CountConfirmedMembers :one
-- CountConfirmedMembers returns how many of the confirmed subscribers of
-- the blog blog_id are members, subscribed with their own account.
SELECT count(*) FROM subscribers WHERE blog_id = ? AND confirmed_at IS NOT NULL AND user_id IS NOT NULL;

-- name: NewestSubscribers :many
-- NewestSubscribers returns up to limit of the confirmed subscribers of
-- the blog blog_id, the newest confirmed first, each member with their
-- username.
SELECT s.id, s.public_id, s.address, s.confirmed_at, u.username
FROM subscribers AS s
LEFT JOIN users AS u ON u.id = s.user_id
WHERE s.blog_id = sqlc.arg(blog_id) AND s.confirmed_at IS NOT NULL
ORDER BY s.confirmed_at DESC, s.id DESC
LIMIT sqlc.arg(limit);

-- name: SubscribersBefore :many
-- SubscribersBefore returns up to limit of the confirmed subscribers of
-- the blog blog_id confirmed before the one confirmed at confirmed_at
-- with the ID id, the newest first, each member with their username.
SELECT s.id, s.public_id, s.address, s.confirmed_at, u.username
FROM subscribers AS s
LEFT JOIN users AS u ON u.id = s.user_id
WHERE s.blog_id = sqlc.arg(blog_id) AND s.confirmed_at IS NOT NULL
    AND (s.confirmed_at, s.id) < (sqlc.arg(confirmed_at), sqlc.arg(id))
ORDER BY s.confirmed_at DESC, s.id DESC
LIMIT sqlc.arg(limit);

-- name: ConfirmedSubscribersAfter :many
-- ConfirmedSubscribersAfter returns up to limit of the confirmed
-- subscribers of the blog blog_id confirmed after the one confirmed at
-- confirmed_at with the ID id, the oldest first: a newsletter's
-- recipients, a batch at a time.
SELECT id, confirmed_at FROM subscribers
WHERE blog_id = sqlc.arg(blog_id) AND confirmed_at IS NOT NULL
    AND (confirmed_at, id) > (sqlc.arg(confirmed_at), sqlc.arg(id))
ORDER BY confirmed_at, id
LIMIT sqlc.arg(limit);

-- name: SetSubscriberRefusals :execrows
-- SetSubscriberRefusals stores the UTC days on which the relay refused a
-- message to the subscriber id, the last of them last_refusal_day, NULL
-- for none, and returns how many rows it changed.
UPDATE subscribers SET refusal_days = sqlc.arg(refusal_days), last_refusal_day = sqlc.narg(last_refusal_day)
WHERE id = sqlc.arg(id);

-- name: SweepSubscribers :execrows
-- SweepSubscribers deletes at most batch of the subscribers never
-- confirmed by now, the first to expire first, and returns how many it
-- deleted.
DELETE FROM subscribers
WHERE id IN (
    SELECT old.id FROM subscribers AS old
    WHERE old.expires_at <= sqlc.arg(now)
    ORDER BY old.expires_at
    LIMIT sqlc.arg(batch)
);

-- name: SubscribeBlog :one
-- SubscribeBlog returns the blog public_id as its subscribe form needs
-- it: the blog, and its writer's account's state and username.
SELECT sqlc.embed(b), u.state AS writer_state, u.username AS writer_username
FROM blogs AS b
CROSS JOIN users AS u ON u.id = b.user_id
WHERE b.public_id = ?;

-- name: RenewSubscriber :execrows
-- RenewSubscriber has the subscriber id, while it waits for its
-- confirmation, wait until expires_at, as a new confirmation is queued,
-- and returns how many rows it changed.
UPDATE subscribers SET expires_at = sqlc.arg(expires_at) WHERE id = sqlc.arg(id) AND confirmed_at IS NULL;

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
