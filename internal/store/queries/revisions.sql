-- name: InsertRevision :one
-- InsertRevision keeps a revision of the post post_id, numbered one past
-- its newest, and returns its ID and number.
INSERT INTO revisions (post_id, number, role, title, body, font, lang, dir, saved_at, html, excerpt_html, summary,
    display_title, tags, needs_maths, needs_code, needs_styles, frame_origins, media_origins, signature_hidden,
    maths_failed, renderer_version, renderer_fingerprint, rendered_role, render_stamp)
SELECT sqlc.arg(post_id), coalesce(max(r.number), 0) + 1, sqlc.arg(role), sqlc.arg(title), sqlc.arg(body),
    sqlc.arg(font), sqlc.arg(lang), sqlc.arg(dir), sqlc.arg(saved_at), sqlc.arg(html), sqlc.arg(excerpt_html),
    sqlc.arg(summary), sqlc.arg(display_title), sqlc.arg(tags), sqlc.arg(needs_maths), sqlc.arg(needs_code),
    sqlc.arg(needs_styles), sqlc.arg(frame_origins), sqlc.arg(media_origins), sqlc.arg(signature_hidden),
    sqlc.arg(maths_failed), sqlc.arg(renderer_version), sqlc.arg(renderer_fingerprint), sqlc.arg(rendered_role),
    sqlc.arg(render_stamp)
FROM revisions AS r
WHERE r.post_id = sqlc.arg(post_id)
RETURNING id, number;

-- name: SetRevisionRole :execrows
-- SetRevisionRole gives the revision id the role role, and returns how
-- many rows it changed: 1, or 0 when there is no such revision.
UPDATE revisions SET role = sqlc.arg(role) WHERE id = sqlc.arg(id);

-- name: RetireRevision :execrows
-- RetireRevision makes the revision of the post post_id whose role is
-- role a saved one, and returns how many rows it changed: 1, or 0 when
-- the post has none of that role.
UPDATE revisions SET role = 'saved' WHERE post_id = sqlc.arg(post_id) AND role = sqlc.arg(role);

-- name: PrunableRevisions :many
-- PrunableRevisions returns what pruning reads of each revision of the
-- post post_id: its ID, its role and when it was saved.
SELECT id, role, saved_at FROM revisions WHERE post_id = ? ORDER BY number;

-- name: DeleteRevision :execrows
-- DeleteRevision deletes the revision id of the post post_id, and returns
-- how many rows it deleted: 1, or 0 when there is no such revision.
DELETE FROM revisions WHERE id = sqlc.arg(id) AND post_id = sqlc.arg(post_id);

-- name: RevisionsOfPost :many
-- RevisionsOfPost returns the revisions of the post post_id, the newest
-- first, without their text or render.
SELECT id, number, role, title, display_title, saved_at FROM revisions WHERE post_id = ? ORDER BY number DESC;

-- name: RevisionByNumber :one
-- RevisionByNumber returns the revision numbered number of the post
-- post_id.
SELECT id, number, role, title, body, font, lang, dir, saved_at, html, excerpt_html, summary, display_title, tags,
    needs_maths, needs_code, needs_styles, frame_origins, media_origins, signature_hidden, maths_failed,
    renderer_version, rendered_role, render_stamp
FROM revisions
WHERE post_id = ? AND number = ?;

-- name: RevisionOfRole :one
-- RevisionOfRole returns the revision of the post post_id whose role is
-- role, scheduled or public; no row when it has none.
SELECT id, number, role, title, body, font, lang, dir, saved_at, html, excerpt_html, summary, display_title, tags,
    needs_maths, needs_code, needs_styles, frame_origins, media_origins, signature_hidden, maths_failed,
    renderer_version, rendered_role, render_stamp
FROM revisions
WHERE post_id = ? AND role = ?;

-- name: NewestRevision :one
-- NewestRevision returns the newest revision of the post post_id; no row
-- when it has none.
SELECT id, number, role, title, body, font, lang, dir, saved_at, html, excerpt_html, summary, display_title, tags,
    needs_maths, needs_code, needs_styles, frame_origins, media_origins, signature_hidden, maths_failed,
    renderer_version, rendered_role, render_stamp
FROM revisions
WHERE post_id = ?
ORDER BY number DESC
LIMIT 1;

-- name: RevisionsOfPostFrom :many
-- RevisionsOfPostFrom returns at most most of the revisions of the post
-- post_id above after, in order, with what renders them again.
SELECT id, body, font, lang, dir FROM revisions
WHERE post_id = sqlc.arg(post_id) AND id > sqlc.arg(after)
ORDER BY id
LIMIT sqlc.arg(most);

-- name: SetRevisionRender :one
-- SetRevisionRender replaces the render of the revision id, drawn again
-- at rendered_at, and returns its post and its role; no row when there
-- is no such revision.
UPDATE revisions
SET html = sqlc.arg(html), excerpt_html = sqlc.arg(excerpt_html), summary = sqlc.arg(summary),
    display_title = sqlc.arg(display_title), tags = sqlc.arg(tags), needs_maths = sqlc.arg(needs_maths),
    needs_code = sqlc.arg(needs_code), needs_styles = sqlc.arg(needs_styles), frame_origins = sqlc.arg(frame_origins),
    media_origins = sqlc.arg(media_origins), signature_hidden = sqlc.arg(signature_hidden),
    maths_failed = sqlc.arg(maths_failed), renderer_version = sqlc.arg(renderer_version),
    renderer_fingerprint = sqlc.arg(renderer_fingerprint), rendered_role = sqlc.arg(rendered_role), render_stamp = sqlc.arg(render_stamp),
    rendered_at = sqlc.arg(rendered_at)
WHERE id = sqlc.arg(id)
RETURNING post_id, role;

-- The licence closes this file rather than opening it: sqlc copies the
-- comments above a query into the code it generates, so a new query goes
-- above these lines.
--
-- SPDX-License-Identifier: AGPL-3.0-only
-- SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>
