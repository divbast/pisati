-- name: StaleRenders :many
-- StaleRenders returns at most most of the revisions above after that a
-- renderer older than version rendered, or one with libraries other than
-- fingerprint names, in order of their IDs, each with its post.
SELECT id, post_id FROM revisions
WHERE (renderer_version < sqlc.arg(version) OR renderer_fingerprint < sqlc.arg(fingerprint)
    OR renderer_fingerprint > sqlc.arg(fingerprint)) AND id > sqlc.arg(after)
ORDER BY id
LIMIT sqlc.arg(most);

-- name: AnyStaleRender :one
-- AnyStaleRender reports whether a renderer older than version, or one
-- with libraries other than fingerprint names, rendered any revision, or
-- any blog's description and signature. Each test is its own EXISTS, so
-- each searches an index.
SELECT CAST(
    EXISTS (SELECT 1 FROM revisions AS r WHERE r.renderer_version < sqlc.arg(version))
    OR EXISTS (SELECT 1 FROM revisions AS r WHERE r.renderer_fingerprint < sqlc.arg(fingerprint))
    OR EXISTS (SELECT 1 FROM revisions AS r WHERE r.renderer_fingerprint > sqlc.arg(fingerprint))
    OR EXISTS (SELECT 1 FROM blogs AS b WHERE b.renderer_version < sqlc.arg(version))
    OR EXISTS (SELECT 1 FROM blogs AS b WHERE b.renderer_fingerprint < sqlc.arg(fingerprint))
    OR EXISTS (SELECT 1 FROM blogs AS b WHERE b.renderer_fingerprint > sqlc.arg(fingerprint))
    AS INTEGER) AS stale;

-- name: WorkingRender :one
-- WorkingRender returns the render kept of the working copy of the post
-- post_id; no row when none is kept.
SELECT version, stamp, html, excerpt_html, summary, display_title, tags, needs_maths, needs_code, needs_styles,
    frame_origins, media_origins, signature_hidden, maths_failed, renderer_version, rendered_role
FROM working_renders
WHERE post_id = ?;

-- name: SetWorkingRender :exec
-- SetWorkingRender keeps the render of the working copy of the post
-- post_id, in place of any kept before.
INSERT INTO working_renders (post_id, version, stamp, html, excerpt_html, summary, display_title, tags, needs_maths,
    needs_code, needs_styles, frame_origins, media_origins, signature_hidden, maths_failed, renderer_version,
    rendered_role)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (post_id) DO UPDATE SET version = excluded.version, stamp = excluded.stamp, html = excluded.html,
    excerpt_html = excluded.excerpt_html, summary = excluded.summary, display_title = excluded.display_title,
    tags = excluded.tags, needs_maths = excluded.needs_maths, needs_code = excluded.needs_code,
    needs_styles = excluded.needs_styles, frame_origins = excluded.frame_origins,
    media_origins = excluded.media_origins, signature_hidden = excluded.signature_hidden,
    maths_failed = excluded.maths_failed, renderer_version = excluded.renderer_version,
    rendered_role = excluded.rendered_role;

-- name: DeleteWorkingRender :exec
-- DeleteWorkingRender drops the render kept of the working copy of the
-- post post_id, if any.
DELETE FROM working_renders WHERE post_id = ?;

-- name: StaleRevisionInputs :many
-- StaleRevisionInputs returns at most most of the revisions above after
-- that a renderer older than version rendered, or one with libraries
-- other than fingerprint names, in order of their IDs, each with what
-- renders it: its text, its post's ID and public ID, its blog's name and
-- maths switch, and its writer's role; the post's ID is for the job that
-- draws that post again. These queries walk the
-- revisions by their IDs, joined in that order (CROSS JOIN), so that no
-- batch sorts every revision that matches: a job reads each row above
-- its first cursor once in all.
SELECT r.id, r.body, r.font, r.lang, r.dir, r.post_id, p.public_id AS post_public_id, b.name AS blog_name, b.maths,
    u.role AS writer_role
FROM revisions AS r
CROSS JOIN posts AS p ON p.id = r.post_id
CROSS JOIN blogs AS b ON b.id = p.blog_id
CROSS JOIN users AS u ON u.id = b.user_id
WHERE (r.renderer_version < sqlc.arg(version) OR r.renderer_fingerprint < sqlc.arg(fingerprint)
    OR r.renderer_fingerprint > sqlc.arg(fingerprint)) AND r.id > sqlc.arg(after)
ORDER BY r.id
LIMIT sqlc.arg(most);

-- name: UserRevisionInputs :many
-- UserRevisionInputs returns at most most of the revisions above after
-- of the posts of the account user_id's blogs, in order of their IDs,
-- with what renders each, as StaleRevisionInputs does.
SELECT r.id, r.body, r.font, r.lang, r.dir, r.post_id, p.public_id AS post_public_id, b.name AS blog_name, b.maths,
    u.role AS writer_role
FROM revisions AS r
CROSS JOIN posts AS p ON p.id = r.post_id
CROSS JOIN blogs AS b ON b.id = p.blog_id
CROSS JOIN users AS u ON u.id = b.user_id
WHERE b.user_id = sqlc.arg(user_id) AND r.id > sqlc.arg(after)
ORDER BY r.id
LIMIT sqlc.arg(most);

-- name: BlogRevisionInputs :many
-- BlogRevisionInputs returns at most most of the revisions above after
-- of the posts of the blog blog_id, in order of their IDs, with what
-- renders each, as StaleRevisionInputs does.
SELECT r.id, r.body, r.font, r.lang, r.dir, r.post_id, p.public_id AS post_public_id, b.name AS blog_name, b.maths,
    u.role AS writer_role
FROM revisions AS r
CROSS JOIN posts AS p ON p.id = r.post_id
CROSS JOIN blogs AS b ON b.id = p.blog_id
CROSS JOIN users AS u ON u.id = b.user_id
WHERE p.blog_id = sqlc.arg(blog_id) AND r.id > sqlc.arg(after)
ORDER BY r.id
LIMIT sqlc.arg(most);

-- name: SafeRevisionInputs :many
-- SafeRevisionInputs returns at most most of the revisions above after
-- whose writer has the role user, and so the safe set, in order of their
-- IDs, with what renders each, as StaleRevisionInputs does.
SELECT r.id, r.body, r.font, r.lang, r.dir, r.post_id, p.public_id AS post_public_id, b.name AS blog_name, b.maths,
    u.role AS writer_role
FROM revisions AS r
CROSS JOIN posts AS p ON p.id = r.post_id
CROSS JOIN blogs AS b ON b.id = p.blog_id
CROSS JOIN users AS u ON u.id = b.user_id
WHERE u.role = 'user' AND r.id > sqlc.arg(after)
ORDER BY r.id
LIMIT sqlc.arg(most);

-- name: PostRevisionInputs :many
-- PostRevisionInputs returns at most most of the revisions above after
-- of the post post_id, in order of their IDs, with what renders each, as
-- StaleRevisionInputs does.
SELECT r.id, r.body, r.font, r.lang, r.dir, r.post_id, p.public_id AS post_public_id, b.name AS blog_name, b.maths,
    u.role AS writer_role
FROM revisions AS r
CROSS JOIN posts AS p ON p.id = r.post_id
CROSS JOIN blogs AS b ON b.id = p.blog_id
CROSS JOIN users AS u ON u.id = b.user_id
WHERE r.post_id = sqlc.arg(post_id) AND r.id > sqlc.arg(after)
ORDER BY r.id
LIMIT sqlc.arg(most);

-- name: StaleBlogInputs :many
-- StaleBlogInputs returns at most most of the blogs above after whose
-- description and signature a renderer older than version rendered, or
-- one with libraries other than fingerprint names, in
-- order of their IDs, each with what renders its description, signature
-- and CSS again: those texts, its name, accent hue and public ID, its
-- writer's role, and its CSS's source, the role it was rewritten for and
-- when it was last saved, all NULL when the blog has no CSS row.
SELECT b.id, b.public_id, b.name, b.description, b.signature, b.accent_hue, u.role AS writer_role,
    c.source AS css_source, c.rewritten_role AS css_role, c.updated_at AS css_updated_at
FROM blogs AS b
CROSS JOIN users AS u ON u.id = b.user_id
LEFT JOIN blog_css AS c ON c.blog_id = b.id
WHERE (b.renderer_version < sqlc.arg(version) OR b.renderer_fingerprint < sqlc.arg(fingerprint)
    OR b.renderer_fingerprint > sqlc.arg(fingerprint)) AND b.id > sqlc.arg(after)
ORDER BY b.id
LIMIT sqlc.arg(most);

-- name: UserBlogInputs :many
-- UserBlogInputs returns at most most of the blogs above after of the
-- account user_id, in order of their IDs, with what renders each, as
-- StaleBlogInputs does.
SELECT b.id, b.public_id, b.name, b.description, b.signature, b.accent_hue, u.role AS writer_role,
    c.source AS css_source, c.rewritten_role AS css_role, c.updated_at AS css_updated_at
FROM blogs AS b
CROSS JOIN users AS u ON u.id = b.user_id
LEFT JOIN blog_css AS c ON c.blog_id = b.id
WHERE b.user_id = sqlc.arg(user_id) AND b.id > sqlc.arg(after)
ORDER BY b.id
LIMIT sqlc.arg(most);

-- name: BlogBlogInputs :many
-- BlogBlogInputs returns the blog blog_id when its ID is above after,
-- with what renders it, as StaleBlogInputs does; at most most rows, so
-- one or none.
SELECT b.id, b.public_id, b.name, b.description, b.signature, b.accent_hue, u.role AS writer_role,
    c.source AS css_source, c.rewritten_role AS css_role, c.updated_at AS css_updated_at
FROM blogs AS b
CROSS JOIN users AS u ON u.id = b.user_id
LEFT JOIN blog_css AS c ON c.blog_id = b.id
WHERE b.id = sqlc.arg(blog_id) AND b.id > sqlc.arg(after)
ORDER BY b.id
LIMIT sqlc.arg(most);

-- name: SafeBlogInputs :many
-- SafeBlogInputs returns at most most of the blogs above after whose
-- writer has the role user, in order of their IDs, with what renders
-- each, as StaleBlogInputs does.
SELECT b.id, b.public_id, b.name, b.description, b.signature, b.accent_hue, u.role AS writer_role,
    c.source AS css_source, c.rewritten_role AS css_role, c.updated_at AS css_updated_at
FROM blogs AS b
CROSS JOIN users AS u ON u.id = b.user_id
LEFT JOIN blog_css AS c ON c.blog_id = b.id
WHERE u.role = 'user' AND b.id > sqlc.arg(after)
ORDER BY b.id
LIMIT sqlc.arg(most);

-- name: RevisionInputByID :one
-- RevisionInputByID returns the revision id with what renders it, as
-- StaleRevisionInputs does: a write transaction's check that a render's
-- inputs still hold.
SELECT r.id, r.body, r.font, r.lang, r.dir, r.post_id, p.public_id AS post_public_id, b.name AS blog_name, b.maths,
    u.role AS writer_role
FROM revisions AS r
CROSS JOIN posts AS p ON p.id = r.post_id
CROSS JOIN blogs AS b ON b.id = p.blog_id
CROSS JOIN users AS u ON u.id = b.user_id
WHERE r.id = sqlc.arg(id);

-- name: BlogInputByID :one
-- BlogInputByID returns the blog id with what renders its texts, as
-- StaleBlogInputs does: a write transaction's check that a render's
-- inputs still hold.
SELECT b.id, b.public_id, b.name, b.description, b.signature, b.accent_hue, u.role AS writer_role,
    c.source AS css_source, c.rewritten_role AS css_role, c.updated_at AS css_updated_at
FROM blogs AS b
CROSS JOIN users AS u ON u.id = b.user_id
LEFT JOIN blog_css AS c ON c.blog_id = b.id
WHERE b.id = sqlc.arg(id);

-- name: RevisionRenderMade :one
-- RevisionRenderMade returns what the render stored for the revision id
-- was made by and for: the renderer's version, the writer's role and the
-- stamp of its other inputs.
SELECT renderer_version, rendered_role, render_stamp FROM revisions WHERE id = ?;

-- name: BlogRenderMade :one
-- BlogRenderMade returns what the rendered description and signature of
-- the blog id were made by and for, as RevisionRenderMade does, and the
-- role its CSS was rewritten for, NULL when it has no CSS row.
SELECT b.renderer_version, b.rendered_role, b.render_stamp, c.rewritten_role AS css_role
FROM blogs AS b
LEFT JOIN blog_css AS c ON c.blog_id = b.id
WHERE b.id = ?;

-- name: CountStaleRenders :one
-- CountStaleRenders returns how many revisions, and blogs' descriptions
-- and signatures, a renderer older than version, or one with libraries
-- other than fingerprint names, rendered. Each row is counted by one of
-- three disjoint tests, each of which searches an index.
SELECT CAST(
    (SELECT count(*) FROM revisions AS r WHERE r.renderer_version < sqlc.arg(version))
    + (SELECT count(*) FROM revisions AS r
        WHERE r.renderer_fingerprint < sqlc.arg(fingerprint) AND r.renderer_version >= sqlc.arg(version))
    + (SELECT count(*) FROM revisions AS r
        WHERE r.renderer_fingerprint > sqlc.arg(fingerprint) AND r.renderer_version >= sqlc.arg(version))
    + (SELECT count(*) FROM blogs AS b WHERE b.renderer_version < sqlc.arg(version))
    + (SELECT count(*) FROM blogs AS b
        WHERE b.renderer_fingerprint < sqlc.arg(fingerprint) AND b.renderer_version >= sqlc.arg(version))
    + (SELECT count(*) FROM blogs AS b
        WHERE b.renderer_fingerprint > sqlc.arg(fingerprint) AND b.renderer_version >= sqlc.arg(version))
    AS INTEGER) AS stale;

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
