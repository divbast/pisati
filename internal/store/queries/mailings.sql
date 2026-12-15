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
SELECT id, public_id, kind, post_id, blog_id, message_id, state, reason, due_at, cutoff_at, subject, html, text,
    placeholder, total, sent, refused, dropped, finished_at
FROM mailings WHERE id = ?;

-- name: MailingOfPost :one
-- MailingOfPost returns the state and counts of the newsletter of the
-- post post_id: no row for none.
SELECT id, state, reason, due_at, total, sent, refused, dropped, finished_at FROM mailings WHERE post_id = ?;

-- name: MailingPostsOfBlog :many
-- MailingPostsOfBlog returns the public IDs of the posts of the blog
-- blog_id that have a newsletter, whatever its state.
SELECT p.public_id FROM mailings AS m JOIN posts AS p ON p.id = m.post_id WHERE m.blog_id = ?;

-- name: StartMailing :execrows
-- StartMailing stores the mailing's subject and parts, rendered once,
-- with the placeholder each recipient's unsubscribe link replaces, and its
-- count of recipients, and moves it from waiting to sending, dropped past
-- cutoff_at; it returns how many rows it changed.
UPDATE mailings SET state = 'sending', subject = sqlc.narg(subject), html = sqlc.narg(html), text = sqlc.narg(text),
    placeholder = sqlc.narg(placeholder), total = sqlc.arg(total), cutoff_at = sqlc.arg(cutoff_at)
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
-- and stores reason as its reason, which the caller chooses from the one
-- it has and the new drops'.
UPDATE mailings SET dropped = dropped + sqlc.arg(n), reason = sqlc.arg(reason) WHERE id = sqlc.arg(id);

-- name: FinishMailing :execrows
-- FinishMailing ends the mailing id in state, sent, partly or dropped,
-- with the reason, '' for none, at finished_at, and deletes its rendered
-- parts; it returns how many rows it changed: 1, or 0 once it ended.
UPDATE mailings SET state = sqlc.arg(state), reason = sqlc.arg(reason), finished_at = sqlc.arg(finished_at),
    subject = NULL, html = NULL, text = NULL, placeholder = NULL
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
SELECT id, subscriber_id, user_id, tries FROM mailing_recipients WHERE mailing_id = ? AND chunk = ? ORDER BY id;

-- name: DeleteMailingRecipient :execrows
-- DeleteMailingRecipient deletes the recipient id, once its message is
-- settled, and returns how many rows it deleted.
DELETE FROM mailing_recipients WHERE id = ?;

-- name: DeleteChunkRecipients :execrows
-- DeleteChunkRecipients deletes every recipient left in the chunk chunk
-- of the mailing mailing_id, and returns how many it deleted.
DELETE FROM mailing_recipients WHERE mailing_id = ? AND chunk = ?;

-- name: RetryMailingRecipient :execrows
-- RetryMailingRecipient counts one more try of the recipient id, which
-- the relay refused for now or failed at, and returns how many rows it
-- changed.
UPDATE mailing_recipients SET tries = tries + 1 WHERE id = ?;

-- name: RetryChunkRecipients :execrows
-- RetryChunkRecipients counts one more try of every recipient left in the
-- chunk chunk of the mailing mailing_id, which waits for mail to be on
-- again, and returns how many rows it changed.
UPDATE mailing_recipients SET tries = tries + 1 WHERE mailing_id = ? AND chunk = ?;

-- name: DeleteMailingRecipients :execrows
-- DeleteMailingRecipients deletes every recipient left of the mailing
-- mailing_id, and returns how many it deleted.
DELETE FROM mailing_recipients WHERE mailing_id = ?;

-- name: MailingsPastCutoff :many
-- MailingsPastCutoff returns the IDs of up to batch of the mailings, of
-- either kind, not yet ended whose cut-off is at or before by, the
-- earliest first: of one still waiting, whose cutoff_at may be no later
-- than its due time, only when it was due at or before due_by too.
SELECT id FROM mailings
WHERE finished_at IS NULL AND cutoff_at <= sqlc.arg(by)
    AND (state <> 'waiting' OR due_at <= sqlc.arg(due_by))
ORDER BY cutoff_at
LIMIT sqlc.arg(batch);

-- name: NewsletterPost :one
-- NewsletterPost returns the post id as its newsletter reads it: its
-- kind, state, slug and writer's choice not to email it, and its public
-- revision's title, HTML, excerpt, language and direction, each NULL when
-- it has none; no row for a post that is gone.
SELECT p.id, p.public_id, p.blog_id, p.kind, p.state, p.slug, p.mail_skip, r.title, r.html, r.excerpt_html, r.lang,
    r.dir
FROM posts AS p
LEFT JOIN revisions AS r ON r.post_id = p.id AND r.role = 'public'
WHERE p.id = ?;

-- name: NewsletterRecipientsAfter :many
-- NewsletterRecipientsAfter returns up to limit of the confirmed
-- subscribers of the blog blog_id confirmed after the one confirmed at
-- confirmed_at with the ID id, the oldest first: a newsletter's
-- recipients, a batch at a time. A member comes with the state of their
-- account and whether it has a confirmed address; an address subscriber
-- with NULL for both.
SELECT s.id, s.confirmed_at, s.user_id, u.state AS member_state,
    CAST(a.user_id IS NOT NULL AS INTEGER) AS member_has_address
FROM subscribers AS s
LEFT JOIN users AS u ON u.id = s.user_id
LEFT JOIN account_addresses AS a ON a.user_id = s.user_id
WHERE s.blog_id = sqlc.arg(blog_id) AND s.confirmed_at IS NOT NULL
    AND (s.confirmed_at, s.id) > (sqlc.arg(confirmed_at), sqlc.arg(id))
ORDER BY s.confirmed_at, s.id
LIMIT sqlc.arg(limit);

-- name: AdminRecipientsAfter :many
-- AdminRecipientsAfter returns up to limit of the accounts with a
-- confirmed address whose ID is above id, the lowest first, each with its
-- state: the accounts an admin message may go to, a batch at a time, the
-- state left for the core's rule to judge.
SELECT u.id, u.state FROM users AS u
JOIN account_addresses AS a ON a.user_id = u.id
WHERE u.id > sqlc.arg(id)
ORDER BY u.id
LIMIT sqlc.arg(limit);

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
