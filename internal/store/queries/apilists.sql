-- name: BlogsPage :many
-- BlogsPage returns at most most of the blogs of the account user_id
-- whose row IDs come after after, the oldest first, as OwnedBlog reads
-- each: every one of its blogs when all_blogs is 1, and otherwise only
-- those the token token_id is limited to, so that a page is cut to a
-- token's blogs before its LIMIT, never after.
SELECT id, public_id, user_id, name, title, description, description_html, visibility, password_hash, format, lang,
    dir, time_zone, maths, signature, signature_html, description_needs_styles, signature_needs_styles,
    signature_frame_origins, signature_media_origins, accent_hue, width, scheme, verification_url, renderer_version, renderer_fingerprint, rendered_role, render_stamp,
    created_at, feed_content, changed_at, mail_on, mail_format, mail_length, mail_hold_minutes, mail_postal, gopher_on,
    standing, standing_reason, standing_at
FROM blogs
WHERE user_id = sqlc.arg(user_id) AND id > sqlc.arg(after)
    AND (CAST(sqlc.arg(all_blogs) AS INTEGER) = 1
        OR id IN (SELECT tb.blog_id FROM api_token_blogs AS tb WHERE tb.token_id = sqlc.arg(token_id)))
ORDER BY id
LIMIT sqlc.arg(most);

-- name: PostsPage :many
-- PostsPage returns at most most of the posts and pages of the blog
-- blog_id whose row IDs come before before, the newest made first, as
-- OwnedPost reads each: of the kind kind and the state state, where an
-- empty one matches every post.
SELECT p.id, p.public_id, p.blog_id, p.kind, p.state, p.slug, p.writer_date, p.scheduled_at, p.first_public_at,
    p.menu_place, p.title, p.body, p.font, p.lang, p.dir, p.rich, p.version, p.created_at, p.updated_at,
    b.public_id AS blog_public_id, b.name AS blog_name, b.time_zone AS blog_time_zone, b.maths AS blog_maths,
    b.standing AS blog_standing
FROM posts AS p
JOIN blogs AS b ON b.id = p.blog_id
WHERE p.blog_id = sqlc.arg(blog_id) AND p.id < sqlc.arg(before)
    AND (CAST(sqlc.arg(kind) AS TEXT) = '' OR p.kind = sqlc.arg(kind))
    AND (CAST(sqlc.arg(state) AS TEXT) = '' OR p.state = sqlc.arg(state))
ORDER BY p.id DESC
LIMIT sqlc.arg(most);

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
