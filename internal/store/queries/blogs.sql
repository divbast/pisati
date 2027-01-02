-- name: NameTaken :one
-- NameTaken reports whether name is taken for the account user: another
-- account's username, a blog's name, or a deleted account's or blog's,
-- whose tombstone keeps it. The account's own username is not taken for
-- it, so that its first blog takes its name; 0 for user counts every
-- account's. It is checked in the transaction that takes the name.
SELECT CAST(
    EXISTS (SELECT 1 FROM users AS u WHERE u.username = sqlc.arg(name) AND u.id <> sqlc.arg(user_id))
    OR EXISTS (SELECT 1 FROM blogs AS b WHERE b.name = sqlc.arg(name))
    OR EXISTS (SELECT 1 FROM username_tombstones AS t WHERE t.username = sqlc.arg(name))
    AS INTEGER) AS taken;

-- name: OwnBlogTombstoned :one
-- OwnBlogTombstoned reports whether name is that of a blog the account
-- user_id deleted. Another account's tombstone is not counted.
SELECT CAST(EXISTS (SELECT 1 FROM blog_tombstones AS t WHERE t.user_id = sqlc.arg(user_id) AND t.name = sqlc.arg(name))
    AS INTEGER) AS gone;

-- name: InsertBlog :one
-- InsertBlog stores a new blog of the account user_id, and returns its ID.
INSERT INTO blogs (public_id, user_id, name, title, description, description_html, visibility, password_hash, format,
    lang, dir, time_zone, maths, signature, signature_html, accent_hue, width, scheme, verification_url,
    renderer_version, renderer_fingerprint, rendered_role, render_stamp, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
RETURNING id;

-- name: CountBlogsOfUser :one
-- CountBlogsOfUser returns how many blogs the account user_id has.
SELECT count(*) FROM blogs WHERE user_id = ?;

-- name: BlogsOfUser :many
-- BlogsOfUser returns the blogs of the account user_id, oldest first,
-- each with its standing, the reason its writer is shown, and when an
-- admin last changed it, NULL before one first did.
SELECT id, public_id, name, title, visibility, created_at, standing, standing_reason, standing_at
FROM blogs
WHERE user_id = ?
ORDER BY id;

-- name: OwnedBlog :one
-- OwnedBlog returns the blog whose public ID is public_id when the
-- account user_id owns it, and no row otherwise: a blog of another
-- account and no blog at all look the same.
SELECT id, public_id, user_id, name, title, description, description_html, visibility, password_hash, format, lang,
    dir, time_zone, maths, signature, signature_html, description_needs_styles, signature_needs_styles,
    signature_frame_origins, signature_media_origins, accent_hue, width, scheme, verification_url, renderer_version, renderer_fingerprint, rendered_role, render_stamp,
    created_at, feed_content, changed_at, mail_on, mail_format, mail_length, mail_hold_minutes, mail_postal, gopher_on,
    standing, standing_reason, standing_at
FROM blogs
WHERE public_id = sqlc.arg(public_id) AND user_id = sqlc.arg(user_id);

-- name: BlogByID :one
-- BlogByID returns the blog id, for a job that names it by its ID.
SELECT id, public_id, user_id, name, title, description, description_html, visibility, password_hash, format, lang,
    dir, time_zone, maths, signature, signature_html, description_needs_styles, signature_needs_styles,
    signature_frame_origins, signature_media_origins, accent_hue, width, scheme, verification_url, renderer_version, renderer_fingerprint, rendered_role, render_stamp,
    created_at, feed_content, changed_at, mail_on, mail_format, mail_length, mail_hold_minutes, mail_postal, gopher_on,
    standing, standing_reason, standing_at
FROM blogs
WHERE id = ?;

-- name: UpdateBlogSettings :execrows
-- UpdateBlogSettings replaces the settings of the blog id, with its
-- description and signature rendered, and when they changed, never moving
-- that back, and returns how many rows it changed: 1, or 0 when there is
-- no such blog.
UPDATE blogs
SET title = sqlc.arg(title), description = sqlc.arg(description), description_html = sqlc.arg(description_html),
    visibility = sqlc.arg(visibility), password_hash = sqlc.arg(password_hash), format = sqlc.arg(format),
    lang = sqlc.arg(lang), dir = sqlc.arg(dir), time_zone = sqlc.arg(time_zone), maths = sqlc.arg(maths),
    signature = sqlc.arg(signature), signature_html = sqlc.arg(signature_html),
    description_needs_styles = sqlc.arg(description_needs_styles),
    signature_needs_styles = sqlc.arg(signature_needs_styles),
    signature_frame_origins = sqlc.arg(signature_frame_origins),
    signature_media_origins = sqlc.arg(signature_media_origins), accent_hue = sqlc.arg(accent_hue),
    width = sqlc.arg(width), scheme = sqlc.arg(scheme), verification_url = sqlc.arg(verification_url),
    renderer_version = sqlc.arg(renderer_version), renderer_fingerprint = sqlc.arg(renderer_fingerprint),
    rendered_role = sqlc.arg(rendered_role),
    render_stamp = sqlc.arg(render_stamp), feed_content = sqlc.arg(feed_content),
    changed_at = max(changed_at, CAST(sqlc.arg(changed_at) AS INTEGER)),
    gopher_on = sqlc.arg(gopher_on)
WHERE id = sqlc.arg(id);

-- name: SetBlogChangedAt :exec
-- SetBlogChangedAt records that what readers see of the blog id itself
-- changed at changed_at, as its CSS does, never moving that back.
UPDATE blogs SET changed_at = max(changed_at, CAST(sqlc.arg(changed_at) AS INTEGER)) WHERE id = sqlc.arg(id);

-- name: OwnersBlog :one
-- OwnersBlog returns the name of the site owner's first blog, whatever
-- its name: no row before the owner exists, or while the owner has no
-- blog.
SELECT b.name
FROM users AS u
JOIN blogs AS b ON b.user_id = u.id
WHERE u.role = 'owner'
ORDER BY b.id
LIMIT 1;

-- name: SetBlogRender :execrows
-- SetBlogRender replaces the rendered description and signature of the
-- blog id, what they were rendered by and for, and when they changed,
-- never moving that back, and returns how many rows it changed: 1, or 0
-- when there is no such blog.
UPDATE blogs
SET description_html = sqlc.arg(description_html), signature_html = sqlc.arg(signature_html),
    description_needs_styles = sqlc.arg(description_needs_styles),
    signature_needs_styles = sqlc.arg(signature_needs_styles),
    signature_frame_origins = sqlc.arg(signature_frame_origins),
    signature_media_origins = sqlc.arg(signature_media_origins), renderer_version = sqlc.arg(renderer_version), renderer_fingerprint = sqlc.arg(renderer_fingerprint),
    rendered_role = sqlc.arg(rendered_role),
    render_stamp = sqlc.arg(render_stamp), changed_at = max(changed_at, CAST(sqlc.arg(changed_at) AS INTEGER))
WHERE id = sqlc.arg(id);

-- name: StaleBlogs :many
-- StaleBlogs returns at most most of the IDs of the blogs above after
-- whose description and signature a renderer older than version
-- rendered, or one with libraries other than fingerprint names, in order.
SELECT id FROM blogs
WHERE (renderer_version < sqlc.arg(version) OR renderer_fingerprint < sqlc.arg(fingerprint)
    OR renderer_fingerprint > sqlc.arg(fingerprint)) AND id > sqlc.arg(after)
ORDER BY id
LIMIT sqlc.arg(most);

-- name: BlogsOfUserFrom :many
-- BlogsOfUserFrom returns at most most of the IDs of the blogs of the
-- account user_id above after, in order, for a job that renders them
-- again.
SELECT id FROM blogs
WHERE user_id = sqlc.arg(user_id) AND id > sqlc.arg(after)
ORDER BY id
LIMIT sqlc.arg(most);

-- name: DeleteBlog :execrows
-- DeleteBlog deletes the blog id, and with it its CSS, its posts and all
-- that goes with them, and returns how many rows it deleted: 1, or 0 when
-- there is no such blog.
DELETE FROM blogs WHERE id = ?;

-- name: BlogCSS :one
-- BlogCSS returns the CSS of the blog blog_id.
SELECT source, rewritten, hash, remote_fonts, rewritten_role, updated_at FROM blog_css WHERE blog_id = ?;

-- name: SetBlogCSS :exec
-- SetBlogCSS stores the CSS of the blog blog_id, in place of any it had.
INSERT INTO blog_css (blog_id, source, rewritten, hash, remote_fonts, rewritten_role, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (blog_id) DO UPDATE SET source = excluded.source, rewritten = excluded.rewritten, hash = excluded.hash,
    remote_fonts = excluded.remote_fonts, rewritten_role = excluded.rewritten_role, updated_at = excluded.updated_at;

-- name: CSSFile :one
-- CSSFile returns what the CSS file whose hash is hash is made of: the
-- blog whose file it is, its accent hue, its CSS as the rewriter left it
-- for the role rewritten_role, and its owner's role now, so that a file
-- rewritten for more trust than its owner has now is rewritten before it
-- is served. Two blogs whose files are the same bytes share it; a row
-- rewritten for the rich set whose owner now has the role user, the one
-- role of the safe set, comes first, so that it is the one rewritten. It
-- gives the blog's standing too, and a suspended blog's row comes after
-- every other, so that the file is missing only when every blog whose
-- file it is is suspended.
SELECT b.id AS blog_id, b.accent_hue, c.rewritten, c.rewritten_role, u.role AS owner_role, b.standing
FROM blog_css AS c
JOIN blogs AS b ON b.id = c.blog_id
JOIN users AS u ON u.id = b.user_id
WHERE c.hash = ?
ORDER BY b.standing = 'suspended', (c.rewritten_role <> 'user' AND u.role = 'user') DESC, c.blog_id
LIMIT 1;

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
