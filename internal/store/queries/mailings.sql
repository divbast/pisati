-- name: InsertNewsletterMailing :one
-- InsertNewsletterMailing stores the newsletter of the post post_id, of
-- the blog blog_id, due at due_at and dropped past cutoff_at, and returns
-- its ID: no row when the post has one already.
INSERT INTO mailings (public_id, kind, post_id, blog_id, due_at, cutoff_at)
VALUES (?, 'newsletter', ?, ?, ?, ?)
ON CONFLICT (post_id) DO NOTHING
RETURNING id;

-- name: InsertAdminMessage :one
-- InsertAdminMessage stores the subject and text of an admin message,
-- and returns its ID.
INSERT INTO admin_messages (subject, body, created_at) VALUES (?, ?, ?) RETURNING id;

-- name: AdminMessage :one
-- AdminMessage returns the subject and text of the admin message id, the
-- text NULL once its mailing ended: no row for none.
SELECT subject, body FROM admin_messages WHERE id = ?;

-- name: ClearAdminMessage :exec
-- ClearAdminMessage deletes the text of the admin message id, once its
-- mailing ended.
UPDATE admin_messages SET body = NULL WHERE id = ?;

-- name: InsertAdminMailing :one
-- InsertAdminMailing stores the mailing of the admin message message_id,
-- due at due_at and dropped past cutoff_at, and returns its ID.
INSERT INTO mailings (public_id, kind, message_id, due_at, cutoff_at)
VALUES (?, 'admin', ?, ?, ?)
RETURNING id;

-- name: Mailing :one
-- Mailing returns the mailing id: no row once it is gone.
SELECT id, public_id, kind, post_id, blog_id, message_id, state, reason, due_at, cutoff_at, subject, html, text, total,
    sent, refused, dropped, finished_at
FROM mailings WHERE id = ?;

-- name: MailingOfPost :one
-- MailingOfPost returns the state and counts of the newsletter of the
-- post post_id: no row for none.
SELECT id, state, reason, due_at, total, sent, refused, dropped, finished_at FROM mailings WHERE post_id = ?;

-- name: StartMailing :execrows
-- StartMailing stores the mailing's subject and parts, rendered once, and
-- its count of recipients, and moves it from waiting to sending, dropped
-- past cutoff_at; it returns how many rows it changed.
UPDATE mailings SET state = 'sending', subject = sqlc.narg(subject), html = sqlc.narg(html), text = sqlc.narg(text),
    total = sqlc.arg(total), cutoff_at = sqlc.arg(cutoff_at)
WHERE id = sqlc.arg(id) AND state = 'waiting';

-- name: AddMailingTotal :exec
-- AddMailingTotal counts n more recipients of the mailing id.
UPDATE mailings SET total = total + sqlc.arg(n) WHERE id = sqlc.arg(id);

-- name: AddMailingSent :exec
-- AddMailingSent counts n more messages of the mailing id the relay
-- accepted.
UPDATE mailings SET sent = sent + sqlc.arg(n) WHERE id = sqlc.arg(id);

-- name: AddMailingRefused :exec
-- AddMailingRefused counts n more messages of the mailing id the relay
-- refused.
UPDATE mailings SET refused = refused + sqlc.arg(n) WHERE id = sqlc.arg(id);

-- name: AddMailingDropped :exec
-- AddMailingDropped counts n more messages of the mailing id dropped,
-- with the reason, when it has none yet.
UPDATE mailings SET dropped = dropped + sqlc.arg(n), reason = CASE WHEN reason = '' THEN sqlc.arg(reason) ELSE reason END
WHERE id = sqlc.arg(id);

-- name: FinishMailing :execrows
-- FinishMailing ends the mailing id in state, sent, partly or dropped,
-- with the reason, '' for none, at finished_at, and deletes its rendered
-- parts; it returns how many rows it changed: 1, or 0 once it ended.
UPDATE mailings SET state = sqlc.arg(state), reason = sqlc.arg(reason), finished_at = sqlc.arg(finished_at),
    subject = NULL, html = NULL, text = NULL
WHERE id = sqlc.arg(id) AND finished_at IS NULL;

-- name: SetPostMailSkip :execrows
-- SetPostMailSkip stores whether the writer chose not to email the post
-- id, and returns how many rows it changed.
UPDATE posts SET mail_skip = sqlc.arg(mail_skip) WHERE id = sqlc.arg(id);

-- name: PostMailSkip :one
-- PostMailSkip returns whether the writer chose not to email the post id.
SELECT mail_skip FROM posts WHERE id = ?;

-- name: InsertMailingRecipient :exec
-- InsertMailingRecipient stores a recipient of the mailing mailing_id, in
-- the chunk chunk: a subscriber or an account, the other NULL.
INSERT INTO mailing_recipients (mailing_id, chunk, subscriber_id, user_id)
VALUES (sqlc.arg(mailing_id), sqlc.arg(chunk), sqlc.narg(subscriber_id), sqlc.narg(user_id));

-- name: ChunkRecipients :many
-- ChunkRecipients returns the recipients of the chunk chunk of the
-- mailing mailing_id not yet settled, in the order they were stored.
SELECT id, subscriber_id, user_id FROM mailing_recipients WHERE mailing_id = ? AND chunk = ? ORDER BY id;

-- name: DeleteMailingRecipient :execrows
-- DeleteMailingRecipient deletes the recipient id, once its message is
-- settled, and returns how many rows it deleted.
DELETE FROM mailing_recipients WHERE id = ?;

-- name: DeleteChunkRecipients :execrows
-- DeleteChunkRecipients deletes every recipient left in the chunk chunk
-- of the mailing mailing_id, and returns how many it deleted.
DELETE FROM mailing_recipients WHERE mailing_id = ? AND chunk = ?;

-- name: MailingRecipientsLeft :one
-- MailingRecipientsLeft reports whether any recipient of the mailing
-- mailing_id is not yet settled.
SELECT EXISTS (SELECT 1 FROM mailing_recipients WHERE mailing_id = ?);

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
