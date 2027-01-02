-- name: MailKey :one
-- MailKey returns the key mail's lookups and unsubscribe links are made
-- under, sealed: no row until it is made.
SELECT sealed FROM mail_key WHERE id = 1;

-- name: InsertMailKey :exec
-- InsertMailKey stores sealed as the key mail's lookups and unsubscribe
-- links are made under.
INSERT INTO mail_key (id, sealed) VALUES (1, ?);

-- name: SiteSubscriptions :one
-- SiteSubscriptions returns the site's switch for subscriptions, 0 or 1.
SELECT subscriptions FROM site_settings WHERE id = 1;

-- name: SetSiteSubscriptions :exec
-- SetSiteSubscriptions sets the site's switch for subscriptions, and when
-- the site's settings last changed, never moving that back.
UPDATE site_settings SET subscriptions = sqlc.arg(subscriptions), changed_at = max(changed_at, CAST(sqlc.arg(changed_at) AS INTEGER)) WHERE id = 1;

-- name: BlogMailSettings :one
-- BlogMailSettings returns the newsletter settings of the blog id.
SELECT mail_on, mail_format, mail_length, mail_hold_minutes, mail_postal FROM blogs WHERE id = ?;

-- name: SetBlogMailSettings :execrows
-- SetBlogMailSettings stores the newsletter settings of the blog id, and
-- returns how many rows it changed: 1, or 0 for no such blog.
UPDATE blogs SET mail_on = sqlc.arg(mail_on), mail_format = sqlc.arg(mail_format), mail_length = sqlc.arg(mail_length),
    mail_hold_minutes = sqlc.arg(mail_hold_minutes), mail_postal = sqlc.arg(mail_postal)
WHERE id = sqlc.arg(id);

-- name: MailWindow :one
-- MailWindow returns how many messages the window of purpose for the
-- keyed hash lookup counted since window_start, and its last request: no
-- row when it has none.
SELECT count, window_start, last_at FROM mail_windows WHERE lookup = ? AND purpose = ?;

-- name: SetMailWindow :exec
-- SetMailWindow stores the window of purpose for the keyed hash lookup:
-- count messages since window_start, the last request at last_at.
INSERT INTO mail_windows (lookup, purpose, count, window_start, last_at)
VALUES (?, ?, ?, ?, ?)
ON CONFLICT (lookup, purpose) DO UPDATE SET
    count = excluded.count, window_start = excluded.window_start, last_at = excluded.last_at;

-- name: SweepMailWindows :execrows
-- SweepMailWindows deletes at most batch of the windows whose last
-- request was before before, the oldest first, and returns how many it
-- deleted. The windows to delete are a list of their own, page, read
-- from inside the IN, and each is then found by its key. With page's
-- SELECT written straight inside the IN, SQLite 3.55 reads the whole table
-- to find them, as it does for any key of more than one column:
-- TestNoQueryScans fails on that.
DELETE FROM mail_windows
WHERE (lookup, purpose) IN (
    SELECT page.lookup, page.purpose FROM (
        SELECT old.lookup, old.purpose FROM mail_windows AS old
        WHERE old.last_at < sqlc.arg(before)
        ORDER BY old.last_at
        LIMIT sqlc.arg(batch)
    ) AS page
);

-- name: InsertMailOutbox :one
-- InsertMailOutbox stores a message to send, of kind, about what its IDs
-- name, NULL for none, to try at next_at and drop past cutoff_at, and
-- returns its ID.
INSERT INTO mail_outbox (kind, user_id, change_id, subscriber_id, blog_id, post_id, notice_id, detail, created_at,
    cutoff_at, next_at)
VALUES (
    sqlc.arg(kind), sqlc.narg(user_id), sqlc.narg(change_id), sqlc.narg(subscriber_id), sqlc.narg(blog_id),
    sqlc.narg(post_id), sqlc.narg(notice_id), sqlc.arg(detail), sqlc.arg(created_at), sqlc.arg(cutoff_at),
    sqlc.arg(next_at)
)
RETURNING id;

-- name: DueMailOutbox :many
-- DueMailOutbox returns up to limit of the messages to try at now or
-- before, the earliest first.
SELECT id, kind, user_id, change_id, subscriber_id, blog_id, post_id, notice_id, detail, created_at, cutoff_at, tries,
    next_at
FROM mail_outbox
WHERE next_at <= sqlc.arg(now)
ORDER BY next_at, id
LIMIT sqlc.arg(limit);

-- name: MailOutboxRow :one
-- MailOutboxRow returns the message id: no row once it is gone.
SELECT id, kind, user_id, change_id, subscriber_id, blog_id, post_id, notice_id, detail, created_at, cutoff_at, tries,
    next_at
FROM mail_outbox WHERE id = ?;

-- name: DeleteMailOutbox :execrows
-- DeleteMailOutbox deletes the message id, and returns how many rows it
-- deleted: 1, or 0 when it was gone.
DELETE FROM mail_outbox WHERE id = ?;

-- name: RetryMailOutbox :execrows
-- RetryMailOutbox counts one more try of the message id, and sets when it
-- is tried next; it returns how many rows it changed.
UPDATE mail_outbox SET tries = tries + 1, next_at = sqlc.arg(next_at) WHERE id = sqlc.arg(id);

-- name: DeferMailOutbox :execrows
-- DeferMailOutbox makes each message due by now due at next_at instead,
-- or at its cut-off when that is sooner, and returns how many it moved.
UPDATE mail_outbox SET next_at = min(CAST(sqlc.arg(next_at) AS INTEGER), cutoff_at) WHERE next_at <= sqlc.arg(now);

-- name: NextMailOutbox :one
-- NextMailOutbox returns when the earliest message is to be tried: no row
-- when none waits.
SELECT next_at FROM mail_outbox ORDER BY next_at LIMIT 1;

-- name: MailOutboxDue :one
-- MailOutboxDue reports whether a message is to be tried at now or
-- before.
SELECT EXISTS (SELECT 1 FROM mail_outbox WHERE next_at <= sqlc.arg(now));

-- name: SweepMailOutbox :execrows
-- SweepMailOutbox deletes at most batch of the messages past their
-- cut-off at now, the first to pass it first, and returns how many it
-- deleted.
DELETE FROM mail_outbox
WHERE id IN (
    SELECT old.id FROM mail_outbox AS old
    WHERE old.cutoff_at <= sqlc.arg(now)
    ORDER BY old.cutoff_at
    LIMIT sqlc.arg(batch)
);

-- name: HoldNoticeMail :execrows
-- HoldNoticeMail makes each message of a notice that the flow whose ID
-- hashes to withdrawn_by withdraws wait until next_at, when it waits less,
-- or until its cut-off when that is sooner, and returns how many it moved.
UPDATE mail_outbox
SET next_at = min(max(next_at, CAST(sqlc.arg(next_at) AS INTEGER)), cutoff_at)
WHERE notice_id IN (SELECT id FROM notices WHERE withdrawn_by = sqlc.arg(withdrawn_by));

-- name: MailNotice :one
-- MailNotice returns the browser and system the notice id names, NULL for
-- none, and when it was raised: no row once it is gone.
SELECT agent_browser, agent_system, created_at FROM notices WHERE id = ?;

-- name: BlogReplyTo :one
-- BlogReplyTo returns the reply-to address of the blog blog_id, sealed,
-- with its token's end and when it was confirmed: no row for none.
SELECT address, expires_at, confirmed_at FROM blog_reply_to WHERE blog_id = ?;

-- name: SetBlogReplyTo :exec
-- SetBlogReplyTo stores address, sealed, as the blog's new reply-to
-- address, waiting for its confirmation until expires_at, with no token
-- until its link is sent. It replaces the one before.
INSERT INTO blog_reply_to (blog_id, address, token, expires_at, confirmed_at)
VALUES (sqlc.arg(blog_id), sqlc.arg(address), NULL, sqlc.arg(expires_at), NULL)
ON CONFLICT (blog_id) DO UPDATE SET
    address = excluded.address, token = NULL, expires_at = excluded.expires_at, confirmed_at = NULL;

-- name: SetBlogReplyToToken :execrows
-- SetBlogReplyToToken stores the hash of the token of the confirmation
-- link of the blog's unconfirmed reply-to address, and its end, and
-- returns how many rows it changed: 1, or 0 when there is none.
UPDATE blog_reply_to SET token = sqlc.arg(token), expires_at = sqlc.arg(expires_at)
WHERE blog_id = sqlc.arg(blog_id) AND confirmed_at IS NULL;

-- name: BlogReplyToByToken :one
-- BlogReplyToByToken returns the blog whose unconfirmed reply-to address
-- the token hashing to token confirms, and the token's end: no row for
-- none.
SELECT blog_id, expires_at FROM blog_reply_to WHERE token = ?;

-- name: ConfirmBlogReplyTo :execrows
-- ConfirmBlogReplyTo confirms the blog's reply-to address the token
-- hashing to token confirms, at confirmed_at, if it is still there and
-- lives at now, and returns how many rows it changed.
UPDATE blog_reply_to SET confirmed_at = sqlc.arg(confirmed_at), token = NULL, expires_at = NULL
WHERE token = sqlc.arg(token) AND expires_at > sqlc.arg(now);

-- name: DeleteBlogReplyTo :exec
-- DeleteBlogReplyTo deletes the reply-to address of the blog blog_id.
DELETE FROM blog_reply_to WHERE blog_id = ?;

-- name: SweepBlogReplyTo :execrows
-- SweepBlogReplyTo deletes at most batch of the reply-to addresses never
-- confirmed by now, the first to expire first, and returns how many it
-- deleted.
DELETE FROM blog_reply_to
WHERE blog_id IN (
    SELECT old.blog_id FROM blog_reply_to AS old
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
