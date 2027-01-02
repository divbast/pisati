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

-- name: SubscriptionsOf :many
-- SubscriptionsOf returns the blogs the account user_id gets by email, as
-- a member who subscribed, the earliest first: each one's name and title,
-- and when the subscription was confirmed. subscribers_by_user serves it.
SELECT b.name, b.title, s.confirmed_at
FROM subscribers AS s
JOIN blogs AS b ON b.id = s.blog_id
WHERE s.user_id = sqlc.arg(user_id) AND s.confirmed_at IS NOT NULL
ORDER BY s.confirmed_at, s.id;

-- name: ExportBlogsOfUser :many
-- ExportBlogsOfUser returns at most most of the blogs of the account
-- user_id, oldest first, for its export: each one's settings as its
-- writer wrote them, and its CSS as written, '' for none; never its
-- password's hash or a render. It holds the blog's newsletter settings
-- and its Gopher switch.
SELECT b.id, b.public_id, b.name, b.title, b.description, b.visibility, b.format, b.lang, b.dir, b.time_zone, b.maths,
    b.signature, b.accent_hue, b.width, b.scheme, b.verification_url, b.created_at, b.feed_content,
    b.mail_on, b.mail_format, b.mail_length, b.mail_hold_minutes, b.mail_postal, b.gopher_on,
    CAST(coalesce(c.source, '') AS TEXT) AS css
FROM blogs AS b
LEFT JOIN blog_css AS c ON c.blog_id = b.id
WHERE b.user_id = sqlc.arg(user_id)
ORDER BY b.id
LIMIT sqlc.arg(most);

-- name: ExportPostOfBlogAfter :one
-- ExportPostOfBlogAfter returns the first post or page of the blog
-- blog_id, in every state, made after the post after, in the order they
-- were made, for its export, which reads them one at a time: its working
-- copy, slug, kind, state, its writer's date and when it first went
-- public, and when it is scheduled to; never a revision or a share
-- link. object_number is the number of its current object, which its
-- likes and boosts belong to. No row is the end.
SELECT id, kind, state, slug, writer_date, first_public_at, scheduled_at, title, body, font, lang, dir, object_number
FROM posts
WHERE blog_id = sqlc.arg(blog_id) AND id > sqlc.arg(after)
ORDER BY id
LIMIT 1;

-- name: ExportTextsOfPost :many
-- ExportTextsOfPost returns the public and the scheduled revision of the
-- post post_id, those it has, for its export: the role, and the copy
-- each holds.
SELECT role, title, body, font, lang, dir
FROM revisions
WHERE post_id = sqlc.arg(post_id) AND role IN ('public', 'scheduled');

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
