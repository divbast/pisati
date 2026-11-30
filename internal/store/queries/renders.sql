-- name: StaleRenders :many
-- StaleRenders returns at most most of the revisions above after that a
-- renderer older than version rendered, in order of their IDs, each with
-- its post.
SELECT id, post_id FROM revisions
WHERE renderer_version < sqlc.arg(version) AND id > sqlc.arg(after)
ORDER BY id
LIMIT sqlc.arg(most);

-- name: AnyStaleRender :one
-- AnyStaleRender reports whether a renderer older than version rendered
-- any revision, or any blog's description and signature.
SELECT CAST(
    EXISTS (SELECT 1 FROM revisions AS r WHERE r.renderer_version < sqlc.arg(version))
    OR EXISTS (SELECT 1 FROM blogs AS b WHERE b.renderer_version < sqlc.arg(version))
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

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
